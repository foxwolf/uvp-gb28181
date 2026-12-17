package models_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// 告警通道并入 gb_channel 后的基线契约（2026-12-13 重构）：
//  1. 三份全量基线都不再出现 gb_alarm_resource / gb_alarm_resource_parent；
//  2. gb_channel 带 channel_type 列；
//  3. gb_alarm_binding 用 alarm_channel_id 指向 gb_channel.id；
//  4. gb_catalog_node 不再保留 alarm_resource_id。
//
// ⛔ 这些断言是「一次重构完成」的判据：只删模型不删基线，或只删基线不删列，
// 都会在这里红。
func TestAlarmChannelBaselineMergedIntoGbChannel(t *testing.T) {
	root := dualVersionDDLRoot(t)
	schemas := []struct {
		name string
		path string
	}{
		{"mysql-full", "resource/database/uvp-gb28181.sql"},
		{"postgresql-full", "resource/database/postgresql_converted.sql"},
		{"sqlserver-full", "resource/database/sqlserver_converted.sql"},
		// 1.2.1 漏过 SQLite 基线（新装绿色包缺列，录像计划接口直接 500）——
		// sqlitebaseline 由此纳入同一组断言，防止再来一次。
		{"sqlite-baseline", "resource/database/sqlitebaseline/baseline.sql"},
	}
	for _, schema := range schemas {
		schema := schema
		t.Run(schema.name, func(t *testing.T) {
			body, err := os.ReadFile(filepath.Join(root, schema.path))
			require.NoError(t, err)
			text := normalizeAlarmDDL(string(body))
			require.NotContains(t, text, "gb_alarm_resource", "告警资源表应已并入 gb_channel")
			require.NotContains(t, text, "alarm_resource_id", "目录/绑定表的告警资源外键应已删除")
			require.Contains(t, text, "channel_type", "gb_channel 必须带类型码列")
			require.Contains(t, text, "alarm_channel_id", "告警绑定必须指向 gb_channel")
			require.Contains(t, text, "gb_alarm_binding", "只保留告警绑定表")
		})
	}
}

func normalizeAlarmDDL(body string) string {
	replacer := strings.NewReplacer(
		"`", "", "[", "", "]", "", "\"", "",
		"\r", " ", "\n", " ", "\t", " ",
	)
	return strings.Join(strings.Fields(strings.ToLower(replacer.Replace(body))), " ")
}

func mustReadAlarmDDL(t *testing.T, root, path string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(root, path))
	require.NoError(t, err)
	return normalizeAlarmDDL(string(body))
}
