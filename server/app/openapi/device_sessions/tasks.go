package devicesessions

import (
	"context"
	"time"

	"gorm.io/plugin/dbresolver"
	"uvplatform.com/uvp-gb28181/app/gb28181/devicecapture"
	"uvplatform.com/uvp-gb28181/app/openapi/resource"
)

type CaptureFilter struct {
	DeviceID, ChannelID, State, From, To string
	Page, PageSize                       int
}
type CaptureSummary struct {
	SessionID     string     `json:"sessionId"`
	DeviceID      string     `json:"deviceId"`
	ChannelID     string     `json:"channelId"`
	State         string     `json:"state"`
	SnapNum       int        `json:"snapNum"`
	Interval      int        `gorm:"column:interval_seconds" json:"interval"`
	ReceivedCount int        `json:"receivedCount"`
	NotifiedCount int        `json:"notifiedCount"`
	Error         string     `gorm:"column:failure_reason" json:"error"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	DeadlineAt    *time.Time `json:"deadlineAt"`
	CompletedAt   *time.Time `json:"completedAt"`
}
type CapturePage struct {
	Items    []CaptureSummary `json:"items"`
	Page     int              `json:"page"`
	PageSize int              `json:"pageSize"`
	Total    int64            `json:"total"`
}

func (s *Service) ListCaptures(ctx context.Context, clientID int64, scope resource.DepartmentScope, f CaptureFilter) (CapturePage, error) {
	var out CapturePage
	if s == nil || s.db == nil || ctx == nil || clientID <= 0 {
		return out, ErrNotFound
	}
	if f.Page == 0 {
		f.Page = 1
	}
	if f.PageSize == 0 {
		f.PageSize = 20
	}
	from, e1 := parseLibraryTime(f.From)
	to, e2 := parseLibraryTime(f.To)
	if e1 != nil || e2 != nil || from != nil && to != nil && from.After(*to) || f.Page < 1 || f.PageSize < 1 || f.PageSize > 100 || f.Page-1 > int(^uint(0)>>1)/f.PageSize ||
		f.DeviceID != "" && !validGBID(f.DeviceID) || f.ChannelID != "" && !validGBID(f.ChannelID) || f.State != "" && !devicecapture.ValidState(f.State) {
		return out, ErrInvalidRequest
	}
	depts, err := resource.ResolveDepartmentIDs(ctx, s.db, scope)
	if err != nil {
		return out, ErrNotFound
	}
	db := s.db.WithContext(ctx)
	if err := devicecapture.RefreshTasks(db, s.now()); err != nil {
		return out, ErrUnavailable
	}
	q := db.Clauses(dbresolver.Write).Table("gb_snapshot_task AS t").
		Joins("JOIN gb_device AS d ON d.id=t.device_id AND d.device_id=t.device_code AND d.deleted_at IS NULL").
		Joins("JOIN gb_channel AS c ON c.id=t.channel_id AND c.channel_id=t.channel_code AND c.device_id=d.device_id AND c.owner_dept_id=d.owner_dept_id AND c.deleted_at IS NULL").
		Where("t.source='openapi' AND t.client_id=? AND d.owner_dept_id IN ?", clientID, depts).
		Where("NOT EXISTS (SELECT 1 FROM gb_device x WHERE x.device_id=d.device_id AND x.deleted_at IS NULL AND x.id<>d.id)").
		Where("NOT EXISTS (SELECT 1 FROM gb_channel x WHERE x.device_id=d.device_id AND x.channel_id=c.channel_id AND x.deleted_at IS NULL AND x.id<>c.id)")
	if f.DeviceID != "" {
		q = q.Where("t.device_code = ?", f.DeviceID)
	}
	if f.ChannelID != "" {
		q = q.Where("t.channel_code = ?", f.ChannelID)
	}
	if f.State != "" {
		q = q.Where("t.state = ?", f.State)
	}
	if from != nil {
		q = q.Where("t.created_at >= ?", *from)
	}
	if to != nil {
		q = q.Where("t.created_at <= ?", *to)
	}
	if err := q.Count(&out.Total).Error; err != nil {
		return out, ErrUnavailable
	}
	out.Page, out.PageSize = f.Page, f.PageSize
	err = q.Select("t.session_id,t.device_code AS device_id,t.channel_code AS channel_id,t.state,t.snap_num,t.interval_seconds,t.received_count,t.notified_count,t.failure_reason,t.created_at,t.updated_at,t.deadline_at,t.completed_at").
		Order("t.created_at DESC,t.session_id DESC").Offset((f.Page - 1) * f.PageSize).Limit(f.PageSize).Find(&out.Items).Error
	if err != nil {
		return CapturePage{}, ErrUnavailable
	}
	return out, nil
}
