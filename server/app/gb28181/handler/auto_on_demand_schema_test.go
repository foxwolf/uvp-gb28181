package handler

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"uvplatform.com/uvp-gb28181/app/gb28181/playurl"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/node"
)

// 这里是「按需点播白名单」与「平台对外下发地址」之间唯一的对齐断言。
//
// ⛔ 判据不是"协议是否常见"，而是**平台会不会把它发给外部系统**：
// 只要 playurl.Build 会产出该协议的固定地址，外部播放器就可能拿着它在
// 无人观看时发起首播，此时 ZLM 会回调 on_stream_not_found，
// 白名单若不含该 schema 就直接拒绝 ⇒ 播放器等满 maxStreamWaitMS 后拿到 404。
//
// 踩过的坑：hls / ts 都在下发列表里，却不在白名单里；平台自家播放器默认走
// ws-flv，所以内部测不出，只有外部复用地址时才暴露。
func TestAutoOnDemandSchemaAcceptsEveryEmittedPlaybackProtocol(t *testing.T) {
	cfg := node.ServerConfig{
		HTTPPort: 18080, HTTPSPort: 18443,
		RTSPPort: 10554, RTSPSPort: 10555,
		RTMPPort: 11935, RTMPSPort: 11936,
		HLSEnabled: true, TSEnabled: true, FMP4Enabled: true,
		RTSPEnabled: true, RTMPEnabled: true,
	}
	urls := playurl.Build("media.example.com", cfg, "rtp", "stream-1").AsMap()

	// HLS/TS 走 http(s) 传输，但 ZLM 在上报 hook 时传的是 media schema，
	// 不是传输层协议 —— 平台按 schema 判定，所以这里按 schema 断言。
	want := map[string]string{
		"wsFlv": "rtmp", "httpFlv": "rtmp", "wssFlv": "rtmp", "httpsFlv": "rtmp",
		"wsFmp4": "fmp4", "httpFmp4": "fmp4", "wssFmp4": "fmp4", "httpsFmp4": "fmp4",
		"wsTs": "ts", "httpTs": "ts", "wssTs": "ts", "httpsTs": "ts",
		"hls": "hls", "httpsHls": "hls",
		"webrtc": "webrtc", "webrtcs": "webrtc",
		"rtmp": "rtmp", "rtmps": "rtmp",
		"rtsp": "rtsp", "rtsps": "rtsp",
	}
	require.NotEmpty(t, urls, "固定播放地址必须至少下发一种协议")
	for key, schema := range want {
		_, emitted := urls[key]
		require.Truef(t, emitted, "playurl.Build 不再下发 %s，请同步更新本断言", key)
		require.Truef(t, validAutoOnDemandSchema(schema),
			"协议 %s(schema=%s) 会下发给外部，自动点播白名单必须接受它", key, schema)
	}
	for key := range urls {
		_, known := want[key]
		require.Truef(t, known, "新增下发协议 %s 未登记 schema，自动点播白名单可能漏掉", key)
	}

	// 反向：非播放协议仍然必须拒绝，避免"全放过"。
	for _, schema := range []string{"file", "hls.fmp4", "", "rtc"} {
		require.Falsef(t, validAutoOnDemandSchema(schema), "schema=%q 不应触发自动点播", schema)
	}
	// 大小写/空白不影响判定。
	require.True(t, validAutoOnDemandSchema("  HLS "))
}

// 下发列表中每个 URL 的传输前缀必须是平台支持的，避免拼出播放器打不开的地址。
func TestEmittedPlaybackProtocolsUseKnownTransport(t *testing.T) {
	cfg := node.ServerConfig{HTTPPort: 18080, HTTPSPort: 18443, HLSEnabled: true, TSEnabled: true, FMP4Enabled: true}
	urls := playurl.Build("media.example.com", cfg, "rtp", "stream-1").AsMap()
	for key, raw := range urls {
		switch {
		case strings.HasPrefix(raw, "http://"), strings.HasPrefix(raw, "https://"),
			strings.HasPrefix(raw, "ws://"), strings.HasPrefix(raw, "wss://"):
		default:
			t.Fatalf("协议 %s 的地址 %q 传输前缀不支持", key, raw)
		}
	}
}
