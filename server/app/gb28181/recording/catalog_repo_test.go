package recording

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"uvplatform.com/uvp-gb28181/app/gb28181/models"
)

func TestCatalogRepoListUsesOneScopedQueryAndStableOrdering(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:catalog-list?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.GbRecordingFile{}))
	now := time.Date(2026, 8, 10, 18, 0, 0, 0, time.UTC)
	old := now.Add(-48 * time.Hour)
	unknown := catalogFile(1, 1, 10, now.Add(-time.Hour), "camera-a.mp4")
	unknown.StartTime = nil
	require.NoError(t, db.Create(&unknown).Error)
	file2 := catalogFile(2, 1, 10, now.Add(-30*time.Minute), "camera-b.mp4")
	file3 := catalogFile(3, 2, 20, now.Add(-20*time.Minute), "secret.mp4")
	file4 := catalogFile(4, 1, 10, old, "old.mp4")
	require.NoError(t, db.Create(&file2).Error)
	require.NoError(t, db.Create(&file3).Error)
	require.NoError(t, db.Create(&file4).Error)

	repo := NewGormRepo(db)
	page, err := repo.ListCatalogFiles(context.Background(), FileQuery{
		Page: 1, PageSize: 20, Start: ptrTime(now.Add(-24 * time.Hour)), End: ptrTime(now),
		AllowedDeptIDs: []uint{1}, KnownNodeIDs: []int64{10}, AccessibleNodeIDs: []int64{10},
	})
	require.NoError(t, err)
	require.EqualValues(t, 1, page.Total)
	require.Len(t, page.Files, 1)
	require.Equal(t, uint64(2), page.Files[0].ID)
}

func TestCatalogRepoAvailabilityFiltersAndScopedDetail(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:catalog-availability?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.GbRecordingFile{}))
	now := time.Now().UTC()
	available := catalogFile(11, 1, 10, now, "available.mp4")
	offline := catalogFile(12, 1, 20, now, "offline.mp4")
	missing := catalogFile(13, 1, 10, now, "missing.mp4")
	missing.MissingAt = ptrTime(now)
	nodeMissing := catalogFile(14, 1, 30, now, "node-missing.mp4")
	for _, file := range []models.GbRecordingFile{available, offline, missing, nodeMissing} {
		require.NoError(t, db.Create(&file).Error)
	}
	repo := NewGormRepo(db)
	base := FileQuery{Page: 1, PageSize: 20, AllowedDeptIDs: []uint{1}, KnownNodeIDs: []int64{10, 20}, OfflineNodeIDs: []int64{20}, AccessibleNodeIDs: []int64{10}}
	for status, wantID := range map[string]uint64{
		AvailabilityAvailable: 11, AvailabilityNodeOffline: 12, AvailabilityFileMissing: 13, AvailabilityNodeMissing: 14,
	} {
		query := base
		query.Availability = status
		page, queryErr := repo.ListCatalogFiles(context.Background(), query)
		require.NoError(t, queryErr, status)
		require.EqualValues(t, 1, page.Total, status)
		require.Equal(t, wantID, page.Files[0].ID, status)
	}
	_, err = repo.GetCatalogFile(context.Background(), 11, []uint{2}, false)
	require.ErrorIs(t, err, ErrRecordingFileNotFound)
}

func TestCatalogRepoHidesUnattributedCacheSegments(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:catalog-cache-segments?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.GbRecordingFile{}))
	now := time.Now().UTC()
	length, size := 93.0, uint64(4096)
	// 缓存任务分片：hook 落库、channel_id=0、归属全空 —— 只属于缓存页
	segment := models.GbRecordingFile{
		ChannelID: 0, DeviceID: "", NodeID: 10, VHost: models.DefaultRecordingVHost, App: models.DefaultRecordingApp,
		Stream: "pb-abc", FileKey: BuildFileKey(10, "/record/pb/seg.mp4"), FileName: "seg.mp4", FilePath: "/record/pb/seg.mp4",
		StartTime: &now, TimeLen: &length, FileSize: &size, Source: models.RecordingFileSourceHook,
		MetadataState: models.RecordingMetadataComplete, DiscoveredAt: now, LastSeenAt: &now,
	}
	require.NoError(t, db.Create(&segment).Error)
	legit := catalogFile(21, 1, 10, now, "camera.mp4")
	require.NoError(t, db.Create(&legit).Error)

	repo := NewGormRepo(db)
	for _, query := range []FileQuery{
		{Page: 1, PageSize: 20, FullAccess: true, KnownNodeIDs: []int64{10}, AccessibleNodeIDs: []int64{10}},
		{Page: 1, PageSize: 20, AllowedDeptIDs: []uint{1}, KnownNodeIDs: []int64{10}, AccessibleNodeIDs: []int64{10}},
	} {
		page, listErr := repo.ListCatalogFiles(context.Background(), query)
		require.NoError(t, listErr)
		require.EqualValues(t, 1, page.Total)
		require.Len(t, page.Files, 1)
		require.Equal(t, legit.ID, page.Files[0].ID)
	}
	// 关键词搜索也不该把缓存分片捞出来
	page, err := repo.ListCatalogFiles(context.Background(), FileQuery{
		Page: 1, PageSize: 20, FullAccess: true, Keyword: "seg", KnownNodeIDs: []int64{10}, AccessibleNodeIDs: []int64{10},
	})
	require.NoError(t, err)
	require.EqualValues(t, 0, page.Total)
}

func TestCatalogRepoDefaultsListWithoutDateFilter(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:catalog-default-window?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.GbRecordingFile{}))
	now := time.Date(2026, 8, 10, 18, 0, 0, 0, time.UTC)
	recent := catalogFile(21, 1, 10, now.Add(-time.Hour), "recent.mp4")
	old := catalogFile(22, 1, 10, now.Add(-25*time.Hour), "old.mp4")
	require.NoError(t, db.Create(&recent).Error)
	require.NoError(t, db.Create(&old).Error)

	repo := NewGormRepo(db)
	page, err := repo.ListCatalogFiles(context.Background(), FileQuery{FullAccess: true})
	require.NoError(t, err)
	require.EqualValues(t, 2, page.Total)
	require.Len(t, page.Files, 2)
	require.Equal(t, uint64(21), page.Files[0].ID)
	require.Equal(t, uint64(22), page.Files[1].ID)
}

func TestCatalogRepoDeletesOneFileByID(t *testing.T) {
	db := newRepoTestDB(t)
	now := time.Now().UTC()
	file := catalogFile(71, 10, 1, now, "delete-me.mp4")
	require.NoError(t, db.Create(&file).Error)
	repo := NewGormRepo(db)

	require.NoError(t, repo.DeleteCatalogFile(context.Background(), file.ID))
	_, err := repo.GetCatalogFile(context.Background(), file.ID, nil, true)
	require.ErrorIs(t, err, ErrRecordingFileNotFound)
}

func TestCatalogRepoOptionsUseFileSnapshotsAndFailClosedScope(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:catalog-options?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.GbRecordingFile{}))
	now := time.Now().UTC()
	visible := catalogFile(31, 1, 10, now, "visible.mp4")
	visible.ChannelName = "大厅"
	visible.DeviceName = "一号设备"
	hidden := catalogFile(32, 2, 20, now, "hidden.mp4")
	require.NoError(t, db.Create(&visible).Error)
	require.NoError(t, db.Create(&hidden).Error)

	repo := NewGormRepo(db)
	var optionQueries []string
	require.NoError(t, db.Callback().Query().After("gorm:query").Register("capture_catalog_option_sql", func(tx *gorm.DB) {
		if strings.Contains(tx.Statement.SQL.String(), "SELECT DISTINCT") {
			optionQueries = append(optionQueries, tx.Statement.SQL.String())
		}
	}))
	options, err := repo.CatalogOptions(context.Background(), FileQuery{AllowedDeptIDs: []uint{1}})
	require.NoError(t, err)
	require.Equal(t, []int64{10}, options.NodeIDs)
	require.Len(t, optionQueries, 1)
	require.NotContains(t, optionQueries[0], "channel_name")
	require.NotContains(t, optionQueries[0], "device_name")

	closed, err := repo.CatalogOptions(context.Background(), FileQuery{})
	require.NoError(t, err)
	require.Empty(t, closed.NodeIDs)
}

func TestCatalogAvailabilityUsesDocumentedPriority(t *testing.T) {
	now := time.Now().UTC()
	file := catalogFile(41, 1, 10, now, "priority.mp4")
	file.MissingAt = &now

	require.Equal(t, AvailabilityNodeMissing, CatalogAvailability(file, nil, nil, nil))
	require.Equal(t, AvailabilityNodeOffline, CatalogAvailability(file, []int64{10}, []int64{10}, nil))
	require.Equal(t, AvailabilityFileMissing, CatalogAvailability(file, []int64{10}, nil, nil))
	file.MissingAt = nil
	require.Equal(t, AvailabilityAccessUnavailable, CatalogAvailability(file, []int64{10}, nil, nil))
	require.Equal(t, AvailabilityAvailable, CatalogAvailability(file, []int64{10}, nil, []int64{10}))
}

func TestCatalogRepoListsScopedActiveSessionsAndReconciliations(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:catalog-active?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.GbChannel{}, &models.GbRecordingSession{}, &models.GbRecordingReconcileState{}))
	now := time.Now().UTC()
	visibleChannel := models.GbChannel{ID: 1, ChannelID: "C1", DeviceID: "D1", Name: "大厅", OwnerDeptID: 10}
	hiddenChannel := models.GbChannel{ID: 2, ChannelID: "C2", DeviceID: "D2", Name: "库房", OwnerDeptID: 20}
	require.NoError(t, db.Create(&visibleChannel).Error)
	require.NoError(t, db.Create(&hiddenChannel).Error)
	for _, session := range []models.GbRecordingSession{
		{ID: 1, ChannelID: 1, DeviceID: "D1", NodeID: 11, VHost: "v", App: "a", Stream: "private-1", State: models.RecordingSessionStateRecording, StartedAt: &now},
		{ID: 2, ChannelID: 2, DeviceID: "D2", NodeID: 12, VHost: "v", App: "a", Stream: "private-2", State: models.RecordingSessionStateStarting, StartedAt: &now},
		{ID: 3, ChannelID: 1, DeviceID: "D1", NodeID: 11, VHost: "v", App: "a", Stream: "private-3", State: models.RecordingSessionStateStopped, StartedAt: &now},
	} {
		require.NoError(t, db.Create(&session).Error)
	}
	for _, state := range []models.GbRecordingReconcileState{
		{NodeID: 12, Status: models.RecordingReconcileFailed, UpdatedAt: now.Add(-time.Minute)},
		{NodeID: 11, Status: models.RecordingReconcileSucceeded, UpdatedAt: now},
	} {
		require.NoError(t, db.Create(&state).Error)
	}

	repo := NewGormRepo(db)
	active, err := repo.ListActiveCatalogSessions(context.Background(), []uint{10}, false)
	require.NoError(t, err)
	require.Len(t, active, 1)
	require.Equal(t, uint64(1), active[0].ID)
	require.Equal(t, "大厅", active[0].ChannelName)
	require.Equal(t, "C1", active[0].ChannelCode)
	payload, err := json.Marshal(active[0])
	require.NoError(t, err)
	require.NotContains(t, string(payload), "private-1")

	states, err := repo.ListCatalogReconcileStates(context.Background())
	require.NoError(t, err)
	require.Equal(t, []int64{11, 12}, []int64{states[0].NodeID, states[1].NodeID})
}

func catalogFile(id uint64, dept uint, nodeID int64, start time.Time, name string) models.GbRecordingFile {
	length, size := 60.0, uint64(1024)
	return models.GbRecordingFile{
		ID: id, ChannelID: uint(id), DeviceID: "34020000002000000001", ChannelCode: "34020000001320000001",
		ChannelName: name, OwnerDeptID: dept, NodeID: nodeID, VHost: models.DefaultRecordingVHost, App: models.DefaultRecordingApp,
		Stream: "stream", FileKey: BuildFileKey(nodeID, "/record/"+name), FileName: name, FilePath: "/record/" + name,
		StartTime: &start, TimeLen: &length, FileSize: &size, Source: models.RecordingFileSourceHook, MetadataState: models.RecordingMetadataComplete,
		DiscoveredAt: start, LastSeenAt: &start, CreatedAt: start, UpdatedAt: start,
	}
}

func ptrTime(value time.Time) *time.Time { return &value }

func TestCatalogRepoAggregatesRecordingDatesWithinScopeAndWindow(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:catalog-dates?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.GbRecordingFile{}))

	day := func(month time.Month, d int) time.Time {
		return time.Date(2026, month, d, 0, 0, 0, 0, time.UTC)
	}
	mk := func(id uint64, channelID uint, dept uint, date time.Time, name string) models.GbRecordingFile {
		file := catalogFile(id, dept, 10, date.Add(8*time.Hour), name)
		file.ChannelID = channelID
		recordDate := date
		file.RecordDate = &recordDate
		return file
	}
	files := []models.GbRecordingFile{
		mk(1, 9, 10, day(time.December, 1), "a.mp4"),
		mk(2, 9, 10, day(time.December, 1), "b.mp4"),
		mk(3, 9, 10, day(time.December, 16), "c.mp4"),
		mk(4, 9, 10, day(time.December, 31), "d.mp4"),
		mk(5, 9, 10, time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC), "next-month.mp4"),
		mk(6, 10, 10, day(time.December, 5), "other-channel.mp4"),
		mk(7, 9, 20, day(time.December, 6), "other-dept.mp4"),
	}
	cacheSegment := mk(8, 0, 10, day(time.December, 7), "cache-fragment.mp4")
	cacheSegment.OwnerType = models.RecordingOwnerChannel
	files = append(files, cacheSegment)
	for i := range files {
		require.NoError(t, db.Create(&files[i]).Error)
	}

	repo := NewGormRepo(db)
	channelID := uint(9)
	start, end := day(time.December, 1), time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)
	dates, err := repo.ListCatalogFileDates(context.Background(), FileQuery{
		ChannelID: &channelID, AllowedDeptIDs: []uint{10},
	}, start, end)
	require.NoError(t, err)
	require.Equal(t, []FileDateCount{
		{Date: "2026-12-01", FileCount: 2},
		{Date: "2026-12-16", FileCount: 1},
		{Date: "2026-12-31", FileCount: 1},
	}, dates)

	// 全量视角也只多出自己部门 + 推流接入，缓存分片/别的通道仍不进来
	allDates, err := repo.ListCatalogFileDates(context.Background(), FileQuery{ChannelID: &channelID, FullAccess: true}, start, end)
	require.NoError(t, err)
	require.Equal(t, []FileDateCount{
		{Date: "2026-12-01", FileCount: 2},
		{Date: "2026-12-06", FileCount: 1},
		{Date: "2026-12-16", FileCount: 1},
		{Date: "2026-12-31", FileCount: 1},
	}, allDates)
}

// 2026-12-16 现场复现：通道行被目录对账删除再重建后通道主键会变，
// 老录像还挂在旧主键上，但 channel_code 与当前通道一致。按当前通道筛选时
// 列表和日历打点都必须能靠国标编码找回这批老录像。
func TestCatalogRepoChannelFilterFallsBackToChannelCodeWhenChannelRowRecreated(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:catalog-recreated-channel?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.GbChannel{}, &models.GbRecordingFile{}))

	channel := models.GbChannel{ID: 64687, ChannelID: "34020000001310000001", DeviceID: "34020000001320000099", Name: "IP PTZ Camera", OwnerDeptID: 1}
	require.NoError(t, db.Create(&channel).Error)

	date := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	legacy := catalogFile(9, 1, 10, date.Add(8*time.Hour), "2026-12-13-10-34-32-0.mp4")
	legacy.ChannelID = 64614 // 已被重建掉的旧通道主键
	legacy.ChannelCode = channel.ChannelID
	legacy.OwnerType = models.RecordingOwnerChannel
	legacy.OwnerID = 64614
	legacy.RecordDate = &date
	require.NoError(t, db.Create(&legacy).Error)

	otherDate := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	otherChannel := catalogFile(10, 1, 10, otherDate.Add(8*time.Hour), "other-channel.mp4")
	otherChannel.ChannelID = 64615
	otherChannel.ChannelCode = "34020000001310000002"
	otherChannel.RecordDate = &otherDate
	require.NoError(t, db.Create(&otherChannel).Error)

	pushIngest := catalogFile(11, 1, 10, date.Add(9*time.Hour), "push-ingest.mp4")
	pushIngest.ChannelID = 0
	pushIngest.ChannelCode = channel.ChannelID // 即使编码碰巧相同也不能算进通道
	pushIngest.OwnerType = models.RecordingOwnerPushIngest
	pushIngest.RecordDate = &date
	require.NoError(t, db.Create(&pushIngest).Error)

	repo := NewGormRepo(db)
	channelID := channel.ID
	page, err := repo.ListCatalogFiles(context.Background(), FileQuery{
		Page: 1, PageSize: 20, ChannelID: &channelID, FullAccess: true,
	})
	require.NoError(t, err)
	require.EqualValues(t, 1, page.Total)
	require.Equal(t, legacy.ID, page.Files[0].ID)

	dates, err := repo.ListCatalogFileDates(context.Background(), FileQuery{
		ChannelID: &channelID, FullAccess: true,
	}, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Equal(t, []FileDateCount{{Date: "2026-12-13", FileCount: 1}}, dates)
}

func TestCatalogRepoTimeRangeFallsBackToRecordDateForPartialFiles(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:catalog-partial-range?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.GbRecordingFile{}))
	day := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	inDay := catalogFile(301, 1, 10, day.Add(10*time.Hour), "partial-in-day.mp4")
	inDay.StartTime = nil
	inDay.MetadataState = models.RecordingMetadataPartial
	inDay.RecordDate = &day
	previousDay := day.AddDate(0, 0, -1)
	previous := catalogFile(302, 1, 10, previousDay.Add(10*time.Hour), "partial-previous.mp4")
	previous.StartTime = nil
	previous.MetadataState = models.RecordingMetadataPartial
	previous.RecordDate = &previousDay
	noDate := catalogFile(303, 1, 10, day.Add(11*time.Hour), "partial-no-date.mp4")
	noDate.StartTime = nil
	noDate.MetadataState = models.RecordingMetadataPartial
	noDate.RecordDate = nil
	for _, file := range []models.GbRecordingFile{inDay, previous, noDate} {
		require.NoError(t, db.Create(&file).Error)
	}

	repo := NewGormRepo(db)
	page, err := repo.ListCatalogFiles(context.Background(), FileQuery{
		Page: 1, PageSize: 20, AllowedDeptIDs: []uint{1}, KnownNodeIDs: []int64{10}, AccessibleNodeIDs: []int64{10},
		Start: ptrTime(day), End: ptrTime(day.Add(24 * time.Hour)),
	})
	require.NoError(t, err)
	require.EqualValues(t, 1, page.Total)
	require.Equal(t, uint64(301), page.Files[0].ID)
}
