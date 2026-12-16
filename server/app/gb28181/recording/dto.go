package recording

import (
	"strconv"
	"time"

	"uvplatform.com/uvp-gb28181/app/gb28181/models"
)

// DefaultRetentionDays 是保留天数未配置时的兜底值，与国标服务配置页
// 「云端录像默认保留天数」的出厂默认值保持一致（controllers/service_config.go）。
const DefaultRetentionDays = 7

// FileDTO is the public catalog representation of a recording file.
type FileDTO struct {
	ID          string `json:"id"`
	FileKey     string `json:"fileKey"`
	ChannelID   string `json:"channelId"`
	ChannelCode string `json:"channelCode"`
	ChannelName string `json:"channelName"`
	// OwnerType 是 channel（国标通道）或 push_ingest（推流接入）。
	// 前端据此决定是否显示「推流接入」标识、是否隐藏设备相关字段。
	OwnerType     string     `json:"ownerType"`
	OwnerID       string     `json:"ownerId"`
	DeviceID      string     `json:"deviceId"`
	DeviceName    string     `json:"deviceName"`
	Node          NodeDTO    `json:"node"`
	FileName      string     `json:"fileName"`
	StartTime     *time.Time `json:"startTime"`
	EndTime       *time.Time `json:"endTime"`
	TimeLen       *float64   `json:"timeLen"`
	FileSize      *uint64    `json:"fileSize"`
	Source        string     `json:"source"`
	MetadataState string     `json:"metadataState"`
	Availability  string     `json:"availability"`
	RecordDate    *time.Time `json:"recordDate"`
	DiscoveredAt  *time.Time `json:"discoveredAt"`
	LastSeenAt    *time.Time `json:"lastSeenAt"`
	MissingAt     *time.Time `json:"missingAt"`
	// RetentionDays 是这条录像**生效的**保留天数：通道所属录像计划单独设置了
	// 保存天数就用计划值，否则回落到全局「云端录像默认保留天数」。前端与后续
	// 清理任务都读它，不要再各自取配置。
	RetentionDays int `json:"retentionDays"`
	// ExpiresAt 是按保留期推算出的清理时刻，仅供台账展示「剩余清理时间」。
	// 录像起始时间未知（元数据 partial）时为 nil —— 宁可显示「--」也不要猜。
	ExpiresAt *time.Time `json:"expiresAt"`
}

// NodeDTO is the public node reference embedded in a file response.
type NodeDTO struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	State string `json:"state,omitempty"`
}

// AccessDTO is the public result of a recording access grant.
type AccessDTO struct {
	Mode       string    `json:"mode"`
	Capability string    `json:"capability"`
	ExpiresAt  time.Time `json:"expiresAt"`
}

type ActiveCatalogSession struct {
	ID          uint64     `json:"-"`
	ChannelID   uint       `json:"-"`
	ChannelCode string     `json:"channelCode"`
	ChannelName string     `json:"channelName"`
	DeviceID    string     `json:"deviceId"`
	NodeID      int64      `json:"-"`
	State       string     `json:"state"`
	StartedAt   *time.Time `json:"startedAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

type ActiveSessionDTO struct {
	ID          string     `json:"id"`
	ChannelID   string     `json:"channelId"`
	ChannelCode string     `json:"channelCode"`
	ChannelName string     `json:"channelName"`
	DeviceID    string     `json:"deviceId"`
	Node        NodeDTO    `json:"node"`
	State       string     `json:"state"`
	StartedAt   *time.Time `json:"startedAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

type StopActiveSessionResult struct {
	ID        string `json:"id"`
	ChannelID string `json:"channelId"`
	Stopped   bool   `json:"stopped"`
}

type ReconciliationDTO struct {
	Node              NodeDTO    `json:"node"`
	Status            string     `json:"status"`
	TriggerSource     string     `json:"triggerSource"`
	EffectiveStart    *time.Time `json:"effectiveStart"`
	EffectiveEnd      *time.Time `json:"effectiveEnd"`
	StartedAt         *time.Time `json:"startedAt"`
	FinishedAt        *time.Time `json:"finishedAt"`
	CandidateCount    int        `json:"candidateCount"`
	SuccessCount      int        `json:"successCount"`
	FailureCount      int        `json:"failureCount"`
	DiscoveredCount   int        `json:"discoveredCount"`
	InsertedCount     int        `json:"insertedCount"`
	UpdatedCount      int        `json:"updatedCount"`
	MissingCount      int        `json:"missingCount"`
	UnattributedCount int        `json:"unattributedCount"`
	UpdatedAt         time.Time  `json:"updatedAt"`
}

type CatalogChannelOptionDTO struct {
	ID   string `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
}

type CatalogDeviceOptionDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type CatalogOptionsDTO struct {
	Channels []CatalogChannelOptionDTO `json:"channels"`
	Devices  []CatalogDeviceOptionDTO  `json:"devices"`
	Nodes    []NodeDTO                 `json:"nodes"`
}

// ApplyRetention 给台账 DTO 补上保留期信息（保留天数 + 推算的清理时刻）。
//
// 基准取「录像结束时间」：文件写完那一刻保留期才开始走（与录像缓存
// recordcache 用 finished_at 的口径一致，避免同一份录像在两张台账里差一天）。
// 结束时间推导不出来就退回起始时间，再退回平台发现时间；三者都没有
// （元数据 partial 且从未对账）就是未知，expiresAt 留空、前端显示「--」。
//
// ⛔ 不在这里读配置：保留天数由调用方按「计划优先、全局兜底」解析后传入。
// 展示与清理都跟着这个入参走，不要在别处再取一次全局配置。
func ApplyRetention(dto FileDTO, days int) FileDTO {
	if days <= 0 {
		days = DefaultRetentionDays
	}
	dto.RetentionDays = days
	base := dto.EndTime
	if base == nil {
		base = dto.StartTime
	}
	if base == nil {
		base = dto.DiscoveredAt
	}
	if base == nil {
		return dto
	}
	expires := base.Add(time.Duration(days) * 24 * time.Hour)
	dto.ExpiresAt = &expires
	return dto
}

// NewFileDTO converts the internal GORM model into the public catalog shape.
// Internal paths and raw ZLM URLs intentionally have no representation here.
func NewFileDTO(file models.GbRecordingFile, node NodeDTO, availability string) FileDTO {
	start := cloneTime(file.StartTime)
	end := endTime(file.StartTime, file.TimeLen)
	return FileDTO{
		ID: strconv.FormatUint(file.ID, 10), FileKey: file.FileKey,
		ChannelID: strconv.FormatUint(uint64(file.ChannelID), 10), ChannelCode: file.ChannelCode, ChannelName: file.ChannelName,
		OwnerType: file.OwnerType, OwnerID: strconv.FormatUint(file.OwnerID, 10),
		DeviceID: file.DeviceID, DeviceName: file.DeviceName, Node: node, FileName: file.FileName,
		StartTime: start, EndTime: end, TimeLen: cloneFloat(file.TimeLen), FileSize: cloneUint64(file.FileSize),
		Source: file.Source, MetadataState: file.MetadataState, Availability: availability, RecordDate: cloneTime(file.RecordDate),
		DiscoveredAt: cloneTimeValue(file.DiscoveredAt), LastSeenAt: cloneTime(file.LastSeenAt), MissingAt: cloneTime(file.MissingAt),
	}
}

func endTime(start *time.Time, length *float64) *time.Time {
	if start == nil || length == nil {
		return nil
	}
	value := start.Add(time.Duration(*length * float64(time.Second)))
	return &value
}

func cloneTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func cloneTimeValue(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	copy := value
	return &copy
}

func cloneFloat(value *float64) *float64 {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func cloneUint64(value *uint64) *uint64 {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
