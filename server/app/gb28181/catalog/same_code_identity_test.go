package catalog_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"uvplatform.com/uvp-gb28181/app/gb28181/catalog"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

func TestIngestSnapshotKeepsAreaAndChannelWithSameDeviceID(t *testing.T) {
	db := newPipelineTestDB(t)
	p := catalog.New(db)
	sender := catalog.Sender{OwnerDeptID: 10, SourceDeviceID: "51018400002000210000"}
	sharedCode := "51018400980010341201"

	_, err := p.IngestSnapshot(t.Context(), sender, []catalog.CatalogItem{
		{DeviceID: sharedCode, CatalogType: "1", Name: "视频通道", ParentID: sender.SourceDeviceID, CivilCode: "510184", StatusOn: true},
		{DeviceID: sharedCode, CatalogType: "0", Name: "目录节点", ParentID: "5101840098001000"},
		{DeviceID: "51018400980010341202", CatalogType: "1", Name: "目录下通道", ParentID: sharedCode, CivilCode: "510184", StatusOn: true},
	}, []string{sharedCode, "51018400980010341202"})
	require.NoError(t, err)

	var area gbmodels.GbCatalogNode
	require.NoError(t, db.Where("owner_dept_id = ? AND source_device_id = ? AND node_type = ? AND code = ?",
		sender.OwnerDeptID, sender.SourceDeviceID, gbmodels.NodeTypeReportedArea, sharedCode).Take(&area).Error)
	var channelNode gbmodels.GbCatalogNode
	require.NoError(t, db.Where("owner_dept_id = ? AND source_device_id = ? AND node_type = ? AND code = ?",
		sender.OwnerDeptID, sender.SourceDeviceID, gbmodels.NodeTypeChannel, sharedCode).Take(&channelNode).Error)

	var channel gbmodels.GbChannel
	require.NoError(t, db.Where("device_id = ? AND channel_id = ?", sender.SourceDeviceID, sharedCode).Take(&channel).Error)
	require.Equal(t, channel.ID, *channelNode.ChannelID)
	require.NotEqual(t, area.ID, channelNode.ID)
	var childNode gbmodels.GbCatalogNode
	require.NoError(t, db.Where("owner_dept_id = ? AND source_device_id = ? AND node_type = ? AND code = ?",
		sender.OwnerDeptID, sender.SourceDeviceID, gbmodels.NodeTypeChannel, "51018400980010341202").Take(&childNode).Error)
	require.NotNil(t, childNode.ParentID)
	require.Equal(t, area.ID, *childNode.ParentID)
}

func TestTypedSnapshotKeepDoesNotCrossPreserveSameCodeResource(t *testing.T) {
	db := newPipelineTestDB(t)
	p := catalog.New(db)
	sender := catalog.Sender{OwnerDeptID: 10, SourceDeviceID: "51018400002000210000"}
	code := "51018400980010341201"
	_, err := p.IngestSnapshot(t.Context(), sender, []catalog.CatalogItem{
		{DeviceID: code, CatalogType: "0", Name: "目录"},
		{DeviceID: code, CatalogType: "1", Name: "通道", ParentID: sender.SourceDeviceID},
	}, []string{code})
	require.NoError(t, err)
	_, err = p.IngestSnapshotWithIdentities(t.Context(), sender, []catalog.CatalogItem{{DeviceID: code, CatalogType: "0", Name: "目录更新"}}, []catalog.CatalogIdentity{{DeviceID: code, CatalogType: "0"}})
	require.NoError(t, err)
	var areaCount, channelCount int64
	require.NoError(t, db.Model(&gbmodels.GbCatalogNode{}).Where("code = ? AND node_type = ?", code, gbmodels.NodeTypeReportedArea).Count(&areaCount).Error)
	require.NoError(t, db.Model(&gbmodels.GbCatalogNode{}).Where("code = ? AND node_type = ?", code, gbmodels.NodeTypeChannel).Count(&channelCount).Error)
	require.EqualValues(t, 1, areaCount, "保留目录不能因同码通道被撤销")
	require.EqualValues(t, 1, channelCount, "通道历史节点保留，但不能继续作为目录成员")
	var channel gbmodels.GbChannel
	require.NoError(t, db.Unscoped().Where("device_id = ? AND channel_id = ?", sender.SourceDeviceID, code).Take(&channel).Error)
	require.False(t, bool(channel.CatalogPresent), "目录身份保留不能意外保留同码通道成员状态")
}

func TestPruneOnlyRemovesSameCodeVideo(t *testing.T) {
	db := newPipelineTestDB(t)
	p := catalog.New(db)
	sender := catalog.Sender{OwnerDeptID: 10, SourceDeviceID: "51018400002000210000"}
	code := "51018400980010341201"
	require.NoError(t, p.Ingest(t.Context(), sender, []catalog.CatalogItem{{DeviceID: code, CatalogType: "0"}, {DeviceID: code, CatalogType: "1"}}))
	require.Error(t, p.IngestDelta(t.Context(), sender, "DEL", catalog.CatalogItem{DeviceID: code}), "缺少类型时不能同时删除两类资源")
	n, err := p.PruneChannels(t.Context(), sender, []string{"other"})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	var node gbmodels.GbCatalogNode
	require.NoError(t, db.Where("code = ?", code).Take(&node).Error)
	require.Equal(t, gbmodels.NodeTypeReportedArea, node.NodeType)
}
