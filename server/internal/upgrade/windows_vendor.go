package upgrade

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"uvplatform.com/uvp-gb28181/internal/upgrade/resourcebundle"
	"uvplatform.com/uvp-gb28181/internal/upgrade/tlsrecovery"
)

// windowsVendorDir 是发布包里的第三方运行时目录；升级时整目录换新，但其中
// 混着客户上传的 HTTPS 证书等运行期 TLS 材料（出包时已从包内删掉）。
const windowsVendorDir = "vendor"

// windowsVendorTLSFiles 是 vendor 下必须跨升级保留的 TLS 文件（相对安装根）。
// ⛔ 替换整个 vendor 会把它们删掉，随后控制脚本用包内自签证书补位 ⇒
//
//	客户上传的真证书永久丢失，HTTPS 回落成自签证书。
var windowsVendorTLSFiles = []struct {
	rel  string
	perm os.FileMode
}{
	{rel: tlsrecovery.NginxCertPath, perm: 0o644},
	{rel: tlsrecovery.NginxKeyPath, perm: 0o600},
	{rel: tlsrecovery.ZLMPEMPath, perm: 0o600},
}

// replaceWindowsVendor 用新包的 vendor 替换现场 vendor，但把现场已有的 TLS
// 材料（客户上传的证书/私钥与 ZLM 合并 PEM）原样保住；现场没有的（全新安装）
// 则保留新包内容。新包永远不带这些文件，所以不会与客户证书冲突。
func replaceWindowsVendor(packageVendor, liveVendor, root string) error {
	type savedFile struct {
		rel  string
		data []byte
		perm os.FileMode
	}
	var saved []savedFile
	for _, item := range windowsVendorTLSFiles {
		path := filepath.Join(root, filepath.FromSlash(item.rel))
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("read %s before vendor replacement: %w", item.rel, err)
		}
		saved = append(saved, savedFile{rel: item.rel, data: data, perm: item.perm})
	}
	if err := resourcebundle.ReplacePath(packageVendor, liveVendor); err != nil {
		return err
	}
	for _, item := range saved {
		target := filepath.Join(root, filepath.FromSlash(item.rel))
		if err := writeFileAtomically(target, item.data, item.perm); err != nil {
			return fmt.Errorf("restore %s after vendor replacement: %w", item.rel, err)
		}
	}
	return nil
}
