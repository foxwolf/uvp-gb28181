package trace

import (
	"net"
	"strings"
	"testing"
	"time"

	"github.com/emiago/sipgo/sip"
	"github.com/stretchr/testify/require"
)

func TestFrameAssemblerUDPDatagramIsOneExactFrame(t *testing.T) {
	assembler := NewFrameAssembler(1024)
	props := testReadProps("UDP", 5060, 15060)
	raw := sipMessage("MESSAGE", "udp-1", []byte("hello"))

	frames := assembler.Push(props, raw)
	require.Len(t, frames, 1)
	require.Equal(t, raw, frames[0].Data)
	require.False(t, frames[0].Malformed)
}

func TestFrameAssemblerTCPHandlesPartialAndStickyFrames(t *testing.T) {
	assembler := NewFrameAssembler(4096)
	props := testReadProps("TCP", 5060, 15060)
	first := sipMessage("MESSAGE", "tcp-1", []byte("first-body"))
	second := sipMessage("BYE", "tcp-2", nil)
	cut := len(first) - 4

	require.Empty(t, assembler.Push(props, first[:cut]))
	frames := assembler.Push(props, append(append([]byte(nil), first[cut:]...), second...))
	require.Len(t, frames, 2)
	require.Equal(t, first, frames[0].Data)
	require.Equal(t, second, frames[1].Data)
}

func TestFrameAssemblerTCPKeepsConnectionsIsolated(t *testing.T) {
	assembler := NewFrameAssembler(4096)
	left := testReadProps("TCP", 5060, 15061)
	right := testReadProps("TCP", 5060, 15062)
	leftRaw := sipMessage("INVITE", "left", []byte("left"))
	rightRaw := sipMessage("SUBSCRIBE", "right", []byte("right"))

	require.Empty(t, assembler.Push(left, leftRaw[:len(leftRaw)/2]))
	require.Empty(t, assembler.Push(right, rightRaw[:len(rightRaw)/2]))
	require.Equal(t, leftRaw, assembler.Push(left, leftRaw[len(leftRaw)/2:])[0].Data)
	require.Equal(t, rightRaw, assembler.Push(right, rightRaw[len(rightRaw)/2:])[0].Data)
}

func TestFrameAssemblerMalformedLengthResynchronizes(t *testing.T) {
	assembler := NewFrameAssembler(4096)
	props := testReadProps("TCP", 5060, 15060)
	malformed := []byte("MESSAGE sip:test SIP/2.0\r\nCall-ID: bad\r\nContent-Length: nope\r\n\r\n")
	valid := sipMessage("REGISTER", "after-bad", nil)

	frames := assembler.Push(props, append(append([]byte(nil), malformed...), valid...))
	require.Len(t, frames, 2)
	require.True(t, frames[0].Malformed)
	require.Equal(t, malformed, frames[0].Data)
	require.Equal(t, valid, frames[1].Data)
}

func TestFrameAssemblerBufferLimitDoesNotBlockLaterMessage(t *testing.T) {
	assembler := NewFrameAssembler(128)
	props := testReadProps("TCP", 5060, 15060)
	oversized := []byte("MESSAGE sip:test SIP/2.0\r\nCall-ID: huge\r\nContent-Length: 9999\r\n\r\n")
	valid := sipMessage("BYE", "after-huge", nil)

	// A stream cannot resynchronize until it has consumed the declared body.
	body := strings.Repeat("x", 9999)
	frames := assembler.Push(props, append(append(oversized, body...), valid...))
	require.Len(t, frames, 2)
	require.True(t, frames[0].Malformed)
	require.Equal(t, valid, frames[1].Data)
}

func TestFrameAssemblerForgetDropsPartialConnection(t *testing.T) {
	assembler := NewFrameAssembler(4096)
	props := testReadProps("TCP", 5060, 15060)
	raw := sipMessage("MESSAGE", "forgotten", []byte("body"))
	require.Empty(t, assembler.Push(props, raw[:len(raw)/2]))
	assembler.Forget(props)
	frames := assembler.Push(props, raw[len(raw)/2:])
	require.Len(t, frames, 1)
	require.True(t, frames[0].Malformed)
}

func TestFrameAssemblerSweepsIdlePartialConnection(t *testing.T) {
	assembler := NewFrameAssembler(4096)
	assembler.idleTTL = time.Second
	props := testReadProps("TCP", 5060, 15060)
	raw := sipMessage("MESSAGE", "idle", []byte("body"))
	require.Empty(t, assembler.Push(props, raw[:len(raw)/2]))
	require.Equal(t, 1, assembler.StreamCount())
	require.Equal(t, 1, assembler.SweepIdle(time.Now().Add(2*time.Second)))
	require.Equal(t, 0, assembler.StreamCount())
}

func testReadProps(transport string, localPort, remotePort int) sip.TransportReadProps {
	return sip.TransportReadProps{
		Transport:  transport,
		LocalAddr:  &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: localPort},
		RemoteAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: remotePort},
	}
}

func sipMessage(method, callID string, body []byte) []byte {
	return []byte(method + " sip:34020000002000000001@3402000000 SIP/2.0\r\n" +
		"Call-ID: " + callID + "\r\n" +
		"CSeq: 1 " + method + "\r\n" +
		"Content-Length: " + intString(len(body)) + "\r\n\r\n" + string(body))
}

func intString(n int) string {
	const digits = "0123456789"
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = digits[n%10]
		n /= 10
	}
	return string(buf[i:])
}

func TestFrameAssemblerSkipsOnlyDeclaredOversizeBody(t *testing.T) {
	a := NewFrameAssembler(256)
	props := testReadProps("TCP", 5060, 15060)
	body := append(sipMessage("MESSAGE", "body-text", nil), []byte(strings.Repeat("x", 600))...)
	large := sipMessage("MESSAGE", "large", body)
	next := sipMessage("MESSAGE", "next", nil)
	head := large[:len(large)-len(body)]
	got := a.Push(props, head)
	require.Len(t, got, 1)
	require.True(t, got[0].Malformed)
	require.Empty(t, a.Push(props, body[:300]))
	got = a.Push(props, append(body[300:], next...))
	require.Len(t, got, 1)
	require.Equal(t, next, got[0].Data)
	require.Zero(t, a.StreamCount())
}

func TestLargeCatalogTraceMetadata(t *testing.T) {
	body := "<Response><CmdType>Catalog</CmdType><SN>1</SN><DeviceID>34020000002000000001</DeviceID>" + strings.Repeat(" ", 77000) + "</Response>"
	meta := extractSIPMetadata(sipMessage("MESSAGE", "large", []byte(body)), DirectionInbound)
	require.Empty(t, meta.ParseError)
	require.Equal(t, BusinessCatalog, meta.BusinessCode)
	require.Equal(t, "large", meta.CallID)
}

func TestFrameAssemblerKeepsHeaderBounded(t *testing.T) {
	a := NewFrameAssembler(DefaultMaxFrameBytes)
	props := testReadProps("TCP", 5060, 15060)
	head := "MESSAGE sip:device SIP/2.0\r\nX-Field: " + strings.Repeat("x", 65536)
	got := a.Push(props, []byte(head))
	require.Len(t, got, 1)
	require.True(t, got[0].Malformed)
}

func TestFrameAssemblerSharesPartialBufferBudget(t *testing.T) {
	a := NewFrameAssembler(DefaultMaxFrameBytes)
	a.maxBuffered = 1024
	first := testReadProps("TCP", 5060, 15060)
	second := testReadProps("TCP", 5060, 15061)
	raw := sipMessage("MESSAGE", "large", []byte(strings.Repeat("x", 1000)))
	require.Empty(t, a.Push(first, raw[:800]))
	got := a.Push(second, raw[:800])
	require.Len(t, got, 1)
	require.Equal(t, FrameBufferFull, got[0].Error)
	require.Equal(t, raw, a.Push(first, raw[800:])[0].Data)
	a.Forget(second)
	require.Zero(t, a.buffered)
	require.Empty(t, a.Push(second, raw[:800]))
	a.SweepIdle(time.Now().Add(3 * time.Minute))
	require.Zero(t, a.buffered)
}

func TestStreamCompleteMessageBoundary(t *testing.T) {
	for _, extra := range []int{0, 1} {
		length := DefaultMaxFrameBytes + extra
		head := "MESSAGE sip:device SIP/2.0\r\nContent-Length: 0000000\r\n\r\n"
		raw := []byte(strings.Replace(head, "0000000", intString(length-len(head)), 1) + strings.Repeat("x", length-len(head)))
		require.Len(t, raw, length)
		a := NewFrameAssembler(DefaultMaxFrameBytes)
		frames := a.Push(testReadProps("TCP", 5060, 15060), raw)
		require.Len(t, frames, 1)
		require.Equal(t, extra == 1, frames[0].Malformed)
		_, err := NewSIPParser().ParseSIP(raw)
		require.Equal(t, extra == 1, err != nil)
	}
}

func TestFrameAssemblerDoesNotRetainLargeFrameBehindShortTail(t *testing.T) {
	a := NewFrameAssembler(DefaultMaxFrameBytes)
	props := testReadProps("TCP", 5060, 15060)
	raw := sipMessage("MESSAGE", "large", []byte(strings.Repeat("x", 77000)))
	frames := a.Push(props, append(raw, "MES"...))
	require.Len(t, frames, 1)
	require.Less(t, a.buffered, 100)
}
