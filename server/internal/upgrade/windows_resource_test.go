package upgrade

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeWindowsResourceFile(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readWindowsResourceFile(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestWindowsResourceEntriesSkipsUserUploads(t *testing.T) {
	root := t.TempDir()
	// 包/现场结构：前端产物、内置种子、用户上传、资源目录。
	writeWindowsResourceFile(t, root, "resource/public/index.html", "index")
	writeWindowsResourceFile(t, root, "resource/public/static/js/app.js", "app")
	writeWindowsResourceFile(t, root, "resource/public/uploads/seed/admin.png", "seed")
	writeWindowsResourceFile(t, root, "resource/public/uploads/snapshots/user.png", "user")
	writeWindowsResourceFile(t, root, "resource/cert/uvp.crt", "crt")
	writeWindowsResourceFile(t, root, "resource/ipdb/ip2region_v4.xdb", "ipdb")
	writeWindowsResourceFile(t, root, "resource/baseline/baseline.sql", "sql")
	writeWindowsResourceFile(t, root, "resource/public/area/area.json", "area")

	entries, err := windowsResourceEntries(root)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(entries, "|")
	for _, want := range []string{
		filepath.Join("resource", "public", "index.html"),
		filepath.Join("resource", "public", "static"),
		filepath.Join("resource", "public", "uploads", "seed"),
		filepath.Join("resource", "cert"),
		filepath.Join("resource", "ipdb"),
		filepath.Join("resource", "baseline"),
		filepath.Join("resource", "public", "area"),
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected %s in resource entries, got %v", want, entries)
		}
	}
	if strings.Contains(joined, filepath.Join("uploads", "snapshots")) {
		t.Errorf("user uploads must not be treated as release entries: %v", entries)
	}
}

func TestWindowsResourceEntriesMissingResourceIsEmpty(t *testing.T) {
	entries, err := windowsResourceEntries(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected no entries when resource is absent, got %v", entries)
	}
}

func TestWindowsResourceActivateUpdatesFrontendAndKeepsUserUploads(t *testing.T) {
	live := t.TempDir()
	// 现场：1.2.0 前端 + 用户上传 + 运行时产物 + 用户改过的证书目录。
	writeWindowsResourceFile(t, live, "resource/public/index.html", "old-index")
	writeWindowsResourceFile(t, live, "resource/public/static/js/old.js", "old-app")
	writeWindowsResourceFile(t, live, "resource/public/uploads/seed/admin.png", "old-seed")
	writeWindowsResourceFile(t, live, "resource/public/uploads/snapshots/user.png", "user-data")
	writeWindowsResourceFile(t, live, "resource/public/area/area.json", "runtime-area")
	writeWindowsResourceFile(t, live, "resource/ipdb/ip2region_v4.xdb", "old-ipdb")
	writeWindowsResourceFile(t, live, "resource/baseline/baseline.sql", "old-sql")
	writeWindowsResourceFile(t, live, "resource/cert/uvp.crt", "old-crt")

	// 新包：1.2.4 前端，无用户上传，带新 seed 和新增前端文件。
	packageRoot := t.TempDir()
	writeWindowsResourceFile(t, packageRoot, "resource/public/index.html", "new-index")
	writeWindowsResourceFile(t, packageRoot, "resource/public/static/js/new.js", "new-app")
	writeWindowsResourceFile(t, packageRoot, "resource/public/uploads/seed/admin.png", "new-seed")
	writeWindowsResourceFile(t, packageRoot, "resource/ipdb/ip2region_v4.xdb", "new-ipdb")
	writeWindowsResourceFile(t, packageRoot, "resource/baseline/baseline.sql", "new-sql")
	writeWindowsResourceFile(t, packageRoot, "resource/cert/uvp.crt", "new-crt")

	snapshot := t.TempDir()
	if err := snapshotWindowsResource(live, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := activateWindowsResource(packageRoot, live); err != nil {
		t.Fatal(err)
	}

	if got := readWindowsResourceFile(t, live, "resource/public/index.html"); got != "new-index" {
		t.Errorf("frontend index.html not updated: %q", got)
	}
	if got := readWindowsResourceFile(t, live, "resource/public/static/js/new.js"); got != "new-app" {
		t.Errorf("new static asset missing: %q", got)
	}
	if _, err := os.Stat(filepath.Join(live, "resource", "public", "static", "js", "old.js")); !os.IsNotExist(err) {
		t.Errorf("old static directory should be replaced wholesale, stat err = %v", err)
	}
	if got := readWindowsResourceFile(t, live, "resource/public/uploads/seed/admin.png"); got != "new-seed" {
		t.Errorf("seed upload not updated: %q", got)
	}
	if got := readWindowsResourceFile(t, live, "resource/public/uploads/snapshots/user.png"); got != "user-data" {
		t.Errorf("user uploads must be preserved: %q", got)
	}
	if got := readWindowsResourceFile(t, live, "resource/public/area/area.json"); got != "runtime-area" {
		t.Errorf("runtime-generated files must be preserved: %q", got)
	}
	if got := readWindowsResourceFile(t, live, "resource/ipdb/ip2region_v4.xdb"); got != "new-ipdb" {
		t.Errorf("ipdb not updated: %q", got)
	}
	if got := readWindowsResourceFile(t, live, "resource/baseline/baseline.sql"); got != "new-sql" {
		t.Errorf("baseline not updated: %q", got)
	}
	if got := readWindowsResourceFile(t, live, "resource/cert/uvp.crt"); got != "new-crt" {
		t.Errorf("bundled cert not updated: %q", got)
	}
	// 快照只留旧程序条目，不复制用户上传。
	if got := readWindowsResourceFile(t, snapshot, "resource/public/index.html"); got != "old-index" {
		t.Errorf("snapshot should keep old frontend: %q", got)
	}
	if _, err := os.Stat(filepath.Join(snapshot, "resource", "public", "uploads", "snapshots")); !os.IsNotExist(err) {
		t.Errorf("snapshot must not copy user uploads, stat err = %v", err)
	}
}

func TestWindowsResourceRollbackRestoresOldFrontendAndRemovesNewEntries(t *testing.T) {
	live := t.TempDir()
	writeWindowsResourceFile(t, live, "resource/public/index.html", "old-index")
	writeWindowsResourceFile(t, live, "resource/public/static/js/old.js", "old-app")
	writeWindowsResourceFile(t, live, "resource/public/uploads/snapshots/user.png", "user-data")

	packageRoot := t.TempDir()
	writeWindowsResourceFile(t, packageRoot, "resource/public/index.html", "new-index")
	writeWindowsResourceFile(t, packageRoot, "resource/public/static/js/new.js", "new-app")
	writeWindowsResourceFile(t, packageRoot, "resource/public/new-only.txt", "new-only")
	writeWindowsResourceFile(t, packageRoot, "resource/public/uploads/seed/admin.png", "new-seed")
	writeWindowsResourceFile(t, packageRoot, "resource/ipdb/ip2region_v4.xdb", "new-ipdb")

	snapshot := t.TempDir()
	if err := snapshotWindowsResource(live, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := activateWindowsResource(packageRoot, live); err != nil {
		t.Fatal(err)
	}
	// 激活后客户端又上传了新文件，回滚不应删除它。
	writeWindowsResourceFile(t, live, "resource/public/uploads/snapshots/after.png", "after-upgrade")

	if err := restoreWindowsResource(live, snapshot); err != nil {
		t.Fatal(err)
	}
	if got := readWindowsResourceFile(t, live, "resource/public/index.html"); got != "old-index" {
		t.Errorf("old frontend index.html not restored: %q", got)
	}
	if got := readWindowsResourceFile(t, live, "resource/public/static/js/old.js"); got != "old-app" {
		t.Errorf("old static asset not restored: %q", got)
	}
	for _, gone := range []string{
		"resource/public/new-only.txt",
		"resource/public/static/js/new.js",
		"resource/public/uploads/seed/admin.png",
		"resource/ipdb/ip2region_v4.xdb",
	} {
		if _, err := os.Stat(filepath.Join(live, filepath.FromSlash(gone))); !os.IsNotExist(err) {
			t.Errorf("rolled back installation still has new entry %s, stat err = %v", gone, err)
		}
	}
	if got := readWindowsResourceFile(t, live, "resource/public/uploads/snapshots/user.png"); got != "user-data" {
		t.Errorf("user uploads must survive rollback: %q", got)
	}
	if got := readWindowsResourceFile(t, live, "resource/public/uploads/snapshots/after.png"); got != "after-upgrade" {
		t.Errorf("uploads added after activation must survive rollback: %q", got)
	}
}
