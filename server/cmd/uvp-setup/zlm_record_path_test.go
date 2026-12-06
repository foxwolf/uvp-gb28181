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

// standaloneIni 是绿色包 config/zlm.ini 里与录像相关的三个键（真实形状）。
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
	for _, dir := range []string{vendor, filepath.Dir(config), filepath.Join(root, "releases", "old")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(config, []byte(ini), 0600); err != nil {
		t.Fatal(err)
	}
	return root, vendor, config
}

// 线上事故的复现：mp4_save_path 与 downloadRoot 都指向程序目录 ⇒ 升级换版本后
// 旧录像取不到、且随旧版本目录被删而丢失。修完必须落在 data/ 持久区，并且
// downloadRoot 覆盖它；第二个 hls_save_path 不能被动（与录像无关）。
func TestZLMRecordPathPinsStandaloneRecordingsToDataDir(t *testing.T) {
	root, vendor, config := setupStandaloneRoot(t, standaloneIni())

	for i := 0; i < 2; i++ {
		if err := preserveZLMRecordPath(root, vendor, config); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}

	stable := filepath.Join(root, "data", "zlm-recordings")
	if info, err := os.Stat(stable); err != nil || !info.IsDir() {
		t.Fatalf("持久录像目录未创建: %v", err)
	}
	raw, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "mp4_save_path="+stable+"\n") {
		t.Fatalf("录像目录没改成持久区:\n%s", text)
	}
	if !strings.Contains(text, "downloadRoot="+stable+";"+filepath.Join(root, "releases")) {
		t.Fatalf("下载根没覆盖录像目录:\n%s", text)
	}
	if !strings.Contains(text, "hls_save_path=./www") {
		t.Fatalf("hls 保存目录不该被动:\n%s", text)
	}
	if !strings.Contains(text, "snapRoot=./www/snap/") {
		t.Fatalf("截图目录不该被动:\n%s", text)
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

// 现场自己指了独立大盘：那是他的选择，不能改；但必须收进下载根，
// 否则「录得进、播不出」照样发生。
func TestZLMRecordPathKeepsOperatorAbsoluteRecordDir(t *testing.T) {
	operatorDir := filepath.Join(t.TempDir(), "big-disk", "recordings")
	ini := strings.Replace(standaloneIni(), "mp4_save_path=./www", "mp4_save_path="+operatorDir, 1)
	root, vendor, config := setupStandaloneRoot(t, ini)

	if err := preserveZLMRecordPath(root, vendor, config); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "mp4_save_path="+operatorDir) {
		t.Fatalf("现场自定义的录像目录被改掉了:\n%s", text)
	}
	if !strings.Contains(text, "downloadRoot="+operatorDir) {
		t.Fatalf("现场自定义的录像目录没进下载根:\n%s", text)
	}
}

// 下载根里历史的手写绝对项要保留（现场可能挂过别的盘），
// 只有落在程序目录里的相对默认值才该被换掉。
func TestMergeDownloadRootsDropsReleaseLocalEntries(t *testing.T) {
	root := t.TempDir()
	vendor := filepath.Join(root, "releases", "old", "vendor", "zlm")
	if err := os.MkdirAll(filepath.Join(root, "releases"), 0755); err != nil {
		t.Fatal(err)
	}
	stable := filepath.Join(root, "data", "zlm-recordings")
	got := mergeDownloadRoots("./www;/mnt/extra-record", vendor, root, []string{stable})

	parts := strings.Split(got, ";")
	if len(parts) != 3 {
		t.Fatalf("期望 3 项（录像目录 + 保留项 + releases），得到 %q", got)
	}
	if parts[0] != stable {
		t.Fatalf("录像目录必须排最前: %q", got)
	}
	for _, p := range parts {
		if filepath.Clean(p) == filepath.Join(vendor, "www") {
			t.Fatalf("程序目录内的默认值没被去掉: %q", got)
		}
	}
	if parts[1] != "/mnt/extra-record" {
		t.Fatalf("现场自加的绝对目录丢了: %q", got)
	}
}
