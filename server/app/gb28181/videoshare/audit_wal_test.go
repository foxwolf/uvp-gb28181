package videoshare

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/global/app"
	basemodels "uvplatform.com/uvp-gb28181/app/models"
	"uvplatform.com/uvp-gb28181/app/utils/authoritytx"
	"uvplatform.com/uvp-gb28181/app/utils/gormhelper"
)

type auditWALConfig struct {
	app.YmlConfigInterf
	path string
}

func (c auditWALConfig) GetString(key string) string {
	if key == "gormv2.sqlite.write.database" {
		return c.path
	}
	return "silent"
}
func (auditWALConfig) GetDuration(string) time.Duration { return 0 }

func newAuditWAL(t *testing.T) *Service {
	t.Helper()
	old := app.ConfigYml
	app.ConfigYml = auditWALConfig{path: filepath.Join(t.TempDir(), "audit.db")}
	defer func() { app.ConfigYml = old }()
	db, err := gormhelper.GetOneSqliteClient()
	require.NoError(t, err)
	raw, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, raw.Close()) })
	require.NoError(t, db.AutoMigrate(&authoritytx.Gate{}, &gbmodels.GbChannelVideoShare{}, &basemodels.SysOperationLog{}))
	require.NoError(t, db.Create(&authoritytx.Gate{ID: 1}).Error)
	now := time.Now().UTC()
	return &Service{db: db, now: func() time.Time { return now }}
}

func TestScanExpiredWALEmptyDoesNotWaitOrWrite(t *testing.T) {
	s := newAuditWAL(t)
	raw, err := s.db.DB()
	require.NoError(t, err)
	tx := s.db.Begin()
	require.NoError(t, tx.Error)
	defer tx.Rollback()
	before := raw.Stats().WaitCount
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	n, err := s.ScanExpired(ctx, 100)
	require.NoError(t, err)
	require.Zero(t, n)
	require.Equal(t, before, raw.Stats().WaitCount)
	require.NoError(t, tx.Rollback().Error)
	var gate authoritytx.Gate
	require.NoError(t, s.db.Take(&gate).Error)
	require.Zero(t, gate.Revision)
	require.NoError(t, s.db.Delete(&gate).Error)
	_, err = s.ScanExpired(t.Context(), 1)
	require.Error(t, err, "missing authority gate must remain visible")
}

func TestScanExpiredWALRechecksRenewalAndRecovers(t *testing.T) {
	s := newAuditWAL(t)
	now := s.now()
	for i, publicID := range []string{"a", "b"} {
		require.NoError(t, s.db.Create(&gbmodels.GbChannelVideoShare{
			ChannelPK: uint(i + 1), PublicID: publicID, Generation: "old", Enabled: true, ExpiresAt: &now,
		}).Error)
	}
	raw, err := s.db.DB()
	require.NoError(t, err)
	tx := s.db.Begin()
	require.NoError(t, tx.Error)
	defer tx.Rollback()
	require.NoError(t, tx.Exec(`UPDATE gb_channel_video_share SET expires_at=?, revision=2, generation='new' WHERE id=1`, now.Add(time.Hour)).Error)
	before := raw.Stats().WaitCount
	ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	type result struct {
		n   int
		err error
	}
	done := make(chan result, 1)
	go func() {
		n, err := s.ScanExpired(ctx, 1)
		done <- result{n, err}
	}()
	// Only the stale first ID was visible to discovery. Once the scanner
	// queues for the writer, commit the renewal before its gate/recheck.
	require.Eventually(t, func() bool { return raw.Stats().WaitCount > before }, time.Second, time.Millisecond)
	require.NoError(t, tx.Commit().Error)
	got := <-done
	require.NoError(t, got.err)
	require.Zero(t, got.n, "do not substitute an unselected ID")
	var share gbmodels.GbChannelVideoShare
	require.NoError(t, s.db.Take(&share, 1).Error)
	require.Equal(t, "new", share.Generation)
	require.Empty(t, share.RevokeReason)
	require.NoError(t, s.db.Exec(`DELETE FROM gb_video_share_authority`).Error)
	_, err = s.ScanExpired(ctx, 1)
	require.Error(t, err)
	require.NoError(t, s.db.Create(&authoritytx.Gate{ID: 1}).Error)
	require.NoError(t, s.db.Exec(`CREATE TRIGGER fail_audit BEFORE INSERT ON sys_operation_logs BEGIN SELECT RAISE(ABORT, 'audit failed'); END`).Error)
	n, err := s.ScanExpired(ctx, 1)
	require.Error(t, err)
	require.Zero(t, n)
	require.NoError(t, s.db.Exec(`DROP TRIGGER fail_audit`).Error)
	n, err = s.ScanExpired(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	n, err = s.ScanExpired(ctx, 1)
	require.NoError(t, err)
	require.Zero(t, n)
	var logs []basemodels.SysOperationLog
	require.NoError(t, s.db.Find(&logs).Error)
	require.Len(t, logs, 1)
	require.Contains(t, logs[0].RequestData, `"channel_row_id":2`)
}
