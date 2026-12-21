package devicecapture

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/plugin/dbresolver"
)

const (
	StatePartial State = "partial"
	StateTimeout State = "timeout"
	StateUnknown State = "unknown"
)

func ValidState(s string) bool {
	switch State(s) {
	case StateCreating, StateWaiting, StateReceiving, StateCompleted, StateFailed, StatePartial, StateTimeout, StateUnknown:
		return true
	}
	return false
}

// Task is the durable source of progress for both entry points. Legacy rows
// keep their original storage key so no file or image record needs rewriting.
type Task struct {
	SessionID         string     `gorm:"primaryKey;size:36" json:"sessionId"`
	RegistrySessionID string     `json:"-"`
	Source            string     `json:"source"`
	ClientID          int64      `json:"-"`
	UserID            uint       `json:"-"`
	DeviceID          uint       `json:"-"`
	ChannelID         uint       `json:"-"`
	DeviceCode        string     `json:"deviceCode"`
	ChannelCode       string     `json:"channelCode"`
	OperationID       string     `json:"operationId"`
	SnapNum           int        `json:"snapNum"`
	Interval          int        `gorm:"column:interval_seconds" json:"interval"`
	State             State      `json:"state"`
	ReceivedCount     int        `json:"receivedCount"`
	NotifiedCount     int        `json:"notifiedCount"`
	NotifiedIDs       string     `json:"-"`
	TokenDigest       string     `json:"-"`
	Error             string     `gorm:"column:failure_reason" json:"error"`
	CreatedAt         time.Time  `json:"createdAt"`
	UpdatedAt         time.Time  `json:"updatedAt"`
	DeadlineAt        *time.Time `json:"deadlineAt"`
	CompletedAt       *time.Time `json:"completedAt"`
}

func (Task) TableName() string        { return "gb_snapshot_task" }
func tokenDigest(token string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(token))) }

func NewTask(s Session, deviceID, channelID, userID uint, clientID int64) Task {
	deadline := s.CreatedAt.Add(time.Duration(30+(s.SnapNum-1)*s.Interval) * time.Second)
	source := "console"
	if clientID > 0 {
		source = "openapi"
	}
	return Task{SessionID: s.ID, RegistrySessionID: s.ID, Source: source, UserID: userID, ClientID: clientID,
		DeviceID: deviceID, ChannelID: channelID, DeviceCode: s.DeviceCode, ChannelCode: s.ChannelCode,
		SnapNum: s.SnapNum, Interval: s.Interval, State: StateCreating, TokenDigest: tokenDigest(s.UploadToken),
		CreatedAt: s.CreatedAt, UpdatedAt: s.CreatedAt, DeadlineAt: &deadline, NotifiedIDs: "[]"}
}

// RecordDispatch must not overwrite an upload or notification that raced Execute.
func RecordDispatch(db *gorm.DB, id, opID, reason string) error {
	now := time.Now().UTC()
	updates := map[string]any{"operation_id": opID, "updated_at": now}
	if reason == "" {
		updates["state"] = gorm.Expr("CASE WHEN state = 'creating' THEN 'waiting' ELSE state END")
	} else {
		updates["state"] = gorm.Expr("CASE WHEN state IN ('creating','waiting') THEN 'failed' ELSE state END")
		updates["failure_reason"] = gorm.Expr("CASE WHEN state IN ('creating','waiting','failed') THEN ? ELSE failure_reason END", reason)
		updates["completed_at"] = gorm.Expr("CASE WHEN state IN ('creating','waiting','failed') THEN ? ELSE completed_at END", now)
	}
	return db.Model(&Task{}).Where("session_id = ?", id).Updates(updates).Error
}

// RefreshTasks settles pending commands before filtering and pagination. The
// conditional updates also make repeated sweeps and concurrent uploads safe.
func RefreshTasks(db *gorm.DB, now time.Time) error {
	now = now.UTC()
	var pending []string
	if err := db.Clauses(dbresolver.Write).Model(&Task{}).Where("state IN ('creating','waiting','receiving')").Limit(1).Pluck("session_id", &pending).Error; err != nil || len(pending) == 0 {
		return err
	}
	rejected := db.Table("gb_ptz_operation").Select("operation_id").Where("status IN ?", []string{"rejected", "cancelled"})
	if err := db.Model(&Task{}).Where("state IN ('creating','waiting') AND received_count = 0 AND operation_id <> '' AND operation_id IN (?)", rejected).
		Updates(map[string]any{"state": StateFailed, "failure_reason": "抓拍命令被拒绝或取消", "updated_at": now, "completed_at": now}).Error; err != nil {
		return err
	}
	return db.Model(&Task{}).Where("state IN ('creating','waiting','receiving') AND deadline_at <= ?", now).
		Updates(map[string]any{"state": gorm.Expr("CASE WHEN received_count > 0 THEN 'partial' ELSE 'timeout' END"),
			"failure_reason": gorm.Expr("CASE WHEN received_count = 0 THEN '设备未在期限内回传图片' WHEN received_count < snap_num THEN '设备仅回传部分图片' ELSE '未收到完整的设备完成通知' END"),
			"updated_at":     now, "completed_at": gorm.Expr("deadline_at")}).Error
}

func (t *Task) settle(now time.Time) {
	if t.State == StateCompleted || t.State == StatePartial || t.State == StateTimeout || t.State == StateUnknown {
		return
	}
	if t.ReceivedCount >= t.SnapNum && t.NotifiedCount >= t.SnapNum {
		t.State, t.Error, t.CompletedAt = StateCompleted, "", &now
	} else if t.ReceivedCount > 0 && t.State != StateFailed {
		t.State = StateReceiving
	}
}

func changeTask(db *gorm.DB, id string, change func(*Task) error) error {
	var t Task
	res := db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("session_id = ?", id).Limit(1).Find(&t)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return ErrNotFound
	}
	now := time.Now().UTC()
	if t.DeadlineAt == nil || !now.Before(*t.DeadlineAt) || t.State == StateCompleted {
		return nil
	}
	if err := change(&t); err != nil {
		return err
	}
	t.settle(now)
	return db.Model(&t).Updates(map[string]any{"state": t.State, "received_count": t.ReceivedCount, "notified_count": t.NotifiedCount, "notified_ids": t.NotifiedIDs, "failure_reason": t.Error, "completed_at": t.CompletedAt, "updated_at": now}).Error
}

// Called inside the image upsert transaction. A failed library insert must
// never count towards completion, and a repeated file counts only once.
func (r *Registry) RecordImage(tx *gorm.DB, id string) error {
	if r.db == nil {
		return nil
	}
	return changeTask(tx, id, func(t *Task) error {
		var n int64
		if err := tx.Table("gb_channel_snapshot").Where("session_id = ? AND channel_id = ? AND device_id = ? AND source = 'device' AND deleted_at IS NULL", id, t.ChannelID, t.DeviceID).Count(&n).Error; err != nil {
			return err
		}
		if int(n) > t.ReceivedCount {
			t.ReceivedCount = int(n)
			if t.State == StateFailed {
				t.State, t.Error, t.CompletedAt = StateReceiving, "", nil
			}
		}
		return nil
	})
}

func (r *Registry) recordNotification(sender, device, id string, ids []string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		return changeTask(tx, id, func(t *Task) error {
			sender = strings.TrimSpace(sender)
			if (sender != "" && sender != t.DeviceCode && sender != t.ChannelCode) || (device != t.DeviceCode && device != t.ChannelCode) {
				return ErrNotFound
			}
			if len(ids) == 0 {
				now := time.Now().UTC()
				t.State, t.Error, t.CompletedAt = StateFailed, "设备上报抓拍全部失败（无任何文件标识）", &now
				return nil
			}
			var seen []string
			if err := json.Unmarshal([]byte(t.NotifiedIDs), &seen); err != nil {
				return err
			}
			unique := map[string]bool{}
			for _, v := range seen {
				unique[v] = true
			}
			for _, v := range ids {
				v = strings.TrimSpace(v)
				if v != "" && !unique[v] && len(seen) < t.SnapNum {
					seen = append(seen, v)
					unique[v] = true
				}
			}
			raw, err := json.Marshal(seen)
			t.NotifiedIDs, t.NotifiedCount = string(raw), len(seen)
			return err
		})
	})
}

func NewPersistentRegistry(root string, db *gorm.DB) *Registry {
	r := NewRegistry(root)
	r.db = db
	return r
}

// Restore an in-flight upload after a process restart or cache eviction.
// Raw upload tokens are never stored in the task table.
func (r *Registry) restoreUpload(token string) bool {
	var t Task
	result := r.db.Clauses(dbresolver.Write).Where("token_digest = ? AND deadline_at > ?", tokenDigest(token), time.Now().UTC()).Limit(1).Find(&t)
	if result.Error != nil || result.RowsAffected != 1 {
		return false
	}
	owner := strconv.FormatUint(uint64(t.UserID), 10)
	if t.ClientID > 0 {
		owner = fmt.Sprintf("openapi-client:%d", t.ClientID)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sessions[t.SessionID] == nil {
		r.pruneLocked()
		r.sessions[t.SessionID] = &Session{ID: t.SessionID, UploadToken: token, OwnerID: owner, ChannelID: strconv.FormatUint(uint64(t.ChannelID), 10), ChannelCode: t.ChannelCode, DeviceCode: t.DeviceCode, SnapNum: t.SnapNum, Interval: t.Interval, State: t.State, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt}
		r.byToken[token] = t.SessionID
	}
	return true
}
