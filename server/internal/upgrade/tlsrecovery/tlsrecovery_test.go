package tlsrecovery

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testCertPair 生成一对自签证书/私钥 PEM（CN 区分不同证书来源）。
func testCertPair(t *testing.T, cn string) (crt, key []byte) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	crt = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	key = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	return crt, key
}

func writeFile(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
}

// 以现场路径写入活文件。
func writeLive(t *testing.T, root, rel string, data []byte, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	writeFile(t, path, data, mode)
	return path
}

func setupBase(t *testing.T) (root, state string, bundledCrt, bundledKey []byte) {
	t.Helper()
	root = t.TempDir()
	state = filepath.Join(root, "updater-state")
	bundledCrt, bundledKey = testCertPair(t, "uvp-local")
	writeLive(t, root, BundledCertPath, bundledCrt, 0o644)
	writeLive(t, root, BundledKeyPath, bundledKey, 0o600)
	return root, state, bundledCrt, bundledKey
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// 现场被旧助手重置成包内自签证书后，应从升级备份找回客户上传的真实证书与 ZLM PEM。
func TestRestoreFromBackupAfterOldUpdaterReset(t *testing.T) {
	root, state, bundledCrt, bundledKey := setupBase(t)
	customCrt, customKey := testCertPair(t, "customer.example.com")

	// 现场：旧助手替换 vendor 后控制脚本补回的自签证书，ZLM PEM 也是自签的。
	writeLive(t, root, NginxCertPath, bundledCrt, 0o644)
	writeLive(t, root, NginxKeyPath, bundledKey, 0o600)
	writeLive(t, root, ZLMPEMPath, append(append([]byte{}, bundledKey...), bundledCrt...), 0o600)

	backup := filepath.Join(state, "backups", "task-new")
	writeFile(t, filepath.Join(backup, "program", "vendor", "nginx", "conf", "uvp.crt"), customCrt, 0o644)
	writeFile(t, filepath.Join(backup, "program", "vendor", "nginx", "conf", "uvp.key"), customKey, 0o600)

	restored, err := RestoreFromBackup(root, state)
	if err != nil {
		t.Fatal(err)
	}
	if !restored {
		t.Fatal("expected certificate to be restored from backup")
	}
	if got := readFile(t, filepath.Join(root, filepath.FromSlash(NginxCertPath))); !bytes.Equal(got, customCrt) {
		t.Errorf("nginx certificate not restored")
	}
	keyPath := filepath.Join(root, filepath.FromSlash(NginxKeyPath))
	if got := readFile(t, keyPath); !bytes.Equal(got, customKey) {
		t.Errorf("nginx private key not restored")
	}
	if info, err := os.Stat(keyPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("private key mode = %v err=%v, want 0600", info.Mode().Perm(), err)
	}
	zlmPEM := readFile(t, filepath.Join(root, filepath.FromSlash(ZLMPEMPath)))
	if !bytes.HasPrefix(zlmPEM, customKey) || !bytes.HasSuffix(zlmPEM, customCrt) {
		t.Errorf("ZLM PEM must be rebuilt from restored key(prefix) + certificate(suffix)")
	}

	// 幂等：现场已是客户证书，下一次启动不能再改回。
	if again, err := RestoreFromBackup(root, state); err != nil || again {
		t.Fatalf("second call should be no-op, restored=%v err=%v", again, err)
	}
}

// 现场当前已是客户证书时，哪怕备份里还有更老的自签/别的证书也不能覆盖。
func TestRestoreFromBackupKeepsExistingCustomCertificate(t *testing.T) {
	root, state, _, _ := setupBase(t)
	liveCrt, liveKey := testCertPair(t, "current.example.com")
	writeLive(t, root, NginxCertPath, liveCrt, 0o644)
	writeLive(t, root, NginxKeyPath, liveKey, 0o600)

	olderCrt, olderKey := testCertPair(t, "older.example.com")
	backup := filepath.Join(state, "backups", "task-old")
	writeFile(t, filepath.Join(backup, "program", "vendor", "nginx", "conf", "uvp.crt"), olderCrt, 0o644)
	writeFile(t, filepath.Join(backup, "program", "vendor", "nginx", "conf", "uvp.key"), olderKey, 0o600)

	restored, err := RestoreFromBackup(root, state)
	if err != nil || restored {
		t.Fatalf("must not touch current custom cert, restored=%v err=%v", restored, err)
	}
	if got := readFile(t, filepath.Join(root, filepath.FromSlash(NginxCertPath))); !bytes.Equal(got, liveCrt) {
		t.Errorf("live certificate overwritten")
	}
}

// 备份里只有包内自签证书（默认安装）时什么都不做，保持包内证书。
func TestRestoreFromBackupIgnoresBundledBackups(t *testing.T) {
	root, state, bundledCrt, bundledKey := setupBase(t)
	writeLive(t, root, NginxCertPath, bundledCrt, 0o644)
	writeLive(t, root, NginxKeyPath, bundledKey, 0o600)

	backup := filepath.Join(state, "backups", "task-default")
	writeFile(t, filepath.Join(backup, "program", "vendor", "nginx", "conf", "uvp.crt"), bundledCrt, 0o644)
	writeFile(t, filepath.Join(backup, "program", "vendor", "nginx", "conf", "uvp.key"), bundledKey, 0o600)

	restored, err := RestoreFromBackup(root, state)
	if err != nil || restored {
		t.Fatalf("bundled backup must not trigger restore, restored=%v err=%v", restored, err)
	}
	if got := readFile(t, filepath.Join(root, filepath.FromSlash(NginxCertPath))); !bytes.Equal(got, bundledCrt) {
		t.Errorf("bundled cert unexpectedly changed")
	}
}

// 备份可能有多个：挑最新一份客户证书；损坏（证书/私钥不配对）的备份跳过。
func TestRestoreFromBackupPicksNewestValidCustom(t *testing.T) {
	root, state, bundledCrt, bundledKey := setupBase(t)
	writeLive(t, root, NginxCertPath, bundledCrt, 0o644)
	writeLive(t, root, NginxKeyPath, bundledKey, 0o600)

	olderCrt, olderKey := testCertPair(t, "older.example.com")
	newerCrt, newerKey := testCertPair(t, "newer.example.com")
	_, brokenKey := testCertPair(t, "broken.example.com")
	otherCrt, _ := testCertPair(t, "mismatch.example.com")

	writeBackup := func(name string, crt, key []byte, mtime time.Time) {
		base := filepath.Join(state, "backups", name, "program", "vendor", "nginx", "conf")
		crtPath := filepath.Join(base, "uvp.crt")
		keyPath := filepath.Join(base, "uvp.key")
		writeFile(t, crtPath, crt, 0o644)
		writeFile(t, keyPath, key, 0o600)
		if err := os.Chtimes(crtPath, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	writeBackup("task-older", olderCrt, olderKey, now.Add(-2*time.Hour))
	writeBackup("task-newer", newerCrt, newerKey, now.Add(-time.Hour))
	// 证书和私钥不配对（最新，但无效）
	writeBackup("task-broken", otherCrt, brokenKey, now)

	restored, err := RestoreFromBackup(root, state)
	if err != nil {
		t.Fatal(err)
	}
	if !restored {
		t.Fatal("expected restore")
	}
	if got := readFile(t, filepath.Join(root, filepath.FromSlash(NginxCertPath))); !bytes.Equal(got, newerCrt) {
		t.Errorf("expected newest valid custom certificate, got %q", strings.SplitN(string(got), "\n", 2)[0])
	}
	if got := readFile(t, filepath.Join(root, filepath.FromSlash(NginxKeyPath))); !bytes.Equal(got, newerKey) {
		t.Errorf("expected key of newest valid custom certificate")
	}
}

// 没有备份目录（全新安装/尚未升级）时安静返回。
func TestRestoreFromBackupWithoutBackupsIsNoop(t *testing.T) {
	root, state, bundledCrt, bundledKey := setupBase(t)
	writeLive(t, root, NginxCertPath, bundledCrt, 0o644)
	writeLive(t, root, NginxKeyPath, bundledKey, 0o600)

	restored, err := RestoreFromBackup(root, state)
	if err != nil || restored {
		t.Fatalf("missing backups should be no-op, restored=%v err=%v", restored, err)
	}
}
