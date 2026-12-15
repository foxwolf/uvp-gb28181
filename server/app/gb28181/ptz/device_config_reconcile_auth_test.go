package ptz

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	gbconfig "uvplatform.com/uvp-gb28181/app/gb28181/config"
	"uvplatform.com/uvp-gb28181/app/gb28181/manscdp"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/playauth"
	"uvplatform.com/uvp-gb28181/internal/authoritytest"
)

// 回归：授权开启时，DeviceConfig 下发被设备确认后自动派生的回读子操作必须带
// 独立授权绑定。曾经的实现直接 INSERT 无 epoch/intent 的子操作，scheduler 立刻判
// DEVICE_EPOCH_REVOKED —— 页面表现为"下发成功但录像计划读取失败"。
func TestApplyDeviceConfigAckCreatesAuthorizedReconcileChild(t *testing.T) {
	if !authoritytest.InProcess(t) {
		return
	}
	f := newSchedulerFixture(t, 1, true)
	require.NoError(t, f.db.Exec("ALTER TABLE gb_device ADD COLUMN access_epoch BIGINT DEFAULT 1").Error)
	require.NoError(t, f.db.Exec("ALTER TABLE gb_device ADD COLUMN cleanup_completed_epoch BIGINT DEFAULT 1").Error)
	require.NoError(t, f.db.Exec("ALTER TABLE gb_device ADD COLUMN legacy_revoked_before DATETIME NULL").Error)
	const device = "34020000001320000090"
	const channel = "37010000001320000001"
	require.NoError(t, f.db.Exec("UPDATE gb_device SET device_id=? WHERE id=1", device).Error)
	require.NoError(t, f.db.Exec("UPDATE gb_channel SET device_id=?, channel_id=? WHERE id=1", device, channel).Error)
	require.NoError(t, f.db.AutoMigrate(&playauth.DeviceOperationIntent{}, &gbmodels.GbDeviceConfig{}))

	authority := authoritytest.Register(t, f.db, "")
	intents, err := playauth.NewAuthorizedDeviceOperationIntentStore(f.db, authority)
	require.NoError(t, err)
	barrier, err := playauth.NewAuthorizedDeviceOperationBarrier(playauth.NewDeviceSecurityStore(f.db), authority)
	require.NoError(t, err)
	service, err := NewAuthorizedService(f.db, f.sender, f.clock.Now, intents, barrier)
	require.NoError(t, err)
	f.scheduler = NewScheduler(service, WithSchedulerDispatcher(f.dispatcher))
	gbconfig.RequirePlayAuth()

	target := Target{DeviceID: 1, DeviceCode: device, DeviceEpoch: 1, ChannelID: 1, ChannelCode: channel,
		IP: "192.0.2.10", Port: 5060, Transport: "UDP", DeviceOnline: true, ChannelOnline: true}
	blocks := manscdp.DeviceConfigBlocks{FrameMirror: &manscdp.FrameMirrorBlock{Value: manscdp.FrameMirrorLeftRight}}
	op, err := service.ApplyDeviceConfig(context.Background(), target, blocks, 1, 1, "dc-auth-reconcile")
	require.NoError(t, err)
	require.NoError(t, f.scheduler.RunDue(f.clock.Now()))
	f.dispatcher.Drain()
	require.Len(t, f.sender.Calls(), 1)

	ack := []byte(fmt.Sprintf(`<Response><CmdType>DeviceConfig</CmdType><SN>%d</SN><DeviceID>%s</DeviceID><Result>OK</Result></Response>`, op.SN, channel))
	require.NoError(t, service.OnPTZMessage(context.Background(), device, "dc-ack", "1", ack))

	parent := loadSchedulerOperation(t, f.db, op.ID)
	require.Equal(t, gbmodels.PTZOperationAccepted, parent.Status)
	require.NotNil(t, parent.ReconcileOperationID)
	var child gbmodels.GbPTZOperation
	require.NoError(t, f.db.First(&child, "operation_id=?", *parent.ReconcileOperationID).Error)
	require.Equal(t, gbmodels.PTZOperationQueued, child.Status)
	require.NotNil(t, child.DeviceEpoch, "子操作缺少 device_epoch 会被 scheduler 立即判授权失效")
	require.EqualValues(t, 1, *child.DeviceEpoch)
	require.NotNil(t, child.DeviceIntentID)
	require.NotEqual(t, *op.DeviceIntentID, *child.DeviceIntentID)
	var intent playauth.DeviceOperationIntent
	require.NoError(t, f.db.First(&intent, "operation_id=?", *child.DeviceIntentID).Error)
	require.Equal(t, playauth.IntentReserved, intent.State)

	require.NoError(t, f.scheduler.RunDue(f.clock.Now()))
	f.dispatcher.Drain()
	require.Len(t, f.sender.Calls(), 2, "对账子操作应能真正发出 ConfigDownload")
	require.NotEqual(t, gbmodels.PTZOperationRejected, loadSchedulerOperation(t, f.db, child.ID).Status)
}

// 回归：抓拍会话（action=snapshot_config）的设备配置应答过去被授权观察拒绝
// （ReserveDeviceConfigReconcile 只认 apply_device_config），导致设备明明回了
// Result=OK，operation 还是被记成 APPLICATION_TIMEOUT，抓拍配置的自动回读也
// 排不出来。快照配置与通用设备配置走同一条 ack/对账路径。
func TestSnapshotConfigAckCreatesAuthorizedReconcileChild(t *testing.T) {
	if !authoritytest.InProcess(t) {
		return
	}
	f := newSchedulerFixture(t, 1, true)
	require.NoError(t, f.db.Exec("ALTER TABLE gb_device ADD COLUMN access_epoch BIGINT DEFAULT 1").Error)
	require.NoError(t, f.db.Exec("ALTER TABLE gb_device ADD COLUMN cleanup_completed_epoch BIGINT DEFAULT 1").Error)
	require.NoError(t, f.db.Exec("ALTER TABLE gb_device ADD COLUMN legacy_revoked_before DATETIME NULL").Error)
	const device = "34020000001320000090"
	const channel = "37010000001320000001"
	require.NoError(t, f.db.Exec("UPDATE gb_device SET device_id=? WHERE id=1", device).Error)
	require.NoError(t, f.db.Exec("UPDATE gb_channel SET device_id=?, channel_id=? WHERE id=1", device, channel).Error)
	require.NoError(t, f.db.AutoMigrate(&playauth.DeviceOperationIntent{}, &gbmodels.GbDeviceConfig{}))

	authority := authoritytest.Register(t, f.db, "")
	intents, err := playauth.NewAuthorizedDeviceOperationIntentStore(f.db, authority)
	require.NoError(t, err)
	barrier, err := playauth.NewAuthorizedDeviceOperationBarrier(playauth.NewDeviceSecurityStore(f.db), authority)
	require.NoError(t, err)
	service, err := NewAuthorizedService(f.db, f.sender, f.clock.Now, intents, barrier)
	require.NoError(t, err)
	f.scheduler = NewScheduler(service, WithSchedulerDispatcher(f.dispatcher))
	gbconfig.RequirePlayAuth()

	target := Target{DeviceID: 1, DeviceCode: device, DeviceEpoch: 1, ChannelID: 1, ChannelCode: channel,
		IP: "192.0.2.10", Port: 5060, Transport: "UDP", DeviceOnline: true, ChannelOnline: true}
	snapNum, interval := 1, 1
	uploadURL, sessionID := "http://192.168.10.106:5177/api/gb28181/device-snapshots/uploads/tok/", "7c04d7ed-262a-40ff-b7d2-3716f6c9b674"
	blocks := manscdp.DeviceConfigBlocks{SnapShot: &manscdp.SnapShotBlock{
		SnapNum: &snapNum, Interval: &interval, UploadURL: &uploadURL, SessionID: &sessionID,
	}}
	op, err := service.Execute(context.Background(), target, Command{
		CmdType: manscdp.CmdDeviceConfig, Action: ActionSnapshotConfig, IdempotencyKey: "snapshot-auth-reconcile",
		Payload: map[string]interface{}{
			"configTypes": []string{manscdp.ConfigTypeSnapShotConfig},
			"blocks":      blocks,
			"sessionId":   sessionID, "snapNum": snapNum, "interval": interval,
		},
		ResponseRequired: true, MaxAttempts: 1,
		Build: func(sn int) ([]byte, error) {
			return manscdp.BuildDeviceConfigBlocksWithProfile(target.Profile, target.ChannelCode, sn, blocks)
		},
	})
	require.NoError(t, err)
	require.NoError(t, f.scheduler.RunDue(f.clock.Now()))
	f.dispatcher.Drain()
	require.Len(t, f.sender.Calls(), 1)

	ack := []byte(fmt.Sprintf(`<Response><CmdType>DeviceConfig</CmdType><SN>%d</SN><DeviceID>%s</DeviceID><Result>OK</Result></Response>`, op.SN, channel))
	require.NoError(t, service.OnPTZMessage(context.Background(), device, "snap-ack", "1", ack))

	parent := loadSchedulerOperation(t, f.db, op.ID)
	require.Equal(t, gbmodels.PTZOperationAccepted, parent.Status)
	require.NotNil(t, parent.ReconcileOperationID)
	var child gbmodels.GbPTZOperation
	require.NoError(t, f.db.First(&child, "operation_id=?", *parent.ReconcileOperationID).Error)
	require.NotNil(t, child.DeviceEpoch)
	require.NotNil(t, child.DeviceIntentID)
	require.NotEqual(t, *op.DeviceIntentID, *child.DeviceIntentID)

	require.NoError(t, f.scheduler.RunDue(f.clock.Now()))
	f.dispatcher.Drain()
	require.Len(t, f.sender.Calls(), 2, "抓拍配置对账子操作应能真正发出 ConfigDownload")
}
