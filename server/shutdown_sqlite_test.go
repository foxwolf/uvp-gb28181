package main

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"uvplatform.com/uvp-gb28181/app/global/app"
	"uvplatform.com/uvp-gb28181/app/openapi/processauthority"
	"uvplatform.com/uvp-gb28181/internal/authoritytest"
)

// Run with -args -- -upgrade-readiness so bootstrap does not open the configured database.
func TestSQLiteCloseOnlyAfterSuccessfulDrain(t *testing.T) {
	previous := app.GormDbSqlite
	defer func() { app.GormDbSqlite = previous }()
	app.GormDbSqlite = nil
	require.NoError(t, finishRootShutdown(nil, nil, nil))
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	app.GormDbSqlite = db
	raw, err := db.DB()
	require.NoError(t, err)
	defer raw.Close()
	lock, err := processauthority.AcquireLocalLock(authoritytest.StateDirectory(t))
	require.NoError(t, err)
	defer lock.Close()
	require.ErrorIs(t, finishRootShutdown(context.DeadlineExceeded, nil, lock), context.DeadlineExceeded)
	require.NoError(t, lock.Check())
	require.NoError(t, raw.Ping())
	require.NoError(t, finishRootShutdown(nil, nil, lock))
	require.Error(t, raw.Ping())
	require.Error(t, lock.Check())
	require.NoError(t, finishRootShutdown(nil, nil, lock))
}
