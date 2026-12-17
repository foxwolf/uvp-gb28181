package controllers_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/text/encoding/simplifiedchinese"
	"gorm.io/gorm"
	"uvplatform.com/uvp-gb28181/app/gb28181/catalog"
	"uvplatform.com/uvp-gb28181/app/gb28181/catalogprogress"
	"uvplatform.com/uvp-gb28181/app/gb28181/civilcode"
	gbcontrollers "uvplatform.com/uvp-gb28181/app/gb28181/controllers"
	"uvplatform.com/uvp-gb28181/app/gb28181/directory"
	"uvplatform.com/uvp-gb28181/app/gb28181/handler"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

type reportedCivilLookup struct{}

func (reportedCivilLookup) Lookup(code string) any {
	if code == "510184" {
		return code
	}
	return nil
}

// 保留样本的目录关系，中文名称使用示例。第一个村的前缀和通道不同，四路的物理父级均为平台。
func TestReportedAreaCatalogToChannelList(t *testing.T) {
	r, db := newDeviceMgmtRouter(t)
	r.GET("/tree", gbcontrollers.NewDirectoryController(func() *gorm.DB { return db }).Tree)
	require.NoError(t, db.AutoMigrate(&civilcode.SysCivilCode{}))
	require.NoError(t, db.Create(&[]civilcode.SysCivilCode{{Code: "510000", Name: "四川省", Level: 1}, {Code: "510100", Name: "成都市", ParentCode: "510000", Level: 2}, {Code: "510184", Name: "崇州市", ParentCode: "510100", Level: 3}}).Error)
	const platform = "51018400002000210000"
	require.NoError(t, db.Create(&gbmodels.GbDevice{DeviceID: platform, Name: "平台甲", OwnerDeptID: 1}).Error)
	previous := catalogprogress.Default
	catalogprogress.Default = catalogprogress.NewTracker(time.Minute, time.Minute)
	catalog.SetCivilCodeLookup(reportedCivilLookup{})
	t.Cleanup(func() { catalog.SetCivilCodeLookup(nil) })
	handler.SetCatalogPipeline(catalog.New(db))
	t.Cleanup(func() { handler.SetCatalogPipeline(nil); catalogprogress.Default = previous })
	const street = "5101840098003000"
	areas := [][3]string{
		{"51", platform, "四川"}, {"5101", "51", "成都"}, {"510184", "5101", "崇州"}, {street, "510184", "三江街道"},
		{"51018009840032013901", street, "甲村"}, {"51018400980030053201", street, "胜利社区"}, {"51018400980032023301", street, "乙村"},
		{"-2", "51", "其他"}, {"51018400002160000009", "510184", "备用甲"}, {"51018400002160000008", "510184", "备用乙"}, {"51018400002160000007", "510184", "备用丙"},
	}
	channels := []string{"51018400980032013902", "51018400980030053202", "51018400980030053203", "51018400980032023302"}
	var items []string
	for _, a := range areas {
		items = append(items, fmt.Sprintf(`<Item><DeviceID>%s</DeviceID><Name>%s</Name><ParentID>%s</ParentID><CatalogType>0</CatalogType><CivilCode>%s</CivilCode></Item>`, a[0], a[2], a[1], a[1]))
	}
	for i, idx := range []int{4, 5, 5, 6} {
		items = append(items, fmt.Sprintf(`<Item><DeviceID>%s</DeviceID><Name>摄像机%d</Name><Status>ON</Status><Parental>0</Parental><CatalogType>1</CatalogType><CivilCode>%s</CivilCode><ParentID>%s</ParentID></Item>`, channels[i], i, areas[idx][0], platform))
	}
	send := func(sn int, rows []string) {
		xml := fmt.Sprintf(`<?xml version="1.0" encoding="GB2312"?><Response><CmdType>Catalog</CmdType><SN>%d</SN><DeviceID>%s</DeviceID><SumNum>%d</SumNum><DeviceList Num="%d">%s</DeviceList></Response>`, sn, platform, len(rows), len(rows), strings.Join(rows, ""))
		body, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(xml))
		require.NoError(t, err)
		catalogprogress.Default.BeginQuery(platform, sn, "")
		handler.HandleCatalogResponse(t.Context(), body, platform, "test", "1")
	}
	query := func(path string, out any) {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		require.Equal(t, 200, w.Code, w.Body.String())
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), out))
	}
	list := func(key string) []string {
		var res struct {
			Data struct {
				List []struct{ ChannelID, DeviceName string }
			}
		}
		query("/api/gb28181/device-mgmt/channels?directoryView=administrative&directoryKey="+key, &res)
		var ids []string
		for _, ch := range res.Data.List {
			require.Equal(t, "平台甲", ch.DeviceName)
			ids = append(ids, ch.ChannelID)
		}
		return ids
	}
	// 模拟旧版忽略 CatalogType 后已经入库的目录，再让新版本完整同步。
	legacy := make([]string, len(items))
	strip := strings.NewReplacer("<CatalogType>0</CatalogType>", "", "<CatalogType>1</CatalogType>", "")
	for i, item := range items {
		legacy[i] = strip.Replace(item)
	}
	send(1, legacy)
	for sn := 2; sn <= 4; sn++ {
		send(sn, items)
	}
	var active int64
	require.NoError(t, db.Model(&gbmodels.GbChannel{}).Count(&active).Error)
	require.EqualValues(t, 4, active)
	var res struct {
		Data struct{ List []directory.DirectoryNodeVO }
	}
	query("/tree?view=administrative", &res)
	nodes := map[string]directory.DirectoryNodeVO{}
	var walk func([]directory.DirectoryNodeVO)
	walk = func(tree []directory.DirectoryNodeVO) {
		for _, n := range tree {
			require.Nil(t, n.Device)
			require.NotContains(t, nodes, n.Code)
			nodes[n.Code] = n
			walk(n.Children)
		}
	}
	walk(res.Data.List)
	require.Len(t, nodes, 11)
	for _, a := range areas[1:] {
		parent := a[1]
		if len(parent) < 6 {
			parent += strings.Repeat("0", 6-len(parent))
		}
		code := a[0]
		if code == "5101" {
			code = "510100"
		}
		require.Contains(t, nodes[parent].Children, nodes[code], "目录 %s 的直属父级应为 %s", code, parent)
	}
	var normalized int64
	require.NoError(t, db.Model(&gbmodels.GbCatalogNode{}).Where("node_type = ? AND civil_code = ?", gbmodels.NodeTypeChannel, "510184").Count(&normalized).Error)
	require.EqualValues(t, 4, normalized, "通道目录项保留级联使用的标准区划码")
	require.Equal(t, 4, nodes[street].Count)
	require.Equal(t, "三江街道", nodes[street].Name)
	require.Empty(t, nodes[street].Meta["directKey"])
	require.ElementsMatch(t, channels, list(nodes[street].Key))
	require.Empty(t, list(nodes["-2"].Key))
	for i, want := range [][]string{channels[:1], channels[1:3], channels[3:]} {
		n := nodes[areas[i+4][0]]
		require.Equal(t, len(want), n.Count)
		require.ElementsMatch(t, want, list(n.Key))
		require.ElementsMatch(t, want, list(n.Meta["directKey"]))
	}
	send(5, items[:13])
	require.ElementsMatch(t, channels[:2], list(nodes[street].Key))
	require.Empty(t, list(nodes[areas[6][0]].Meta["directKey"]))
	send(6, nil)
	require.Empty(t, list(nodes[street].Key))
}

func TestReportedAreaHiddenSource(t *testing.T) {
	r, db := newDeviceMgmtRouter(t, withClaims(42))
	seedDeptScopedUser(t, db, 42, 10)
	require.NoError(t, db.AutoMigrate(&civilcode.SysCivilCode{}))
	for _, dept := range []uint{10, 11} {
		code := fmt.Sprintf("510184000020002100%02d", dept)
		require.NoError(t, db.Create(&gbmodels.GbDevice{DeviceID: code, OwnerDeptID: dept}).Error)
		n := gbmodels.GbCatalogNode{Code: "same", Name: "社区", NodeType: gbmodels.NodeTypeReportedArea, SourceDeviceID: code, OwnerDeptID: dept, Path: "/"}
		require.NoError(t, db.Create(&n).Error)
		require.NoError(t, db.Create(&gbmodels.GbChannel{DeviceID: code, ChannelID: "51018400980030053202", CivilCode: "same", OwnerDeptID: dept}).Error)
		for _, prefix := range []string{"administrative:catalog:", "administrative:direct:catalog:"} {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest("GET", fmt.Sprintf("/api/gb28181/device-mgmt/channels?directoryView=administrative&directoryKey=%s%d", prefix, n.ID), nil))
			require.Equal(t, 200, w.Code, w.Body.String())
			require.Equal(t, dept == 10, strings.Contains(w.Body.String(), code), w.Body.String())
		}
	}
}
