package timesync

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"uvplatform.com/uvp-gb28181/app/global/app"
)

// DefaultSyncInterval 是后台向校时服务器取时的周期。
// 太短会在内网环境里制造无谓的 DNS/UDP 流量，太长又会让本机时钟漂移累积 ——
// 普通晶振一天漂 1~2 秒，10 分钟一次足以把误差压在毫秒级。
const DefaultSyncInterval = 10 * time.Minute

// DefaultTimeout 是单台服务器的等待上限（域名解析 + UDP 往返）。
const DefaultTimeout = 2 * time.Second

const (
	// maxRoundBudget 是一轮取时的耗时上限（主备回退 + 逐包重试全算在内）。
	// 现场填 4 台服务器时理论值约 50 秒，这里截到 45 秒 —— 再长不如直接报失败，
	// 让运维去看网络，而不是盯着一个转圈的界面。
	maxRoundBudget = 45 * time.Second
	// syncingStallGrace 是「同步标志位明显卡住」的宽限：正常一轮最长 maxRoundBudget，
	// 超过它再加宽限就说明这一轮出了意外，状态里按「没在同步」显示。
	syncingStallGrace = 30 * time.Second
)

// RoundBudget 返回一轮取时的最大耗时预算，供调用方给异步任务设超时。
//
// 算法是「一台服务器的 3 次尝试（拨号 + 应答各算一次超时）」，再乘服务器台数；
// 调用方（HTTP 保存接口）不该自己拍一个固定值 —— 拍小了会在第一台超时时就把
// 整轮掐掉，用户只看到一个 context deadline exceeded，看不出是服务器不通。
func RoundBudget(serverCount int) time.Duration {
	if serverCount <= 0 {
		return 0
	}
	perAttempt := 2*DefaultTimeout + sntpRetryDelay
	budget := time.Duration(serverCount) * sntpAttempts * perAttempt
	if budget > maxRoundBudget {
		return maxRoundBudget
	}
	return budget
}

// Status 是「设备校时」运行时状态，直接作为服务配置接口的响应字段给前端。
//
// PlatformTime 是本机系统时间，EffectiveTime 是「如果现在给设备下发时间，实际会
// 发出去的那个时间」。两者之差就是 OffsetMs —— 现场排查「设备时间还是不对」时，
// 先看这两个值是否一致，就能分清是校时源没生效还是设备没接受。
type Status struct {
	Server        string    `json:"server"`
	Synced        bool      `json:"synced"`
	Syncing       bool      `json:"syncing"`
	LastOK        bool      `json:"lastOk"`
	LastSyncAt    time.Time `json:"lastSyncAt,omitempty"`
	OffsetMs      int64     `json:"offsetMs"`
	RTTMs         int64     `json:"rttMs"`
	LastError     string    `json:"lastError,omitempty"`
	PlatformTime  time.Time `json:"platformTime"`
	EffectiveTime time.Time `json:"effectiveTime"`
}

// Manager 保存「本机时间与校时服务器的偏差」，供 SIP Date 头取用。
//
// ⛔ 它不写操作系统时钟。偏差只在内存里，进程重启后归零（回到本机时间），
// 直到下一轮同步成功 —— 这是刻意的：一个坏掉的 NTP 源不应该在重启后继续
// 把错误时间下发给设备。
type Manager struct {
	timeout time.Duration
	now     func() time.Time

	offsetNS atomic.Int64
	synced   atomic.Bool
	syncing  atomic.Bool
	// syncingSince 是这一轮开始取时的时刻（UnixNano，0 表示没在同步）。
	// 只为了给 Status 判断「标志位是不是卡住了」，不参与运算。
	syncingSince atomic.Int64

	mu     sync.RWMutex
	status Status
}

func NewManager() *Manager {
	return &Manager{timeout: DefaultTimeout, now: time.Now}
}

var defaultManager = NewManager()

// Default 返回进程级共享的校时管理器。
func Default() *Manager {
	return defaultManager
}

// Now 返回「应当下发给设备的时间」。
// 没有同步成功过时原样返回本机时间，与历史行为一致。
func (m *Manager) Now() time.Time {
	current := m.now()
	if !m.synced.Load() {
		return current
	}
	return current.Add(time.Duration(m.offsetNS.Load()))
}

// Status 返回一份快照，时间字段按调用时刻现算。
func (m *Manager) Status() Status {
	m.mu.RLock()
	status := m.status
	m.mu.RUnlock()
	status.Syncing = m.syncing.Load()
	if status.Syncing {
		if since := m.syncingSince.Load(); since > 0 &&
			m.now().Sub(time.Unix(0, since)) > maxRoundBudget+syncingStallGrace {
			// 标志位卡住（这一轮里跑丢了 defer）时别再让界面永远转圈：
			// 按「没在同步」显示，最近一次失败原因会接着说清到底发生了什么。
			status.Syncing = false
		}
	}
	status.Synced = m.synced.Load()
	status.PlatformTime = m.now()
	status.EffectiveTime = m.Now()
	if status.Synced {
		status.OffsetMs = time.Duration(m.offsetNS.Load()).Milliseconds()
	}
	return status
}

// SyncNow 立即向 servers 取时一次。并发调用时后到的那个直接拿到 ErrBusy。
func (m *Manager) SyncNow(ctx context.Context, servers []string) (Sample, error) {
	if !m.syncing.CompareAndSwap(false, true) {
		return Sample{}, ErrBusy
	}
	m.syncingSince.Store(m.now().UnixNano())
	defer func() {
		m.syncingSince.Store(0)
		m.syncing.Store(false)
	}()

	// 自己兜住整轮的耗时：调用方给的 ctx 可能没有截止时间（后台定时器就是），
	// 也可能拍得比实际需要短（保存接口）。有更早的截止时间时 WithTimeout 会保留它。
	ctx, cancel := context.WithTimeout(ctx, RoundBudget(len(servers)))
	defer cancel()

	sample, err := Query(ctx, servers, m.timeout)
	m.record(sample, err)
	return sample, err
}

// EnsureSync 与 SyncNow 相同，但「已经在同步」不算错误 —— 后台定时器和用户
// 点「立即校时」经常撞在一起，这种碰撞不该让用户看到一个失败提示。
func (m *Manager) EnsureSync(ctx context.Context, servers []string) {
	if _, err := m.SyncNow(ctx, servers); err != nil && err != ErrBusy {
		m.log().Warn("设备校时同步失败",
			zap.String("event", "gb28181.timesync.sync_failed"),
			zap.Strings("servers", servers),
			zap.Error(err))
	}
}

func (m *Manager) record(sample Sample, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	if err != nil {
		// 失败不清空已有偏差：一次网络抖动不该让下发时间突然跳回错误的本机时间。
		m.status.LastOK = false
		m.status.LastError = err.Error()
		m.status.LastSyncAt = now
		return
	}
	m.offsetNS.Store(int64(sample.Offset))
	m.synced.Store(true)
	m.status.Server = sample.Server
	m.status.LastOK = true
	m.status.LastError = ""
	m.status.LastSyncAt = now
	m.status.OffsetMs = sample.Offset.Milliseconds()
	m.status.RTTMs = sample.RTT.Milliseconds()
}

// Run 按 interval 周期取时，直到 ctx 结束。
//
// provider 每次都会现读配置：开关和服务器地址都是保存即生效的，
// 这里不能缓存成启动时的快照。
func (m *Manager) Run(ctx context.Context, interval time.Duration, provider func() (bool, []string)) {
	if interval <= 0 {
		interval = DefaultSyncInterval
	}
	if provider == nil {
		return
	}
	// 启动后先等几秒：别和 SIP 服务、ZLM 注册抢着初始化。
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			enabled, servers := provider()
			if enabled && len(servers) > 0 {
				m.EnsureSync(ctx, servers)
			}
			timer.Reset(interval)
		}
	}
}

func (m *Manager) log() *zap.Logger {
	logger := app.Log(context.Background())
	if logger == nil {
		return zap.NewNop()
	}
	return logger.Named("gb28181.timesync")
}
