package catalog_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"uvplatform.com/uvp-gb28181/app/gb28181/catalog"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

func TestReconcileChannelsWithdrawsMissingAndRestoresOriginalIdentity(t *testing.T) {
	db := newPipelineTestDB(t)
	p := catalog.New(db)
	ctx := context.Background()
	sender := catalog.Sender{OwnerDeptID: 10, SourceDeviceID: "37011200001170000001"}
	items := make([]catalog.CatalogItem, 8)
	for i := range items {
		items[i] = catalog.CatalogItem{DeviceID: fmt.Sprintf("370112000013200000%02d", i+1), StatusOn: true}
	}
	require.NoError(t, p.Ingest(ctx, sender, items))
	var original gbmodels.GbChannel
	require.NoError(t, db.Where("channel_id = ?", items[1].DeviceID).Take(&original).Error)
	require.NoError(t, db.Model(&original).Updates(map[string]any{"alias": "人工别名", "stream_transport": "UDP", "audio_enabled": false}).Error)
	parent := gbmodels.GbCatalogNode{Code: "manual", NodeType: gbmodels.NodeTypeVirtualOrg, OwnerDeptID: 10, Source: gbmodels.NodeSourceManual, Path: "/"}
	require.NoError(t, db.Create(&parent).Error)
	require.NoError(t, db.Create(&gbmodels.GbChannelMount{ChannelID: original.ID, ParentNodeID: parent.ID, OwnerDeptID: 10, MountSource: gbmodels.MountSourceManual}).Error)
	other := catalog.Sender{OwnerDeptID: 10, SourceDeviceID: "37011200001170000002"}
	require.NoError(t, p.Ingest(ctx, other, items[:1]))

	n, err := p.ReconcileChannels(ctx, sender, []string{items[0].DeviceID})
	require.NoError(t, err)
	require.Equal(t, 7, n)
	require.EqualValues(t, 1, countChannels(t, db, sender.SourceDeviceID))
	require.EqualValues(t, 1, countChannels(t, db, other.SourceDeviceID))
	var total int64
	require.NoError(t, db.Unscoped().Model(&gbmodels.GbChannel{}).Where("device_id = ?", sender.SourceDeviceID).Count(&total).Error)
	require.EqualValues(t, 8, total, "撤销不能物理删除原通道")
	var absent gbmodels.GbChannel
	require.NoError(t, db.Unscoped().Where("id = ?", original.ID).Take(&absent).Error)
	require.Equal(t, gbmodels.ChannelStatusOffline, absent.Status)

	require.NoError(t, p.Ingest(ctx, sender, items[1:2]))
	var restored gbmodels.GbChannel
	require.NoError(t, db.Where("channel_id = ? AND device_id = ?", original.ChannelID, sender.SourceDeviceID).Take(&restored).Error)
	require.Equal(t, original.ID, restored.ID)
	require.Equal(t, "人工别名", restored.Alias)
	require.Equal(t, "UDP", restored.StreamTransport)
	require.False(t, restored.AudioEnabled)
	require.EqualValues(t, 2, countChannels(t, db, sender.SourceDeviceID))
}

func TestReconcileChannelsExplicitEmptySnapshotWithdrawsAll(t *testing.T) {
	db := newPipelineTestDB(t)
	p := catalog.New(db)
	sender := catalog.Sender{OwnerDeptID: 10, SourceDeviceID: "37011200001170000001"}
	require.NoError(t, p.Ingest(t.Context(), sender, []catalog.CatalogItem{{DeviceID: "37011200001320000001", StatusOn: true}}))
	n, err := p.ReconcileChannels(t.Context(), sender, nil)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.EqualValues(t, 0, countChannels(t, db, sender.SourceDeviceID))
	n, err = p.ReconcileChannels(t.Context(), sender, nil)
	require.NoError(t, err)
	require.Zero(t, n, "重复快照幂等")
}

func TestReconcileChannelsRetiresShareWithoutRevivingOnReappearance(t *testing.T) {
	f := newCatalogShareFixture(t)
	n, err := f.pipeline.ReconcileChannels(t.Context(), f.sender, []string{f.channels[1].ChannelID})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	var retired gbmodels.GbChannelVideoShare
	require.NoError(t, f.db.Where("channel_pk = ?", f.channels[0].ID).Take(&retired).Error)
	require.False(t, retired.Enabled)
	require.NotNil(t, retired.RevokedAt)
	require.NoError(t, f.pipeline.Ingest(t.Context(), f.sender, []catalog.CatalogItem{{DeviceID: f.channels[0].ChannelID, StatusOn: true}}))
	var restored gbmodels.GbChannel
	require.NoError(t, f.db.Where("id = ?", f.channels[0].ID).Take(&restored).Error)
	_, err = f.shares.Resolve(t.Context(), f.links[0].PublicID, f.links[0].Signature)
	require.Error(t, err, "原分享链接不随通道恢复而复活")
	f.assertUnaffected(t)
}

func TestReconcileChannelsRollsBackShareRevocationWhenWithdrawalFails(t *testing.T) {
	f := newCatalogShareFixture(t)
	require.NoError(t, f.db.Callback().Update().Before("gorm:update").Register("test:fail_withdrawal", func(tx *gorm.DB) {
		if tx.Statement.Table == "gb_channel" {
			tx.AddError(errors.New("injected withdrawal failure"))
		}
	}))
	_, err := f.pipeline.ReconcileChannels(t.Context(), f.sender, []string{f.channels[1].ChannelID})
	require.ErrorContains(t, err, "injected withdrawal failure")
	require.EqualValues(t, 2, countChannels(t, f.db, f.sender.SourceDeviceID))
	_, err = f.shares.Resolve(t.Context(), f.links[0].PublicID, f.links[0].Signature)
	require.NoError(t, err, "the channel and its share must withdraw in the same transaction")
}

func TestIngestSnapshotRollsBackMidWrite(t *testing.T) {
	db := newPipelineTestDB(t)
	p := catalog.New(db)
	sender := catalog.Sender{OwnerDeptID: 10, SourceDeviceID: "37011200001170000001"}
	old := catalog.CatalogItem{DeviceID: "37011200001320000001", Name: "原通道", StatusOn: true}
	require.NoError(t, p.Ingest(t.Context(), sender, []catalog.CatalogItem{old}))
	var originalMounts []gbmodels.GbChannelMount
	require.NoError(t, db.Find(&originalMounts).Error)
	require.NotEmpty(t, originalMounts)
	require.NoError(t, db.Exec(`CREATE TRIGGER fail_channel BEFORE INSERT ON gb_channel
		WHEN NEW.channel_id = '37011200001320000005'
		BEGIN SELECT RAISE(ABORT, 'mid-write failure'); END`).Error)

	var items []catalog.CatalogItem
	var keep []string
	for i := 1; i <= 6; i++ {
		code := fmt.Sprintf("370112000013200000%02d", i)
		items = append(items, catalog.CatalogItem{DeviceID: code, Name: "新通道", CivilCode: "510184"})
		keep = append(keep, code)
	}
	n, err := p.IngestSnapshot(t.Context(), sender, items, keep)
	require.ErrorContains(t, err, "mid-write failure")
	require.Zero(t, n)
	var channels []gbmodels.GbChannel
	require.NoError(t, db.Unscoped().Find(&channels).Error)
	require.Len(t, channels, 1)
	require.Equal(t, old.Name, channels[0].Name)
	require.Equal(t, gbmodels.ChannelStatusOnline, channels[0].Status)
	var mounts []gbmodels.GbChannelMount
	require.NoError(t, db.Find(&mounts).Error)
	require.Equal(t, originalMounts, mounts)
	var nodes int64
	require.NoError(t, db.Unscoped().Model(&gbmodels.GbCatalogNode{}).Where("code = ?", "510184").Count(&nodes).Error)
	require.Zero(t, nodes)
}

func TestIngestSnapshotRollsBackWhenAreaWithdrawalFails(t *testing.T) {
	f := newCatalogShareFixture(t)
	area := catalog.CatalogItem{DeviceID: "510184", CatalogType: "0", Name: "原目录"}
	require.NoError(t, f.pipeline.Ingest(t.Context(), f.sender, []catalog.CatalogItem{area}))
	require.NoError(t, f.db.Exec(`CREATE TRIGGER fail_area BEFORE UPDATE OF deleted_at ON gb_catalog_node
		WHEN OLD.code = '510184' AND NEW.deleted_at IS NOT NULL
		BEGIN SELECT RAISE(ABORT, 'area withdrawal failure'); END`).Error)

	item := catalog.CatalogItem{DeviceID: f.channels[1].ChannelID, Name: "新名称"}
	n, err := f.pipeline.IngestSnapshot(t.Context(), f.sender, []catalog.CatalogItem{item}, []string{item.DeviceID})
	require.ErrorContains(t, err, "area withdrawal failure")
	require.EqualValues(t, 2, countChannels(t, f.db, f.sender.SourceDeviceID))
	require.Zero(t, n)
	var kept gbmodels.GbChannel
	require.NoError(t, f.db.Take(&kept, f.channels[1].ID).Error)
	require.Equal(t, f.channels[1].Name, kept.Name)
	_, err = f.shares.Resolve(t.Context(), f.links[0].PublicID, f.links[0].Signature)
	require.NoError(t, err, "对账失败不能撤销原通道分享")
}

func TestIngestSnapshotKeepsNewerNotificationAndAcceptsExplicitEmpty(t *testing.T) {
	f := newCatalogShareFixture(t)
	sender := catalog.Sender{SourceDeviceID: f.sender.SourceDeviceID}
	item := catalog.CatalogItem{DeviceID: "37011200001320000003", StatusOn: true}
	keep := []string{item.DeviceID, f.channels[1].ChannelID}
	n, err := f.pipeline.IngestSnapshot(t.Context(), sender, []catalog.CatalogItem{item}, keep)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.EqualValues(t, 2, countChannels(t, f.db, sender.SourceDeviceID))
	f.assertUnaffected(t)
	n, err = f.pipeline.IngestSnapshot(t.Context(), sender, nil, nil)
	require.NoError(t, err)
	require.Equal(t, 2, n)
	require.Zero(t, countChannels(t, f.db, sender.SourceDeviceID))
}
