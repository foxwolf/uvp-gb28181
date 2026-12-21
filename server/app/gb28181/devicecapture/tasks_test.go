package devicecapture

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

func TestPersistentTaskProgress(t *testing.T) {
	for _, notifyFirst := range []bool{true, false} {
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
		require.NoError(t, err)
		require.NoError(t, db.AutoMigrate(&Task{}, &gbmodels.GbChannelSnapshot{}, &gbmodels.GbPTZOperation{}))
		root := t.TempDir()
		registry := NewPersistentRegistry(root, db)
		session := registry.Create(CreateRequest{DeviceCode: "34020000002000000001", ChannelCode: "34020000001320000001", ChannelID: "8", SnapNum: 2, Interval: 3})
		task := NewTask(session, 7, 8, 0, 91)
		require.NoError(t, db.Create(&task).Error)
		require.Equal(t, 33*time.Second, task.DeadlineAt.Sub(task.CreatedAt))
		require.NotContains(t, task.TokenDigest, session.UploadToken)
		check := func(state State, n, reported int) {
			var got Task
			require.NoError(t, db.First(&got, "session_id = ?", session.ID).Error)
			require.Equal(t, state, got.State)
			require.Equal(t, n, got.ReceivedCount)
			require.Equal(t, reported, got.NotifiedCount)
			if state == StateCompleted {
				require.NotNil(t, got.CompletedAt)
			}
		}
		notify := func(ids ...string) {
			body := uploadSnapShotFinishedBody(session.ID, session.ChannelCode, ids...)
			require.NoError(t, registry.OnUploadSnapShotFinished(context.Background(), session.DeviceCode, body))
		}
		if notifyFirst {
			notify("a")
			notify("a")
			check(StateCreating, 0, 1)
		}
		registry = NewPersistentRegistry(root, db)
		for _, name := range []string{"one.jpg", "two.jpg"} {
			_, err := registry.Upload(session.UploadToken, name, "image/jpeg", bytes.NewReader([]byte{255, 216, 255, 217}))
			require.NoError(t, err)
			require.NoError(t, db.Create(&gbmodels.GbChannelSnapshot{SessionID: &session.ID, DeviceID: 7, ChannelID: 8, FileName: name, ChannelCode: session.ChannelCode, Source: "device"}).Error)
			for i := 0; i < 2; i++ {
				require.NoError(t, db.Transaction(func(tx *gorm.DB) error { return registry.RecordImage(tx, session.ID) }))
			}
		}
		if !notifyFirst {
			check(StateReceiving, 2, 0)
			notify("a")
		}
		check(StateReceiving, 2, 1)
		registry = NewPersistentRegistry(root, db)
		notify("a", "b")
		check(StateCompleted, 2, 2)
		require.NoError(t, RecordDispatch(db, session.ID, "late-op", ""))
		notify()
		require.NoError(t, RefreshTasks(db, task.DeadlineAt.Add(time.Hour)))
		check(StateCompleted, 2, 2)
	}
}

func TestPersistentTaskExpiry(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Task{}, &gbmodels.GbPTZOperation{}))
	for n, want := range []State{StateTimeout, StatePartial, StatePartial} {
		s := NewRegistry(t.TempDir()).Create(CreateRequest{SnapNum: 2, Interval: 1})
		task := NewTask(s, 1, 2, 3, 0)
		task.ReceivedCount = n
		require.NoError(t, db.Create(&task).Error)
		require.NoError(t, RecordDispatch(db, s.ID, "op", ""))
		require.NoError(t, RefreshTasks(db, task.DeadlineAt.Add(time.Second)))
		var got Task
		require.NoError(t, db.First(&got, "session_id=?", s.ID).Error)
		require.Equal(t, want, got.State)
		require.NotEmpty(t, got.Error)
		require.NotNil(t, got.CompletedAt)
	}
}
