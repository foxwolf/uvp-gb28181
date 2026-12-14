package catalog_test

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"uvplatform.com/uvp-gb28181/app/gb28181/catalog"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

const (
	targetDeviceCode  = "34020000001180000001"
	targetChannelCode = "34020000001310000001"
)

func newAlarmTargetDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&gbmodels.GbChannel{},
		&gbmodels.GbAlarmBinding{},
	))
	return db
}

// createAlarmChannel 在 gb_channel 里造一条 134 报警输入 —— 与视频通道同表。
func createAlarmChannel(t *testing.T, db *gorm.DB, deviceCode, code string, parents ...string) gbmodels.GbChannel {
	t.Helper()
	alarm := gbmodels.GbChannel{
		ChannelType:    gbmodels.ChannelTypeAlarmInput,
		ChannelID:      code,
		DeviceID:       deviceCode,
		Name:           code,
		ParentID:       strings.Join(parents, "/"),
		CatalogPresent: true,
		OwnerDeptID:    1,
	}
	require.NoError(t, db.Create(&alarm).Error)
	return alarm
}

func TestResolveAlarmTargetPrefersManualBinding(t *testing.T) {
	db := newAlarmTargetDB(t)
	direct := createAlarmChannel(t, db, targetDeviceCode, "34020000001340000001", targetChannelCode)
	manual := createAlarmChannel(t, db, targetDeviceCode, "34020000001340000002", targetDeviceCode)
	require.NoError(t, db.Create(&gbmodels.GbAlarmBinding{
		DeviceID: 7, ChannelCode: targetChannelCode, AlarmChannelID: manual.ID, Source: gbmodels.AlarmBindingSourceManual,
	}).Error)

	got, err := catalog.ResolveAlarmTarget(context.Background(), db, 7, targetDeviceCode, targetChannelCode)
	require.NoError(t, err)
	require.Equal(t, catalog.AlarmTargetResolved, got.Status)
	require.Equal(t, catalog.AlarmTargetSourceManual, got.Source)
	require.NotNil(t, got.Target)
	require.Equal(t, manual.ChannelID, got.Target.ChannelID)
	require.NotEqual(t, direct.ChannelID, got.Target.ChannelID)
}

func TestResolveAlarmTargetUsesDirectParentBeforeDeviceFallback(t *testing.T) {
	db := newAlarmTargetDB(t)
	direct := createAlarmChannel(t, db, targetDeviceCode, "34020000001340000001", targetChannelCode)
	createAlarmChannel(t, db, targetDeviceCode, "34020000001340000002", targetDeviceCode)

	got, err := catalog.ResolveAlarmTarget(context.Background(), db, 7, targetDeviceCode, targetChannelCode)
	require.NoError(t, err)
	require.Equal(t, catalog.AlarmTargetResolved, got.Status)
	require.Equal(t, catalog.AlarmTargetSourceDirectParent, got.Source)
	require.NotNil(t, got.Target)
	require.Equal(t, direct.ChannelID, got.Target.ChannelID)
}

func TestResolveAlarmTargetUsesOnlyUniqueDeviceInput(t *testing.T) {
	db := newAlarmTargetDB(t)
	alarm := createAlarmChannel(t, db, targetDeviceCode, "34020000001340000001", "34020000002160000001")

	got, err := catalog.ResolveAlarmTarget(context.Background(), db, 7, targetDeviceCode, targetChannelCode)
	require.NoError(t, err)
	require.Equal(t, catalog.AlarmTargetResolved, got.Status)
	require.Equal(t, catalog.AlarmTargetSourceUniqueDevice, got.Source)
	require.NotNil(t, got.Target)
	require.Equal(t, alarm.ChannelID, got.Target.ChannelID)
}

func TestResolveAlarmTargetReturnsAmbiguousInsteadOfGuessing(t *testing.T) {
	db := newAlarmTargetDB(t)
	createAlarmChannel(t, db, targetDeviceCode, "34020000001340000001", targetChannelCode)
	createAlarmChannel(t, db, targetDeviceCode, "34020000001340000002", targetChannelCode)

	got, err := catalog.ResolveAlarmTarget(context.Background(), db, 7, targetDeviceCode, targetChannelCode)
	require.NoError(t, err)
	require.Equal(t, catalog.AlarmTargetAmbiguous, got.Status)
	require.Nil(t, got.Target)
	require.Len(t, got.Candidates, 2)
}

func TestResolveAlarmTargetIgnoresAlarmOutputs(t *testing.T) {
	db := newAlarmTargetDB(t)
	output := gbmodels.GbChannel{
		ChannelType: gbmodels.ChannelTypeAlarmOutput, ChannelID: "34020000001350000001",
		DeviceID: targetDeviceCode, Name: "输出", CatalogPresent: true, OwnerDeptID: 1,
	}
	require.NoError(t, db.Create(&output).Error)

	got, err := catalog.ResolveAlarmTarget(context.Background(), db, 7, targetDeviceCode, targetChannelCode)
	require.NoError(t, err)
	require.Equal(t, catalog.AlarmTargetUnavailable, got.Status)
	require.Nil(t, got.Target)
	require.Empty(t, got.Candidates)
}

func TestResolveAlarmTargetDoesNotCrossLocalDeviceBoundaryForDuplicateCode(t *testing.T) {
	db := newAlarmTargetDB(t)
	local := createAlarmChannel(t, db, targetDeviceCode, "34020000001340000001", targetChannelCode)
	createAlarmChannel(t, db, "34020000001180000009", "34020000001340000002", targetChannelCode)

	got, err := catalog.ResolveAlarmTarget(context.Background(), db, 7, targetDeviceCode, targetChannelCode)
	require.NoError(t, err)
	require.Equal(t, catalog.AlarmTargetResolved, got.Status)
	require.NotNil(t, got.Target)
	require.Equal(t, local.ID, got.Target.ID)
	require.Len(t, got.Candidates, 1)
}

func TestResolveAlarmTargetIgnoresChannelsNoLongerInCatalog(t *testing.T) {
	db := newAlarmTargetDB(t)
	alarm := createAlarmChannel(t, db, targetDeviceCode, "34020000001340000001", targetChannelCode)
	require.NoError(t, db.Model(&gbmodels.GbChannel{}).Where("id = ?", alarm.ID).
		Update("catalog_present", false).Error)

	got, err := catalog.ResolveAlarmTarget(context.Background(), db, 7, targetDeviceCode, targetChannelCode)
	require.NoError(t, err)
	require.Equal(t, catalog.AlarmTargetUnavailable, got.Status)
}
