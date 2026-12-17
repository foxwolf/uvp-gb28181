package talk

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// SSRC 必须落在 32 位有符号正整数内且保持 10 位十进制：
// 越界值大华 NVR 会把 y= 截成 2147483647 回显，甚至直接拒绝应答。
func TestRandomSSRCFitsSignedInt32AndTenDigits(t *testing.T) {
	for i := 0; i < 1000; i++ {
		ssrc, err := randomSSRC()
		require.NoError(t, err)
		require.Len(t, ssrc, 10)
		n, err := strconv.ParseUint(ssrc, 10, 32)
		require.NoError(t, err)
		require.Greater(t, n, uint64(0))
		require.LessOrEqual(t, n, uint64(2147483647))
	}
}
