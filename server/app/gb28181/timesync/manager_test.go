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
	manager.syncingSince.Store(time.Now().UnixNano())
	_, err := manager.SyncNow(context.Background(), []string{"127.0.0.1:123"})
	require.ErrorIs(t, err, ErrBusy)
}

// 一轮取时的预算要随服务器台数增长，但有上限：现场填 4 台主备时不能无限等下去。
func TestRoundBudgetScalesWithServers(t *testing.T) {
	require.Equal(t, time.Duration(0), RoundBudget(0))
	one := RoundBudget(1)
	require.Greater(t, one, 3*DefaultTimeout)
	require.Less(t, one, 15*time.Second)
	require.Greater(t, RoundBudget(2), one)
	require.Equal(t, maxRoundBudget, RoundBudget(64))
}

// ⛔ 回归：标志位万一卡住（这一轮里跑丢了 defer），状态里不能再报「同步中」，
// 否则界面上那个「校时中…」会一直转圈，用户永远等不到结论。
func TestStatusDoesNotReportStuckSyncing(t *testing.T) {
	manager := NewManager()
	manager.syncing.Store(true)
	manager.syncingSince.Store(
		time.Now().Add(-(maxRoundBudget + syncingStallGrace + time.Minute)).UnixNano(),
	)
	require.False(t, manager.Status().Syncing, "卡住的同步标志位必须按「没在同步」显示")

	manager.syncingSince.Store(time.Now().UnixNano())
	require.True(t, manager.Status().Syncing, "正常进行中的一轮仍要显示同步中")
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
