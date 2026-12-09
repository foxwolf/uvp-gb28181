package httpsconfig

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tlsServer 模拟前端容器里的 nginx：
//   - reload=true  时每次握手都从证书目录读文件（等价于监工循环发现变化后 reload）
//   - reload=false 时永远用启动那一刻的证书（等价于"文件换了但没人重载"）
type tlsServer struct {
	port int
	stop func()
}

func serveContainerTLS(t *testing.T, dir string, reload bool) *tlsServer {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	frozen, err := tls.LoadX509KeyPair(filepath.Join(dir, containerCertName), filepath.Join(dir, containerKeyName))
	if err != nil {
		t.Fatal(err)
	}
	cfg := &tls.Config{
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			if !reload {
				return &frozen, nil
			}
			pair, err := tls.LoadX509KeyPair(filepath.Join(dir, containerCertName), filepath.Join(dir, containerKeyName))
			if err != nil {
				return &frozen, nil // nginx -t 不过就不 reload，继续用旧的
			}
			return &pair, nil
		},
	}
	tlsLn := tls.NewListener(ln, cfg)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })}
	go func() { _ = srv.Serve(tlsLn) }()
	return &tlsServer{port: port, stop: func() { _ = srv.Close() }}
}

func containerFixture(t *testing.T, reload bool) (*Manager, *tlsServer, []byte, []byte) {
	t.Helper()
	dir := t.TempDir()
	oldCrt, oldKey := material(t, time.Now().Add(24*time.Hour))
	if err := os.WriteFile(filepath.Join(dir, containerCertName), oldCrt, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, containerKeyName), oldKey, 0600); err != nil {
		t.Fatal(err)
	}
	srv := serveContainerTLS(t, dir, reload)
	m := NewContainer(dir, srv.port, "linux")
	// 测试里把等待窗口压到 2 秒，语义不变。
	m.reloadWindow = 2 * time.Second
	m.rollbackWindow = 2 * time.Second
	return m, srv, oldCrt, oldKey
}

func waitResult(t *testing.T, m *Manager) Result {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		done := !m.busy && m.last != nil
		var result Result
		if m.last != nil {
			result = *m.last
		}
		m.mu.Unlock()
		if done {
			return result
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("operation did not finish")
	return Result{}
}

func TestContainerApplyWaitsForReloadedCertificate(t *testing.T) {
	m, srv, _, _ := containerFixture(t, true)
	defer srv.stop()
	crt, key := material(t, time.Now().Add(48*time.Hour))

	if _, err := m.Start(Request{Settings: Settings{Enabled: true, Port: m.httpsPort}, Certificate: crt, PrivateKey: key}); err != nil {
		t.Fatal(err)
	}
	result := waitResult(t, m)
	if result.State != "succeeded" || result.Nginx != "applied" {
		t.Fatalf("unexpected result: %+v", result)
	}
	info, err := ValidateCertificate(crt, key)
	if err != nil {
		t.Fatal(err)
	}
	fp, err := servedCertificate(context.Background(), srv.port)
	if err != nil || fp != info.Fingerprint {
		t.Fatalf("nginx serves a stale certificate: %s %v", fp, err)
	}
}

// 否证：证书写进去了、nginx 没重载（浏览器拿到的仍是旧证书）时，
// 必须判失败并回滚，不能报"已生效"。
func TestContainerApplyRollsBackWhenNginxNeverReloads(t *testing.T) {
	m, srv, oldCrt, oldKey := containerFixture(t, false)
	defer srv.stop()
	crt, key := material(t, time.Now().Add(48*time.Hour))

	if _, err := m.Start(Request{Settings: Settings{Enabled: true, Port: m.httpsPort}, Certificate: crt, PrivateKey: key}); err != nil {
		t.Fatal(err)
	}
	result := waitResult(t, m)
	if result.State != "failed" || result.Nginx != "restored" {
		t.Fatalf("stale certificate reported as success: %+v", result)
	}
	if !strings.Contains(result.Error, "已回滚") {
		t.Fatalf("error does not explain the rollback: %q", result.Error)
	}
	restoredCrt, _ := os.ReadFile(filepath.Join(m.tlsDir, containerCertName))
	restoredKey, _ := os.ReadFile(filepath.Join(m.tlsDir, containerKeyName))
	if string(restoredCrt) != string(oldCrt) || string(restoredKey) != string(oldKey) {
		t.Fatal("certificate files were not rolled back")
	}
}

func TestContainerRejectsUnsupportedChanges(t *testing.T) {
	m, srv, _, _ := containerFixture(t, true)
	defer srv.stop()
	crt, key := material(t, time.Now().Add(48*time.Hour))
	cases := map[string]Request{
		"关闭 HTTPS": {Settings: Settings{Enabled: false, Port: m.httpsPort}, Certificate: crt, PrivateKey: key},
		"改端口":      {Settings: Settings{Enabled: true, Port: m.httpsPort + 1}, Certificate: crt, PrivateKey: key},
		"同步 ZLM":   {Settings: Settings{Enabled: true, Port: m.httpsPort}, Certificate: crt, PrivateKey: key, SyncZLM: true},
	}
	for name, req := range cases {
		if _, err := m.Start(req); err == nil {
			t.Errorf("%s 被静默接受", name)
		}
	}
	if err := m.CheckPort(m.httpsPort + 1); err == nil {
		t.Fatal("容器版端口被允许修改")
	}
}

func TestContainerStatusReportsRestrictionAndCapabilities(t *testing.T) {
	m, srv, _, _ := containerFixture(t, true)
	defer srv.stop()
	status := m.Status()
	if !status.Supported || status.Mode != ModeContainer {
		t.Fatalf("container install reported as unsupported: %+v", status)
	}
	if status.Capabilities.Toggle || status.Capabilities.Port || status.Capabilities.SyncZLM {
		t.Fatalf("container advertises unavailable capabilities: %+v", status.Capabilities)
	}
	if !status.Capabilities.Certificate || status.Restriction == "" {
		t.Fatalf("certificate replacement not advertised: %+v", status)
	}
	if !status.NginxHealthy || status.Certificate == nil {
		t.Fatalf("healthy certificate not detected: %+v", status)
	}
	if !status.Settings.Enabled || status.Settings.Port != m.httpsPort {
		t.Fatalf("settings do not reflect the orchestrated listener: %+v", status.Settings)
	}
}

func TestContainerStatusFlagsMismatchedCertificate(t *testing.T) {
	m, srv, _, _ := containerFixture(t, false)
	defer srv.stop()
	crt, key := material(t, time.Now().Add(48*time.Hour))
	// 只换文件、不重载 nginx（模拟有人在宿主机上直接覆盖文件却没有重载）。
	if err := os.WriteFile(filepath.Join(m.tlsDir, containerCertName), crt, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.tlsDir, containerKeyName), key, 0600); err != nil {
		t.Fatal(err)
	}
	status := m.Status()
	if status.NginxHealthy || status.ProbeError == "" {
		t.Fatalf("mismatch not reported: %+v", status)
	}
}

func TestNewFromEnvSelectsContainerMode(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("UVP_STANDALONE_ROOT", "")
	t.Setenv("UVP_TLS_DIR", dir)
	t.Setenv("UVP_HTTPS_PORT", "53000")
	m := NewFromEnv("linux")
	if m.mode != ModeContainer || m.tlsDir != dir || m.httpsPort != 53000 {
		t.Fatalf("environment not honoured: %+v", m)
	}
	// 端口缺失时必须给出可读原因，而不是"仅支持绿色包"。
	t.Setenv("UVP_HTTPS_PORT", "")
	if err := NewFromEnv("linux").Supported(); err == nil || !strings.Contains(err.Error(), "端口") {
		t.Fatalf("missing port not explained: %v", err)
	}
}
