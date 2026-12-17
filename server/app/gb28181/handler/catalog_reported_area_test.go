package handler

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"uvplatform.com/uvp-gb28181/app/gb28181/catalog"
	"uvplatform.com/uvp-gb28181/app/gb28181/catalogprogress"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

func TestCatalogReportedAreaSnapshot(t *testing.T) {
	db, device, _ := newCatalogSnapshotFixture(t)
	const video = "51018400980030053202"
	areas := []struct{ code, name string }{
		{"51", "四川省"}, {"5101", "成都市"}, {"510184", "崇州市"},
		{"5101840098003000", "三江街道"}, {"51018400980030053201", "胜利社区"}, {"51018400002160000001", "小区"}, {"-2", "空目录"},
	}
	var items []string
	parent := device
	for _, area := range areas {
		items = append(items, fmt.Sprintf(`<Item><DeviceID>%s</DeviceID><Name>%s</Name><ParentID>%s</ParentID><CatalogType>0</CatalogType></Item>`, area.code, area.name, parent))
		parent = area.code
	}
	items = append(items, fmt.Sprintf(`<Item><DeviceID>%s</DeviceID><Name>入口</Name><ParentID>%s</ParentID><CivilCode>%s</CivilCode><CatalogType>1</CatalogType><Status>ON</Status></Item>`, video, device, areas[4].code))
	send := func(sn, total int, part []string) {
		body := fmt.Sprintf(`<Response><CmdType>Catalog</CmdType><SN>%d</SN><DeviceID>%s</DeviceID><SumNum>%d</SumNum><DeviceList Num="%d">%s</DeviceList></Response>`, sn, device, total, len(part), strings.Join(part, ""))
		HandleCatalogResponse(t.Context(), []byte(body), device, "split", "1")
	}
	var ids []uint
	for sn := 2; sn <= 3; sn++ {
		catalogprogress.Default.BeginQuery(device, sn, "")
		send(sn, len(items), items[3:])
		send(sn, len(items), items[3:])
		send(sn, len(items), items[:3])
		var nodes []gbmodels.GbCatalogNode
		require.NoError(t, db.Where("node_type = ?", "reported_area").Order("id").Find(&nodes).Error)
		require.Len(t, nodes, len(areas))
		var pid *uint
		path := "/"
		for i, node := range nodes {
			if sn == 2 {
				ids = append(ids, node.ID)
			}
			require.Equal(t, ids[i], node.ID)
			require.Equal(t, areas[i].code, node.Code)
			require.Equal(t, areas[i].name, node.Name)
			require.Equal(t, device, node.SourceDeviceID)
			require.EqualValues(t, 1, node.OwnerDeptID)
			require.Equal(t, pid, node.ParentID)
			path = catalog.BuildPath(path, node.ID)
			require.Equal(t, path, node.Path)
			pid = &node.ID
		}
		var videos []gbmodels.GbChannel
		require.NoError(t, db.Find(&videos).Error)
		require.Len(t, videos, 1)
		require.Equal(t, video, videos[0].ChannelID)
		require.Equal(t, device, videos[0].ParentID)
		require.Equal(t, areas[4].code, videos[0].CivilCode)
		var count int64
		require.NoError(t, db.Model(&gbmodels.GbCatalogNode{}).Where("length(civil_code) > 6 OR anomaly = ?", true).Count(&count).Error)
		require.Zero(t, count)
	}
	catalogprogress.Default.BeginQuery(device, 4, "")
	send(4, 0, nil)
	var remaining int64
	require.NoError(t, db.Model(&gbmodels.GbCatalogNode{}).Where("node_type = ?", "reported_area").Count(&remaining).Error)
	require.Zero(t, remaining)
}
