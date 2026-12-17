package recording

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"uvplatform.com/uvp-gb28181/app/gb28181/models"
)

const (
	AvailabilityAvailable         = "available"
	AvailabilityNodeOffline       = "node_offline"
	AvailabilityNodeMissing       = "node_missing"
	AvailabilityFileMissing       = "file_missing"
	AvailabilityAccessUnavailable = "access_unavailable"
)

var ErrRecordingFileNotFound = errors.New("recording file not found")

type FileQuery struct {
	Page              int
	PageSize          int
	Start             *time.Time
	End               *time.Time
	ChannelID         *uint
	DeviceID          string
	NodeID            *int64
	Keyword           string
	MetadataState     string
	Availability      string
	AllowedDeptIDs    []uint
	FullAccess        bool
	KnownNodeIDs      []int64
	OfflineNodeIDs    []int64
	AccessibleNodeIDs []int64
}

type FilePage struct {
	Files    []models.GbRecordingFile
	Total    int64
	Page     int
	PageSize int
}

// FileDateCount 是按录像索引登记日期聚合后的结果（日期 + 当日可见录像条数）。
type FileDateCount struct {
	Date      string `json:"date"`
	FileCount int64  `json:"fileCount"`
}

type CatalogOptions struct {
	NodeIDs []int64
}

// ListCatalogFileDates 按 record_date 聚合 [startDate, endDate) 区间内有录像的日期。
// 走和列表同一套可见性过滤（部门隔离 / 排除缓存分片），保证日历上的点与点开后能看到的段一致。
func (r *GormRepo) ListCatalogFileDates(ctx context.Context, query FileQuery, startDate, endDate time.Time) ([]FileDateCount, error) {
	query = normalizeFileQuery(query)
	rows := make([]struct {
		RecordDate *time.Time `gorm:"column:record_date"`
		FileCount  int64      `gorm:"column:file_count"`
	}, 0)
	err := r.catalogFileQuery(ctx, query).
		Where("record_date IS NOT NULL AND record_date >= ? AND record_date < ?", startDate.Format("2006-01-02"), endDate.Format("2006-01-02")).
		Select("record_date, COUNT(*) AS file_count").
		Group("record_date").
		Order("record_date ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	result := make([]FileDateCount, 0, len(rows))
	for _, row := range rows {
		if row.RecordDate == nil {
			continue
		}
		result = append(result, FileDateCount{Date: row.RecordDate.Format("2006-01-02"), FileCount: row.FileCount})
	}
	return result, nil
}

// ListCatalogFiles 按时间倒序分页返回目录索引。
func (r *GormRepo) ListCatalogFiles(ctx context.Context, query FileQuery) (FilePage, error) {
	query = normalizeFileQuery(query)
	base := r.catalogFileQuery(ctx, query)
	var total int64
	if err := base.Count(&total).Error; err != nil {
		return FilePage{}, err
	}
	files := make([]models.GbRecordingFile, 0, query.PageSize)
	err := base.
		Order("CASE WHEN start_time IS NULL THEN 1 ELSE 0 END").
		Order("start_time DESC").Order("id DESC").
		Offset((query.Page - 1) * query.PageSize).Limit(query.PageSize).
		Find(&files).Error
	return FilePage{Files: files, Total: total, Page: query.Page, PageSize: query.PageSize}, err
}

func (r *GormRepo) CatalogOptions(ctx context.Context, query FileQuery) (CatalogOptions, error) {
	query = normalizeFileQuery(query)
	result := CatalogOptions{NodeIDs: make([]int64, 0)}
	if err := r.catalogFileQuery(ctx, query).Distinct("node_id").Order("node_id").Pluck("node_id", &result.NodeIDs).Error; err != nil {
		return CatalogOptions{}, err
	}
	return result, nil
}

func (r *GormRepo) GetCatalogFile(ctx context.Context, id uint64, allowedDeptIDs []uint, fullAccess bool) (*models.GbRecordingFile, error) {
	query := FileQuery{AllowedDeptIDs: allowedDeptIDs, FullAccess: fullAccess}
	var file models.GbRecordingFile
	result := r.catalogFileQuery(ctx, query).Where("id = ?", id).Limit(1).Find(&file)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, ErrRecordingFileNotFound
	}
	return &file, nil
}

func (r *GormRepo) DeleteCatalogFile(ctx context.Context, id uint64) error {
	result := r.db.WithContext(ctx).Where("id = ?", id).Delete(&models.GbRecordingFile{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrRecordingFileNotFound
	}
	return nil
}

// ListCatalogFilesForRetention 按 id 游标批量取「可能已过保存期」的云端录像，
// 供保留期清理粗筛用。
//
// 粗筛条件刻意只比较开始时间 / 发现时间，不做日期加减（跨 MySQL / PostgreSQL /
// SQL Server / 达梦 / SQLite 的日期函数写法不统一）：真正是否到期由调用方按
// 每条录像的生效保存天数（含录像时长）精确判断。范围与云端录像台账一致：
// 排除 channel_id=0 的录像缓存分片（它们归 recordcache 自己的保留期清理管）。
func (r *GormRepo) ListCatalogFilesForRetention(ctx context.Context, cutoff time.Time, afterID uint64, limit int) ([]models.GbRecordingFile, error) {
	if r == nil || r.db == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = CatalogCleanupBatchSize
	}
	rows := make([]models.GbRecordingFile, 0, limit)
	err := r.db.WithContext(ctx).Model(&models.GbRecordingFile{}).
		Where("id > ?", afterID).
		Where("(channel_id <> 0 OR owner_type = ?)", models.RecordingOwnerPushIngest).
		Where("((start_time IS NOT NULL AND start_time <= ?) OR (start_time IS NULL AND discovered_at <= ?))", cutoff, cutoff).
		Order("id ASC").Limit(limit).Find(&rows).Error
	return rows, err
}

// MinChannelRetentionDays 返回所有录像计划里单独设置的保存天数最小值；
// 没有计划单独设置时返回 0。粗筛必须用「最短生效保存天数」：计划可以把保存
// 天数设得比全局默认更短，用全局值粗筛会把那些更早该清的录像漏掉。
func (r *GormRepo) MinChannelRetentionDays(ctx context.Context) (int, error) {
	if r == nil || r.db == nil {
		return 0, nil
	}
	var minDays *int
	if err := r.db.WithContext(ctx).Model(&models.GbRecordingPlan{}).
		Where("retention_days > 0").
		Select("MIN(retention_days)").Scan(&minDays).Error; err != nil {
		return 0, err
	}
	if minDays == nil || *minDays <= 0 {
		return 0, nil
	}
	return *minDays, nil
}

func (r *GormRepo) ListActiveCatalogSessions(ctx context.Context, allowedDeptIDs []uint, fullAccess bool) ([]ActiveCatalogSession, error) {
	query := r.db.WithContext(ctx).
		Table("gb_recording_session AS recording_session").
		Select(`recording_session.id, recording_session.channel_id, channel.channel_id AS channel_code,
			CASE WHEN channel.alias <> '' THEN channel.alias ELSE channel.name END AS channel_name,
			recording_session.device_id, recording_session.node_id, recording_session.state,
			recording_session.started_at, recording_session.updated_at`).
		Joins("JOIN gb_channel AS channel ON channel.id = recording_session.channel_id").
		Where("recording_session.state IN ?", []string{
			models.RecordingSessionStateStarting,
			models.RecordingSessionStateRecording,
			models.RecordingSessionStateStopping,
		})
	if !fullAccess {
		if len(allowedDeptIDs) == 0 {
			query = query.Where("1 = 0")
		} else {
			query = query.Where("channel.owner_dept_id IN ?", allowedDeptIDs)
		}
	}
	result := make([]ActiveCatalogSession, 0)
	err := query.Order("recording_session.started_at DESC").Order("recording_session.id DESC").Scan(&result).Error
	return result, err
}

func (r *GormRepo) ListCatalogReconcileStates(ctx context.Context) ([]models.GbRecordingReconcileState, error) {
	states := make([]models.GbRecordingReconcileState, 0)
	err := r.db.WithContext(ctx).Order("node_id").Find(&states).Error
	return states, err
}

func (r *GormRepo) catalogFileQuery(ctx context.Context, query FileQuery) *gorm.DB {
	db := r.db.WithContext(ctx).Model(&models.GbRecordingFile{})
	// ⛔ channel_id=0 的行原本有两种：录像缓存任务（设备录像下载）的分片，
	// 以及推流接入的录像。前者只属于缓存页（recordcache 靠它们拿时长/大小推进度），
	// 2026-10-03 拍板不进云端录像列表；后者必须进。所以过滤条件从
	// 「channel_id <> 0」改成「有归属的通道 或 推流接入」——
	// 缓存分片的 owner_type 恒为 channel 且 channel_id=0，仍然被排除。
	db = db.Where("channel_id <> 0 OR owner_type = ?", models.RecordingOwnerPushIngest)
	if !query.FullAccess {
		// 推流接入没有部门归属（表里就没有这个维度），只能按「有录像查看权限即可见」
		// 处理；通道录像仍按部门隔离。
		if len(query.AllowedDeptIDs) == 0 {
			db = db.Where("owner_type = ?", models.RecordingOwnerPushIngest)
		} else {
			db = db.Where("owner_dept_id IN ? OR owner_type = ?", query.AllowedDeptIDs, models.RecordingOwnerPushIngest)
		}
	}
	if query.Start != nil {
		// 待完善录像没有 start_time，按对账登记的日期 record_date 兜底参与时间过滤，
		// 否则「按通道」视图默认带时间范围会把这些录像全部过滤掉。
		startDay := time.Date(query.Start.Year(), query.Start.Month(), query.Start.Day(), 0, 0, 0, 0, query.Start.Location())
		db = db.Where("(start_time >= ? OR (start_time IS NULL AND record_date IS NOT NULL AND record_date >= ?))", *query.Start, startDay)
	}
	if query.End != nil {
		db = db.Where("(start_time < ? OR (start_time IS NULL AND record_date IS NOT NULL AND record_date < ?))", *query.End, *query.End)
	}
	if query.ChannelID != nil {
		// ⛔ channel_id 是 gb_channel 自增主键；通道行被目录对账删掉再建后主键会变，
		// 老录像的 channel_id 就指向了死行（2026-12-16 实测：设备 7H0B83FRAJ1B091
		// 12-13 的录像 channel_id=64614，当前通道行已是 64687）。国标编码
		// channel_code 是稳定标识，所以这里按「当前主键 或 同一国标编码」匹配；
		// 推流接入没有通道，不能因为编码碰巧相同被带进来。
		if code := r.catalogChannelCode(ctx, *query.ChannelID); code != "" {
			db = db.Where("(channel_id = ? OR (owner_type <> ? AND channel_code = ?))",
				*query.ChannelID, models.RecordingOwnerPushIngest, code)
		} else {
			db = db.Where("channel_id = ?", *query.ChannelID)
		}
	}
	if query.DeviceID != "" {
		db = db.Where("device_id = ?", query.DeviceID)
	}
	if query.NodeID != nil {
		db = db.Where("node_id = ?", *query.NodeID)
	}
	if query.MetadataState != "" {
		db = db.Where("metadata_state = ?", query.MetadataState)
	}
	if keyword := strings.TrimSpace(query.Keyword); keyword != "" {
		like := "%" + strings.ToLower(keyword) + "%"
		db = db.Where("LOWER(file_name) LIKE ? OR LOWER(channel_name) LIKE ? OR LOWER(channel_code) LIKE ? OR LOWER(device_id) LIKE ? OR LOWER(device_name) LIKE ?", like, like, like, like, like)
	}
	return applyAvailabilityFilter(db, query)
}

// catalogChannelCode 取通道行稳定的国标编码（gb_channel.channel_id），用于
// 兼容主键被目录对账重建后失效的老录像。查不到返回空串，调用方退回只按主键过滤。
func (r *GormRepo) catalogChannelCode(ctx context.Context, channelID uint) string {
	if channelID == 0 {
		return ""
	}
	var channel models.GbChannel
	result := r.db.WithContext(ctx).Unscoped().Select("channel_id").Where("id = ?", channelID).Limit(1).Find(&channel)
	if result.Error != nil || result.RowsAffected == 0 {
		return ""
	}
	return strings.TrimSpace(channel.ChannelID)
}

func applyAvailabilityFilter(db *gorm.DB, query FileQuery) *gorm.DB {
	switch query.Availability {
	case AvailabilityNodeMissing:
		if len(query.KnownNodeIDs) == 0 {
			return db
		}
		return db.Where("node_id NOT IN ?", query.KnownNodeIDs)
	case AvailabilityNodeOffline:
		return whereIDs(db, "node_id", query.OfflineNodeIDs)
	case AvailabilityFileMissing:
		return whereIDs(db, "node_id", onlineNodeIDs(query.KnownNodeIDs, query.OfflineNodeIDs)).Where("missing_at IS NOT NULL")
	case AvailabilityAccessUnavailable:
		online := onlineNodeIDs(query.KnownNodeIDs, query.OfflineNodeIDs)
		if len(online) == 0 {
			return db.Where("1 = 0")
		}
		db = db.Where("node_id IN ?", online).Where("missing_at IS NULL")
		if len(query.AccessibleNodeIDs) == 0 {
			return db
		}
		return db.Where("node_id NOT IN ?", query.AccessibleNodeIDs)
	case AvailabilityAvailable:
		return whereIDs(db, "node_id", query.AccessibleNodeIDs).Where("missing_at IS NULL")
	default:
		return db
	}
}

func whereIDs(db *gorm.DB, column string, ids []int64) *gorm.DB {
	if len(ids) == 0 {
		return db.Where("1 = 0")
	}
	return db.Where(column+" IN ?", ids)
}

func onlineNodeIDs(known, offline []int64) []int64 {
	blocked := make(map[int64]struct{}, len(offline))
	for _, id := range offline {
		blocked[id] = struct{}{}
	}
	result := make([]int64, 0, len(known))
	for _, id := range known {
		if _, found := blocked[id]; !found {
			result = append(result, id)
		}
	}
	return result
}

func CatalogAvailability(file models.GbRecordingFile, knownNodeIDs, offlineNodeIDs, accessibleNodeIDs []int64) string {
	if !containsNodeID(knownNodeIDs, file.NodeID) {
		return AvailabilityNodeMissing
	}
	if containsNodeID(offlineNodeIDs, file.NodeID) {
		return AvailabilityNodeOffline
	}
	if file.MissingAt != nil {
		return AvailabilityFileMissing
	}
	if !containsNodeID(accessibleNodeIDs, file.NodeID) {
		return AvailabilityAccessUnavailable
	}
	return AvailabilityAvailable
}

func containsNodeID(ids []int64, want int64) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

func normalizeFileQuery(query FileQuery) FileQuery {
	if query.Page < 1 {
		query.Page = 1
	}
	if query.PageSize < 1 {
		query.PageSize = 20
	}
	if query.PageSize > 200 {
		query.PageSize = 200
	}
	return query
}

func (r *GormRepo) currentTime() time.Time {
	if r.now == nil {
		return time.Now()
	}
	return r.now()
}
