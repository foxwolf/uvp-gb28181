package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDeviceTimeSyncNTPServersFallsBackToNationalTimeCenter(t *testing.T) {
	require.Equal(t, []string{DefaultDeviceTimeSyncNTPServer}, DeviceTimeSyncNTPServersFrom(nil),
		"没有配置源时必须给出默认值，不能让校时静默失效")
	require.Equal(t, "ntp.ntsc.ac.cn", DefaultDeviceTimeSyncNTPServer, "国家授时中心的公开 NTP 域名")

	source := &playAuthMutableSource{values: map[string]interface{}{}}
	require.Equal(t, []string{DefaultDeviceTimeSyncNTPServer}, DeviceTimeSyncNTPServersFrom(source))

	// 只填了分隔符也要回退默认值，而不是返回空列表。
	source.Set(DeviceTimeSyncNTPServerConfigKey, " , ，")
	require.Equal(t, []string{DefaultDeviceTimeSyncNTPServer}, DeviceTimeSyncNTPServersFrom(source))
}

func TestDeviceTimeSyncNTPServersSplitsMixedSeparators(t *testing.T) {
	source := &playAuthMutableSource{values: map[string]interface{}{}}
	source.Set(DeviceTimeSyncNTPServerConfigKey, "ntp.ntsc.ac.cn，10.0.0.5 ; ntp.aliyun.com")
	require.Equal(t,
		[]string{"ntp.ntsc.ac.cn", "10.0.0.5", "ntp.aliyun.com"},
		DeviceTimeSyncNTPServersFrom(source))
}

func TestDeviceTimeSyncNTPServersTruncatesToLimit(t *testing.T) {
	source := &playAuthMutableSource{values: map[string]interface{}{}}
	source.Set(DeviceTimeSyncNTPServerConfigKey, "a.example,b.example,c.example,d.example,e.example,f.example")
	servers := DeviceTimeSyncNTPServersFrom(source)
	require.Len(t, servers, MaxDeviceTimeSyncNTPServers, "读取侧必须截断，避免历史脏数据拖慢每一轮同步")
}

func TestValidateDeviceTimeSyncNTPServersAcceptsCommonForms(t *testing.T) {
	for _, raw := range []string{
		"",
		"ntp.ntsc.ac.cn",
		"10.0.0.5:123",
		"ntp.ntsc.ac.cn,10.0.0.5",
		"[::1]:123",
	} {
		require.NoError(t, ValidateDeviceTimeSyncNTPServers(raw), raw)
	}
}

func TestValidateDeviceTimeSyncNTPServersRejectsBadInput(t *testing.T) {
	cases := map[string]string{
		"http://ntp.example.com": "包含非法字符",
		"10.0.0.5:0":             "端口必须是 1-65535",
		"10.0.0.5:70000":         "端口必须是 1-65535",
		"::1":                    "IPv6 请写成 [地址]:端口",
	}
	for raw, want := range cases {
		err := ValidateDeviceTimeSyncNTPServers(raw)
		require.Error(t, err, raw)
		require.Contains(t, err.Error(), want, raw)
	}

	require.Error(t, ValidateDeviceTimeSyncNTPServers("a.example,a.example"), "重复地址应被拒绝")
	require.Error(t, ValidateDeviceTimeSyncNTPServers("a.example,b.example,c.example,d.example,e.example"),
		"超过上限应被拒绝")
}
