package handler

import (
	"testing"

	"github.com/stretchr/testify/require"

	"uvplatform.com/uvp-gb28181/app/gb28181/catalogprogress"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

func TestTrackedSnapshotRollsBackNewChannelOnReconcileFailure(t *testing.T) {
	db, device, codes := newCatalogSnapshotFixture(t)
	tracker := catalogprogress.Default
	id := tracker.Start(device).Snapshot.OperationID
	tracker.BeginQuery(device, 2, id)
	// Ingest a new channel, then fail withdrawal of a missing one.
	require.NoError(t, db.Exec(`CREATE TRIGGER fail_withdraw BEFORE UPDATE OF catalog_present ON gb_channel WHEN NEW.catalog_present=0 BEGIN SELECT RAISE(ABORT, 'withdraw failed'); END`).Error)
	HandleCatalogResponse(t.Context(), catalogResponseBody(2, 1, device, "37011200001310000099"), device, "snapshot", "2")
	progress, ok := tracker.Get(id)
	require.True(t, ok)
	require.Equal(t, catalogprogress.StatusFailed, progress.Status)
	var current []string
	require.NoError(t, db.Model(&gbmodels.GbChannel{}).Order("channel_id").Pluck("channel_id", &current).Error)
	require.Equal(t, codes, current)
}
