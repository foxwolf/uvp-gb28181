// Package resourcebundle 划分绿色包安装目录 resource/ 里「程序自带产物」与「客户数据」：
// 升级或自愈时只替换程序条目（网页、IP 库、数据库基线、内置证书），
// 永远保留 resource/public/uploads 下客户上传的数据（内置 seed/ 仍随包更新）。
//
// 单独成包（只依赖标准库）的原因：升级助手（internal/upgrade）与首次运行辅助
// uvp-setup 都要用它，而 uvp-setup 由控制脚本在每次启动时调用，不能把 upgrade 包
// 那套 sqlite / viper 依赖带进它的二进制。
package resourcebundle

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ResourceDirName 是安装根下混放程序产物与用户数据的目录名。
const ResourceDirName = "resource"

// Entries 枚举 dir/resource 下应当随发布包更新的条目，返回相对 dir 的路径。
// resource 不存在时返回空。
//
// 规则：
//   - resource/public 下除 uploads 外的条目全部纳入（前端产物）；
//   - resource/public/uploads 只纳入 seed（内置头像种子），其余是用户数据；
//   - resource 下其它条目（cert、ipdb、baseline 等）全部纳入。
func Entries(dir string) ([]string, error) {
	resourceDir := filepath.Join(dir, ResourceDirName)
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
			entries = append(entries, filepath.Join(ResourceDirName, name))
			continue
		}
		publicItems, err := os.ReadDir(filepath.Join(resourceDir, name))
		if err != nil {
			return nil, fmt.Errorf("read resource/public directory: %w", err)
		}
		for _, child := range publicItems {
			childName := child.Name()
			if childName != "uploads" || !child.IsDir() {
				entries = append(entries, filepath.Join(ResourceDirName, name, childName))
				continue
			}
			uploadsItems, err := os.ReadDir(filepath.Join(resourceDir, name, childName))
			if err != nil {
				return nil, fmt.Errorf("read resource/public/uploads directory: %w", err)
			}
			for _, upload := range uploadsItems {
				if upload.Name() == "seed" {
					entries = append(entries, filepath.Join(ResourceDirName, name, childName, upload.Name()))
				}
			}
		}
	}
	sort.Strings(entries)
	return entries, nil
}

// Snapshot 把当前安装的 resource 程序条目快照到 snapshotRoot，供回滚恢复。
// uploads 下的用户文件不进快照。
func Snapshot(root, snapshotRoot string) error {
	entries, err := Entries(root)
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
		if err := CopyPath(source, filepath.Join(snapshotRoot, rel)); err != nil {
			return fmt.Errorf("snapshot %s: %w", rel, err)
		}
	}
	return nil
}

// Activate 用新包替换现场 resource 的程序条目（移动语义，候选包的 resource 会被消耗），
// 保留 uploads 用户数据。升级助手的 Activate 阶段使用。
func Activate(packageRoot, root string) error {
	entries, err := Entries(packageRoot)
	if err != nil {
		return err
	}
	for _, rel := range entries {
		target := filepath.Join(root, rel)
		if !isWithin(root, target) {
			return fmt.Errorf("resource entry %q escapes installation root", rel)
		}
		if err := ReplacePath(filepath.Join(packageRoot, rel), target); err != nil {
			return fmt.Errorf("replace %s: %w", rel, err)
		}
	}
	return nil
}

// Restore 把 resource 从快照还原：先删掉新版引入、旧版没有的条目，再把旧版条目搬回去。
// 用户上传文件与运行时产物（如 area/）原样不动。
func Restore(root, snapshotRoot string) error {
	current, err := Entries(root)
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
	snapshotEntries, err := Entries(snapshotRoot)
	if err != nil {
		return err
	}
	for _, rel := range snapshotEntries {
		if err := ReplacePath(filepath.Join(snapshotRoot, rel), filepath.Join(root, rel)); err != nil {
			return fmt.Errorf("restore %s: %w", rel, err)
		}
	}
	return nil
}

// ReplacePath swaps target with source. Windows cannot rename over an existing
// directory or a locked file, so the old entry is removed first; the caller has
// already validated that the new entry extracted cleanly.
func ReplacePath(source, target string) error {
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if err := os.Rename(source, target); err != nil {
		return err
	}
	return nil
}

// CopyPath copies a file or a whole directory tree.
func CopyPath(source, destination string) error {
	info, err := os.Stat(source)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return copyTree(source, destination)
	}
	return copyFile(source, destination)
}

// CopyFileFromPath copies a single file.
func CopyFileFromPath(source, destination string) error {
	return copyFile(source, destination)
}

func copyTree(source, destination string) error {
	return filepath.Walk(source, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		target := filepath.Join(destination, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported resource entry %q", rel)
		}
		return copyFile(path, target)
	})
}

func copyFile(source, destination string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	written, err := io.Copy(out, in)
	if err != nil {
		_ = out.Close()
		return err
	}
	if written != info.Size() {
		_ = out.Close()
		return io.ErrShortWrite
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func isWithin(root, path string) bool {
	root, path = filepath.Clean(root), filepath.Clean(path)
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// releaseIdentity 是 version.json 里与升级一致性相关的字段。
type releaseIdentity struct {
	Version string `json:"version"`
	BuildID string `json:"build_id"`
}

// resourceSyncMarker 记录某个 build_id 的 resource 已经自愈同步过，避免每次启动都重复拷贝。
type resourceSyncMarker struct {
	Version  string `json:"version"`
	BuildID  string `json:"build_id"`
	SyncedAt string `json:"synced_at"`
}

const syncMarkerName = "resource-sync.json"

// taskIdentity 是 tasks.json 里用于匹配候选包归属的字段。
type taskIdentity struct {
	TaskID    string `json:"task_id"`
	Version   string `json:"version"`
	BuildID   string `json:"build_id"`
	UpdatedAt string `json:"updated_at"`
}

// SyncFromCandidate 在服务启动时兜底修复「升级后前端仍是旧版」：
//
// ⛔ 执行升级的是客户机上当时安装的 uvp-updater。若它还是旧版本（没有 resource
// 按条目合并的逻辑），升级时会把整个 resource 当持久目录跳过 —— 后端换了新版本，
// 网页文件却留在旧版本，页面一直提示「前端与服务端不一致」。新助手要等下一次
// 启动才能换上，所以不能只靠助手侧修复。
//
// 升级助手在 Migrate 阶段会把升级包解压到 <state>/candidate/<taskID>/ 下，
// 但 Activate 会把候选包顶层的 version.json 搬进安装根（旧助手跳过 resource，
// 所以 candidates 里只剩 resource 目录）⇒ 不能只靠候选包里的 version.json 认版本。
// 这里以 <state>/tasks.json 的任务记录（task_id/version/build_id）匹配当前安装根
// version.json，把对应候选包的 resource 程序条目复制到安装根（保留 uploads 用户
// 数据）；兼容候选包仍带 version.json 的情况。成功后写 <state>/resource-sync.json
// 标记，同一 build_id 不再重复同步。
func SyncFromCandidate(root, state string) (bool, error) {
	if state == "" {
		state = filepath.Join(root, "updater-state")
	}
	current, ok, err := readIdentity(root)
	if err != nil {
		return false, err
	}
	if !ok || current.Version == "" {
		return false, nil
	}
	markerPath := filepath.Join(state, syncMarkerName)
	if marker, ok := readSyncMarker(markerPath); ok &&
		marker.Version == current.Version && marker.BuildID == current.BuildID {
		return false, nil
	}

	roots := taskCandidateRoots(state, current)
	// 兼容候选包仍保留 version.json 的情况（未激活/未来保留身份文件）。
	if candidates, err := os.ReadDir(filepath.Join(state, "candidate")); err == nil {
		for _, candidate := range candidates {
			if !candidate.IsDir() {
				continue
			}
			packageRoot, err := candidatePackageRoot(filepath.Join(state, "candidate", candidate.Name()))
			if err != nil {
				continue
			}
			identity, ok, err := readIdentity(packageRoot)
			if err != nil || !ok {
				continue
			}
			if identity.Version != current.Version || identity.BuildID != current.BuildID {
				continue
			}
			roots = append(roots, packageRoot)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("read upgrade candidates: %w", err)
	}

	for _, packageRoot := range roots {
		entries, err := Entries(packageRoot)
		if err != nil {
			return false, err
		}
		if len(entries) == 0 {
			continue
		}
		if err := copyActivate(packageRoot, root); err != nil {
			return false, err
		}
		marker := resourceSyncMarker{
			Version:  current.Version,
			BuildID:  current.BuildID,
			SyncedAt: time.Now().UTC().Format(time.RFC3339),
		}
		if err := writeSyncMarker(markerPath, marker); err != nil {
			return true, err
		}
		return true, nil
	}
	return false, nil
}

// taskCandidateRoots 按 tasks.json 的任务记录（version + build_id 与当前安装根
// 一致）解析候选包目录，最新的任务优先。tasks.json 缺失或损坏时返回空。
func taskCandidateRoots(state string, current releaseIdentity) []string {
	data, err := os.ReadFile(filepath.Join(state, "tasks.json"))
	if err != nil {
		return nil
	}
	var tasks []taskIdentity
	if err := json.Unmarshal(data, &tasks); err != nil {
		return nil
	}
	sort.SliceStable(tasks, func(i, j int) bool {
		return tasks[i].UpdatedAt > tasks[j].UpdatedAt
	})
	var roots []string
	for _, task := range tasks {
		if task.TaskID == "" || task.Version != current.Version || task.BuildID != current.BuildID {
			continue
		}
		if filepath.Base(task.TaskID) != task.TaskID || task.TaskID == "." || task.TaskID == ".." {
			continue
		}
		directory := filepath.Join(state, "candidate", task.TaskID)
		packageRoot, err := candidatePackageRoot(directory)
		if err != nil {
			continue
		}
		if !isWithin(state, packageRoot) {
			continue
		}
		roots = append(roots, packageRoot)
	}
	return roots
}

// copyActivate 与 Activate 语义相同，但复制而不是移动候选包里的文件，
// 保留候选包内容供升级助手后续校验/重试使用。
func copyActivate(packageRoot, root string) error {
	entries, err := Entries(packageRoot)
	if err != nil {
		return err
	}
	for _, rel := range entries {
		source := filepath.Join(packageRoot, rel)
		target := filepath.Join(root, rel)
		if !isWithin(root, target) {
			return fmt.Errorf("resource entry %q escapes installation root", rel)
		}
		staged := target + ".uvp-sync"
		if err := os.RemoveAll(staged); err != nil {
			return fmt.Errorf("clear staged %s: %w", rel, err)
		}
		if err := CopyPath(source, staged); err != nil {
			_ = os.RemoveAll(staged)
			return fmt.Errorf("stage %s: %w", rel, err)
		}
		if err := ReplacePath(staged, target); err != nil {
			_ = os.RemoveAll(staged)
			return fmt.Errorf("sync %s: %w", rel, err)
		}
	}
	return nil
}

// candidatePackageRoot 解析候选任务目录里的包根：
// 升级包只有一个顶层目录（uvp-gb28181/）时进入它，否则目录本身就是包根。
func candidatePackageRoot(directory string) (string, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return "", err
	}
	packageRoot := directory
	if len(entries) == 1 && entries[0].IsDir() {
		packageRoot = filepath.Join(directory, entries[0].Name())
	}
	if !isWithin(directory, packageRoot) {
		return "", errors.New("candidate package root escapes task directory")
	}
	return packageRoot, nil
}

func readIdentity(dir string) (releaseIdentity, bool, error) {
	data, err := os.ReadFile(filepath.Join(dir, "version.json"))
	if errors.Is(err, os.ErrNotExist) {
		return releaseIdentity{}, false, nil
	}
	if err != nil {
		return releaseIdentity{}, false, fmt.Errorf("read %s version.json: %w", dir, err)
	}
	var identity releaseIdentity
	if err := json.Unmarshal(data, &identity); err != nil {
		return releaseIdentity{}, false, fmt.Errorf("decode %s version.json: %w", dir, err)
	}
	return identity, true, nil
}

func readSyncMarker(path string) (resourceSyncMarker, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return resourceSyncMarker{}, false
	}
	var marker resourceSyncMarker
	if err := json.Unmarshal(data, &marker); err != nil {
		return resourceSyncMarker{}, false
	}
	return marker, true
}

func writeSyncMarker(path string, marker resourceSyncMarker) error {
	data, err := json.Marshal(marker)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
