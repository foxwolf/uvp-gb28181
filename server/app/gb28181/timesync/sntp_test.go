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
