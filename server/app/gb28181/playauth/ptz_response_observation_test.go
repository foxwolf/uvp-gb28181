package playauth

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

func TestPTZResponseScopeCannotLeaveOrphanOnReuse(t *testing.T) {
	f, store := newIntentFixture(t)
	require.NoError(t, f.db.AutoMigrate(&gbmodels.GbPTZOperation{}, &gbmodels.GbPTZOperationAttempt{}))
	id := intentIdentity(901)
	id.Kind = "ptz"
	op, err := store.ReservePTZOperation(context.Background(), id, gbmodels.GbPTZOperation{
		OperationID: "scope-source", IdempotencyKey: "scope-source", DeviceID: 1, DeviceCode: id.DeviceCode,
		ChannelID: 11, ChannelCode: id.TargetCode, TargetScope: "channel", TargetCode: id.TargetCode,
		CmdType: "DeviceControl", Action: "home_position", Status: gbmodels.PTZOperationQueued, MaxAttempts: 1})
	require.NoError(t, err)
	require.NoError(t, f.db.Session(&gorm.Session{PrepareStmt: true}).Transaction(func(tx *gorm.DB) error {
		scope, err := store.BeginPTZResponseObservation(tx, op)
		require.NoError(t, err)
		require.NoError(t, tx.Model(&op).Update("status", gbmodels.PTZOperationAccepted).Error)
		deadline := time.Now().Add(time.Second)
		child := gbmodels.GbPTZOperation{OperationID: "first-child", CmdType: "HomePositionQuery", Action: "refresh_home_position",
			Status: gbmodels.PTZOperationQueued, ResponseRequired: true, MaxAttempts: 3, QueueDeadlineAt: &deadline}
		require.NoError(t, scope.ReserveHomePositionQuery(child))
		child.OperationID = "second-child"
		require.Error(t, scope.ReserveHomePositionQuery(child))
		return nil // Deliberately swallow the second error to test API safety.
	}))
	var count int64
	require.NoError(t, f.db.Model(&DeviceOperationIntent{}).Count(&count).Error)
	require.EqualValues(t, 2, count, "source plus exactly one child, no orphan reservation")
}

func TestPTZResponseScopeReservesDeviceConfigReconcileChild(t *testing.T) {
	f, store := newIntentFixture(t)
	require.NoError(t, f.db.AutoMigrate(&gbmodels.GbPTZOperation{}, &gbmodels.GbPTZOperationAttempt{}))
	id := intentIdentity(902)
	id.Kind = "ptz"
	op, err := store.ReservePTZOperation(context.Background(), id, gbmodels.GbPTZOperation{
		OperationID: "config-source", IdempotencyKey: "config-source", DeviceID: 1, DeviceCode: id.DeviceCode,
		ChannelID: 11, ChannelCode: id.TargetCode, TargetScope: "channel", TargetCode: id.TargetCode,
		CmdType: "DeviceConfig", Action: "apply_device_config", Status: gbmodels.PTZOperationQueued, MaxAttempts: 1})
	require.NoError(t, err)
	require.NoError(t, f.db.Session(&gorm.Session{PrepareStmt: true}).Transaction(func(tx *gorm.DB) error {
		scope, err := store.BeginPTZResponseObservation(tx, op)
		require.NoError(t, err)
		require.NoError(t, tx.Model(&op).Update("status", gbmodels.PTZOperationAccepted).Error)
		deadline := time.Now().Add(time.Second)
		child := gbmodels.GbPTZOperation{OperationID: "config-child", CmdType: "ConfigDownload", Action: "refresh_device_configs",
			Status: gbmodels.PTZOperationQueued, ResponseRequired: true, MaxAttempts: 3, QueueDeadlineAt: &deadline}
		require.NoError(t, scope.ReserveDeviceConfigReconcile(child))
		var stored gbmodels.GbPTZOperation
		require.NoError(t, tx.First(&stored, "operation_id=?", "config-child").Error)
		require.NotNil(t, stored.DeviceIntentID, "对账子操作必须拥有独立授权，否则 scheduler 会判 DEVICE_EPOCH_REVOKED")
		require.NotNil(t, stored.DeviceEpoch)
		require.EqualValues(t, *op.DeviceIntentID != *stored.DeviceIntentID, true)
		require.Equal(t, "device-config-reconcile:config-source", stored.IdempotencyKey)
		var intent DeviceOperationIntent
		require.NoError(t, tx.First(&intent, "operation_id=?", *stored.DeviceIntentID).Error)
		require.Equal(t, IntentReserved, intent.State)
		return nil
	}))
}

func TestPTZResponseScopeReservesDeviceScopedConfigReconcileChild(t *testing.T) {
	f, store := newIntentFixture(t)
	require.NoError(t, f.db.AutoMigrate(&gbmodels.GbPTZOperation{}, &gbmodels.GbPTZOperationAttempt{}))
	id := intentIdentity(903)
	id.Kind = "ptz"
	op, err := store.ReservePTZOperation(context.Background(), id, gbmodels.GbPTZOperation{
		OperationID: "config-source-device", IdempotencyKey: "config-source-device",
		DeviceID: 1, DeviceCode: id.DeviceCode,
		ChannelID: 11, ChannelCode: id.TargetCode, TargetScope: "channel", TargetCode: id.TargetCode,
		CmdType: "DeviceConfig", Action: "apply_device_config", Status: gbmodels.PTZOperationQueued, MaxAttempts: 1})
	require.NoError(t, err)
	require.NoError(t, f.db.Session(&gorm.Session{PrepareStmt: true}).Transaction(func(tx *gorm.DB) error {
		scope, err := store.BeginPTZResponseObservation(tx, op)
		require.NoError(t, err)
		require.NoError(t, tx.Model(&op).Update("status", gbmodels.PTZOperationAccepted).Error)
		deadline := time.Now().Add(time.Second)
		child := gbmodels.GbPTZOperation{OperationID: "config-child-device", CmdType: "ConfigDownload", Action: "refresh_device_configs",
			TargetScope: "device", TargetCode: id.DeviceCode, Status: gbmodels.PTZOperationQueued,
			ResponseRequired: true, MaxAttempts: 3, QueueDeadlineAt: &deadline}
		require.NoError(t, scope.ReserveDeviceConfigReconcile(child))
		var stored gbmodels.GbPTZOperation
		require.NoError(t, tx.First(&stored, "operation_id=?", "config-child-device").Error)
		require.Equal(t, "device", stored.TargetScope)
		require.Equal(t, id.DeviceCode, stored.TargetCode)
		require.Equal(t, "device:"+id.DeviceCode, stored.ScopeKey)
		require.NotNil(t, stored.DeviceIntentID)
		var intent DeviceOperationIntent
		require.NoError(t, tx.First(&intent, "operation_id=?", *stored.DeviceIntentID).Error)
		require.Equal(t, "device", intent.TargetScope)
		require.EqualValues(t, 1, intent.TargetPK)
		require.Equal(t, id.DeviceCode, intent.TargetCode)
		require.True(t, ptzIntentTargetMatches(stored, intent.DeviceOperationIntentIdentity))
		return nil
	}))
}
