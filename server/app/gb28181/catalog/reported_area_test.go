package catalog_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"uvplatform.com/uvp-gb28181/app/gb28181/catalog"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

func TestReportedAreaCorrectsLegacyIdentityInSourceOnly(t *testing.T) {
	db := newPipelineTestDB(t)
	p := catalog.New(db)
	ctx := t.Context()
	sender := catalog.Sender{OwnerDeptID: 10, SourceDeviceID: "51018400002000000001"}
	other := catalog.Sender{OwnerDeptID: 10, SourceDeviceID: "51018400002000000002"}
	const oldCamera = "51018400000000000001"
	const oldOrg = "51018400002160000002"
	legacy := []catalog.CatalogItem{{DeviceID: oldCamera}, {DeviceID: oldOrg}, {DeviceID: "510184"}}
	for _, s := range []catalog.Sender{sender, other} {
		require.NoError(t, db.Create(&gbmodels.GbDevice{DeviceID: s.SourceDeviceID, OwnerDeptID: s.OwnerDeptID}).Error)
		require.NoError(t, p.Ingest(ctx, s, legacy))
	}
	items := []catalog.CatalogItem{
		{DeviceID: oldCamera, CatalogType: "0", Name: "街道", ParentID: "510184"},
		{DeviceID: oldOrg, CatalogType: "0", Name: "社区", ParentID: oldCamera},
		{DeviceID: "510184", CatalogType: "0", Name: "崇州市"},
	}
	for range 2 {
		require.NoError(t, p.Ingest(ctx, sender, items))
	}
	var nodes []gbmodels.GbCatalogNode
	require.NoError(t, db.Where("source_device_id = ?", sender.SourceDeviceID).Find(&nodes).Error)
	require.Len(t, nodes, 3)
	for _, n := range nodes {
		require.Equal(t, gbmodels.NodeTypeReportedArea, n.NodeType)
		require.False(t, n.Anomaly)
		require.Nil(t, n.ChannelID)
		require.Nil(t, n.DeviceID)
	}
	require.Zero(t, countChannels(t, db, sender.SourceDeviceID))
	require.EqualValues(t, 1, countChannels(t, db, other.SourceDeviceID))
	require.NoError(t, p.Ingest(ctx, other, items))
	_, err := p.ReconcileChannels(ctx, sender, nil)
	require.NoError(t, err)
	var active []gbmodels.GbCatalogNode
	require.NoError(t, db.Where("node_type = ?", gbmodels.NodeTypeReportedArea).Find(&active).Error)
	require.Len(t, active, 3)
	for _, n := range active {
		require.Equal(t, other.SourceDeviceID, n.SourceDeviceID)
	}
	var shared int64
	require.NoError(t, db.Model(&gbmodels.GbCatalogNode{}).Where("node_type = ? AND code = ?", gbmodels.NodeTypeCivilCode, "510184").Count(&shared).Error)
	require.EqualValues(t, 1, shared)
}

func TestReportedAreaSparseVideoAndParentReappearance(t *testing.T) {
	db := newPipelineTestDB(t)
	p := catalog.New(db)
	ctx := t.Context()
	sender := catalog.Sender{OwnerDeptID: 10, SourceDeviceID: "51018400002000000001"}
	area := catalog.CatalogItem{DeviceID: "510184", CatalogType: "0", Name: "崇州市"}
	child := catalog.CatalogItem{DeviceID: "510184-2", CatalogType: "0", Name: "东门", ParentID: area.DeviceID}
	video := catalog.CatalogItem{DeviceID: "37011200001320000001", CatalogType: "1", Name: "监控", CivilCode: area.DeviceID, ParentID: sender.SourceDeviceID}
	require.NoError(t, p.Ingest(ctx, sender, []catalog.CatalogItem{child, area, video}))
	require.NoError(t, p.IngestDelta(ctx, sender, "UPDATE", catalog.CatalogItem{DeviceID: video.DeviceID, StatusOn: true}))
	var ch gbmodels.GbChannel
	require.NoError(t, db.Take(&ch).Error)
	require.Equal(t, area.DeviceID, ch.CivilCode)
	require.NoError(t, p.IngestDelta(ctx, sender, "DEL", catalog.CatalogItem{DeviceID: area.DeviceID}))
	require.NoError(t, p.IngestDelta(ctx, sender, "ADD", area))
	var parent, leaf gbmodels.GbCatalogNode
	require.NoError(t, db.Where("node_type = ? AND code = ?", gbmodels.NodeTypeReportedArea, area.DeviceID).Take(&parent).Error)
	require.NoError(t, db.Where("node_type = ? AND code = ?", gbmodels.NodeTypeReportedArea, child.DeviceID).Take(&leaf).Error)
	require.Equal(t, &parent.ID, leaf.ParentID)
	require.Equal(t, catalog.BuildPath(parent.Path, leaf.ID), leaf.Path)
}

func TestReportedAreaVideoRefreshClearsOldAnomaly(t *testing.T) {
	db := newPipelineTestDB(t)
	p := catalog.New(db)
	sender := catalog.Sender{OwnerDeptID: 10, SourceDeviceID: "51018400002000210000"}
	video := catalog.CatalogItem{DeviceID: "51018400980030053202", CivilCode: "51018400980030053201", ParentID: sender.SourceDeviceID}
	require.NoError(t, p.Ingest(t.Context(), sender, []catalog.CatalogItem{video}))
	var before gbmodels.GbCatalogNode
	require.NoError(t, db.Where("code = ?", video.DeviceID).Take(&before).Error)
	require.True(t, before.Anomaly)
	video.CatalogType = "1"
	require.NoError(t, p.Ingest(t.Context(), sender, []catalog.CatalogItem{video}))
	require.NoError(t, p.IngestDelta(t.Context(), sender, "UPDATE", catalog.CatalogItem{DeviceID: video.DeviceID, Name: "新名称"}))
	var after gbmodels.GbCatalogNode
	require.NoError(t, db.Take(&after, before.ID).Error)
	require.False(t, after.Anomaly)
	require.Equal(t, before.ChannelID, after.ChannelID)
	var count int64
	require.NoError(t, db.Model(&gbmodels.GbAnomalyRecord{}).Where("resolved = ?", false).Count(&count).Error)
	require.Zero(t, count)
}
