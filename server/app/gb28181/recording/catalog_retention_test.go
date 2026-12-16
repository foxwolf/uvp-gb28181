package recording

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/node"
)

// 保留期从「录像结束时间」开始算，不是从开始时间。
// 若从开始时间算，一小时的录像会被提前一小时判到期，
// 与录像缓存（recordcache 用 finished_at）也不一致。
func TestApplyRetentionCountsFromRecordingEnd(t *testing.T) {
	start := time.Date(2026, 8, 10, 9, 0, 0, 0, time.UTC)
	length := 600.0
	dto := ApplyRetention(NewFileDTO(models.GbRecordingFile{
		ID: 1, StartTime: &start, TimeLen: &length, MetadataState: models.RecordingMetadataComplete,
	}, NodeDTO{ID: "1"}, AvailabilityAvailable), 7)

	require.Equal(t, 7, dto.RetentionDays)
	require.NotNil(t, dto.ExpiresAt)
	require.True(t, dto.ExpiresAt.Equal(start.Add(10*time.Minute).Add(7*24*time.Hour)))
}

// 时间未知时**不许猜**：宁可在台账上显示「--」，也不要拿 now 编一个到期时刻。
func TestApplyRetentionNeverInventsExpiryForUnknownTime(t *testing.T) {
	dto := ApplyRetention(NewFileDTO(models.GbRecordingFile{
		ID: 1, MetadataState: models.RecordingMetadataPartial,
	}, NodeDTO{ID: "1"}, AvailabilityAvailable), 0)

	// 保留天数未配置（<=0）时落到出厂默认值，前端 tooltip 要能显示「保留 7 天」。
	require.Equal(t, DefaultRetentionDays, dto.RetentionDays)
	require.Nil(t, dto.ExpiresAt)

	// 起始时间缺失但平台发现时间已知：以发现时间为基准，好过直接不显示。
	discovered := time.Date(2026, 8, 10, 9, 0, 0, 0, time.UTC)
	dto = ApplyRetention(NewFileDTO(models.GbRecordingFile{
		ID: 2, DiscoveredAt: discovered, MetadataState: models.RecordingMetadataPartial,
	}, NodeDTO{ID: "1"}, AvailabilityAvailable), 3)
	require.NotNil(t, dto.ExpiresAt)
	require.True(t, dto.ExpiresAt.Equal(discovered.Add(3*24*time.Hour)))
}

// 台账的剩余时间必须跟着配置实时变：改完「云端录像默认保留天数」不用重启，
// 也不该读到旧值（配置回调每次现取）。
func TestCatalogServiceUsesLiveRetentionDays(t *testing.T) {
	db := newCatalogServiceDB(t)
	start := time.Date(2026, 8, 10, 9, 0, 0, 0, time.UTC)
	file := catalogFile(201, 10, 1, start, "090000-091000.mp4")
	require.NoError(t, db.Create(&file).Error)

	days := 30
	service := NewCatalogService(CatalogServiceConfig{
		Repo:  NewGormRepo(db),
		Nodes: catalogTestNodes{nodes: map[int64]*node.Node{1: {ID: 1, State: node.StateActive}}},
		ResolveAccess: func(context.Context, uint) (CatalogAccess, error) {
			return CatalogAccess{DeptIDs: []uint{10}}, nil
		},
		RetentionDays: func() int { return days },
	})

	page, err := service.ListFiles(context.Background(), 7, FileQuery{Page: 1, PageSize: 20})
	require.NoError(t, err)
	require.Len(t, page.List, 1)
	require.Equal(t, 30, page.List[0].RetentionDays)
	require.NotNil(t, page.List[0].ExpiresAt)

	days = 90
	detail, err := service.FileDetail(context.Background(), 7, 201)
	require.NoError(t, err)
	require.Equal(t, 90, detail.RetentionDays, "保留天数必须即时生效，否则台账上的倒计时会与配置页对不上")
}

// 通道绑定的录像计划单独设了保存天数时按计划值走；没绑定 / 计划未设置 /
// 计划已删除 / 推流接入（channel_id=0）都回落全局默认值。
func TestCatalogServicePrefersPlanRetentionDays(t *testing.T) {
	db := newCatalogServiceDB(t)
	require.NoError(t, db.AutoMigrate(&models.GbRecordingPlan{}, &models.GbRecordingPlanBinding{}))
	start := time.Date(2026, 8, 10, 9, 0, 0, 0, time.UTC)
	planned := catalogFile(301, 10, 1, start, "planned.mp4") // ChannelID=301
	fallback := catalogFile(302, 10, 1, start, "fallback.mp4")
	require.NoError(t, db.Create(&planned).Error)
	require.NoError(t, db.Create(&fallback).Error)

	plan := models.GbRecordingPlan{Name: "保存30天", Status: 1, Version: 1, OwnerDeptID: 10, RetentionDays: 30}
	require.NoError(t, db.Create(&plan).Error)
	require.NoError(t, db.Create(&models.GbRecordingPlanBinding{
		PlanID: plan.ID, ChannelID: 301, OwnerDeptID: 10, AssignedAt: start,
	}).Error)

	service := NewCatalogService(CatalogServiceConfig{
		Repo:  NewGormRepo(db),
		Nodes: catalogTestNodes{nodes: map[int64]*node.Node{1: {ID: 1, State: node.StateActive}}},
		ResolveAccess: func(context.Context, uint) (CatalogAccess, error) {
			return CatalogAccess{DeptIDs: []uint{10}}, nil
		},
		RetentionDays: func() int { return 7 },
		LookupChannelRetentionDays: func(ctx context.Context, channelIDs []uint) (map[uint]int, error) {
			return LookupChannelRetentionDays(ctx, db, channelIDs)
		},
	})

	page, err := service.ListFiles(context.Background(), 7, FileQuery{Page: 1, PageSize: 20})
	require.NoError(t, err)
	require.Len(t, page.List, 2)
	daysByID := map[string]int{}
	for _, item := range page.List {
		daysByID[item.ID] = item.RetentionDays
	}
	require.Equal(t, 30, daysByID["301"])
	require.Equal(t, 7, daysByID["302"])

	detail, err := service.FileDetail(context.Background(), 7, 301)
	require.NoError(t, err)
	require.Equal(t, 30, detail.RetentionDays)

	// 计划改了保存天数，已经录好的文件到期时间跟着变（不缓存旧值）。
	require.NoError(t, db.Model(&models.GbRecordingPlan{}).Where("id = ?", plan.ID).Update("retention_days", 90).Error)
	detail, err = service.FileDetail(context.Background(), 7, 301)
	require.NoError(t, err)
	require.Equal(t, 90, detail.RetentionDays)

	// 计划未单独设置 => 回落全局默认。
	require.NoError(t, db.Model(&models.GbRecordingPlan{}).Where("id = ?", plan.ID).Update("retention_days", 0).Error)
	detail, err = service.FileDetail(context.Background(), 7, 301)
	require.NoError(t, err)
	require.Equal(t, 7, detail.RetentionDays)

	// 计划被软删除 => 回落全局默认。
	require.NoError(t, db.Model(&models.GbRecordingPlan{}).Where("id = ?", plan.ID).Update("retention_days", 30).Error)
	require.NoError(t, db.Delete(&models.GbRecordingPlan{}, plan.ID).Error)
	detail, err = service.FileDetail(context.Background(), 7, 301)
	require.NoError(t, err)
	require.Equal(t, 7, detail.RetentionDays)
}
