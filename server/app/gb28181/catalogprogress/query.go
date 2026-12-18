package catalogprogress

import (
	"errors"
	"time"
)

// A single latest query (including its terminal tombstone) per device prevents
// late responses from falling back to unsolicited ingestion. Old SNs do not
// accumulate as devices are queried repeatedly.
type catalogQuery struct {
	sn            int
	operationID   string
	pending       bool
	expiresAt     time.Time
	timer         *time.Timer
	release       func()
	notifications map[CatalogIdentity]bool
	statuses      map[string]ChannelStatusNotification
}

// CatalogIdentity distinguishes legal same-code entries with different CatalogType values.
type CatalogIdentity struct {
	DeviceID    string
	CatalogType string
}

// ChannelStatusNotification can precede discovery of the channel itself.
// It updates a channel only if the complete snapshot confirms its membership.
type ChannelStatusNotification struct {
	Online bool
	Event  string
}

// LockDevice serializes query registration, snapshot commits and notifications.
// Fixed stripes bound the lock set; callers must release before acquiring again.
func (t *Tracker) LockDevice(deviceID string) func() {
	var hash uint32 = 2166136261
	for i := 0; i < len(deviceID); i++ {
		hash = (hash ^ uint32(deviceID[i])) * 16777619
	}
	lock := &t.deviceLocks[hash%uint32(len(t.deviceLocks))]
	lock.Lock()
	return lock.Unlock
}

// BeginQuery must run while holding LockDevice, before sending the MESSAGE.
func (t *Tracker) BeginQuery(deviceID string, sn int, operationID string) {
	t.TryBeginQuery(deviceID, sn, operationID)
}

// TryBeginQuery has the same locking contract as BeginQuery. A false result
// means the operation is no longer eligible and the request must not be sent.
func (t *Tracker) TryBeginQuery(deviceID string, sn int, operationID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	previous := t.pendingQueryLocked(deviceID)
	operation := t.operations[operationID]
	if operationID != "" {
		// A delayed trigger must not supersede a retry after cancellation or timeout.
		if operation == nil || operation.snapshot.DeviceID != deviceID || (operation.snapshot.Status != StatusWaiting && operation.snapshot.Status != StatusReceiving) {
			return false
		}
		if t.timeout > 0 && !time.Now().Before(operation.snapshot.StartedAt.Add(t.timeout)) {
			t.timeoutOperationLocked(operation)
			return false
		}
	}
	if previous != nil {
		if previous.operationID == operationID {
			previous.close()
		} else {
			t.endQueryLocked(previous, StatusFailed, errors.New("Catalog 查询已被新的查询替代"))
		}
	}
	query := &catalogQuery{sn: sn, operationID: operationID, pending: true}
	t.queries[deviceID] = query
	if operation != nil {
		operation.sn = sn
		operation.snapshot.Status = StatusWaiting
		operation.snapshot.ReceivedCount = 0
		operation.snapshot.TotalCount = nil
		operation.snapshot.UpdatedAt = time.Now()
		// Start already owns the timer; retrying must not extend its deadline.
		if t.timeout > 0 {
			query.expiresAt = operation.snapshot.StartedAt.Add(t.timeout)
		}
	} else if t.timeout > 0 {
		query.expiresAt = time.Now().Add(t.timeout)
		query.timer = time.AfterFunc(t.timeout, func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			if t.queries[deviceID] == query {
				t.pendingQueryLocked(deviceID)
			}
		})
	}
	return true
}

// Timer delivery may lag the deadline. Check it under the same lock as each
// read or transition, especially when a final chunk stops the reception timer.
func (t *Tracker) pendingQueryLocked(deviceID string) *catalogQuery {
	query := t.queries[deviceID]
	if query == nil || !query.pending {
		return nil
	}
	if !query.expiresAt.IsZero() && !time.Now().Before(query.expiresAt) {
		t.endQueryLocked(query, StatusTimeout, errors.New("Catalog 查询超时"))
		return nil
	}
	return query
}

// AttachAggregation binds the first partial batch to the query while the caller
// holds LockDevice. Release runs under t.mu and must never call back into Tracker.
func (t *Tracker) AttachAggregation(deviceID string, sn int, release func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	query := t.pendingQueryLocked(deviceID)
	if query == nil || query.sn != sn {
		// Timeout or cancellation won the race with the first chunk.
		release()
		return
	}
	query.release = release
}

// AcceptQuery distinguishes legacy unsolicited responses from current queries.
// Once this device has a query history, every other or terminal SN is rejected.
func (t *Tracker) AcceptQuery(deviceID string, sn int) (tracked, accepted bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.queries[deviceID] == nil {
		return false, true
	}
	query := t.pendingQueryLocked(deviceID)
	return true, query != nil && query.sn == sn
}

func (t *Tracker) CompleteQuery(deviceID string, sn int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if query := t.pendingQueryLocked(deviceID); query != nil && query.sn == sn {
		t.endQueryLocked(query, StatusCompleted, nil)
	}
}

func (t *Tracker) FailQuery(deviceID string, sn int, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if query := t.pendingQueryLocked(deviceID); query != nil && query.sn == sn {
		t.endQueryLocked(query, StatusFailed, err)
	}
}

// RecordNotification is the legacy untyped membership API.
func (t *Tracker) RecordNotification(deviceID, code string, present bool) {
	t.RecordTypedNotification(deviceID, code, "", present)
}

// RecordTypedNotification remembers typed membership changes since the query began.
func (t *Tracker) RecordTypedNotification(deviceID, code, catalogType string, present bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if query := t.pendingQueryLocked(deviceID); query != nil && code != "" {
		if query.notifications == nil {
			query.notifications = make(map[CatalogIdentity]bool)
		}
		query.notifications[CatalogIdentity{DeviceID: code, CatalogType: catalogType}] = present
	}
}

// TypedNotifications returns newer membership changes without collapsing same-code types.
func (t *Tracker) TypedNotifications(deviceID string, sn int) map[CatalogIdentity]bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	query := t.pendingQueryLocked(deviceID)
	if query == nil || query.sn != sn {
		return nil
	}
	copy := make(map[CatalogIdentity]bool, len(query.notifications))
	for identity, present := range query.notifications {
		copy[identity] = present
	}
	return copy
}

// Notifications is the legacy projection of typed notifications, keyed by code.
func (t *Tracker) Notifications(deviceID string, sn int) map[string]bool {
	result := make(map[string]bool)
	for identity, present := range t.TypedNotifications(deviceID, sn) {
		result[identity.DeviceID] = result[identity.DeviceID] || present
	}
	return result
}

func (t *Tracker) RecordStatusNotification(deviceID, code string, status ChannelStatusNotification) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if query := t.pendingQueryLocked(deviceID); query != nil && code != "" {
		if query.statuses == nil {
			query.statuses = make(map[string]ChannelStatusNotification)
		}
		query.statuses[code] = status
	}
}

func (t *Tracker) StatusNotifications(deviceID string, sn int) map[string]ChannelStatusNotification {
	t.mu.Lock()
	defer t.mu.Unlock()
	query := t.pendingQueryLocked(deviceID)
	if query == nil || query.sn != sn {
		return nil
	}
	result := make(map[string]ChannelStatusNotification, len(query.statuses))
	for code, status := range query.statuses {
		result[code] = status
	}
	return result
}

func (query *catalogQuery) stopReception() {
	query.expiresAt = time.Time{}
	if query.timer != nil {
		query.timer.Stop()
		query.timer = nil
	}
	if query.release != nil {
		query.release()
		query.release = nil
	}
}

func (query *catalogQuery) close() {
	query.stopReception()
	query.pending = false
	query.notifications = nil
	query.statuses = nil
}

func (t *Tracker) endQueryLocked(query *catalogQuery, status Status, err error) {
	query.close()
	t.endOperationLocked(t.operations[query.operationID], status, err)
}

func (t *Tracker) endOperationLocked(operation *operation, status Status, err error) {
	if operation == nil || isTerminal(operation.snapshot.Status) {
		return
	}
	now := time.Now()
	operation.snapshot.Status = status
	operation.snapshot.ErrorMessage = errString(err)
	operation.snapshot.UpdatedAt = now
	operation.snapshot.CompletedAt = &now
	if operation.timer != nil {
		operation.timer.Stop()
	}
	if t.activeByDevice[operation.snapshot.DeviceID] == operation.snapshot.OperationID {
		delete(t.activeByDevice, operation.snapshot.DeviceID)
	}
	t.scheduleRemovalLocked(operation.snapshot.OperationID)
}

func (t *Tracker) closeOperationQueryLocked(operation *operation) {
	if query := t.queries[operation.snapshot.DeviceID]; query != nil && query.operationID == operation.snapshot.OperationID {
		query.close()
	}
}
