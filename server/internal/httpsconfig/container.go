package httpsconfig

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// 容器版（docker compose）适配器。
//
// ⛔⛔ 容器版能做和不能做的边界，是**部署形态**决定的，不是权限问题：
//   · nginx 跑在**另一个容器**里，后端既看不到它的配置目录，也没法执行
//     `nginx -s reload`（两容器之间没有共享进程空间）。
//   · 端口由 install.sh 按 PORT_BASE 整段推导（SIP = HTTPS 端口 + 64），
//     防火墙按段放行。页面上让人改一个数，这条推导立刻错位 ⇒
//     设备注册端口、放行规则全对不上，表现是"平台里一切正常、设备就是连不上"。
// ⇒ 所以这里只做「换证书」：把证书写进两容器共享的卷，由前端容器的
//   entrypoint 监工循环发现指纹变化后自行 reload。
//
// ⛔ 重载的判据是**证书指纹**而不是 mtime：后端是原子替换（临时文件 + rename），
//   mtime 在部分文件系统上精度只有秒级，刚写就 reload 会读到旧证书。

const (
	// 与前端容器 entrypoint.sh 里 UVP_TLS_CERT / UVP_TLS_KEY 的默认文件名一致。
	containerCertName = "uvp.crt"
	containerKeyName  = "uvp.key"

	// 证书写盘后等待前端容器完成 reload 的窗口。监工循环 2 秒一轮，
	// nginx reload 本身 <1 秒，25 秒足够覆盖容器负载高时的抖动。
	containerReloadWindow = 25 * time.Second
	// 回滚后等旧证书重新生效的窗口。此时 nginx 只要还活着就已经在提供旧证书，
	// 主要是等监工循环发现文件回退并 reload。
	containerRollbackWindow = 12 * time.Second
)

// ContainerRestriction 是容器版页面上的说明文案。
// ⛔ 文案要能直接回答"为什么这里是灰的"，否则现场会当成故障上报。
const ContainerRestriction = "当前为 Docker 容器部署：HTTPS 与端口由安装编排固定，" +
	"这里只能更换访问证书。换证书后 Nginx 会在几秒内自动重载，不需要重启容器。"

// NewFromEnv 按部署形态选择适配器。
//
//	UVP_STANDALONE_ROOT 有值 ⇒ 绿色安装包（内置 nginx 由本进程托管）
//	UVP_TLS_DIR 有值        ⇒ 容器版（nginx 在另一个容器，只共享证书目录）
//
// 两者都没有时仍按绿色包构造，由 Supported() 给出中文原因，页面照旧禁用。
func NewFromEnv(platform string) *Manager {
	if root := strings.TrimSpace(os.Getenv("UVP_STANDALONE_ROOT")); root != "" {
		return New(root, platform)
	}
	if dir := strings.TrimSpace(os.Getenv("UVP_TLS_DIR")); dir != "" {
		port, _ := strconv.Atoi(strings.TrimSpace(os.Getenv("UVP_HTTPS_PORT")))
		return NewContainer(dir, port, platform)
	}
	return New("", platform)
}

// NewContainer 构造容器版适配器。root 刻意留空：容器版没有"安装根目录"，
// 任何误走绿色包路径的调用都应该失败而不是悄悄写到证书目录里。
func NewContainer(tlsDir string, httpsPort int, platform string) *Manager {
	m := New("", platform)
	m.mode = ModeContainer
	m.tlsDir = tlsDir
	m.httpsPort = httpsPort
	return m
}

func (m *Manager) supportedContainer() error {
	if !filepath.IsAbs(m.tlsDir) {
		return errors.New("容器版缺少证书目录（UVP_TLS_DIR），无法管理证书")
	}
	if m.httpsPort < 1 || m.httpsPort > 65535 {
		return errors.New("容器版缺少 HTTPS 端口（UVP_HTTPS_PORT），无法确认证书是否生效")
	}
	info, err := os.Stat(m.tlsDir)
	if err != nil {
		return errors.New("证书目录不可访问，请检查 config/tls 是否已挂载")
	}
	if !info.IsDir() {
		return errors.New("证书目录不是目录，请检查 config/tls 的挂载")
	}
	return nil
}

func (m *Manager) statusContainer() Status {
	status := Status{
		Supported:    true,
		Mode:         ModeContainer,
		Capabilities: Capabilities{Certificate: true},
		Restriction:  ContainerRestriction,
		// 容器版恒为 HTTPS，端口由编排决定；页面据此显示只读信息。
		Settings: Settings{Enabled: true, Port: m.httpsPort},
	}
	crt, crtErr := os.ReadFile(m.certPath())
	key, keyErr := os.ReadFile(m.keyPath())
	if crtErr != nil || keyErr != nil {
		status.ProbeError = "证书文件缺失或不可读，请重新上传证书"
	} else if info, err := parseCertificate(crt, key, false); err != nil {
		// ⛔ 这里用不校验有效期的解析：证书**过期**也要把主体和到期日显示出来，
		//   否则页面只会说"探测失败"，管理员看不出到底是"没换"还是"换了个过期的"。
		status.ProbeError = "证书目录中的证书与私钥无法配对，请重新上传"
	} else {
		status.Certificate = &info
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	fp, err := servedCertificate(ctx, m.httpsPort)
	status.NginxFingerprint = fp
	switch {
	case err != nil:
		status.ProbeError = fmt.Sprintf("Nginx 在端口 %d 上未应答 TLS 握手，请检查前端容器是否运行", m.httpsPort)
	case status.Certificate == nil:
		// 保留上面已经写好的具体原因（文件缺失 / 无法配对）。
	case fp != status.Certificate.Fingerprint:
		status.ProbeError = "Nginx 当前提供的证书与证书目录不一致（可能尚未完成重载）"
	default:
		status.NginxHealthy = true
	}
	if m.last != nil {
		op := *m.last
		status.Operation = &op
	}
	return status
}

// startContainer 只接受「上传新证书」。启用/关闭/改端口/同步 ZLM 一律显式拒绝 ——
// 静默忽略会让管理员以为改动生效了。
func (m *Manager) startContainer(req Request) (Result, error) {
	if !req.Settings.Enabled {
		return Result{}, errors.New("容器版固定启用 HTTPS，不支持在页面上关闭；如需改协议请调整编排里的 nginx 模板")
	}
	if req.Port != 0 && req.Port != m.httpsPort {
		return Result{}, fmt.Errorf("容器版 HTTPS 端口由安装编排固定为 %d（端口段基址），页面上不支持修改", m.httpsPort)
	}
	if req.SyncZLM {
		return Result{}, errors.New("容器版的 ZLMediaKit 与前端共用同一个证书目录（config/tls），无需单独同步；上传新证书后 ZLM 容器会自动重建 PEM 并重启")
	}
	info, err := ValidateCertificate(req.Certificate, req.PrivateKey)
	if err != nil {
		return Result{}, err
	}
	if err := probeWritable(m.tlsDir); err != nil {
		return Result{}, err
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return Result{}, err
	}
	op := Result{ID: hex.EncodeToString(id), State: "running", Nginx: "pending", ZLM: "unchanged", UpdatedAt: time.Now()}
	m.last = nil
	m.busy = true
	go func() {
		// 写证书 + 等重载 + 失败回滚，最坏情况约 25s + 12s。
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		result := m.applyContainer(ctx, req.Certificate, req.PrivateKey, info)
		result.ID = op.ID
		result.UpdatedAt = time.Now()
		m.mu.Lock()
		defer m.mu.Unlock()
		m.last = &result
		m.busy = false
	}()
	return op, nil
}

// probeWritable 用一个临时文件确认目录可写。
// ⛔ 必须单独探：目录存在但属主不对（升级上来的老部署是 root:root）时，
//
//	AtomicWrite 只会抛一句 "permission denied"，现场完全看不出该改什么。
func probeWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".uvp-https-probe-*")
	if err != nil {
		return fmt.Errorf("证书目录不可写：请确认 %s 对平台进程用户可写（宿主机上可执行 chown 修正）", dir)
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return nil
}

func (m *Manager) applyContainer(ctx context.Context, crt, key []byte, info CertificateInfo) (result Result) {
	result = Result{State: "failed", Nginx: "unchanged", ZLM: "unchanged", UpdatedAt: time.Now()}
	fail := func(err error) Result { result.Error = err.Error(); return result }

	previous, err := capture(m.certPath(), m.keyPath())
	if err != nil {
		return fail(fmt.Errorf("无法读取当前证书，未执行变更: %w", err))
	}
	hadPrevious := len(previous) == 2 && previous[0].exists
	restorePrevious := func() error {
		if err := restore(previous); err != nil {
			return err
		}
		if !hadPrevious {
			return nil
		}
		oldInfo, err := parseCertificate(previous[0].data, previous[1].data, false)
		if err != nil {
			return nil
		}
		return m.waitServedCertificate(ctx, oldInfo.Fingerprint, m.rollbackWindow)
	}

	if err = AtomicWrite(m.keyPath(), key, 0600); err != nil {
		return fail(fmt.Errorf("写入私钥失败: %w", err))
	}
	if err = AtomicWrite(m.certPath(), crt, 0644); err != nil {
		if restored := restorePrevious(); restored != nil {
			result.State = "recovery_required"
			result.Error = fmt.Sprintf("写入证书失败: %v；回滚也失败: %v", err, restored)
			return result
		}
		return fail(fmt.Errorf("写入证书失败: %w", err))
	}

	if err = m.waitServedCertificate(ctx, info.Fingerprint, m.reloadWindow); err != nil {
		restoreErr := restorePrevious()
		result.Nginx = "restored"
		if restoreErr != nil {
			result.State = "recovery_required"
			result.Nginx = "recovery_required"
			result.Error = fmt.Sprintf("新证书未生效: %v；回滚旧证书也未确认: %v。"+
				"请检查前端容器状态与日志（docker compose -p uvp-gb28181 logs frontend）", err, restoreErr)
			return result
		}
		return fail(fmt.Errorf("新证书未在 %s 内生效，已回滚旧证书: %w。"+
			"请检查前端容器日志（docker compose -p uvp-gb28181 logs frontend）",
			m.reloadWindow, err))
	}
	result.Nginx = "applied"
	result.State = "succeeded"
	return result
}

// waitServedCertificate 等到 Nginx 真正开始用目标证书应答为止。
// ⛔ 只看文件写成功是不够的：文件换掉了、nginx 没重载，浏览器拿到的还是旧证书，
//
//	页面却会显示"已生效"—— 这正是这次要消灭的假成功。
func (m *Manager) waitServedCertificate(ctx context.Context, fingerprint string, window time.Duration) error {
	deadline := time.NewTimer(window)
	defer deadline.Stop()
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	last := ""
	for {
		probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		fp, err := servedCertificate(probeCtx, m.httpsPort)
		cancel()
		if err == nil && fp == fingerprint {
			return nil
		}
		if err != nil {
			last = fmt.Sprintf("端口 %d TLS 握手失败: %v", m.httpsPort, err)
		} else {
			last = fmt.Sprintf("端口 %d 仍是旧证书（%s）", m.httpsPort, shortFingerprint(fp))
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s", last)
		case <-deadline.C:
			return fmt.Errorf("%s", last)
		case <-tick.C:
		}
	}
}

func shortFingerprint(fp string) string {
	if len(fp) > 12 {
		return fp[:12]
	}
	return fp
}
