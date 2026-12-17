package upgrade

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// Windows 绿色包是「原地覆盖」安装：升级把安装根下的程序条目整块换成新包。
//
// ⛔⛔ resource/ 不能当持久目录整块跳过（2026-12-17 客户现场踩到）：
//   - 前端静态产物（index.html、static/、easyplayer/、map-styles/、css/、share.html）就在
//     resource/public 下，跳过 resource 的后果是「后端升到新版、网页还是旧版」，
//     界面一直报「前端与服务端不一致」，点刷新也只是重新拿同一份旧文件；
//   - 但 resource/public/uploads 是客户上传的快照 / 固件 / 头像，不能删；
//   - resource/cert、resource/ipdb、resource/baseline 是包内自带的种子（真证书在
//     vendor/nginx/conf，不在 resource 里），应当随包换新。
//
// 所以 resource 按条目处理：除 public/uploads 下用户数据外全部替换，
// uploads 里只有内置的 seed/ 随包更新。
const windowsResourceDir = "resource"

// windowsResourceEntries 枚举 dir/resource 下应当随发布包更新的条目，
// 返回相对 dir 的路径（用 filepath.Join 拼接）。resource 不存在时返回空。
//
// 规则：
//   - resource/public 下除 uploads 外的条目全部纳入（前端产物）；
//   - resource/public/uploads 只纳入 seed（内置头像种子），其余是用户数据；
//   - resource 下其它条目（cert、ipdb、baseline 等）全部纳入。
func windowsResourceEntries(dir string) ([]string, error) {
	resourceDir := filepath.Join(dir, windowsResourceDir)
	items, err := os.ReadDir(resourceDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read resource directory: %w", err)
	}
	var entries []string
	for _, item := range items {
		name := item.Name()
		if name != "public" || !item.IsDir() {
			entries = append(entries, filepath.Join(windowsResourceDir, name))
			continue
		}
		publicItems, err := os.ReadDir(filepath.Join(resourceDir, name))
		if err != nil {
			return nil, fmt.Errorf("read resource/public directory: %w", err)
		}
		for _, child := range publicItems {
			childName := child.Name()
			if childName != "uploads" || !child.IsDir() {
				entries = append(entries, filepath.Join(windowsResourceDir, name, childName))
				continue
			}
			uploadsItems, err := os.ReadDir(filepath.Join(resourceDir, name, childName))
			if err != nil {
				return nil, fmt.Errorf("read resource/public/uploads directory: %w", err)
			}
			for _, upload := range uploadsItems {
				if upload.Name() == "seed" {
					entries = append(entries, filepath.Join(windowsResourceDir, name, childName, upload.Name()))
				}
			}
		}
	}
	sort.Strings(entries)
	return entries, nil
}

// snapshotWindowsResource 把当前安装的 resource 程序条目快照到 backupRoot，
// 供 Rollback 恢复旧前端 / 旧 ipdb / 旧 baseline。uploads 下的用户文件不进快照。
func snapshotWindowsResource(root, snapshotRoot string) error {
	entries, err := windowsResourceEntries(root)
	if err != nil {
		return err
	}
	for _, rel := range entries {
		source := filepath.Join(root, rel)
		if _, err := os.Stat(source); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return fmt.Errorf("stat %s: %w", rel, err)
		}
		if err := copyPath(source, filepath.Join(snapshotRoot, rel)); err != nil {
			return fmt.Errorf("snapshot %s: %w", rel, err)
		}
	}
	return nil
}

// activateWindowsResource 用新包替换现场 resource 的程序条目，保留 uploads 用户数据。
func activateWindowsResource(packageRoot, root string) error {
	entries, err := windowsResourceEntries(packageRoot)
	if err != nil {
		return err
	}
	for _, rel := range entries {
		target := filepath.Join(root, rel)
		if !isWithin(root, target) {
			return fmt.Errorf("resource entry %q escapes installation root", rel)
		}
		if err := replacePath(filepath.Join(packageRoot, rel), target); err != nil {
			return fmt.Errorf("replace %s: %w", rel, err)
		}
	}
	return nil
}

// restoreWindowsResource 把 resource 从快照还原：先删掉新版引入、旧版没有的条目，
// 再把旧版条目搬回去。用户上传文件与运行时产物（如 area/）原样不动。
func restoreWindowsResource(root, snapshotRoot string) error {
	current, err := windowsResourceEntries(root)
	if err != nil {
		return err
	}
	for _, rel := range current {
		if _, err := os.Lstat(filepath.Join(snapshotRoot, rel)); errors.Is(err, os.ErrNotExist) {
			if removeErr := os.RemoveAll(filepath.Join(root, rel)); removeErr != nil {
				return fmt.Errorf("remove new resource entry %s: %w", rel, removeErr)
			}
		} else if err != nil {
			return fmt.Errorf("stat resource snapshot %s: %w", rel, err)
		}
	}
	snapshotEntries, err := windowsResourceEntries(snapshotRoot)
	if err != nil {
		return err
	}
	for _, rel := range snapshotEntries {
		if err := replacePath(filepath.Join(snapshotRoot, rel), filepath.Join(root, rel)); err != nil {
			return fmt.Errorf("restore %s: %w", rel, err)
		}
	}
	return nil
}
