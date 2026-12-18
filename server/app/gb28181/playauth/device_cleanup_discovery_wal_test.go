package playauth

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"uvplatform.com/uvp-gb28181/app/global/app"
	"uvplatform.com/uvp-gb28181/app/utils/gormhelper"
)

type cleanupWALConfig struct {
	app.YmlConfigInterf
	path string
}

func (c cleanupWALConfig) GetString(key string) string {
	if key == "gormv2.sqlite.write.database" {
		return c.path
	}
	return "silent"
}
func (cleanupWALConfig) GetDuration(string) time.Duration { return 0 }

func cleanupWALDB(t testing.TB) *gorm.DB {
	t.Helper()
	old := app.ConfigYml
	app.ConfigYml = cleanupWALConfig{path: filepath.Join(t.TempDir(), "cleanup.db")}
	defer func() { app.ConfigYml = old }()
	db, err := gormhelper.GetOneSqliteClient()
	require.NoError(t, err)
	raw, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, raw.Close()) })
	require.NoError(t, db.Exec(`CREATE TABLE gb_device (id INTEGER PRIMARY KEY, device_id TEXT,
		access_epoch INTEGER, cleanup_completed_epoch INTEGER, deleted_at DATETIME)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO gb_device VALUES (1, ?, 2, 1, NULL)`, cleanupDeviceA).Error)
	return db
}

func TestDeviceCleanupDiscoveryWALWaitAndRecovery(t *testing.T) {
	db := cleanupWALDB(t)
	s := NewDeviceCleanupStore(db)
	raw, err := db.DB()
	require.NoError(t, err)
	tx := db.Begin()
	require.NoError(t, tx.Error)
	defer tx.Rollback()
	require.NoError(t, tx.Exec(`UPDATE gb_device SET access_epoch=3`).Error)

	// A normal SELECT must still wait on the single writer. This is the
	// pre-isolation failure mode, not a SQLite busy_timeout.
	before := raw.Stats()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err = s.Load(ctx, cleanupDeviceA)
	require.ErrorIs(t, err, ErrDeviceCleanupUnavailable)
	blocked := raw.Stats()
	require.Greater(t, blocked.WaitCount, before.WaitCount)
	require.Greater(t, blocked.WaitDuration, before.WaitDuration)
	t.Logf("authority wait: %v", blocked.WaitDuration-before.WaitDuration)

	ctx, stop := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer stop()
	upper, err := s.PendingUpperBound(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, upper)
	page, err := s.DiscoverPending(ctx, 0, upper, 1)
	require.NoError(t, err)
	require.Len(t, page.Targets, 1)
	require.EqualValues(t, 2, page.Targets[0].AccessEpoch)
	after := raw.Stats()
	require.Equal(t, blocked.WaitCount, after.WaitCount)
	require.Equal(t, blocked.WaitDuration, after.WaitDuration)
	t.Logf("WAL discovery writer wait: %v", after.WaitDuration-blocked.WaitDuration)
	own, err := NewDeviceCleanupStore(tx).DiscoverPending(ctx, 0, upper, 1)
	require.NoError(t, err)
	require.Len(t, own.Targets, 1)
	require.EqualValues(t, 3, own.Targets[0].AccessEpoch)
	require.NoError(t, tx.Commit().Error)
	require.ErrorIs(t, s.Complete(ctx, cleanupDeviceA, 2), ErrDeviceCleanupStaleTarget)
	page, err = s.DiscoverPending(ctx, 0, upper, 1)
	require.NoError(t, err)
	require.Len(t, page.Targets, 1)
	require.EqualValues(t, 3, page.Targets[0].AccessEpoch)
	require.NoError(t, s.Complete(ctx, cleanupDeviceA, 3))
	upper, err = s.PendingUpperBound(ctx)
	require.NoError(t, err)
	require.Zero(t, upper)
}

// Both cases share the exact same writer pool and SQL. Only the second
// GORM handle has the production discovery binding. Report query time separately from the fixed hold.
func BenchmarkDeviceCleanupDiscoveryWriterHeld(b *testing.B) {
	db := cleanupWALDB(b)
	raw, err := db.DB()
	require.NoError(b, err)
	baseline := db.Session(&gorm.Session{})
	baseline.Config.Plugins = nil
	for _, tc := range []struct {
		name string
		db   *gorm.DB
	}{{"single", baseline}, {"wal", db}} {
		b.Run(tc.name, func(b *testing.B) {
			s := NewDeviceCleanupStore(tc.db)
			before := raw.Stats()
			var elapsed time.Duration
			for b.Loop() {
				conn, err := raw.Conn(b.Context())
				require.NoError(b, err)
				done := make(chan error, 1)
				time.AfterFunc(5*time.Millisecond, func() { done <- conn.Close() })
				start := time.Now()
				upper, err := s.PendingUpperBound(b.Context())
				if err != nil {
					b.Fatal(err)
				}
				page, err := s.DiscoverPending(b.Context(), 0, upper, 32)
				elapsed += time.Since(start)
				require.NoError(b, err)
				require.Len(b, page.Targets, 1)
				require.NoError(b, <-done)
			}
			b.ReportMetric(float64(elapsed.Microseconds())/float64(b.N), "discovery-us/op")
			after := raw.Stats()
			b.ReportMetric(float64(after.WaitCount-before.WaitCount)/float64(b.N), "writer-waits/op")
			b.ReportMetric(float64(after.WaitDuration-before.WaitDuration)/float64(time.Microsecond)/float64(b.N), "writer-wait-us/op")
		})
	}
}
