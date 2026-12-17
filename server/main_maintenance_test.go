package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestMaintenanceModeDetection(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"uvp-gb28181"}, ""},
		{[]string{"uvp-gb28181", "-migrate-up"}, "migrate-up"},
		{[]string{"uvp-gb28181", "-publish-catalog"}, "publish-catalog"},
		{[]string{"uvp-gb28181", "-migrate-down=2026-12-16-a.sql"}, "migrate-down"},
	}
	for _, tc := range cases {
		if got := maintenanceMode(tc.args); got != tc.want {
			t.Fatalf("maintenanceMode(%v)=%q, want %q", tc.args, got, tc.want)
		}
	}
}

// 迁移失败必须把原始错误明文写到 stderr，而不是只留 sinking 日志里的 sink_failure。
func TestFinishMaintenanceFailureIsWrittenPlainly(t *testing.T) {
	var out bytes.Buffer
	code := finishMaintenance("migrate-up", errors.New("迁移 2026-12-16-x 执行失败: duplicate column"), &out)
	if code != 1 {
		t.Fatalf("code=%d, want 1", code)
	}
	if !strings.Contains(out.String(), "migrate-up failed: 迁移 2026-12-16-x 执行失败: duplicate column") {
		t.Fatalf("stderr missing plain error: %q", out.String())
	}
}

// 迁移成功但日志 sink 关闭失败时退出码仍应为 0（日志写失败不能回滚已完成的迁移）。
func TestFinishMaintenanceSuccessIgnoresLogSinkClose(t *testing.T) {
	var out bytes.Buffer
	if code := finishMaintenance("migrate-up", nil, &out); code != 0 {
		t.Fatalf("code=%d, want 0", code)
	}
}
