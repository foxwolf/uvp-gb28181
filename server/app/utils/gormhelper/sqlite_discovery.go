package gormhelper

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"path/filepath"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

const discoveryPlugin = "uvp:sqlite-discovery"

// sqliteDiscovery belongs to one writer, not to a path or a process global.
// database/sql calls the connector's Close on DB.Close, not on connection
// recycling. The GORM plugin only holds the binding; it installs no callbacks.
type sqliteDiscovery struct {
	dsn            string
	writer, reader *sql.DB
}

func newSQLiteDiscovery(path string) (*sqliteDiscovery, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	// sql.Open is lazy: only explicit discovery will open a second connection.
	reader, err := sql.Open(sqlite.DriverName, sqliteReadOnlyDSN(abs))
	if err != nil {
		return nil, err
	}
	reader.SetMaxOpenConns(1)
	reader.SetMaxIdleConns(1)
	// Escape the same filename on both sides: a literal '?' must not be
	// parsed as the start of writer DSN options.
	uri := sqliteFileURI(abs)
	p := &sqliteDiscovery{dsn: sqliteDSN(uri.String()), reader: reader}
	p.writer = sql.OpenDB(p)
	p.writer.SetMaxOpenConns(1)
	p.writer.SetMaxIdleConns(1)
	return p, nil
}

func (p *sqliteDiscovery) Driver() driver.Driver { return p.reader.Driver() }
func (p *sqliteDiscovery) Connect(context.Context) (driver.Conn, error) {
	return p.Driver().Open(p.dsn)
}
func (p *sqliteDiscovery) Close() error { return p.reader.Close() }

func (p *sqliteDiscovery) Name() string { return discoveryPlugin }
func (p *sqliteDiscovery) Initialize(_ *gorm.DB) error {
	var mode string
	if err := p.writer.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		return err
	}
	if mode != "wal" {
		return fmt.Errorf("SQLite discovery requires WAL, got journal_mode=%q", mode)
	}
	return nil
}

// DiscoveryDB is only for advisory candidate scans. Never escape a transaction,
// pinned connection or a different pool. A failed read is not retried on the writer.
func DiscoveryDB(ctx context.Context, db *gorm.DB) (*gorm.DB, bool) {
	if ctx == nil {
		return db, false // WithContext(nil) shares the original statement.
	}
	q := db.WithContext(ctx)
	p, ok := db.Plugins[discoveryPlugin].(*sqliteDiscovery)
	if !ok || db.Statement.ConnPool != p.writer {
		return q, false
	}
	// WithContext clones both Config and Statement; keep the caller untouched.
	q.Config.ConnPool = p.reader
	q.Statement.ConnPool = p.reader
	return q, true
}
