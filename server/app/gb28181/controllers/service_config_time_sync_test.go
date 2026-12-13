package controllers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	gbconfig "uvplatform.com/uvp-gb28181/app/gb28181/config"
	"uvplatform.com/uvp-gb28181/app/global/app"
)

func newDeviceTimeSyncTestRouter(t *testing.T) (*serviceConfigTestYAML, http.Handler) {
	t.Helper()
	previous := app.ConfigYml
	t.Cleanup(func() { app.ConfigYml = previous })
	config := &serviceConfigTestYAML{values: map[string]interface{}{}}
	app.ConfigYml = config
	return config, newServiceConfigRouter(NewServiceConfigController())
}

func TestServiceConfigReturnsTimeSyncServerAndStatus(t *testing.T) {
	config, router := newDeviceTimeSyncTestRouter(t)
	config.Set(gbconfig.DeviceTimeSyncNTPServerConfigKey, "10.0.0.5")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/service-config", nil))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	var envelope struct {
		Data ServiceConfig `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &envelope))
	require.Equal(t, "10.0.0.5", envelope.Data.DeviceTimeSync.NTPServer)
	require.NotNil(t, envelope.Data.DeviceTimeSync.Status, "页面要展示同步状态，必须始终返回")
	require.False(t, envelope.Data.DeviceTimeSync.Status.Synced)
}

// 没配过（或整串都是分隔符）时也要回显默认地址：前端输入框把它当值显示，
// 用户才不会看到「空框 + placeholder」还以为是没生效。
func TestServiceConfigTimeSyncFallsBackToDefaultServer(t *testing.T) {
	cases := []struct {
		name  string
		set   bool
		value string
	}{
		{name: "未配置"},
		{name: "配成空串", set: true, value: ""},
		{name: "整串分隔符", set: true, value: " , ; "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			config, router := newDeviceTimeSyncTestRouter(t)
			if tc.set {
				config.Set(gbconfig.DeviceTimeSyncNTPServerConfigKey, tc.value)
			}

			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/service-config", nil))
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

			var envelope struct {
				Data ServiceConfig `json:"data"`
			}
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &envelope))
			require.Equal(t, gbconfig.DefaultDeviceTimeSyncNTPServer, envelope.Data.DeviceTimeSync.NTPServer)
		})
	}
}

func TestServiceConfigSavesTimeSyncServer(t *testing.T) {
	config, router := newDeviceTimeSyncTestRouter(t)
	config.Set(gbconfig.DeviceTimeSyncNTPServerConfigKey, "ntp.ntsc.ac.cn")

	request := NewServiceConfigController().currentServiceConfig()
	request.DeviceTimeSync.Enabled = false
	request.DeviceTimeSync.NTPServer = "ntp.aliyun.com,ntp.tencent.com"

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/service-config", jsonBody(t, request)))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, "ntp.aliyun.com,ntp.tencent.com", config.values[gbconfig.DeviceTimeSyncNTPServerConfigKey])
	require.Equal(t, false, config.values[gbconfig.DeviceTimeSyncEnabledConfigKey])
}

// 老前端（以及只关心开关的第三方客户端）发的是 {"deviceTimeSync":{"enabled":true}}，
// 没有 ntpServer 字段 —— 这种请求绝不能把用户配好的服务器地址抹掉。
func TestServiceConfigLegacyTimeSyncPayloadKeepsServer(t *testing.T) {
	config, router := newDeviceTimeSyncTestRouter(t)
	config.Set(gbconfig.DeviceTimeSyncNTPServerConfigKey, "10.0.0.9")

	// 完整聚合做底稿，只把 deviceTimeSync 换成老前端的形状（只有 enabled）。
	raw, err := json.Marshal(NewServiceConfigController().currentServiceConfig())
	require.NoError(t, err)
	var payload map[string]interface{}
	require.NoError(t, json.Unmarshal(raw, &payload))
	payload["deviceTimeSync"] = map[string]interface{}{"enabled": true}

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/service-config", jsonBody(t, payload)))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, "10.0.0.9", config.values[gbconfig.DeviceTimeSyncNTPServerConfigKey])
	require.Equal(t, true, config.values[gbconfig.DeviceTimeSyncEnabledConfigKey])
}

func TestServiceConfigMissingTimeSyncKeyKeepsEverything(t *testing.T) {
	config, router := newDeviceTimeSyncTestRouter(t)
	config.Set(gbconfig.DeviceTimeSyncEnabledConfigKey, true)
	config.Set(gbconfig.DeviceTimeSyncNTPServerConfigKey, "10.0.0.7")

	// 用完整聚合做底稿再摘掉 deviceTimeSync 键：只发一个字段的话，别的字段
	// 会以零值参与校验（例如 play.request_timeout_ms=0），测不到本用例要测的东西。
	raw, err := json.Marshal(NewServiceConfigController().currentServiceConfig())
	require.NoError(t, err)
	var payload map[string]interface{}
	require.NoError(t, json.Unmarshal(raw, &payload))
	delete(payload, "deviceTimeSync")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/service-config", jsonBody(t, payload)))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, "10.0.0.7", config.values[gbconfig.DeviceTimeSyncNTPServerConfigKey],
		"请求里没有 deviceTimeSync 键时不能把服务器地址抹成默认值")
	require.Equal(t, true, config.values[gbconfig.DeviceTimeSyncEnabledConfigKey])
}

func TestServiceConfigRejectsInvalidTimeSyncServer(t *testing.T) {
	config, router := newDeviceTimeSyncTestRouter(t)
	request := NewServiceConfigController().currentServiceConfig()
	request.DeviceTimeSync.NTPServer = "http://ntp.example.com"

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/service-config", jsonBody(t, request)))
	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.Zero(t, config.saveNum, "校验失败时不该落盘")
}

// 「立即校时」走同一个 PUT 加 ?sync=1；关闭状态下也允许触发，方便先测连通性。
func TestServiceConfigForceSyncQueryAccepted(t *testing.T) {
	config, router := newDeviceTimeSyncTestRouter(t)
	request := NewServiceConfigController().currentServiceConfig()
	request.DeviceTimeSync.Enabled = false
	// 指向一个必然失败的本地端口：快速返回，不会真的访问公网 NTP。
	request.DeviceTimeSync.NTPServer = "127.0.0.1:1"

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/service-config?sync=1", jsonBody(t, request)))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, "127.0.0.1:1", config.values[gbconfig.DeviceTimeSyncNTPServerConfigKey])
}
