package gormhelper

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"uvplatform.com/uvp-gb28181/app/openapi/processauthority"
	"uvplatform.com/uvp-gb28181/internal/authoritytest"
)

func openDiscoveryWriter(t *testing.T, path string) *gorm.DB {
	t.Helper()
	withSQLiteConfig(t, sqliteFixture{"gormv2.sqlite.write.database": path, "gormv2.sqlite.loglevel": "silent"})
	db, err := GetOneSqliteClient()
	require.NoError(t, err)
	raw, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, raw.Close()) })
	return db
}

func TestSQLiteDiscoveryReadOnlyAndReconnect(t *testing.T) {
	db := openDiscoveryWriter(t, filepath.Join(t.TempDir(), "读 #100%.db"))
	require.NoError(t, db.Exec(`CREATE TABLE probe(id INTEGER PRIMARY KEY)`).Error)
	writer, err := db.DB()
	require.NoError(t, err)
	read, ok := DiscoveryDB(t.Context(), db.WithContext(t.Context()))
	require.True(t, ok)
	reader, err := read.DB()
	require.NoError(t, err)
	require.NotSame(t, writer, reader)
	require.Equal(t, 1, writer.Stats().MaxOpenConnections)
	require.Equal(t, 1, reader.Stats().MaxOpenConnections)
	var journal string
	require.NoError(t, reader.QueryRow("PRAGMA journal_mode").Scan(&journal))
	require.Equal(t, "wal", journal)
	var only int
	require.NoError(t, reader.QueryRow("PRAGMA query_only").Scan(&only))
	require.Equal(t, 1, only)
	require.Error(t, read.Exec(`INSERT INTO probe VALUES (1)`).Error)
	// Even removing the connection-local guard must not defeat mode=ro.
	_, err = reader.Exec(`PRAGMA query_only=OFF`)
	require.NoError(t, err)
	_, err = reader.Exec(`INSERT INTO probe VALUES (2)`)
	require.ErrorContains(t, err, "readonly")
	reader.SetMaxIdleConns(0)
	reader.SetMaxIdleConns(1)
	require.NoError(t, reader.QueryRow("PRAGMA query_only").Scan(&only))
	require.Equal(t, 1, only)
	require.NoError(t, db.Exec(`INSERT INTO probe VALUES (3)`).Error)
	var id int
	require.NoError(t, read.Raw(`SELECT id FROM probe`).Scan(&id).Error)
	require.Equal(t, 3, id)
}

func TestSQLiteDiscoveryCloseAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "first.db")
	first := openDiscoveryWriter(t, path)
	require.NoError(t, first.Exec(`CREATE TABLE probe AS SELECT 7 AS id`).Error)
	other := openDiscoveryWriter(t, filepath.Join(t.TempDir(), "other.db"))
	read, ok := DiscoveryDB(t.Context(), first)
	require.True(t, ok)
	reader, err := read.DB()
	require.NoError(t, err)
	var id int
	require.NoError(t, reader.QueryRow(`SELECT id FROM probe`).Scan(&id))
	require.Equal(t, 7, id)
	writer, err := first.DB()
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	require.NoError(t, writer.Close())
	require.Error(t, reader.Ping())
	stale, _ := DiscoveryDB(t.Context(), first)
	require.Error(t, stale.Raw(`SELECT id FROM probe`).Scan(&id).Error)
	live, ok := DiscoveryDB(t.Context(), other)
	require.True(t, ok)
	require.NoError(t, live.Exec(`SELECT 1`).Error)
	reopened := openDiscoveryWriter(t, path)
	fresh, ok := DiscoveryDB(t.Context(), reopened)
	require.True(t, ok)
	id = 0
	require.NoError(t, fresh.Raw(`SELECT id FROM probe`).Scan(&id).Error)
	require.Equal(t, 7, id)
}

func TestSQLiteDiscoveryReaderTimeoutDoesNotFallBack(t *testing.T) {
	db := openDiscoveryWriter(t, filepath.Join(t.TempDir(), "wait.db"))
	read, ok := DiscoveryDB(t.Context(), db)
	require.True(t, ok)
	reader, err := read.DB()
	require.NoError(t, err)
	conn, err := reader.Conn(t.Context())
	require.NoError(t, err)
	defer conn.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	blocked, _ := DiscoveryDB(ctx, db)
	var n int
	require.ErrorIs(t, blocked.Raw(`SELECT 1`).Scan(&n).Error, context.DeadlineExceeded)
	require.NoError(t, db.Exec(`CREATE TABLE probe(id INTEGER)`).Error)
	require.NoError(t, conn.Close())
	require.NoError(t, read.Raw(`SELECT 1`).Scan(&n).Error)
	require.Equal(t, 1, n)
}

func TestSQLiteDiscoveryUnboundAndMySQLStayOnOriginalPool(t *testing.T) {
	mem, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	raw, err := mem.DB()
	require.NoError(t, err)
	defer raw.Close()
	mysqlDB, err := gorm.Open(mysql.New(mysql.Config{Conn: raw, SkipInitializeWithVersion: true}), &gorm.Config{DryRun: true})
	require.NoError(t, err)
	for _, db := range []*gorm.DB{mem, mysqlDB} {
		got, ok := DiscoveryDB(t.Context(), db)
		require.False(t, ok)
		require.Same(t, db.Statement.ConnPool, got.Statement.ConnPool)
	}
}

func TestSQLiteDiscoveryNilContextCannotRedirectWriter(t *testing.T) {
	db := openDiscoveryWriter(t, filepath.Join(t.TempDir(), "nil.db"))
	writer, err := db.DB()
	require.NoError(t, err)
	_, _ = DiscoveryDB(nil, db) //nolint:staticcheck // nil must never mutate shared statement state.
	require.Same(t, writer, db.Statement.ConnPool)
}

func TestSQLiteDiscoveryFileIdentity(t *testing.T) {
	if filepath.Separator == '\\' {
		t.Skip("Windows forbids '?' in file names")
	}
	db := openDiscoveryWriter(t, filepath.Join(t.TempDir(), "file?1.db"))
	require.NoError(t, db.Exec(`CREATE TABLE probe AS SELECT 9 AS id`).Error)
	read, ok := DiscoveryDB(t.Context(), db)
	require.True(t, ok)
	var id int
	require.NoError(t, read.Raw(`SELECT id FROM probe`).Scan(&id).Error)
	require.Equal(t, 9, id)
}

func TestSQLiteDiscoveryWindowsDriveURI(t *testing.T) {
	path := filepath.FromSlash("C:/Program Files/视频 #1/100%+ready.db")
	uri := sqliteFileURI(path)
	const want = "file:///C:/Program%20Files/%E8%A7%86%E9%A2%91%20%231/100%25+ready.db?"
	writer := sqliteDSN(uri.String())
	reader := sqliteReadOnlyDSN(path)
	require.True(t, strings.HasPrefix(writer, want), writer)
	require.True(t, strings.HasPrefix(reader, want), reader)
	require.Contains(t, writer, "_txlock=immediate")
	require.NotContains(t, reader, "_txlock")
	require.Contains(t, reader, "mode=ro")
}

func TestSQLiteDiscoveryCannotActAsProcessAuthority(t *testing.T) {
	if !authoritytest.InProcess(t) {
		return
	}
	db := openDiscoveryWriter(t, filepath.Join(t.TempDir(), "authority.db"))
	authority := authoritytest.Register(t, db, "")
	read, isolated := DiscoveryDB(t.Context(), db)
	require.True(t, isolated)
	require.ErrorIs(t, read.Transaction(authority.CheckTx), processauthority.ErrProcessAuthorityUnavailable)
	require.NoError(t, db.Transaction(authority.CheckTx))
	authority.Seal()
	require.ErrorIs(t, db.Transaction(authority.CheckTx), processauthority.ErrProcessAuthorityUnavailable)
}
