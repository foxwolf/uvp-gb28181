package controllers

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"uvplatform.com/uvp-gb28181/app/gb28181/civilcode"
	"uvplatform.com/uvp-gb28181/app/gb28181/directory"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/global/app"
	"uvplatform.com/uvp-gb28181/app/utils/response"
)

func TestReportedAreaTreeAndScope(t *testing.T) {
	app.Response = response.NewResponseHandler()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&gbmodels.GbDevice{}, &gbmodels.GbCatalogNode{}, &gbmodels.GbChannel{}, &gbmodels.GbCustomGroup{}, &civilcode.SysCivilCode{}))
	require.NoError(t, db.Create(&[]civilcode.SysCivilCode{{Code: "510000", Name: "四川省", Level: 1}, {Code: "510100", Name: "成都市", ParentCode: "510000", Level: 2}, {Code: "510184", Name: "崇州市", ParentCode: "510100", Level: 3}}).Error)
	const platform = "51018400002000210000"
	add := func(owner uint, source, alias string) []gbmodels.GbCatalogNode {
		require.NoError(t, db.Create(&gbmodels.GbDevice{DeviceID: source, OwnerDeptID: owner, Alias: alias, Status: 1}).Error)
		nodes := []gbmodels.GbCatalogNode{{Code: "51", Name: "四川"}, {Code: "5101", Name: "成都"}, {Code: "510184", Name: "崇州"}, {Code: "5101840098003000", Name: "三江街道"}, {Code: "51018009840032013901", Name: "甲村"}, {Code: "51018400980030053201", Name: "胜利社区"}, {Code: "51018400980032023301", Name: "乙村"}, {Code: "-2", Name: "空目录"}}
		for i := range nodes {
			n := &nodes[i]
			n.OwnerDeptID = owner
			n.SourceDeviceID = source
			n.Source = gbmodels.NodeSourceCatalog
			n.NodeType = "reported_area"
			n.Path = "/"
			if i > 0 {
				n.ParentID = &nodes[min(i-1, 3)].ID
			}
			require.NoError(t, db.Create(n).Error)
		}
		return nodes
	}
	nodes := add(10, platform, "平台甲")
	channel := func(owner uint, source string, n int, area string) uint {
		ch := gbmodels.GbChannel{OwnerDeptID: owner, ChannelID: fmt.Sprintf("5101840098003005%04d", n), Name: fmt.Sprintf("摄像机%d", n), DeviceID: source, CivilCode: area, ParentID: source, Status: int8(n % 2)}
		require.NoError(t, db.Create(&ch).Error)
		return ch.ID
	}
	ids := []uint{}
	for i, node := range []int{4, 5, 5, 6} {
		ids = append(ids, channel(10, platform, 3201+i, nodes[node].Code))
	}
	router := gin.New()
	router.GET("/tree", NewDirectoryController(func() *gorm.DB { return db }).Tree)
	tree := func(params string) []directory.DirectoryNodeVO {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/tree?view=administrative"+params, nil))
		require.Equal(t, 200, w.Code, w.Body.String())
		var body struct {
			Data struct{ List []directory.DirectoryNodeVO }
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		return body.Data.List
	}
	scope := func(key string) []uint {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("GET", "/channels?directoryView=administrative&directoryKey="+key, nil)
		result, err := resolveDirectoryDeviceScope(c, db)
		require.NoError(t, err, key)
		require.NotNil(t, result.ChannelIDs)
		return result.ChannelIDs
	}
	county := func(q string) directory.DirectoryNodeVO {
		roots := tree(q)
		require.Len(t, roots, 1)
		require.Equal(t, "510000", roots[0].Code)
		require.Len(t, roots[0].Children, 1)
		city := roots[0].Children[0]
		require.Equal(t, "510100", city.Code)
		require.Len(t, city.Children, 1)
		return city.Children[0]
	}
	area := county("")
	require.Equal(t, "510184", area.Code)
	require.Len(t, area.Children, 1)
	street := area.Children[0]
	require.Equal(t, "三江街道", street.Name)
	require.Equal(t, "true", area.Meta["reported"])
	require.Equal(t, 4, area.Count)
	require.Equal(t, 2, street.OnlineCount)
	require.Len(t, street.Children, 4)
	require.Empty(t, street.Meta["directKey"])
	require.ElementsMatch(t, ids, scope(street.Key))
	require.ElementsMatch(t, ids, scope(area.Key))
	v := street.Children[1]
	require.Equal(t, "胜利社区", v.Name)
	require.Equal(t, 2, v.Count)
	require.Equal(t, "平台甲", v.Meta["sourceName"])
	require.ElementsMatch(t, ids[1:3], scope(v.Key))
	// 展开单个社区时不应为每一页重新读取全部目录节点。
	var readAll bool
	require.NoError(t, db.Callback().Query().After("gorm:query").Register("test:catalog_page", func(tx *gorm.DB) {
		if tx.Statement.Table == "gb_catalog_node" && tx.RowsAffected > 1 {
			readAll = true
		}
	}))
	require.ElementsMatch(t, ids[1:3], scope(v.Meta["directKey"]))
	require.False(t, readAll)
	require.NoError(t, db.Callback().Query().Remove("test:catalog_page"))
	require.Empty(t, scope(street.Children[3].Key))
	filtered := county("&assetKind=channel&q=摄像机3202")
	require.Equal(t, 1, filtered.Count)
	require.Len(t, filtered.Children[0].Children, 1)
	require.Equal(t, v.Key, filtered.Children[0].Children[0].Key)
	require.NoError(t, db.Model(&gbmodels.GbChannel{}).Where("id=?", ids[1]).Update("catalog_present", false).Error)
	require.Equal(t, []uint{ids[2]}, scope(v.Key))
	require.Equal(t, 3, county("").Count)
	const platformB = "51018400002000210001"
	second := add(11, platformB, "平台乙")
	other := channel(11, platformB, 3202, second[5].Code)
	mixed := county("")
	require.Len(t, mixed.Children, 2)
	require.NotEqual(t, mixed.Children[0].Name, mixed.Children[1].Name)
	require.Equal(t, []uint{ids[2]}, scope(v.Key))
	require.Equal(t, []uint{other}, scope(mixed.Children[1].Key))
	require.ElementsMatch(t, []uint{ids[0], ids[2], ids[3], other}, scope(area.Key))

	require.Empty(t, scope("administrative:direct:catalog:999999"))
	require.Equal(t, 2, county("&assetKind=channel&status=online").Count)
	loose := channel(10, platform, 3301, "no-such-area")
	mixed = county("")
	require.Len(t, mixed.Children, 3)
	for _, n := range mixed.Children {
		if n.Code == platform {
			require.Equal(t, []uint{loose}, scope(n.Meta["directKey"]))
			require.Equal(t, 1, n.Count)
		}
	}
	require.NoError(t, db.Model(&gbmodels.GbDevice{}).Where("device_id = ?", platformB).Update("alias", "平台甲").Error)
	mixed = county("")
	require.NotEqual(t, mixed.Children[0].Name, mixed.Children[2].Name)
	const nvr = "51010100001110000001"
	require.NoError(t, db.Create(&civilcode.SysCivilCode{Code: "510101", Name: "邻县", Level: 3, ParentCode: "510100"}).Error)
	require.NoError(t, db.Create(&gbmodels.GbDevice{DeviceID: nvr, OwnerDeptID: 10, Name: "普通录像机"}).Error)
	channel(10, nvr, 3401, "510101")
	channel(10, nvr, 3402, "510101")
	roots := tree("")
	require.Equal(t, 7, roots[0].Count, "省级汇总按通道计数，不能把隔壁区县的 NVR 当成一路")
	require.Len(t, scope(roots[0].Key), 7)
	require.Equal(t, 4, tree("&assetKind=channel&status=online")[0].Count)
}
