package sip

import (
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 回归：录像计划的 DeviceConfig XML 很容易超过以太网单帧（旧实现按 UDPMTUSize-200=1300 拒发，
// 表现为平台点了下发但报文根本没出门）。超过 MTU 的 UDP 报文应放行，交给 IP 分片。
func TestUDPWriteMsgAllowsPacketLargerThanEthernetMTU(t *testing.T) {
	server, err := net.ListenPacket("udp4", "127.0.0.1:0")
	require.NoError(t, err)
	defer server.Close()
	clientSocket, err := net.ListenPacket("udp4", "127.0.0.1:0")
	require.NoError(t, err)
	defer clientSocket.Close()

	conn := &UDPConnection{PacketConn: clientSocket, PacketAddr: clientSocket.LocalAddr().String()}
	req := NewRequest(MESSAGE, Uri{Scheme: "sip", Host: "127.0.0.1", Port: 5060})
	req.AppendHeader(NewHeader("Content-Type", "Application/MANSCDP+xml"))
	body := []byte("<Control><CmdType>DeviceConfig</CmdType><VideoRecordPlan>" +
		strings.Repeat("<TimeSegment><StartHour>0</StartHour><StopHour>23</StopHour></TimeSegment>", 40) +
		"</VideoRecordPlan></Control>")
	req.SetBody(body)
	req.SetDestination(server.LocalAddr().String())
	require.Greater(t, len(req.String()), UDPMTUSize, "test message must exceed the old 1300-byte cutoff")

	require.NoError(t, conn.WriteMsg(req))

	buf := make([]byte, 65535)
	require.NoError(t, server.SetReadDeadline(time.Now().Add(2*time.Second)))
	n, _, err := server.ReadFrom(buf)
	require.NoError(t, err)
	require.Equal(t, len(req.String()), n)
}
