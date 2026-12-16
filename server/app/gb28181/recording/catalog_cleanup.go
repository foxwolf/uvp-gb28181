package recording

import (
	"context"
	"errors"
	"sync"
	"time"

	"go.uber.org/zap"

	"uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/global/app"
	"uvplatform.com/uvp-gb28181/app/utils/logging"
)

const (
	// CatalogCleanupBatchSize 是每轮清理最多删除的文件数，也是分页粗筛的批大小。
	CatalogCleanupBatchSize = 200
	// CatalogCleanupMaxScan 是每轮最多扫描的候选行数，防止一次清理被大量离线节点
	// 拖成无界长任务。
	CatalogCleanupMaxScan = 5000
)

var ErrCatalogCleanupStopTimeout = errors.New("cloud recording cleanup scheduler stop timeout")

// CatalogCleanupResult 是一轮保留期清理的统计，便于日志与测试断言。
type CatalogCleanupResult struct {
	Scanned int `json:"scanned"`
	Deleted int `json:"deleted"`
	Failed  int `json:"failed"`
}

// recordingFileExpiresAt 推算一条录像的到期时刻，口径与 ApplyRetention 完全一致：
// 起算时刻取录像结束时间（起始时间 + 时长），其次起始时间，再退回平台发现时间；
// 三者都没有（元数据 partial 且从未对账）就是未知，返回 false，不参与清理。
func recordingFileExpiresAt(file *models.GbRecordingFile, days int) (time.Time, bool) {
	if file == nil {
		return time.Time{}, false
	}
	var base time.Time
	if end := endTime(file.StartTime, file.TimeLen); end != nil {
		base = *end
	} else if file.StartTime != nil {
		base = *file.StartTime
	} else if !file.DiscoveredAt.IsZero() {
		base = file.DiscoveredAt
	} else {
		return time.Time{}, false
	}
	if days <= 0 {
		days = DefaultRetentionDays
	}
	return base.Add(time.Duration(days) * 24 * time.Hour), true
}

// CleanupExpiredFiles 删除已经超过保存期的云端录像（物理文件 + 台账索引）。
//
// 口径：
//   - 每条录像的保存天数按「通道当前绑定的录像计划优先、全局默认保存天数兜底」
//     实时解析，保留期起算时刻与台账展示同源，台账上显示已到期的才删；
//   - 每轮最多删除 limit 个文件，单条失败（节点离线 / ZLM 删除失败）只记为失败、
//     不中断整轮，下一轮继续重试；
//   - 只处理云端录像台账范围内的文件，channel_id=0 的录像缓存分片不归这里管。
//
// 返回 error 只表示无法继续扫描（数据库查询失败）；单条失败计入 Failed。
func (s *CatalogService) CleanupExpiredFiles(ctx context.Context, now time.Time, limit int) (CatalogCleanupResult, error) {
	var result CatalogCleanupResult
	if s == nil || s.repo == nil {
		return result, nil
	}
	if limit <= 0 {
		limit = CatalogCleanupBatchSize
	}
	// 同一时刻只跑一轮：上一轮没结束时本轮直接跳过，避免同一个文件被并发删两次。
	if !s.cleanupMu.TryLock() {
		return result, nil
	}
	defer s.cleanupMu.Unlock()

	defaultDays := s.currentRetentionDays()
	// 粗筛用最短生效保存天数：计划可能比全局默认更短，用全局值会漏掉更早到期的录像。
	minDays := defaultDays
	if planMin, err := s.repo.MinChannelRetentionDays(ctx); err == nil && planMin > 0 && planMin < minDays {
		minDays = planMin
	}
	cutoff := now.Add(-time.Duration(minDays) * 24 * time.Hour)

	var afterID uint64
	for result.Scanned < CatalogCleanupMaxScan {
		batch, err := s.repo.ListCatalogFilesForRetention(ctx, cutoff, afterID, CatalogCleanupBatchSize)
		if err != nil {
			return result, err
		}
		if len(batch) == 0 {
			break
		}
		channelIDs := make([]uint, 0, len(batch))
		for i := range batch {
			channelIDs = append(channelIDs, batch[i].ChannelID)
		}
		overrides := s.channelRetentionOverrides(ctx, channelIDs)

		stop := false
		for i := range batch {
			file := &batch[i]
			afterID = file.ID
			result.Scanned++
			days := effectiveRetentionDays(defaultDays, overrides, file.ChannelID)
			expires, ok := recordingFileExpiresAt(file, days)
			if !ok || expires.After(now) {
				continue
			}
			if result.Deleted >= limit {
				stop = true
				break
			}
			if err := s.deleteCatalogFileRecord(ctx, file); err != nil {
				result.Failed++
				app.Log(ctx).Named("recording.cleanup").Warn("云端录像保留期清理删除失败",
					zap.String("event", "recording.catalog.cleanup_delete_failed"),
					zap.Uint64("file_id", file.ID),
					zap.Int64("node_id", file.NodeID),
					logging.Error(err))
				continue
			}
			result.Deleted++
		}
		if stop || len(batch) < CatalogCleanupBatchSize {
			break
		}
	}
	if result.Deleted > 0 || result.Failed > 0 {
		app.Log(ctx).Named("recording.cleanup").Info("云端录像保留期清理完成",
			zap.String("event", "recording.catalog.cleanup_finished"),
			zap.Int("scanned", result.Scanned),
			zap.Int("deleted", result.Deleted),
			zap.Int("failed", result.Failed))
	}
	return result, nil
}

// CatalogCleanupScheduler 按固定周期运行云端录像保留期清理。
type CatalogCleanupScheduler struct {
	service  *CatalogService
	interval time.Duration
	stopWait time.Duration
	now      func() time.Time

	mu      sync.Mutex
	started bool
	cancel  context.CancelFunc
	done    chan struct{}
}

func NewCatalogCleanupScheduler(service *CatalogService, interval time.Duration) *CatalogCleanupScheduler {
	if interval <= 0 {
		interval = 10 * time.Minute
	}
	return &CatalogCleanupScheduler{service: service, interval: interval, stopWait: 10 * time.Second, now: time.Now}
}

// Start 启动清理循环（幂等）。启动后先跑一轮，尽快回收停机期间到期的文件。
func (s *CatalogCleanupScheduler) Start(parent context.Context) {
	if s == nil || s.service == nil {
		return
	}
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(parent)
	s.started = true
	s.cancel = cancel
	s.done = make(chan struct{})
	done := s.done
	s.mu.Unlock()

	go func() {
		defer close(done)
		s.runOnce(ctx)
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.runOnce(ctx)
			}
		}
	}()
}

// Stop 停止清理循环并等待在途一轮结束。
func (s *CatalogCleanupScheduler) Stop() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return nil
	}
	cancel, done := s.cancel, s.done
	s.started = false
	s.cancel, s.done = nil, nil
	s.mu.Unlock()

	cancel()
	select {
	case <-done:
		return nil
	case <-time.After(s.stopWait):
		return ErrCatalogCleanupStopTimeout
	}
}

func (s *CatalogCleanupScheduler) runOnce(ctx context.Context) {
	roundCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if _, err := s.service.CleanupExpiredFiles(roundCtx, s.now(), CatalogCleanupBatchSize); err != nil {
		app.Log(roundCtx).Named("recording.cleanup").Warn("云端录像保留期清理本轮失败",
			zap.String("event", "recording.catalog.cleanup_failed"),
			logging.Error(err))
	}
}
