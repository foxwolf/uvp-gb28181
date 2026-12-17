package subscribe

import (
	"testing"

	"github.com/stretchr/testify/require"

	"uvplatform.com/uvp-gb28181/app/gb28181/catalog"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

func TestCatalogReportedAreaNotify(t *testing.T) {
	db := newCatalogProcessorDB(t)
	device := &gbmodels.GbDevice{DeviceID: "51018400002000000001", OwnerDeptID: 1}
	require.NoError(t, db.Create(device).Error)
	p := NewCatalogProcessor(catalog.New(db))
	notify := func(code, event, attrs string) {
		t.Helper()
		body := `<Notify><CmdType>Catalog</CmdType><SN>9</SN><DeviceID>` + device.DeviceID + `</DeviceID><DeviceList Num="1"><Item><DeviceID>` + code + `</DeviceID><Event>` + event + `</Event>` + attrs + `</Item></DeviceList></Notify>`
		require.NoError(t, p.Process(t.Context(), device, Notification{Body: []byte(body)}))
	}
	const area = "51018400000000000001"
	const video = "51018400980030053202"
	notify(area, "ADD", `<CatalogType>0</CatalogType><Name>公园</Name><ParentID>510184</ParentID>`)
	notify("510184", "ADD", `<CatalogType>0</CatalogType><Name>崇州市</Name><ParentID>5101</ParentID>`)
	notify("5101", "ADD", `<CatalogType>0</CatalogType><Name>成都市</Name>`)
	notify(area, "UPDATE", `<Name>东湖公园</Name>`)
	notify(area, "UPDATE", `<CatalogType>0</CatalogType>`)
	notify("510184", "UPDATE", `<Name>崇州</Name>`)
	var city, county, park gbmodels.GbCatalogNode
	for code, node := range map[string]*gbmodels.GbCatalogNode{"5101": &city, "510184": &county, area: &park} {
		require.NoError(t, db.Where("code = ? AND node_type = ?", code, "reported_area").Take(node).Error)
	}
	require.Equal(t, &city.ID, county.ParentID)
	require.Equal(t, "崇州", county.Name)
	require.Equal(t, &county.ID, park.ParentID)
	require.Equal(t, catalog.BuildPath(county.Path, park.ID), park.Path)
	require.Equal(t, "东湖公园", park.Name)
	notify(video, "ADD", `<CatalogType>1</CatalogType><Name>湖边</Name><ParentID>`+device.DeviceID+`</ParentID><CivilCode>`+area+`</CivilCode>`)
	notify(video, "UPDATE", `<Status>ON</Status>`)
	var channels []gbmodels.GbChannel
	require.NoError(t, db.Find(&channels).Error)
	require.Len(t, channels, 1)
	require.Equal(t, area, channels[0].CivilCode)
	require.Equal(t, device.DeviceID, channels[0].ParentID)
	require.Equal(t, gbmodels.ChannelStatusOnline, channels[0].Status)
	var anomalies int64
	require.NoError(t, db.Model(&gbmodels.GbAnomalyRecord{}).Where("resolved = ?", false).Count(&anomalies).Error)
	require.Zero(t, anomalies)
	for range 2 {
		notify(area, "DEL", "")
	}
	var active int64
	require.NoError(t, db.Model(&gbmodels.GbCatalogNode{}).Where("id = ?", park.ID).Count(&active).Error)
	require.Zero(t, active)
}

func TestCatalogReportedAreaSparseVideoUpdatePreservesMount(t *testing.T) {
	db := newCatalogProcessorDB(t)
	device := &gbmodels.GbDevice{DeviceID: "51018400002000210000", OwnerDeptID: 1}
	require.NoError(t, db.Create(device).Error)
	p := NewCatalogProcessor(catalog.New(db))
	const video = "51018400980030053202"
	const physical = "51018400002000000002"
	const business = "51018400002150000001"
	const area = "51018400980030053201"
	notify := func(event, attrs string) {
		t.Helper()
		body := `<Notify><CmdType>Catalog</CmdType><SN>1</SN><DeviceID>` + device.DeviceID + `</DeviceID><DeviceList Num="1"><Item><DeviceID>` + video + `</DeviceID><CatalogType>1</CatalogType><Event>` + event + `</Event>` + attrs + `</Item></DeviceList></Notify>`
		require.NoError(t, p.Process(t.Context(), device, Notification{Body: []byte(body)}))
	}
	notify("ADD", `<ParentID>`+physical+`</ParentID><BusinessGroupID>`+business+`</BusinessGroupID><CivilCode>`+area+`</CivilCode><Status>OFF</Status>`)
	var group gbmodels.GbCatalogNode
	require.NoError(t, db.Where("code = ?", business).Take(&group).Error)
	var mount gbmodels.GbChannelMount
	require.NoError(t, db.Where("parent_node_id = ? AND is_primary = ?", group.ID, true).Take(&mount).Error)
	notify("UPDATE", `<Status>ON</Status>`)
	var channel gbmodels.GbChannel
	require.NoError(t, db.Take(&channel, mount.ChannelID).Error)
	require.Equal(t, gbmodels.ChannelStatusOnline, channel.Status)
	require.Equal(t, physical, channel.ParentID)
	require.Equal(t, area, channel.CivilCode)
	var node gbmodels.GbCatalogNode
	require.NoError(t, db.Where("channel_id = ?", channel.ID).Take(&node).Error)
	require.Equal(t, &group.ID, node.ParentID)
	var mounts []gbmodels.GbChannelMount
	require.NoError(t, db.Where("channel_id = ?", channel.ID).Find(&mounts).Error)
	require.Equal(t, []gbmodels.GbChannelMount{mount}, mounts)
}
