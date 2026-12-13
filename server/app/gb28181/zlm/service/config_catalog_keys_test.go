package service_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/node"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/service"
)

// buildinZLMIniPaths 是随包发布的内置 ZLM 配置模板（Linux / Windows 两份）。
//
// 它同时是「ZLM 接受哪些配置键」的唯一判据：ZLM 的 setServerConfig 只改 ini 里
// **已经存在**的键（server/WebApi.cpp：`ini.find(key)==end` 就 continue，changed
// 不增），键名写错的表现是接口返回 code=0、changed=0、回读值不变 ⇒ 平台只能报
// 400「下发配置失败」。Gitee issue IL27XR 整组「录制与截图」失效就是这么来的
// （record.filePath / record.fileSecond / api.snap_root 全是老版本键名）。
var buildinZLMIniPaths = []string{
	filepath.Join("..", "..", "..", "..", "..", "deploy", "standalone", "bin", "zlm", "config.ini"),
	filepath.Join("..", "..", "..", "..", "..", "deploy", "standalone-windows", "bin", "zlm", "config.ini"),
}

// parZLMIniKeys 把 config.ini 解析成扁平的 "section.key" 集合。
// ⛔ Windows 那份可能带 CRLF，必须先去 \r，否则键名尾部多一个字符、永远匹配不上。
func parseZLMIniKeys(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "读内置 ZLM 配置失败：%s", path)
	keys := map[string]string{}
	section := ""
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r", ""), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = line[1 : len(line)-1]
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || section == "" {
			continue
		}
		keys[section+"."+strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	require.NotEmpty(t, keys, "内置 ZLM 配置解析为空：%s", path)
	return keys
}

// catalogItems 取页面真实会渲染的全部配置项（含生效后的 Mode）。
func catalogItems(t *testing.T) map[string]service.ConfigItem {
	t.Helper()
	cli := &mockZLMClient{getReturn: map[string]string{}}
	reg := fakeRegistry(t, node.Node{Name: "n1", MediaServerUUID: "uuid-a", State: node.StateActive})
	svc := service.NewConfigService(reg, cli)
	grouped, err := svc.GetGrouped(context.Background(), reg.List()[0].ID)
	require.NoError(t, err)
	items := map[string]service.ConfigItem{}
	for _, group := range grouped {
		for _, item := range group.Items {
			items[item.Key] = item
		}
	}
	require.NotEmpty(t, items)
	return items
}

// TestConfigCatalogOnlyExposesKeysBuiltinZLMAccepts 是这一页的根本护栏：
// 页面上的每个键必须逐字出现在内置 ZLM 的 config.ini 里，否则就是「点了没反应」。
func TestConfigCatalogOnlyExposesKeysBuiltinZLMAccepts(t *testing.T) {
	items := catalogItems(t)
	for _, ini := range buildinZLMIniPaths {
		accepted := parseZLMIniKeys(t, ini)
		var unknown []string
		for key := range items {
			if _, ok := accepted[key]; !ok {
				unknown = append(unknown, key)
			}
		}
		require.Empty(t, unknown,
			"%s 里不存在的配置键被暴露到了页面上（ZLM 会静默跳过，保存必报 400）：%v", ini, unknown)
	}
}

// TestConfigCatalogDropsRetiredRecordingKeys 防倒车：这三个键是 ZLM 老版本的写法，
// 一旦被"优化"回页面就会重现 issue IL27XR。
func TestConfigCatalogDropsRetiredRecordingKeys(t *testing.T) {
	items := catalogItems(t)
	for _, key := range []string{"record.filePath", "record.fileSecond", "api.snap_root"} {
		_, exists := items[key]
		require.False(t, exists, "%s 是 ZLM 老版本键名，当前版本不存在，不能出现在页面上", key)
	}
}

// TestConfigCatalogRecordingGroupPolicy 锁住「录制与截图」组的可改范围：
//
//   - 切片秒数可以热改（ZLM 立即生效，重启也保留）；
//   - 录像 / 截图目录只读：uvp-setup zlm-record-path 每次启动都会把它们钉回
//     <安装根>/data/*，且 api.downloadRoot 必须覆盖录像目录 —— 页面改了只有当前
//     进程有效，重启还原且会打断云端录像下载（2026-12-06 事故同款）。
func TestConfigCatalogRecordingGroupPolicy(t *testing.T) {
	items := catalogItems(t)

	slice, ok := items["protocol.mp4_max_second"]
	require.True(t, ok)
	require.Equal(t, service.ConfigModeHotReload, slice.Mode)

	for _, key := range []string{"protocol.mp4_save_path", "api.snapRoot"} {
		item, ok := items[key]
		require.True(t, ok, "缺少 %s", key)
		require.Equal(t, service.ConfigModeReadOnly, item.Mode,
			"%s 由部署脚本钉死，改成可下发就是假改（重启还原 + 录像下载 502）", key)
		require.False(t, item.HotReloadable, key)
		require.False(t, item.RestartRequired, key)
	}
}
