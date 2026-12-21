package migration

import (
	"os"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	migrationsfs "uvplatform.com/uvp-gb28181/resource/database/gb28181"
)

func TestSnapshotTasksSQLiteBootstrapAndUpgrade(t *testing.T) {
	const name = "2026-12-21-snapshot-tasks-sqlite.sql"
	sql, err := migrationsfs.FS.ReadFile("migrations/" + name)
	require.NoError(t, err)
	pending, err := needsBaselineUpgrade(name, schemaProbe{})
	require.NoError(t, err)
	require.True(t, pending)
	baseline, err := os.ReadFile("../../../resource/database/sqlitebaseline/baseline.sql")
	require.NoError(t, err)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(baseline)).Error)
	require.NoError(t, db.Exec(`INSERT INTO sys_openapi_device_capture_session
 (client_id,idempotency_digest,request_digest,session_id,registry_session_id,device_id,channel_id,internal_device_id,internal_channel_id,department_id,snap_num,interval_seconds,state,created_at,updated_at)
 VALUES(91,'key','body','public','internal','dev','channel',1,2,1,1,1,'waiting',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO sys_casbin_rule (ptype,v0,v1,v2,v3,v4,v5) VALUES('p','role_999','/api/gb28181/device-mgmt/snapshots','GET','*','','')`).Error)
	for i := 0; i < 2; i++ {
		require.NoError(t, db.Exec(string(sql)).Error)
		for query, want := range map[string]int64{
			"SELECT COUNT(*) FROM gb_snapshot_task WHERE session_id='public' AND registry_session_id='internal' AND state='unknown'":         1,
			"SELECT COUNT(*) FROM sys_menu_api m JOIN sys_api a ON m.api_id=a.id WHERE m.menu_id=140509 AND a.path LIKE '%/snapshot-tasks%'": 2,
			"SELECT COUNT(*) FROM sys_casbin_rule WHERE v0='role_999' AND v1 LIKE '%/snapshot-tasks%' AND v2='GET'":                          2,
			"SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name LIKE 'idx_snap_task_%'":                                          5,
		} {
			var got int64
			require.NoError(t, db.Raw(query).Scan(&got).Error)
			require.Equal(t, want, got, query)
		}
	}
}
