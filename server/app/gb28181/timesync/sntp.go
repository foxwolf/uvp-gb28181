package timesync

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

// SNTP（RFC 4330）最小客户端。
//
// 为什么不用第三方库：这里只需要「拿一次服务器时间、算偏移」这一件事，
// 48 字节报文的编解码不到百行；引新依赖要过 vendor / 离线构建 / SBOM，
// 成本和收益不成比例。
//
// ⛔ 我们**不修改操作系统时钟**（那需要 root，绿色包和容器里都不成立，
// 而且会连带改掉录像文件时间轴、日志时间）。只维护一个「与 NTP 的偏差」，
// 下发给设备的时间 = 本机时间 + 偏差。见 manager.go。

// ntpEpochOffset 是 NTP 纪元（1900-01-01）到 Unix 纪元（1970-01-01）的秒数。
const ntpEpochOffset = 2208988800

const (
	sntpPacketSize = 48
	// 请求首字节：LI=0（无闰秒警告）、VN=4（版本 4）、Mode=3（客户端）。
	sntpRequestFirstByte = 0x23
	// 响应 Mode 必须是 4（服务器）。
	sntpModeServer = 4
	// stratum 0 是 Kiss-o'-Death（服务器拒绝服务），>15 属于未同步的从属时钟。
	sntpMaxStratum = 15
)

const (
	// 同一台服务器的最多尝试次数。
	//
	// UDP 123 单发丢包很常见：实测国内授时源（ntp.ntsc.ac.cn）在普通宽带出口上
	// 一轮里能丢一半，而 ntp.aliyun.com 几乎不丢。只发一次的客户端会把它表现成
	// 「校时一直失败」的红色提示，其实隔 150ms 再发一次多半就回来了。
	// 另一方面不能无限重试：现场配错地址时必须尽快给出失败反馈。
	sntpAttempts = 3
	// 两次尝试之间的间隔。NTP 应答要么几百毫秒内就回，要么就是真丢了，
	// 多等没有意义，反而拖慢失败反馈。
	sntpRetryDelay = 150 * time.Millisecond
)

var (
	// ErrNoServer 表示没有配置任何可用校时服务器。
	ErrNoServer = errors.New("未配置校时服务器")
	// ErrBusy 表示已有一轮同步在进行，调用方不必重复发起。
	ErrBusy = errors.New("校时正在进行")
)

// Sample 是一次 SNTP 交互的观测结果。
type Sample struct {
	// Server 是真正应答的服务器地址（host:port 形式的原样值）。
	Server string
	// Offset 是「服务器时间 - 本机时间」的偏差，正数表示本机慢了。
	Offset time.Duration
	// RTT 是协议层的往返延迟（已扣掉服务器处理时间）。
	RTT time.Duration
	// At 是本机收到应答的时刻。
	At time.Time
}

// QueryOnce 向单个服务器发一次 SNTP 请求。
// addr 允许是 "host"、"host:port"、"1.2.3.4:123" 或 "[::1]:123"；
// 没有端口时补默认的 123。
func QueryOnce(ctx context.Context, addr string, timeout time.Duration) (Sample, error) {
	target, err := normalizeNTPServer(addr)
	if err != nil {
		return Sample{}, err
	}
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	if ctx == nil {
		ctx = context.Background()
	}
	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "udp", target)
	if err != nil {
		return Sample{}, fmt.Errorf("连接校时服务器 %s 失败: %w", target, err)
	}
	defer conn.Close()
	// ⛔ 不能直接用 ctx 的截止时间：调用方为了容下「多台主备 × 逐包重试」会给几十秒
	// 预算，直接照搬就变成「一次尝试等几十秒」—— 界面上那个「校时中…」会长时间转圈，
	// 而后台其实早就该重发下一包了。取「本次尝试的超时」与 ctx 截止时间中更早的那个。
	deadline := time.Now().Add(timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetDeadline(deadline)

	request := make([]byte, sntpPacketSize)
	request[0] = sntpRequestFirstByte
	t1 := time.Now()
	binary.BigEndian.PutUint64(request[40:], encodeNTPTime(t1))
	if _, err := conn.Write(request); err != nil {
		return Sample{}, fmt.Errorf("向校时服务器 %s 发送请求失败: %w", target, err)
	}

	response := make([]byte, 256)
	n, err := conn.Read(response)
	t4 := time.Now()
	if err != nil {
		return Sample{}, fmt.Errorf("等待校时服务器 %s 应答超时: %w", target, err)
	}
	if n < sntpPacketSize {
		return Sample{}, fmt.Errorf("校时服务器 %s 应答长度不足（%d 字节）", target, n)
	}
	if mode := response[0] & 0x07; mode != sntpModeServer {
		return Sample{}, fmt.Errorf("校时服务器 %s 应答模式异常（%d）", target, mode)
	}
	if response[1] == 0 {
		return Sample{}, fmt.Errorf("校时服务器 %s 拒绝服务（stratum=0）", target)
	}
	if response[1] > sntpMaxStratum {
		return Sample{}, fmt.Errorf("校时服务器 %s 自身尚未同步（stratum=%d）", target, response[1])
	}
	t2 := decodeNTPTime(binary.BigEndian.Uint64(response[32:40]))
	t3 := decodeNTPTime(binary.BigEndian.Uint64(response[40:48]))
	if t3.IsZero() {
		return Sample{}, fmt.Errorf("校时服务器 %s 未返回有效发送时间", target)
	}
	return Sample{
		Server: target,
		Offset: (t2.Sub(t1) + t3.Sub(t4)) / 2,
		RTT:    t4.Sub(t1) - t3.Sub(t2),
		At:     t4,
	}, nil
}

// Query 依次尝试 servers，返回第一个成功的结果。
//
// 顺序尝试（而不是并发择优）是因为现场填写的主备关系就是「主的通就用主的」；
// 并发查询会让「备用服务器其实已过期」这类问题被掩盖。
func Query(ctx context.Context, servers []string, timeout time.Duration) (Sample, error) {
	cleaned := make([]string, 0, len(servers))
	for _, server := range servers {
		if value := strings.TrimSpace(server); value != "" {
			cleaned = append(cleaned, value)
		}
	}
	if len(cleaned) == 0 {
		return Sample{}, ErrNoServer
	}
	failures := make([]string, 0, len(cleaned))
	for _, server := range cleaned {
		sample, err := queryWithRetry(ctx, server, timeout)
		if err == nil {
			return sample, nil
		}
		failures = append(failures, err.Error())
	}
	return Sample{}, errors.New(strings.Join(failures, "；"))
}

// queryWithRetry 在单台服务器上最多尝试 sntpAttempts 次。
//
// 只对「超时」重试：地址格式错、拒绝服务（stratum=0）、应答模式不对都是
// 确定性结果，再问几次也一样，只会拖慢反馈。
func queryWithRetry(ctx context.Context, addr string, timeout time.Duration) (Sample, error) {
	var lastErr error
	for attempt := 1; attempt <= sntpAttempts; attempt++ {
		sample, err := QueryOnce(ctx, addr, timeout)
		if err == nil {
			return sample, nil
		}
		lastErr = err
		if attempt == sntpAttempts || !isTimeoutError(err) || ctx.Err() != nil {
			break
		}
		timer := time.NewTimer(sntpRetryDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return Sample{}, lastErr
		case <-timer.C:
		}
	}
	if lastErr != nil && isTimeoutError(lastErr) {
		// 重试过还超时就把次数写进错误里：现场看到「已重试 3 次」才知道不是偶发。
		return Sample{}, fmt.Errorf("%w（已重试 %d 次）", lastErr, sntpAttempts)
	}
	return Sample{}, lastErr
}

// isTimeoutError 判断这次失败是不是「没等到应答」。
// UDP 里这类失败（读超时、对端静默丢弃）才值得重发，别的都是确定性错误。
func isTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded)
}

// normalizeNTPServer 校验并补全端口。
func normalizeNTPServer(addr string) (string, error) {
	value := strings.TrimSpace(addr)
	if value == "" {
		return "", ErrNoServer
	}
	if host, port, err := net.SplitHostPort(value); err == nil {
		return net.JoinHostPort(host, port), nil
	}
	// 只有主机名/IP、没有端口：IPv6 字面量可能写成 "[::1]" 或裸 "::1"。
	if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
		return net.JoinHostPort(strings.TrimSuffix(strings.TrimPrefix(value, "["), "]"), "123"), nil
	}
	if strings.Contains(value, ":") {
		return "", fmt.Errorf("校时服务器 %q 格式无效（IPv6 请写成 [地址]:端口）", addr)
	}
	return net.JoinHostPort(value, "123"), nil
}

func encodeNTPTime(t time.Time) uint64 {
	t = t.UTC()
	seconds := uint64(t.Unix() + ntpEpochOffset)
	fraction := uint64(t.Nanosecond()) * (1 << 32) / uint64(time.Second)
	return seconds<<32 | fraction
}

func decodeNTPTime(value uint64) time.Time {
	if value == 0 {
		return time.Time{}
	}
	seconds := int64(value>>32) - ntpEpochOffset
	fraction := int64(value & 0xFFFFFFFF)
	nanos := fraction * int64(time.Second) >> 32
	return time.Unix(seconds, nanos).UTC()
}
