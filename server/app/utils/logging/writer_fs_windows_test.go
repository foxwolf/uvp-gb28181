//go:build windows

package logging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestWindowsWriterRotatesAndCleansWhileActiveOpen 锁住 Windows 上「日志文件还开着
// 也能轮转/清理」的行为：
//   - CreateFile 必须带 FILE_SHARE_DELETE，否则 MoveFileEx 重命名被本进程打开的
//     active 文件会返回 ERROR_SHARING_VIOLATION(32)，writer 永久卡死；
//   - 后果是 -migrate-up 收尾 Close 返回错误 → exit 1，升级助手把已成功的迁移回滚。
// 这个测试在旧实现（os.OpenFile，不带 SHARE_DELETE）上会在第一次轮转就失败。
func TestWindowsWriterRotatesAndCleansWhileActiveOpen(t *testing.T) {
	options := writerOptions{
		path:       filepath.Join(t.TempDir(), "server.log"),
		maxBytes:   256,
		maxBackups: 2,
		maxAge:     15 * 24 * time.Hour,
		now:        func() time.Time { return time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC) },
	}
	writer, err := openFileWriter(options)
	if err != nil {
		t.Fatalf("open writer: %v", err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = writer.Close()
		}
	}()

	record := []byte(strings.Repeat("x", 100) + "\n")
	for i := 0; i < 10; i++ {
		n, err := writer.Write(record)
		if err != nil || n != len(record) {
			t.Fatalf("write %d: n=%d err=%v", i, n, err)
		}
	}
	if err := writer.Sync(); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if err := writer.Maintain(); err != nil {
		t.Fatalf("maintain: %v", err)
	}

	entries, err := os.ReadDir(filepath.Dir(options.path))
	if err != nil {
		t.Fatal(err)
	}
	active, rotated := 0, 0
	for _, entry := range entries {
		switch {
		case entry.Name() == "server.log":
			active++
		case strings.HasPrefix(entry.Name(), "server.log.uvp-v1-"):
			rotated++
		}
	}
	if active != 1 || rotated == 0 || rotated > options.maxBackups {
		t.Fatalf("active=%d rotated=%d, want active=1 and 1<=rotated<=%d", active, rotated, options.maxBackups)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	closed = true
}
