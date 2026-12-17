package resourcebundle

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func writeIdentityFile(t *testing.T, dir, version, buildID string) {
	t.Helper()
	data, err := json.Marshal(map[string]string{"name": "uvp-gb28181", "version": version, "build_id": buildID})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "version.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestEntriesSkipsUserUploads(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "resource/public/index.html", "index")
	writeFile(t, root, "resource/public/static/js/app.js", "app")
	writeFile(t, root, "resource/public/uploads/seed/admin.png", "seed")
	writeFile(t, root, "resource/public/uploads/snapshots/user.png", "user")
	writeFile(t, root, "resource/cert/uvp.crt", "crt")
	writeFile(t, root, "resource/ipdb/ip2region_v4.xdb", "ipdb")
	writeFile(t, root, "resource/baseline/baseline.sql", "sql")
	writeFile(t, root, "resource/public/area/area.json", "area")

	entries, err := Entries(root)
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

func TestEntriesMissingResourceIsEmpty(t *testing.T) {
	entries, err := Entries(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected no entries when resource is absent, got %v", entries)
	}
}

func TestActivateUpdatesFrontendAndKeepsUserUploads(t *testing.T) {
	live := t.TempDir()
	writeFile(t, live, "resource/public/index.html", "old-index")
	writeFile(t, live, "resource/public/static/js/old.js", "old-app")
	writeFile(t, live, "resource/public/uploads/seed/admin.png", "old-seed")
	writeFile(t, live, "resource/public/uploads/snapshots/user.png", "user-data")
	writeFile(t, live, "resource/public/area/area.json", "runtime-area")
	writeFile(t, live, "resource/ipdb/ip2region_v4.xdb", "old-ipdb")
	writeFile(t, live, "resource/baseline/baseline.sql", "old-sql")
	writeFile(t, live, "resource/cert/uvp.crt", "old-crt")

	packageRoot := t.TempDir()
	writeFile(t, packageRoot, "resource/public/index.html", "new-index")
	writeFile(t, packageRoot, "resource/public/static/js/new.js", "new-app")
	writeFile(t, packageRoot, "resource/public/uploads/seed/admin.png", "new-seed")
	writeFile(t, packageRoot, "resource/ipdb/ip2region_v4.xdb", "new-ipdb")
	writeFile(t, packageRoot, "resource/baseline/baseline.sql", "new-sql")
	writeFile(t, packageRoot, "resource/cert/uvp.crt", "new-crt")

	snapshot := t.TempDir()
	if err := Snapshot(live, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := Activate(packageRoot, live); err != nil {
		t.Fatal(err)
	}

	if got := readFile(t, live, "resource/public/index.html"); got != "new-index" {
		t.Errorf("frontend index.html not updated: %q", got)
	}
	if got := readFile(t, live, "resource/public/static/js/new.js"); got != "new-app" {
		t.Errorf("new static asset missing: %q", got)
	}
	if _, err := os.Stat(filepath.Join(live, "resource", "public", "static", "js", "old.js")); !os.IsNotExist(err) {
		t.Errorf("old static directory should be replaced wholesale, stat err = %v", err)
	}
	if got := readFile(t, live, "resource/public/uploads/seed/admin.png"); got != "new-seed" {
		t.Errorf("seed upload not updated: %q", got)
	}
	if got := readFile(t, live, "resource/public/uploads/snapshots/user.png"); got != "user-data" {
		t.Errorf("user uploads must be preserved: %q", got)
	}
	if got := readFile(t, live, "resource/public/area/area.json"); got != "runtime-area" {
		t.Errorf("runtime-generated files must be preserved: %q", got)
	}
	if got := readFile(t, live, "resource/ipdb/ip2region_v4.xdb"); got != "new-ipdb" {
		t.Errorf("ipdb not updated: %q", got)
	}
	if got := readFile(t, live, "resource/baseline/baseline.sql"); got != "new-sql" {
		t.Errorf("baseline not updated: %q", got)
	}
	if got := readFile(t, live, "resource/cert/uvp.crt"); got != "new-crt" {
		t.Errorf("bundled cert not updated: %q", got)
	}
	if got := readFile(t, snapshot, "resource/public/index.html"); got != "old-index" {
		t.Errorf("snapshot should keep old frontend: %q", got)
	}
	if _, err := os.Stat(filepath.Join(snapshot, "resource", "public", "uploads", "snapshots")); !os.IsNotExist(err) {
		t.Errorf("snapshot must not copy user uploads, stat err = %v", err)
	}
}

func TestRestoreRemovesNewEntriesAndKeepsUploads(t *testing.T) {
	live := t.TempDir()
	writeFile(t, live, "resource/public/index.html", "old-index")
	writeFile(t, live, "resource/public/static/js/old.js", "old-app")
	writeFile(t, live, "resource/public/uploads/snapshots/user.png", "user-data")

	packageRoot := t.TempDir()
	writeFile(t, packageRoot, "resource/public/index.html", "new-index")
	writeFile(t, packageRoot, "resource/public/static/js/new.js", "new-app")
	writeFile(t, packageRoot, "resource/public/new-only.txt", "new-only")
	writeFile(t, packageRoot, "resource/public/uploads/seed/admin.png", "new-seed")
	writeFile(t, packageRoot, "resource/ipdb/ip2region_v4.xdb", "new-ipdb")

	snapshot := t.TempDir()
	if err := Snapshot(live, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := Activate(packageRoot, live); err != nil {
		t.Fatal(err)
	}
	// 激活后客户端又上传了新文件，回滚不应删除它。
	writeFile(t, live, "resource/public/uploads/snapshots/after.png", "after-upgrade")

	if err := Restore(live, snapshot); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, live, "resource/public/index.html"); got != "old-index" {
		t.Errorf("old frontend index.html not restored: %q", got)
	}
	if got := readFile(t, live, "resource/public/static/js/old.js"); got != "old-app" {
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
	if got := readFile(t, live, "resource/public/uploads/snapshots/user.png"); got != "user-data" {
		t.Errorf("user uploads must survive rollback: %q", got)
	}
	if got := readFile(t, live, "resource/public/uploads/snapshots/after.png"); got != "after-upgrade" {
		t.Errorf("uploads added after activation must survive rollback: %q", got)
	}
}

func TestSyncFromCandidateRepairsStaleFrontend(t *testing.T) {
	live := t.TempDir()
	writeIdentityFile(t, live, "1.2.6", "1.2.6-abcdef12")
	writeFile(t, live, "resource/public/index.html", "old-index")
	writeFile(t, live, "resource/public/static/js/old.js", "old-app")
	writeFile(t, live, "resource/public/uploads/seed/admin.png", "old-seed")
	writeFile(t, live, "resource/public/uploads/snapshots/user.png", "user-data")

	state := filepath.Join(live, "updater-state")
	candidate := filepath.Join(state, "candidate", "task-1", "uvp-gb28181")
	if err := os.MkdirAll(candidate, 0o755); err != nil {
		t.Fatal(err)
	}
	writeIdentityFile(t, candidate, "1.2.6", "1.2.6-abcdef12")
	writeFile(t, candidate, "resource/public/index.html", "new-index")
	writeFile(t, candidate, "resource/public/static/js/new.js", "new-app")
	writeFile(t, candidate, "resource/public/uploads/seed/admin.png", "new-seed")

	synced, err := SyncFromCandidate(live, state)
	if err != nil {
		t.Fatal(err)
	}
	if !synced {
		t.Fatal("expected resource sync to happen for matching candidate")
	}
	if got := readFile(t, live, "resource/public/index.html"); got != "new-index" {
		t.Errorf("frontend index.html not synced: %q", got)
	}
	if got := readFile(t, live, "resource/public/static/js/new.js"); got != "new-app" {
		t.Errorf("new static asset missing: %q", got)
	}
	if _, err := os.Stat(filepath.Join(live, "resource", "public", "static", "js", "old.js")); !os.IsNotExist(err) {
		t.Errorf("old static file should be replaced wholesale, stat err = %v", err)
	}
	if got := readFile(t, live, "resource/public/uploads/seed/admin.png"); got != "new-seed" {
		t.Errorf("seed upload not refreshed: %q", got)
	}
	if got := readFile(t, live, "resource/public/uploads/snapshots/user.png"); got != "user-data" {
		t.Errorf("user uploads must be preserved: %q", got)
	}
	// 候选包内容不能因为同步而被搬空（升级助手后续可能仍要校验）。
	if got := readFile(t, candidate, "resource/public/index.html"); got != "new-index" {
		t.Errorf("candidate package must stay intact after sync: %q", got)
	}
	// 同一 build_id 第二次调用应幂等跳过。
	if syncedAgain, err := SyncFromCandidate(live, state); err != nil || syncedAgain {
		t.Fatalf("expected second sync to be skipped, got synced=%v err=%v", syncedAgain, err)
	}
}

func TestSyncFromCandidateIgnoresOtherVersionCandidate(t *testing.T) {
	live := t.TempDir()
	writeIdentityFile(t, live, "1.2.6", "1.2.6-abcdef12")
	writeFile(t, live, "resource/public/index.html", "old-index")

	state := filepath.Join(live, "updater-state")
	candidate := filepath.Join(state, "candidate", "task-old", "uvp-gb28181")
	if err := os.MkdirAll(candidate, 0o755); err != nil {
		t.Fatal(err)
	}
	writeIdentityFile(t, candidate, "1.2.5", "1.2.5-ffffffff")
	writeFile(t, candidate, "resource/public/index.html", "stale-index")

	synced, err := SyncFromCandidate(live, state)
	if err != nil {
		t.Fatal(err)
	}
	if synced {
		t.Fatal("candidate with a different identity must not be synced")
	}
	if got := readFile(t, live, "resource/public/index.html"); got != "old-index" {
		t.Errorf("root resource must stay unchanged: %q", got)
	}
}

func TestSyncFromCandidateWithoutCandidateDirIsNoop(t *testing.T) {
	live := t.TempDir()
	writeIdentityFile(t, live, "1.2.6", "1.2.6-abcdef12")
	synced, err := SyncFromCandidate(live, filepath.Join(live, "updater-state"))
	if err != nil {
		t.Fatal(err)
	}
	if synced {
		t.Fatal("expected no sync without candidates")
	}
}

// 现场真实形态：Activate 会把候选包顶层的 version.json 搬进安装根（旧助手又跳过
// resource），候选目录里只剩 resource；只能靠 updater-state/tasks.json 的任务记录
// （version + build_id）把候选包和当前安装版本对应起来。
func TestSyncFromCandidateUsesTaskRecordAfterActivation(t *testing.T) {
	live := t.TempDir()
	writeIdentityFile(t, live, "1.2.6", "1.2.6-d9eb5cc7")
	writeFile(t, live, "resource/public/index.html", "old-index")
	writeFile(t, live, "resource/public/static/js/old.js", "old-app")
	writeFile(t, live, "resource/public/uploads/seed/admin.png", "old-seed")
	writeFile(t, live, "resource/public/uploads/snapshots/user.png", "user-data")

	state := filepath.Join(live, "updater-state")
	candidate := filepath.Join(state, "candidate", "task-new", "uvp-gb28181")
	if err := os.MkdirAll(candidate, 0o755); err != nil {
		t.Fatal(err)
	}
	// version.json 在 Activate 时已被搬走，候选目录里没有它。
	writeFile(t, candidate, "resource/public/index.html", "new-index")
	writeFile(t, candidate, "resource/public/static/js/new.js", "new-app")
	writeFile(t, candidate, "resource/public/uploads/seed/admin.png", "new-seed")

	// 另一个旧任务的候选包（版本不同）不能被误用。
	oldCandidate := filepath.Join(state, "candidate", "task-old", "uvp-gb28181")
	if err := os.MkdirAll(oldCandidate, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, oldCandidate, "resource/public/index.html", "stale-index")
	writeFile(t, oldCandidate, "resource/public/upload-old-only.txt", "stale-only")

	tasks := `[
	  {"task_id":"task-old","version":"1.2.5","build_id":"1.2.5-768ae586","phase":"rolled_back","updated_at":"2026-12-17T05:00:00Z"},
	  {"task_id":"task-new","version":"1.2.6","build_id":"1.2.6-d9eb5cc7","phase":"succeeded","updated_at":"2026-12-17T06:15:00Z"}
	]`
	if err := os.WriteFile(filepath.Join(state, "tasks.json"), []byte(tasks), 0o644); err != nil {
		t.Fatal(err)
	}

	synced, err := SyncFromCandidate(live, state)
	if err != nil {
		t.Fatal(err)
	}
	if !synced {
		t.Fatal("expected task-record matched candidate to be synced")
	}
	if got := readFile(t, live, "resource/public/index.html"); got != "new-index" {
		t.Errorf("frontend index.html not synced: %q", got)
	}
	if got := readFile(t, live, "resource/public/static/js/new.js"); got != "new-app" {
		t.Errorf("new static asset missing: %q", got)
	}
	if _, err := os.Stat(filepath.Join(live, "resource", "public", "static", "js", "old.js")); !os.IsNotExist(err) {
		t.Errorf("old static file should be replaced wholesale, stat err = %v", err)
	}
	if got := readFile(t, live, "resource/public/uploads/seed/admin.png"); got != "new-seed" {
		t.Errorf("seed upload not refreshed: %q", got)
	}
	if got := readFile(t, live, "resource/public/uploads/snapshots/user.png"); got != "user-data" {
		t.Errorf("user uploads must be preserved: %q", got)
	}
	if _, err := os.Stat(filepath.Join(live, "resource", "upload-old-only.txt")); !os.IsNotExist(err) {
		t.Errorf("candidate of another version must not be copied, stat err = %v", err)
	}
	// 幂等：同 build_id 第二次跳过。
	if syncedAgain, err := SyncFromCandidate(live, state); err != nil || syncedAgain {
		t.Fatalf("expected second sync to be skipped, got synced=%v err=%v", syncedAgain, err)
	}
}

func TestSyncFromCandidateTaskRecordVersionMismatchSkips(t *testing.T) {
	live := t.TempDir()
	writeIdentityFile(t, live, "1.2.6", "1.2.6-d9eb5cc7")
	writeFile(t, live, "resource/public/index.html", "old-index")

	state := filepath.Join(live, "updater-state")
	candidate := filepath.Join(state, "candidate", "task-new", "uvp-gb28181")
	if err := os.MkdirAll(candidate, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, candidate, "resource/public/index.html", "new-index")
	tasks := `[{"task_id":"task-new","version":"1.2.5","build_id":"1.2.5-768ae586"}]`
	if err := os.WriteFile(filepath.Join(state, "tasks.json"), []byte(tasks), 0o644); err != nil {
		t.Fatal(err)
	}
	synced, err := SyncFromCandidate(live, state)
	if err != nil {
		t.Fatal(err)
	}
	if synced {
		t.Fatal("task record with another version must not trigger sync")
	}
	if got := readFile(t, live, "resource/public/index.html"); got != "old-index" {
		t.Errorf("root resource must stay unchanged: %q", got)
	}
}
