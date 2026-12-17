// Package tlsrecovery 在 Windows 绿色包升级后兜底恢复客户上传的 HTTPS 证书。
//
// 背景：旧版升级助手替换整个 vendor 目录时，会把客户在页面里上传的真证书
// （vendor/nginx/conf/uvp.crt / uvp.key，以及据此合成的 vendor/zlm/uvp-ssl.pem）
// 一起删掉；控制脚本随后发现证书缺失，就把包内自签证书拷回去 ⇒ 升级后
// HTTPS 回落成自签证书。客户机上执行升级的是当时安装的旧助手，新助手的
// 逻辑要下次升级才生效，所以必须由新版本启动时从这次升级的备份快照
// （updater-state/backups/<taskID>/program/vendor/...）把客户证书找回来。
//
// 单独成包（只依赖标准库）的原因：uvp-setup 每次启动都会调用它，不能把
// upgrade 包那套 sqlite / viper 依赖带进它的二进制。
package tlsrecovery

import (
	"bytes"
	"crypto/tls"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// 证书与私钥在绿色包里的固定路径（相对安装根）。
const (
	NginxCertPath = "vendor/nginx/conf/uvp.crt"
	NginxKeyPath  = "vendor/nginx/conf/uvp.key"
	ZLMPEMPath    = "vendor/zlm/uvp-ssl.pem"
	// 包内自带的默认自签证书（与 Linux 版共用同一份资产，跨版本稳定）。
	BundledCertPath = "resource/cert/uvp.crt"
	BundledKeyPath  = "resource/cert/uvp.key"
)

type candidate struct {
	crt     []byte
	key     []byte
	updated time.Time
}

// RestoreFromBackup 检查现场证书是否已被重置成包内自签证书（或缺失），若是则从
// 升级备份快照里找回客户上传过的证书（新备份优先），并同步合成 ZLM 的合并
// PEM。当前现场已经是非内置证书（客户上传或此前已恢复）时保持不动。
//
// 返回值 restored 表示本次是否真的写了文件。
func RestoreFromBackup(root, state string) (bool, error) {
	if root == "" {
		return false, errors.New("installation root is required")
	}
	if state == "" {
		state = filepath.Join(root, "updater-state")
	}
	bundledCrt, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(BundledCertPath)))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read bundled certificate: %w", err)
	}
	bundledKey, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(BundledKeyPath)))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read bundled private key: %w", err)
	}

	liveCrt, crtErr := os.ReadFile(filepath.Join(root, filepath.FromSlash(NginxCertPath)))
	liveKey, keyErr := os.ReadFile(filepath.Join(root, filepath.FromSlash(NginxKeyPath)))
	livePresent := crtErr == nil && keyErr == nil
	if livePresent && !(bytes.Equal(liveCrt, bundledCrt) && bytes.Equal(liveKey, bundledKey)) {
		// 现有证书不是包内自签证书：尊重现场（客户上传或之前已恢复的）。
		return false, nil
	}
	if (crtErr != nil && !errors.Is(crtErr, os.ErrNotExist)) || (keyErr != nil && !errors.Is(keyErr, os.ErrNotExist)) {
		// 读不到现有文件且不是"不存在"（例如权限问题）时不贸然覆盖。
		return false, nil
	}

	candidates, err := backupCandidates(state, bundledCrt, bundledKey)
	if err != nil {
		return false, err
	}
	if len(candidates) == 0 {
		return false, nil
	}
	found := candidates[0]
	if err := atomicWrite(filepath.Join(root, filepath.FromSlash(NginxCertPath)), found.crt, 0o644); err != nil {
		return false, fmt.Errorf("restore nginx certificate: %w", err)
	}
	if err := atomicWrite(filepath.Join(root, filepath.FromSlash(NginxKeyPath)), found.key, 0o600); err != nil {
		return false, fmt.Errorf("restore nginx private key: %w", err)
	}
	// ZLM 只认「私钥 + 证书合一」的单文件 PEM（先私钥后证书，顺序不能反）。
	zlmDir := filepath.Dir(filepath.Join(root, filepath.FromSlash(ZLMPEMPath)))
	if info, err := os.Stat(zlmDir); err == nil && info.IsDir() {
		combined := append(append([]byte{}, found.key...), '\n')
		combined = append(combined, found.crt...)
		if err := atomicWrite(filepath.Join(root, filepath.FromSlash(ZLMPEMPath)), combined, 0o600); err != nil {
			return true, fmt.Errorf("restore zlm certificate: %w", err)
		}
	}
	return true, nil
}

// backupCandidates 从 <state>/backups 里找出客户上传过的证书（与包内自签不同、
// 且证书与私钥能配对），按备份时间从新到旧排列。
func backupCandidates(state string, bundledCrt, bundledKey []byte) ([]candidate, error) {
	backupsDir := filepath.Join(state, "backups")
	items, err := os.ReadDir(backupsDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read upgrade backups: %w", err)
	}
	var candidates []candidate
	for _, item := range items {
		if !item.IsDir() {
			continue
		}
		name := item.Name()
		if name == "" || name == "." || name == ".." || filepath.Base(name) != name {
			continue
		}
		program := filepath.Join(backupsDir, name, "program")
		crtPath := filepath.Join(program, "vendor", "nginx", "conf", "uvp.crt")
		keyPath := filepath.Join(program, "vendor", "nginx", "conf", "uvp.key")
		crt, crtErr := os.ReadFile(crtPath)
		key, keyErr := os.ReadFile(keyPath)
		if crtErr != nil || keyErr != nil {
			continue
		}
		if bytes.Equal(crt, bundledCrt) && bytes.Equal(key, bundledKey) {
			continue // 备份里就是包内自签证书，不是客户上传的
		}
		if _, err := tls.X509KeyPair(crt, key); err != nil {
			continue // 损坏或不配对的备份不采用
		}
		updated := time.Time{}
		if info, err := os.Stat(crtPath); err == nil {
			updated = info.ModTime()
		} else if info, err := os.Stat(filepath.Join(backupsDir, name)); err == nil {
			updated = info.ModTime()
		}
		candidates = append(candidates, candidate{crt: crt, key: key, updated: updated})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].updated.After(candidates[j].updated)
	})
	return candidates, nil
}

func atomicWrite(destination string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(destination)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(destination)+".tmp-")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}()
	if err := tmp.Chmod(mode); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, destination); err != nil {
		return err
	}
	return nil
}
