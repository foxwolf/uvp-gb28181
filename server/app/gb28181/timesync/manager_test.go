package timesync

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func fixedClock(at time.Time) func() time.Time {
	return func() time.Time { return at }
}

func TestManagerWithoutSyncUsesLocalTime(t *testing.T) {
	base := time.Date(2026, 12, 13, 3, 0, 0, 0, time.UTC)
	manager := NewManager()
	manager.now = fixedClock(base)

	require.Equal(t, base, manager.Now(), "没有同步过时必须原样返回本机时间")
	status := manager.Status()
	require.False(t, status.Synced)
	require.Equal(t, int64(0), status.OffsetMs)
	require.Equal(t, base, status.EffectiveTime)
}

func TestManagerAppliesOffsetAfterSync(t *testing.T) {
	base := time.Date(2026, 12, 13, 3, 0, 0, 0, time.UTC)
	manager := NewManager()
	manager.now = fixedClock(base)
	manager.record(Sample{Server: "ntp.ntsc.ac.cn:123", Offset: 2500 * time.Millisecond, RTT: 20 * time.Millisecond}, nil)

	require.Equal(t, base.Add(2500*time.Millisecond), manager.Now())
	status := manager.Status()
	require.True(t, status.Synced)
	require.True(t, status.LastOK)
	require.Equal(t, int64(2500), status.OffsetMs)
	require.Equal(t, int64(20), status.RTTMs)
	require.Equal(t, "ntp.ntsc.ac.cn:123", status.Server)
}

func TestManagerKeepsOffsetWhenLaterSyncFails(t *testing.T) {
	base := time.Date(2026, 12, 13, 3, 0, 0, 0, time.UTC)
	manager := NewManager()
	manager.now = fixedClock(base)
	manager.record(Sample{Offset: -1200 * time.Millisecond}, nil)
	manager.record(Sample{}, errors.New("dial udp 1.2.3.4:123: i/o timeout"))

	require.Equal(t, base.Add(-1200*time.Millisecond), manager.Now(), "一次失败不该让已校准的偏差丢掉")
	status := manager.Status()
	require.True(t, status.Synced)
	require.False(t, status.LastOK)
	require.Equal(t, "dial udp 1.2.3.4:123: i/o timeout", status.LastError)
}

func TestManagerReportsBusyDuringSync(t *testing.T) {
	manager := NewManager()
	manager.syncing.Store(true)
	_, err := manager.SyncNow(context.Background(), []string{"127.0.0.1:123"})
	require.ErrorIs(t, err, ErrBusy)
}

func TestManagerRunStopsWithContext(t *testing.T) {
	manager := NewManager()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		manager.Run(ctx, time.Hour, func() (bool, []string) { return false, nil })
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run 没有随 ctx 退出")
	}
}
