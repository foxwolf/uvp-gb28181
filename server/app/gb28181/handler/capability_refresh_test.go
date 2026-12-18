package handler

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"uvplatform.com/uvp-gb28181/app/gb28181/manscdp"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/ptz"
)

func newCapabilityRefreshTest(t *testing.T, deviceCode, deviceType string) *deviceCapabilityRefresher {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { conn.Close() })
	require.NoError(t, db.AutoMigrate(&gbmodels.GbDevice{}, &gbmodels.GbChannel{}, &gbmodels.GbPTZOperation{}))
	require.NoError(t, db.Create(&gbmodels.GbDevice{
		DeviceID: deviceCode, DeviceType: deviceType, Status: gbmodels.DeviceStatusOnline,
		IP: "192.0.2.10", Port: 5060, Transport: "UDP",
	}).Error)
	service, err := ptz.NewService(db, notifyPTZSender{}, time.Now)
	require.NoError(t, err)
	return &deviceCapabilityRefresher{db: db, ptz: service, workers: make(chan struct{}, 1)}
}

func TestCapabilityRefreshSkipsPlatformChannelQueries(t *testing.T) {
	for _, tc := range []struct{ name, deviceCode, deviceType string }{
		{"manual", "34020000001320000001", gbmodels.DeviceTypePlatform},
		{"central-signaling", "34020000002000000001", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newCapabilityRefreshTest(t, tc.deviceCode, tc.deviceType)
			require.NoError(t, r.db.Create(&gbmodels.GbChannel{
				DeviceID: tc.deviceCode, ChannelID: "34020000001310000001", ChannelType: gbmodels.ChannelTypeCamera,
			}).Error)
			channelReads := 0
			require.NoError(t, r.db.Callback().Query().Before("gorm:query").Register("count-platform-channel-reads", func(tx *gorm.DB) {
				if tx.Statement.Table == "gb_channel" {
					channelReads++
				}
			}))

			r.refreshDevice(context.Background(), tc.deviceCode, "first", 0)
			r.refreshDevice(context.Background(), tc.deviceCode, "follow-up", 1)
			var ops []gbmodels.GbPTZOperation
			require.NoError(t, r.db.Find(&ops).Error)
			require.Len(t, ops, 1)
			require.Equal(t, gbmodels.ControlTargetScopeDevice, ops[0].TargetScope)
			require.Equal(t, tc.deviceCode, ops[0].TargetCode)
			require.Contains(t, ops[0].PayloadJSON, manscdp.ConfigTypeBasicParam)
			require.Zero(t, channelReads, "平台首轮和补轮都不应扫描目录")
		})
	}
}

func TestCapabilityRefreshSkipsOfflineDevice(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&gbmodels.GbDevice{}))
	deviceCode := "34020000001320000001"
	require.NoError(t, db.Create(&gbmodels.GbDevice{DeviceID: deviceCode, Status: gbmodels.DeviceStatusOffline}).Error)
	channelReads := 0
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("count-channel-reads", func(tx *gorm.DB) {
		if tx.Statement.Table == "gb_channel" {
			channelReads++
		}
	}))

	r := &deviceCapabilityRefresher{db: db}
	r.refreshDevice(context.Background(), deviceCode, "offline", 0)
	require.Zero(t, channelReads, "offline device must not continue into capability queries")
}

// 能力刷新必须"只补没读到的通道"。
//
// 现场事故：67 通道的设备同步一次目录排了 136 条 ConfigDownload（两轮 × 68），
// 其中 96 条被 5 秒排队窗口判死。去重是这次修复的第一道闸：
// 已经成功读过 VideoParamOpt 的通道不再重复排。
func TestPendingCapabilityChannelsSkipsFreshChannels(t *testing.T) {
	channels := []gbmodels.GbChannel{
		{ID: 1, ChannelID: "34020000001320000001"},
		{ID: 2, ChannelID: "34020000001320000002"},
		{ID: 3, ChannelID: "34020000001320000003"},
	}
	fresh := map[string]struct{}{"34020000001320000002": {}}

	pending := pendingCapabilityChannels(channels, fresh)
	require.Len(t, pending, 2)
	require.Equal(t, "34020000001320000001", pending[0].ChannelID)
	require.Equal(t, "34020000001320000003", pending[1].ChannelID)

	// 全部刚读过 ⇒ 一条都不用发（第二波触发就该是空操作）。
	all := map[string]struct{}{
		"34020000001320000001": {}, "34020000001320000002": {}, "34020000001320000003": {},
	}
	require.Empty(t, pendingCapabilityChannels(channels, all))

	// 去重集合为空（查询失败）时必须退回"全读"，不能因为查不到就一条不发。
	require.Len(t, pendingCapabilityChannels(channels, nil), 3)
}

// 同一台设备同时只跑一轮刷新；轮内再来的触发登记为"待补"，
// ⛔ 不能直接丢弃——分批 Catalog 的后几批通道是刚入目录的，丢了就永远读不到能力。
func TestCapabilityRefresherSingleFlightPerDevice(t *testing.T) {
	r := &deviceCapabilityRefresher{
		running: make(map[string]struct{}),
		pending: make(map[string]struct{}),
	}
	require.True(t, r.begin("34020000002000000001"), "首次触发应抢占到执行权")
	require.False(t, r.begin("34020000002000000001"), "同一设备并发触发不得并行再跑一轮")
	require.True(t, r.consumePending("34020000002000000001"), "并发触发必须留下待补标记")
	require.False(t, r.consumePending("34020000002000000001"), "待补标记只消费一次")

	// 不同设备互不影响。
	require.True(t, r.begin("34020000002000000002"))

	r.finish("34020000002000000001")
	require.True(t, r.begin("34020000002000000001"), "收尾后应能重新被触发")
}

func TestCapabilityRefreshOnlyCurrentVideoChannels(t *testing.T) {
	const deviceCode = "34020000001180000001"
	r := newCapabilityRefreshTest(t, deviceCode, gbmodels.DeviceTypeNVR)
	types := []string{
		gbmodels.ChannelTypeCamera, gbmodels.ChannelTypeIPCamera,
		gbmodels.ChannelTypeAlarmInput, gbmodels.ChannelTypeAlarmOutput, gbmodels.ChannelTypeAlarmOutput2,
		gbmodels.ChannelTypeVoiceInput, gbmodels.ChannelTypeVoiceOutput, "", "999",
	}
	for i, channelType := range types {
		require.NoError(t, r.db.Create(&gbmodels.GbChannel{
			DeviceID: deviceCode, ChannelID: fmt.Sprintf("3402000000132%07d", i+1), ChannelType: channelType,
			Status: gbmodels.ChannelStatusOffline,
		}).Error)
	}
	now := time.Now()
	require.NoError(t, r.db.Create(&gbmodels.GbChannel{
		DeviceID: deviceCode, ChannelID: "34020000001320000010", ChannelType: gbmodels.ChannelTypeCamera, DeletedAt: &now,
	}).Error)
	r.refreshDevice(context.Background(), deviceCode, "first", 0)
	// 模拟下一批目录刚落库，补轮只应新增这一路。
	require.NoError(t, r.db.Create(&gbmodels.GbChannel{
		DeviceID: deviceCode, ChannelID: "34020000001320000011", ChannelType: gbmodels.ChannelTypeIPCamera,
	}).Error)
	r.refreshDevice(context.Background(), deviceCode, "follow-up", 1)

	var ops []gbmodels.GbPTZOperation
	require.NoError(t, r.db.Where("target_scope = ?", gbmodels.ControlTargetScopeChannel).Order("target_code").Find(&ops).Error)
	want := []string{"34020000001320000001", "34020000001320000002", "34020000001320000011"}
	require.Len(t, ops, len(want), "补轮不重复入队，目录 OFF 不影响能力读取")
	for i, op := range ops {
		require.Equal(t, want[i], op.TargetCode)
		require.Contains(t, op.PayloadJSON, manscdp.ConfigTypeVideoParamOpt)
	}
}

func TestCapabilityRefreshDoesNotInferPlatformFromMalformedCode(t *testing.T) {
	const deviceCode = "vendor00002000000001" // 第 11–13 位是 200，但并非合法的 20 位数字编码。
	r := newCapabilityRefreshTest(t, deviceCode, "")
	require.NoError(t, r.db.Create(&gbmodels.GbChannel{
		DeviceID: deviceCode, ChannelID: "34020000001310000001", ChannelType: gbmodels.ChannelTypeCamera,
	}).Error)
	r.refreshDevice(context.Background(), deviceCode, "follow-up", 1)
	var op gbmodels.GbPTZOperation
	require.NoError(t, r.db.First(&op).Error)
	require.Equal(t, "34020000001310000001", op.TargetCode)
}

func TestCapabilityRefreshSkipsFreshLookupWithoutCurrentVideo(t *testing.T) {
	const deviceCode = "34020000001320000001"
	r := newCapabilityRefreshTest(t, deviceCode, gbmodels.DeviceTypeIPC)
	require.NoError(t, r.db.Create(&[]gbmodels.GbChannel{
		{DeviceID: deviceCode, ChannelID: "34020000001310000001", ChannelType: gbmodels.ChannelTypeCamera},
		{DeviceID: deviceCode, ChannelID: "34020000001340000001", ChannelType: gbmodels.ChannelTypeAlarmInput},
	}).Error)
	require.NoError(t, r.db.Model(&gbmodels.GbChannel{}).Where("channel_type = ?", gbmodels.ChannelTypeCamera).Update("catalog_present", false).Error)
	operationReads := 0
	require.NoError(t, r.db.Callback().Query().Before("gorm:query").Register("count-operation-reads", func(tx *gorm.DB) {
		if tx.Statement.Table == "gb_ptz_operation" {
			operationReads++
		}
	}))

	r.refreshDevice(context.Background(), deviceCode, "follow-up", 1)
	require.Zero(t, operationReads, "只剩已撤销视频和报警资源时，不应查询去重集合或逐路入队")
}
