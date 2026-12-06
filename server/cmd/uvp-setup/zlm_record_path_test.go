package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestZLMRecordPathPreservesExistingRecordings(t *testing.T) {
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	vendor := filepath.Join(root, "releases", "old", "vendor", "zlm")
	old := filepath.Join(vendor, "www", "record")
	config := filepath.Join(root, "config", "zlm.ini")
	for _, dir := range []string{old, filepath.Dir(config), filepath.Join(root, "data")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(old, "video.mp4"), []byte("recording"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("[record]\nfilePath=./www/record\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := preserveZLMRecordPath(root, vendor, config); err != nil {
			t.Fatal(err)
		}
	}
	stable := filepath.Join(root, "data", "zlm-recordings")
	for _, dir := range []string{stable, old} {
		got, err := os.ReadFile(filepath.Join(dir, "video.mp4"))
		if err != nil || string(got) != "recording" {
			t.Fatalf("recording inaccessible: %s %v", dir, err)
		}
	}
	got, err := os.ReadFile(config)
	if err != nil || !strings.Contains(string(got), "filePath="+stable) {
		t.Fatalf("configuration not persistent: %s %v", got, err)
	}
}

// 配置目录都还没有（空安装、包解压不完整）时必须安静退出，
// ⛔ 不能报错 —— 启动脚本里这一步失败会拦住整套平台启动。
func TestZLMRecordPathToleratesMissingConfigDir(t *testing.T) {
	root := t.TempDir()
	if err := runZLMRecordPath([]string{"--root", root}); err != nil {
		t.Fatalf("缺 config/ 时应安静跳过，实际报错: %v", err)
	}
}

// standaloneIni 是绿色包 config/zlm.ini 里与录像相关的键（真实形状）。
func standaloneIni() string {
	return strings.Join([]string{
		"[api]",
		"apiDebug=1",
		"snapRoot=./www/snap/",
		"downloadRoot=./www",
		"",
		"[protocol]",
		"enable_mp4=0",
		"mp4_save_path=./www",
		"hls_save_path=./www",
		"",
	}, "\n")
}

func setupStandaloneRoot(t *testing.T, ini string) (root, vendor, config string) {
	t.Helper()
	root = t.TempDir()
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	root = resolved
	vendor = filepath.Join(root, "releases", "old", "vendor", "zlm")
	config = filepath.Join(root, "config", "zlm.ini")
	for _, dir := range []string{
		vendor,
		filepath.Dir(config),
		filepath.Join(root, "releases", "old"),
		filepath.Join(vendor, "www", "record"),
	} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(config, []byte(ini), 0600); err != nil {
		t.Fatal(err)
	}
	return root, vendor, config
}

// 线上事故的复现：mp4_save_path / snapRoot 与 downloadRoot 都指向程序目录 ⇒
// 升级换版本后旧录像、旧截图取不到，且随旧版本目录被删而丢失。修完必须落在
// data/ 持久区，并且 downloadRoot 覆盖它（含历史 www，旧录像才播得出来）。
func TestZLMRecordPathPinsStandaloneMediaToDataDir(t *testing.T) {
	root, vendor, config := setupStandaloneRoot(t, standaloneIni())

	for i := 0; i < 2; i++ {
		if err := preserveZLMRecordPath(root, vendor, config); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}

	recordDir := filepath.Join(root, "data", "zlm-recordings")
	snapDir := filepath.Join(root, "data", "zlm-snapshots")
	for _, dir := range []string{recordDir, snapDir} {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Fatalf("持久目录未创建: %s %v", dir, err)
		}
	}
	raw, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "mp4_save_path="+recordDir+"\n") {
		t.Fatalf("录像目录没改成持久区:\n%s", text)
	}
	// snapRoot 原值带尾斜杠，写回也保留这个风格。
	if !strings.Contains(text, "snapRoot="+snapDir+"/\n") {
		t.Fatalf("截图目录没改成持久区:\n%s", text)
	}
	legacyWeb := filepath.Join(vendor, "www")
	for _, want := range []string{"./www", recordDir, legacyWeb} {
		if !strings.Contains(text, "downloadRoot=") || !strings.Contains(text, want) {
			t.Fatalf("下载根缺 %s:\n%s", want, text)
		}
	}
	if !strings.Contains(text, "hls_save_path=./www") {
		t.Fatalf("hls 保存目录不该被动:\n%s", text)
	}

	// 幂等：第二次跑必须一个字节都不改（每次启动/升级都会调）。
	before := text
	if err := preserveZLMRecordPath(root, vendor, config); err != nil {
		t.Fatal(err)
	}
	again, err := os.ReadFile(config)
	if err != nil || string(again) != before {
		t.Fatalf("非幂等，第二次运行改动了配置:\n%s", again)
	}
}

// 现场自己指了独立大盘：那是他的选择，录像、截图目录都不能改；但录像目录必须
// 收进下载根，否则「录得进、播不出」照样发生。
func TestZLMRecordPathKeepsOperatorAbsoluteDirs(t *testing.T) {
	operatorRecord := filepath.Join(t.TempDir(), "big-disk", "recordings")
	operatorSnap := filepath.Join(t.TempDir(), "big-disk", "snaps")
	ini := standaloneIni()
	ini = strings.Replace(ini, "mp4_save_path=./www", "mp4_save_path="+operatorRecord, 1)
	ini = strings.Replace(ini, "snapRoot=./www/snap/", "snapRoot="+operatorSnap, 1)
	root, vendor, config := setupStandaloneRoot(t, ini)

	if err := preserveZLMRecordPath(root, vendor, config); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "mp4_save_path="+operatorRecord+"\n") {
		t.Fatalf("现场自定义的录像目录被改掉了:\n%s", text)
	}
	if !strings.Contains(text, "snapRoot="+operatorSnap+"\n") {
		t.Fatalf("现场自定义的截图目录被改掉了:\n%s", text)
	}
	if !strings.Contains(text, operatorRecord) || !strings.Contains(text, "downloadRoot=") {
		t.Fatalf("现场自定义的录像目录没进下载根:\n%s", text)
	}
}

// 现场用软链接指向大盘时，配置里写的那个路径不能被改写成真实路径：
// ZLM 会把录像写成「配置值 + 相对路径」并存进库，下载根若拿真实路径做前缀，
// 就永远匹配不上 ⇒ 录得进、播不出。
func TestZLMRecordPathKeepsSymlinkedRecordDirAsWritten(t *testing.T) {
	linkRoot := t.TempDir()
	realDir := filepath.Join(t.TempDir(), "big", "media")
	if err := os.MkdirAll(realDir, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(linkRoot, "media")
	if err := os.Symlink(realDir, link); err != nil {
		t.Skipf("无法创建软链接: %v", err)
	}
	ini := strings.Replace(standaloneIni(), "mp4_save_path=./www", "mp4_save_path="+link, 1)
	root, vendor, config := setupStandaloneRoot(t, ini)

	if err := preserveZLMRecordPath(root, vendor, config); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "mp4_save_path="+link+"\n") {
		t.Fatalf("软链接写法被改掉了:\n%s", text)
	}
	if !strings.Contains(text, link) || !strings.Contains(text, "downloadRoot=") {
		t.Fatalf("下载根没用配置里的原写法:\n%s", text)
	}
	if strings.Contains(text, realDir) {
		t.Fatalf("下载根被写成了真实路径（应该保持现场写法）:\n%s", text)
	}
}

// 老现场那份 ini 可能没有 downloadRoot 这个键 ⇒ ZLM 用内置默认（版本目录 www），
// 录像挪到 data/ 之后会一条都播不出来。段在就必须补上。
func TestZLMRecordPathAddsMissingDownloadRoot(t *testing.T) {
	ini := strings.Replace(standaloneIni(), "downloadRoot=./www\n", "", 1)
	root, vendor, config := setupStandaloneRoot(t, ini)

	if err := preserveZLMRecordPath(root, vendor, config); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	recordDir := filepath.Join(root, "data", "zlm-recordings")
	if !strings.Contains(text, "downloadRoot=") || !strings.Contains(text, recordDir) {
		t.Fatalf("缺键没被补上（录像会播不出来）:\n%s", text)
	}
}

// 下载根只做加法：现场原有项（连顺序）一个字不动，只追加录像目录与历史 www。
func TestMergeDownloadRootsKeepsExistingEntries(t *testing.T) {
	root := t.TempDir()
	vendor := filepath.Join(root, "releases", "old", "vendor", "zlm")
	www := filepath.Join(vendor, "www")
	if err := os.MkdirAll(filepath.Join(www, "record"), 0755); err != nil {
		t.Fatal(err)
	}
	stable := filepath.Join(root, "data", "zlm-recordings")

	got := mergeDownloadRoots("./www;/mnt/extra-record", vendor, root, []string{stable})
	want := strings.Join([]string{"./www", "/mnt/extra-record", stable, www}, ";")
	if got != want {
		t.Fatalf("下载根应只追加不改序:\n got %q\nwant %q", got, want)
	}

	// 已经在里面就别重复写（幂等的另一半）。
	again := mergeDownloadRoots(got, vendor, root, []string{stable})
	if again != got {
		t.Fatalf("重复追加了: %q -> %q", got, again)
	}
}
