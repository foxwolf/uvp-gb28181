package recording

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"gorm.io/gorm"

	"uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/node"
)

type cleanupFileClient struct {
	mu        sync.Mutex
	deleted   []string
	errByName map[string]error
}

func (c *cleanupFileClient) DeleteMP4RecordFile(_ context.Context, vhost, app, stream, period, name string) error {
	c.mu.Lock()
	c.deleted = append(c.deleted, name)
	err := c.errByName[name]
	c.mu.Unlock()
	return err
}

func (c *cleanupFileClient) deletedNames() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.deleted...)
}

// 走与生产相同的装配路径：仓库是 GormRepo，保存天数来自可变的全局默认值 +
// 录像计划绑定（LookupChannelRetentionDays 直接查库）。
func newCleanupService(t *testing.T, db *gorm.DB, client *cleanupFileClient, nodes map[int64]*node.Node, days func() int) *CatalogService {
	t.Helper()
	require.NoError(t, db.AutoMigrate(&models.GbRecordingPlan{}, &models.GbRecordingPlanBinding{}))
	return NewCatalogService(CatalogServiceConfig{
		Repo:  NewGormRepo(db),
		Nodes: catalogTestNodes{nodes: nodes},
		NewFileClient: func(*node.Node) CatalogFileClient {
			return client
		},
		RetentionDays: days,
		LookupChannelRetentionDays: func(ctx context.Context, channelIDs []uint) (map[uint]int, error) {
			return LookupChannelRetentionDays(ctx, db, channelIDs)
		},
	})
}

func cleanupFile(id uint64, channelID uint, nodeID int64, start time.Time, name string) models.GbRecordingFile {
	file := catalogFile(id, 10, nodeID, start, name)
	file.ChannelID = channelID
	file.OwnerType = models.RecordingOwnerChannel
	return file
}

func bindPlan(t *testing.T, db *gorm.DB, name string, days int, channelID uint) {
	t.Helper()
	plan := models.GbRecordingPlan{Name: name, Status: 1, Version: 1, OwnerDeptID: 10, RetentionDays: days}
	require.NoError(t, db.Create(&plan).Error)
	require.NoError(t, db.Create(&models.GbRecordingPlanBinding{
		PlanID: plan.ID, ChannelID: channelID, OwnerDeptID: 10, AssignedAt: time.Now(),
	}).Error)
}

func activeNode() map[int64]*node.Node {
	return map[int64]*node.Node{1: {ID: 1, State: node.StateActive}}
}

func TestCleanupExpiredFilesDeletesExpiredAndKeepsFresh(t *testing.T) {
	db := newCatalogServiceDB(t)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	expired := cleanupFile(101, 101, 1, now.Add(-10*24*time.Hour), "expired.mp4")
	fresh := cleanupFile(102, 102, 1, now.Add(-1*24*time.Hour), "fresh.mp4")
	require.NoError(t, db.Create(&expired).Error)
	require.NoError(t, db.Create(&fresh).Error)

	client := &cleanupFileClient{}
	service := newCleanupService(t, db, client, activeNode(), func() int { return 7 })

	result, err := service.CleanupExpiredFiles(context.Background(), now, 10)
	require.NoError(t, err)
	require.Equal(t, 1, result.Deleted)
	require.Equal(t, 0, result.Failed)
	require.Equal(t, []string{"expired.mp4"}, client.deletedNames())

	var count int64
	require.NoError(t, db.Model(&models.GbRecordingFile{}).Where("id = ?", 101).Count(&count).Error)
	require.Zero(t, count, "过期录像的台账索引应随物理文件一起删除")
	require.NoError(t, db.Model(&models.GbRecordingFile{}).Where("id = ?", 102).Count(&count).Error)
	require.EqualValues(t, 1, count, "未过期的录像不能被删")
}

// 保存天数按「计划优先、全局默认兜底」：计划比全局长的不提前删，比全局短的提前删。
func TestCleanupExpiredFilesHonorsPlanRetentionDays(t *testing.T) {
	db := newCatalogServiceDB(t)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	longPlan := cleanupFile(201, 201, 1, now.Add(-10*24*time.Hour), "long-plan.mp4")
	shortPlan := cleanupFile(202, 202, 1, now.Add(-2*24*time.Hour), "short-plan.mp4")
	fallback := cleanupFile(203, 203, 1, now.Add(-10*24*time.Hour), "fallback.mp4")
	for _, file := range []models.GbRecordingFile{longPlan, shortPlan, fallback} {
		require.NoError(t, db.Create(&file).Error)
	}
	client := &cleanupFileClient{}
	service := newCleanupService(t, db, client, activeNode(), func() int { return 7 })
	bindPlan(t, db, "保存30天", 30, 201)
	bindPlan(t, db, "保存1天", 1, 202)
	minDays, err := NewGormRepo(db).MinChannelRetentionDays(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, minDays, "粗筛必须看到比全局更短的计划保存天数")

	result, err := service.CleanupExpiredFiles(context.Background(), now, 10)
	require.NoError(t, err)
	require.Equal(t, 2, result.Deleted)
	require.ElementsMatch(t, []string{"short-plan.mp4", "fallback.mp4"}, client.deletedNames())

	var kept int64
	require.NoError(t, db.Model(&models.GbRecordingFile{}).Where("id = ?", 201).Count(&kept).Error)
	require.EqualValues(t, 1, kept, "计划保存 30 天的老录像不能被全局默认 7 天提前清理")
}

func TestCleanupExpiredFilesHandlesMissingOfflineAndScopes(t *testing.T) {
	db := newCatalogServiceDB(t)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	nodes := map[int64]*node.Node{
		1: {ID: 1, State: node.StateActive},
		2: {ID: 2, State: node.StateOffline},
	}

	missingAt := now.Add(-48 * time.Hour)
	missing := cleanupFile(301, 301, 1, now.Add(-10*24*time.Hour), "missing.mp4")
	missing.MissingAt = &missingAt
	offline := cleanupFile(302, 302, 2, now.Add(-10*24*time.Hour), "offline.mp4")
	gone := cleanupFile(303, 303, 1, now.Add(-10*24*time.Hour), "gone.mp4")
	pushIngest := cleanupFile(304, 0, 1, now.Add(-10*24*time.Hour), "push.mp4")
	pushIngest.OwnerType = models.RecordingOwnerPushIngest
	pushIngest.OwnerID = 88
	cacheFragment := cleanupFile(305, 0, 1, now.Add(-10*24*time.Hour), "cache-fragment.mp4")
	cacheFragment.OwnerType = models.RecordingOwnerChannel
	unknown := cleanupFile(306, 306, 1, now, "unknown-time.mp4")
	unknown.StartTime = nil
	unknown.TimeLen = nil
	unknown.MetadataState = models.RecordingMetadataPartial
	unknown.DiscoveredAt = time.Time{}
	for _, file := range []models.GbRecordingFile{missing, offline, gone, pushIngest, cacheFragment, unknown} {
		require.NoError(t, db.Create(&file).Error)
	}

	client := &cleanupFileClient{errByName: map[string]error{"gone.mp4": zlm.ErrRecordingNotFound}}
	service := newCleanupService(t, db, client, nodes, func() int { return 7 })

	result, err := service.CleanupExpiredFiles(context.Background(), now, 20)
	require.NoError(t, err)
	// 缺失标记的只清索引、不碰节点；ZLM 回「文件已不在」按幂等删除；推流接入照常清。
	require.Equal(t, 3, result.Deleted)
	// 离线节点的文件删不掉：记失败、保留索引等下一轮重试。
	require.Equal(t, 1, result.Failed)
	require.ElementsMatch(t, []string{"gone.mp4", "push.mp4"}, client.deletedNames())

	for _, id := range []uint64{301, 303, 304} {
		var count int64
		require.NoError(t, db.Model(&models.GbRecordingFile{}).Where("id = ?", id).Count(&count).Error)
		require.Zero(t, count, "file %d 的索引应被清理", id)
	}
	for _, id := range []uint64{302, 305, 306} {
		var count int64
		require.NoError(t, db.Model(&models.GbRecordingFile{}).Where("id = ?", id).Count(&count).Error)
		require.EqualValues(t, 1, count, "file %d 不应被保留期清理", id)
	}
}

func TestCleanupExpiredFilesRespectsPerRoundLimit(t *testing.T) {
	db := newCatalogServiceDB(t)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		file := cleanupFile(uint64(400+i), uint(400+i), 1, now.Add(-10*24*time.Hour), "expired.mp4")
		file.FileName = "expired-" + string(rune('a'+i)) + ".mp4"
		file.FileKey = BuildFileKey(1, "/record/"+file.FileName)
		require.NoError(t, db.Create(&file).Error)
	}
	client := &cleanupFileClient{}
	service := newCleanupService(t, db, client, activeNode(), func() int { return 7 })

	result, err := service.CleanupExpiredFiles(context.Background(), now, 2)
	require.NoError(t, err)
	require.Equal(t, 2, result.Deleted)
	require.Len(t, client.deletedNames(), 2)

	var remaining int64
	require.NoError(t, db.Model(&models.GbRecordingFile{}).Count(&remaining).Error)
	require.EqualValues(t, 3, remaining)
}

func TestCatalogCleanupSchedulerRunsOnStartAndStops(t *testing.T) {
	db := newCatalogServiceDB(t)
	now := time.Now().UTC()
	file := cleanupFile(501, 501, 1, now.Add(-10*24*time.Hour), "expired.mp4")
	require.NoError(t, db.Create(&file).Error)
	client := &cleanupFileClient{}
	service := newCleanupService(t, db, client, activeNode(), func() int { return 7 })

	scheduler := NewCatalogCleanupScheduler(service, time.Hour)
	scheduler.Start(context.Background())
	require.Eventually(t, func() bool {
		var count int64
		_ = db.Model(&models.GbRecordingFile{}).Where("id = ?", 501).Count(&count).Error
		return count == 0
	}, 5*time.Second, 20*time.Millisecond, "启动后应立即跑一轮清理")
	require.NoError(t, scheduler.Stop())
}
