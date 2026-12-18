package catalogprogress

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAutomaticQueryExpiresWithoutAnotherPacket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tracker := NewTracker(time.Minute, time.Minute)
		tracker.BeginQuery("dev", 1, "")
		time.Sleep(30 * time.Second)
		tracker.BeginQuery("dev", 2, "")
		tracker.RecordNotification("dev", "new", true)
		time.Sleep(31 * time.Second)
		synctest.Wait()
		_, accepted := tracker.AcceptQuery("dev", 2)
		require.True(t, accepted)
		time.Sleep(30 * time.Second)
		synctest.Wait()
		tracker.mu.Lock()
		defer tracker.mu.Unlock()
		require.False(t, tracker.queries["dev"].pending)
		require.Empty(t, tracker.queries["dev"].notifications)
	})
}

func TestQueryProgressIsBoundToItsOperation(t *testing.T) {
	tracker := NewTracker(time.Minute, time.Minute)
	tracker.BeginQuery("dev", 1, "")
	id := tracker.Start("dev").Snapshot.OperationID
	// A manual trigger may still be waiting on LockDevice behind an automatic response.
	tracker.Observe("dev", 1, 1, 1, true)
	tracker.CompleteQuery("dev", 1)
	progress, _ := tracker.Get(id)
	require.Equal(t, StatusWaiting, progress.Status)
	tracker.BeginQuery("dev", 2, id)
	tracker.Observe("dev", 2, 2, 5, false)
	tracker.BeginQuery("dev", 3, id)
	tracker.Observe("dev", 2, 5, 5, true)
	tracker.Observe("dev", 3, 1, 4, false)
	progress, _ = tracker.Get(id)
	require.Equal(t, 1, progress.ReceivedCount)
	require.Equal(t, 4, *progress.TotalCount)
	tracker.Fail(id, context.Canceled)
	tracker.BeginQuery("dev", 4, "")
	tracker.BeginQuery("dev", 2, id) // delayed registration of a canceled operation
	_, accepted := tracker.AcceptQuery("dev", 4)
	require.True(t, accepted)
}

func TestObserveCannotReviveExpiredQuery(t *testing.T) {
	tracker := NewTracker(time.Minute, time.Minute)
	id := tracker.Start("dev").Snapshot.OperationID
	tracker.BeginQuery("dev", 1, id)
	_, accepted := tracker.AcceptQuery("dev", 1)
	require.True(t, accepted)
	// Expiration can occur between accepting a chunk and finishing its merge.
	tracker.queries["dev"].expiresAt = time.Now().Add(-time.Second)
	tracker.Observe("dev", 1, 1, 1, true)
	_, accepted = tracker.AcceptQuery("dev", 1)
	require.False(t, accepted)
	progress, _ := tracker.Get(id)
	require.Equal(t, StatusTimeout, progress.Status)
}

func TestBeginQueryKeepsRegistrationSignature(t *testing.T) {
	require.IsType(t, (func(string, int, string))(nil), Default.BeginQuery)
}

func TestTerminalQueryReleasesAggregationAndNotificationsOnce(t *testing.T) {
	for _, outcome := range []string{"cancel", "send failure", "persist failure", "timeout", "expiry before timer"} {
		t.Run(outcome, func(t *testing.T) {
			tracker := NewTracker(time.Minute, time.Minute)
			id := tracker.Start("dev").Snapshot.OperationID
			tracker.BeginQuery("dev", 1, id)
			releases := 0
			tracker.AttachAggregation("dev", 1, func() { releases++ })
			tracker.RecordNotification("dev", "a", true)
			tracker.RecordStatusNotification("dev", "b", ChannelStatusNotification{Online: true})
			want := StatusFailed
			switch outcome {
			case "cancel":
				tracker.Fail(id, context.Canceled)
			case "send failure":
				tracker.FailQuery("dev", 1, context.Canceled)
			case "persist failure":
				tracker.Observe("dev", 1, 2, 2, true)
				require.Len(t, tracker.Notifications("dev", 1), 1)
				require.Len(t, tracker.StatusNotifications("dev", 1), 1)
				tracker.FailQuery("dev", 1, context.Canceled)
			case "timeout":
				want = StatusTimeout
				tracker.timeoutOperation(id)
			case "expiry before timer":
				want = StatusTimeout
				tracker.mu.Lock()
				tracker.queries["dev"].expiresAt = time.Now().Add(-time.Second)
				tracker.mu.Unlock()
				require.Empty(t, tracker.Notifications("dev", 1))
			}
			tracker.RecordNotification("dev", "late", false)
			tracker.RecordStatusNotification("dev", "late", ChannelStatusNotification{})
			tracker.CompleteQuery("dev", 1)
			tracker.FailQuery("dev", 1, context.DeadlineExceeded)
			progress, _ := tracker.Get(id)
			require.Equal(t, want, progress.Status)
			require.Equal(t, 1, releases)
			require.Nil(t, tracker.queries["dev"].notifications)
			require.Nil(t, tracker.queries["dev"].statuses)
			next := tracker.Start("dev").Snapshot.OperationID
			tracker.Finish("dev", 1, nil)
			progress, _ = tracker.Get(next)
			require.Equal(t, StatusWaiting, progress.Status)
			tracker.Fail(next, context.Canceled)
		})
	}
}
