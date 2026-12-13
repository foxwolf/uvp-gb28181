package timesync

import (
	"context"
	"encoding/binary"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// fakeNTPServer 在本机回一个 stratum=2 的应答，服务器时间 = 本机时间 + shift。
// 用它把「协议编解码 + 偏移计算」钉住，避免测试依赖公网。
func fakeNTPServer(t *testing.T, shift time.Duration) (addr string, stop func()) {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)
	done := make(chan struct{})
	go func() {
		defer close(done)
		buffer := make([]byte, 256)
		for {
			n, peer, err := conn.ReadFrom(buffer)
			if err != nil {
				return
			}
			if n < sntpPacketSize {
				continue
			}
			response := make([]byte, sntpPacketSize)
			response[0] = 0x24 // LI=0 VN=4 Mode=4（服务器）
			response[1] = 2    // stratum 2
			serverTime := time.Now().Add(shift)
			binary.BigEndian.PutUint32(response[24:], binary.BigEndian.Uint32(buffer[40:44]))
			binary.BigEndian.PutUint64(response[32:], encodeNTPTime(serverTime))
			binary.BigEndian.PutUint64(response[40:], encodeNTPTime(serverTime))
			_, _ = conn.WriteTo(response, peer)
		}
	}()
	return conn.LocalAddr().String(), func() {
		_ = conn.Close()
		<-done
	}
}

func TestQueryOnceReturnsServerOffset(t *testing.T) {
	shift := 1500 * time.Millisecond
	addr, stop := fakeNTPServer(t, shift)
	defer stop()

	sample, err := QueryOnce(context.Background(), addr, time.Second)
	require.NoError(t, err)
	// 允许 50ms 误差：本机回环抖动远小于此，但别把断言写成「恰好相等」。
	require.InDelta(t, shift.Milliseconds(), sample.Offset.Milliseconds(), 50)
	require.Equal(t, addr, sample.Server)
	require.False(t, sample.At.IsZero())
}

func TestQueryOnceRejectsKissOfDeath(t *testing.T) {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)
	defer conn.Close()
	go func() {
		buffer := make([]byte, 256)
		if _, peer, readErr := conn.ReadFrom(buffer); readErr == nil {
			response := make([]byte, sntpPacketSize)
			response[0] = 0x24
			response[1] = 0 // stratum=0 表示拒绝服务
			_, _ = conn.WriteTo(response, peer)
		}
	}()

	_, err = QueryOnce(context.Background(), conn.LocalAddr().String(), time.Second)
	require.Error(t, err)
	require.Contains(t, err.Error(), "拒绝服务")
}

func TestQueryOnceTimesOut(t *testing.T) {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := conn.LocalAddr().String()
	_ = conn.Close() // 端口关掉，发出去没人应答

	_, err = QueryOnce(context.Background(), addr, 200*time.Millisecond)
	require.Error(t, err)
}

// ⛔ 回归：调用方给了几十秒预算时，单次尝试仍必须按 timeout 放弃。
// 照搬 ctx 截止时间会让一次尝试就等满整轮预算，界面上「校时中…」长时间转圈，
// 而后台其实早就该重发下一包了。
func TestQueryOnceCapsAttemptByTimeoutNotByContextDeadline(t *testing.T) {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)
	defer conn.Close() // 端口占着但没人回包：读会一直等到 deadline

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	start := time.Now()
	_, err = QueryOnce(ctx, conn.LocalAddr().String(), 150*time.Millisecond)
	elapsed := time.Since(start)

	require.Error(t, err)
	require.Less(t, elapsed, 2*time.Second, "单次尝试应按 timeout 超时，不该等满 ctx 预算")
}

// fakeFlakyNTPServer 与 fakeNTPServer 相同，但前 dropFirst 个请求故意不回包，
// 用来钉住「UDP 丢包不能直接判失败」—— 实测国内授时源单发丢包接近一半。
func fakeFlakyNTPServer(t *testing.T, shift time.Duration, dropFirst int) (addr string, stop func()) {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)
	done := make(chan struct{})
	go func() {
		defer close(done)
		buffer := make([]byte, 256)
		received := 0
		for {
			n, peer, readErr := conn.ReadFrom(buffer)
			if readErr != nil {
				return
			}
			if n < sntpPacketSize {
				continue
			}
			received++
			if received <= dropFirst {
				continue
			}
			response := make([]byte, sntpPacketSize)
			response[0] = 0x24
			response[1] = 2
			serverTime := time.Now().Add(shift)
			binary.BigEndian.PutUint32(response[24:], binary.BigEndian.Uint32(buffer[40:44]))
			binary.BigEndian.PutUint64(response[32:], encodeNTPTime(serverTime))
			binary.BigEndian.PutUint64(response[40:], encodeNTPTime(serverTime))
			_, _ = conn.WriteTo(response, peer)
		}
	}()
	return conn.LocalAddr().String(), func() {
		_ = conn.Close()
		<-done
	}
}

func TestQueryRetriesDroppedPackets(t *testing.T) {
	addr, stop := fakeFlakyNTPServer(t, 0, 2)
	defer stop()

	sample, err := Query(context.Background(), []string{addr}, 300*time.Millisecond)
	require.NoError(t, err, "前两个包丢掉后应当靠重试拿到时间")
	require.Equal(t, addr, sample.Server)
}

// 拒绝服务是确定性结果，重试只会拖慢失败反馈 —— 只该问一次。
func TestQueryDoesNotRetryRefusal(t *testing.T) {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)
	defer conn.Close()

	requests := make(chan int, 8)
	go func() {
		buffer := make([]byte, 256)
		count := 0
		for {
			_, peer, readErr := conn.ReadFrom(buffer)
			if readErr != nil {
				return
			}
			count++
			requests <- count
			response := make([]byte, sntpPacketSize)
			response[0] = 0x24
			response[1] = 0 // stratum=0，拒绝服务
			_, _ = conn.WriteTo(response, peer)
		}
	}()

	_, err = Query(context.Background(), []string{conn.LocalAddr().String()}, 300*time.Millisecond)
	require.Error(t, err)
	require.Contains(t, err.Error(), "拒绝服务")

	// 读掉第一次请求计数，再等一小会儿确认没有第二次。
	require.Equal(t, 1, <-requests)
	select {
	case count := <-requests:
		t.Fatalf("拒绝服务不该重试，但收到了第 %d 次请求", count)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestQueryFallsBackToNextServer(t *testing.T) {
	addr, stop := fakeNTPServer(t, 0)
	defer stop()

	sample, err := Query(context.Background(), []string{"127.0.0.1:1", addr}, 300*time.Millisecond)
	require.NoError(t, err)
	require.Equal(t, addr, sample.Server)
}

func TestQueryRequiresServers(t *testing.T) {
	_, err := Query(context.Background(), []string{"  ", ""}, time.Second)
	require.ErrorIs(t, err, ErrNoServer)
}

func TestNormalizeNTPServerAddsDefaultPort(t *testing.T) {
	cases := map[string]string{
		"ntp.ntsc.ac.cn":    "ntp.ntsc.ac.cn:123",
		"10.0.0.5":          "10.0.0.5:123",
		"10.0.0.5:1123":     "10.0.0.5:1123",
		"[::1]":             "[::1]:123",
		"[::1]:123":         "[::1]:123",
		"  ntp.aliyun.com ": "ntp.aliyun.com:123",
	}
	for input, want := range cases {
		got, err := normalizeNTPServer(input)
		require.NoError(t, err, input)
		require.Equal(t, want, got, input)
	}

	_, err := normalizeNTPServer("::1")
	require.Error(t, err)
	require.True(t, strings.Contains(err.Error(), "IPv6"))
}

func TestNTPTimeRoundTrip(t *testing.T) {
	original := time.Date(2026, 12, 13, 11, 20, 31, 456789000, time.UTC)
	decoded := decodeNTPTime(encodeNTPTime(original))
	// 小数部分精度是 2^-32 秒（约 233 皮秒），纳秒级往返应当无差别。
	require.WithinDuration(t, original, decoded, time.Nanosecond)
}
