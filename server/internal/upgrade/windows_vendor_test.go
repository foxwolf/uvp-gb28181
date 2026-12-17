package upgrade

import (
	"os"
	"path/filepath"
	"testing"

	"uvplatform.com/uvp-gb28181/internal/upgrade/tlsrecovery"
)

func writeTestFile(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// 回归：Windows 升级替换整个 vendor 目录时，客户上传的 HTTPS 证书/私钥与
// ZLM 合并 PEM 必须原样保住，同时新包程序文件要正常换新。
func TestReplaceWindowsVendorPreservesUploadedTLS(t *testing.T) {
	root := t.TempDir()
	liveVendor := filepath.Join(root, "vendor")
	packageVendor := filepath.Join(t.TempDir(), "vendor")

	// 现场旧 vendor：旧程序 + 客户上传的证书/私钥 + ZLM PEM。
	writeTestFile(t, filepath.Join(liveVendor, "nginx", "nginx.exe"), "old-nginx", 0o755)
	writeTestFile(t, filepath.Join(liveVendor, "zlm", "MediaServer.exe"), "old-zlm", 0o755)
	customCert := "CUSTOM CERT PEM\n"
	customKey := "CUSTOM KEY PEM\n"
	customPEM := "CUSTOM KEY PEM\nCUSTOM CERT PEM\n"
	writeTestFile(t, filepath.Join(root, filepath.FromSlash(tlsrecovery.NginxCertPath)), customCert, 0o644)
	writeTestFile(t, filepath.Join(root, filepath.FromSlash(tlsrecovery.NginxKeyPath)), customKey, 0o600)
	writeTestFile(t, filepath.Join(root, filepath.FromSlash(tlsrecovery.ZLMPEMPath)), customPEM, 0o600)

	// 新包 vendor（出包时已删掉证书）：只有新程序。
	writeTestFile(t, filepath.Join(packageVendor, "nginx", "nginx.exe"), "new-nginx", 0o755)
	writeTestFile(t, filepath.Join(packageVendor, "zlm", "MediaServer.exe"), "new-zlm", 0o755)

	if err := replaceWindowsVendor(packageVendor, liveVendor, root); err != nil {
		t.Fatal(err)
	}

	if got := readTestFile(t, filepath.Join(liveVendor, "nginx", "nginx.exe")); got != "new-nginx" {
		t.Errorf("nginx binary not upgraded: %q", got)
	}
	if got := readTestFile(t, filepath.Join(liveVendor, "zlm", "MediaServer.exe")); got != "new-zlm" {
		t.Errorf("zlm binary not upgraded: %q", got)
	}
	if got := readTestFile(t, filepath.Join(root, filepath.FromSlash(tlsrecovery.NginxCertPath))); got != customCert {
		t.Errorf("uploaded certificate lost: %q", got)
	}
	keyPath := filepath.Join(root, filepath.FromSlash(tlsrecovery.NginxKeyPath))
	if got := readTestFile(t, keyPath); got != customKey {
		t.Errorf("uploaded private key lost: %q", got)
	}
	if info, err := os.Stat(keyPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("private key mode = %v err=%v, want 0600", info.Mode().Perm(), err)
	}
	if got := readTestFile(t, filepath.Join(root, filepath.FromSlash(tlsrecovery.ZLMPEMPath))); got != customPEM {
		t.Errorf("ZLM PEM lost: %q", got)
	}
}

// 全新安装现场没有证书文件时，替换 vendor 不应凭空造出证书文件（默认证书由
// 控制脚本启动时按需从 resource/cert 拷贝）。
func TestReplaceWindowsVendorWithoutLiveTLS(t *testing.T) {
	root := t.TempDir()
	liveVendor := filepath.Join(root, "vendor")
	packageVendor := filepath.Join(t.TempDir(), "vendor")
	writeTestFile(t, filepath.Join(liveVendor, "nginx", "nginx.exe"), "old-nginx", 0o755)
	writeTestFile(t, filepath.Join(packageVendor, "nginx", "nginx.exe"), "new-nginx", 0o755)

	if err := replaceWindowsVendor(packageVendor, liveVendor, root); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, filepath.Join(liveVendor, "nginx", "nginx.exe")); got != "new-nginx" {
		t.Errorf("nginx binary not upgraded: %q", got)
	}
	for _, rel := range []string{tlsrecovery.NginxCertPath, tlsrecovery.NginxKeyPath, tlsrecovery.ZLMPEMPath} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); !os.IsNotExist(err) {
			t.Errorf("%s should stay absent, err=%v", rel, err)
		}
	}
}
