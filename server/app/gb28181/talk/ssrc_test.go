package talk

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// SSRC 必须落在 32 位有符号正整数内且保持 10 位十进制，首位固定 0（实时流）：
// 越界值大华 NVR 会把 y= 截成 2147483647 回显，甚至直接拒绝应答；
// 首位写成 1 会被当成历史回放流，2 以上不符合 GB/T 28181 的 SSRC 编码。
func TestRandomSSRCFitsSignedInt32AndTenDigits(t *testing.T) {
	for i := 0; i < 1000; i++ {
		ssrc, err := randomSSRC()
		require.NoError(t, err)
		require.Len(t, ssrc, 10)
		require.Equal(t, byte('0'), ssrc[0], "实时流 SSRC 首位必须是 0")
		n, err := strconv.ParseUint(ssrc, 10, 32)
		require.NoError(t, err)
		require.Greater(t, n, uint64(0))
		require.LessOrEqual(t, n, uint64(999999999))
	}
}

func TestBroadcastNegotiatedSSRC(t *testing.T) {
	require.Equal(t, "0271963231", broadcastNegotiatedSSRC("0100000001", "0271963231"), "设备 offer 的 y= 合法时必须原样回显")
	require.Equal(t, "0100000001", broadcastNegotiatedSSRC("0100000001", ""), "设备没带 y= 时回退会话 SSRC")
	require.Equal(t, "0100000001", broadcastNegotiatedSSRC("0100000001", "0"), "y=0 视为无效")
	require.Equal(t, "0100000001", broadcastNegotiatedSSRC("0100000001", "12345678901"), "超过 10 位视为无效")
	require.Equal(t, "0100000001", broadcastNegotiatedSSRC("0100000001", "12abc"), "非数字视为无效")
	require.Equal(t, "0100000001", broadcastNegotiatedSSRC("0100000001", "4294967296"), "超过 uint32 视为无效")
}
