package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// runZLMRecordPath 把 ZLM 的**录像落盘目录**钉到安装根的持久区
// （<根>/data/zlm-recordings），并保证 ZLM 的 downloadFile 接口能读到它。
//
//	uvp-setup zlm-record-path --root <安装根>
//
// ⛔⛔ 为什么必须有它（2026-12-06 线上事故）：绿色包启动 ZLM 时 cwd 是
// `releases/<sha>/vendor/zlm`，配置里 `mp4_save_path=./www` 是**相对 cwd** 的
// ⇒ 录像写进 `releases/<sha>/vendor/zlm/www/record/…`，而 hook 回传、库里存的是
// **绝对路径**。升级换 release 之后：
//   - 旧路径不再落在 ZLM 的下载根内 ⇒ downloadFile 报
//     "You can not download files outside the root directory" ⇒ 云端录像 502；
//   - 更狠的是升级只保留 2 个版本，第三次升级把旧 release 整目录删掉 ⇒
//     **录像文件物理消失**。
//
// ⇒ 落盘目录必须在「升级不换」的持久区（data/），下载根也要跟着指过去。
//
// 历史包袱：Compose/旧打包形态用的是 `[record] filePath`（仍按老逻辑迁移+软链），
// 绿色包用的是 `[protocol] mp4_save_path` + `[api] downloadRoot`。两种都要管。
func runZLMRecordPath(args []string) error {
	fs := newFlagSet("zlm-record-path")
	root := fs.String("root", "", "安装根目录（迁移阶段可为候选目录）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !filepath.IsAbs(*root) {
		return errors.New("录像路径迁移需要绝对安装目录")
	}
	// 迁移候选目录通过 config/ 软链接共享原安装根。
	configDir, err := filepath.EvalSymlinks(filepath.Join(*root, "config"))
	if errors.Is(err, os.ErrNotExist) {
		// 还没有 config/（空目录、或包不完整）：没有配置可改，交给启动脚本的
		// ensure_zlm_ini 种子之后再跑一遍即可。⛔ 不能在这里失败——否则
		// 一个没配好的目录会让整套平台起不来。
		return nil
	}
	if err != nil {
		return err
	}
	installRoot := filepath.Dir(configDir)
	activeRoot := installRoot
	if _, err := os.Lstat(filepath.Join(installRoot, "current")); err == nil {
		activeRoot, err = filepath.EvalSymlinks(filepath.Join(installRoot, "current"))
		if err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	vendor := filepath.Join(activeRoot, "vendor", "zlm")
	config := filepath.Join(configDir, "zlm.ini")
	if _, err := os.Stat(config); errors.Is(err, os.ErrNotExist) {
		legacy, err := os.ReadFile(filepath.Join(vendor, "config.ini"))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := os.WriteFile(config, legacy, 0644); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	return preserveZLMRecordPath(installRoot, vendor, config)
}

// recordStorageDir 是录像的持久落盘目录：与 data/uvp.db 同级，升级不换。
func recordStorageDir(installRoot string) string {
	return filepath.Join(installRoot, "data", "zlm-recordings")
}

// preserveZLMRecordPath 幂等地把配置改成「录像落在持久区 + 下载根覆盖它」。
//
// ⛔ 幂等是硬要求：它在每次 start 和每次升级的 migrate 阶段都会被调用，
// 第二次跑必须一个字节都不改（否则每次启动都刷 mtime、现场会以为配置被动过）。
func preserveZLMRecordPath(root, vendor, config string) error {
	raw, err := os.ReadFile(config)
	if err != nil {
		return err
	}
	eol := detectEOL(string(raw))
	lines := splitLines(string(raw), eol)
	before := strings.Join(lines, eol)

	target := recordStorageDir(root)

	// ⛔ 顺序要紧：旧形态是「整体 rename 到 target」，必须先搬再建目录，
	//   否则 target 已存在会让搬迁判定为"无法安全合并"。
	recordDirs, err := migrateLegacyRecordPath(root, vendor, target, lines)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		// ⛔ 建不出目录就别改配置：改了等于让 ZLM 往一个写不进去的地方录
		//（录不了还看不出来）。留原值至少还能录，且不阻塞整套平台启动。
		warn("ZLM 录像持久目录创建失败（%s），录像目录保持原值：%v", target, err)
		return nil
	}

	dir, err := pinMP4SavePath(vendor, target, &lines)
	if err != nil {
		return err
	}
	if dir != "" {
		recordDirs = append(recordDirs, dir)
	}

	if err := ensureDownloadRoot(root, vendor, recordDirs, lines); err != nil {
		return err
	}

	after := strings.Join(lines, eol)
	if after == before {
		return nil
	}
	return writeFileAtomic(config, after, 0o644)
}

// migrateLegacyRecordPath 处理 `[record] filePath`（Compose/旧打包形态）。
// 录像还在程序目录里就整体搬到持久区，并留一条软链接给回滚后的旧版 ZLM 用。
func migrateLegacyRecordPath(root, vendor, target string, lines []string) ([]string, error) {
	value, ok := readINIScalar(lines, "record", "filePath")
	if !ok || strings.TrimSpace(value) == "" {
		return nil, nil
	}
	source := filepath.Clean(value)
	if !filepath.IsAbs(source) {
		source = filepath.Join(vendor, source)
	}
	if resolved, err := filepath.EvalSymlinks(source); err == nil && resolved != source {
		// 已挂载到持久卷的目录无需移动，直接保留真实绝对路径。
		source = resolved
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	// Absolute operator-managed storage outside the release already survives upgrades.
	activeRoot := filepath.Dir(filepath.Dir(vendor))
	if activeRoot != root && recordPathWithin(activeRoot, source) && !recordPathWithin(vendor, source) {
		return nil, errors.New("录像目录位于旧版本程序目录中，请先迁移至独立持久目录")
	}
	if filepath.IsAbs(value) && value == source && !recordPathWithin(vendor, source) {
		return []string{source}, nil
	}
	if recordPathWithin(vendor, source) {
		if source == vendor {
			return nil, errors.New("ZLM 录像路径不能是程序目录")
		}
		if err := moveZLMRecordings(source, target); err != nil {
			return nil, err
		}
	}
	if _, err := replaceINIScalar(lines, "record", "filePath", target); err != nil {
		return nil, err
	}
	note("ZLM 录像目录已固定为 %s", target)
	return []string{target}, nil
}

// pinMP4SavePath 把绿色包的 `[protocol] mp4_save_path` 从「相对程序目录」
// 改成绝对持久目录，返回**该配置实际指向的**录像目录。
//
// ⛔ 只改「落在程序目录里」的值：现场若自己指了别的绝对盘（大容量存储），
// 那是他的选择，改了等于把人家的盘拔掉 —— 只把它收进下载根。
func pinMP4SavePath(vendor, target string, lines *[]string) (string, error) {
	value, ok := readINIScalar(*lines, "protocol", "mp4_save_path")
	if !ok {
		// 老现场那份可能是手抄的、少了这个键：ZLM 缺键会退回内置默认 `./www`
		//（照样落在版本目录里）⇒ 段还在就把它补上，段不在就别硬造。
		updated, inserted := insertINIScalar(*lines, "protocol", "mp4_save_path", target)
		if !inserted {
			return "", nil
		}
		*lines = updated
		note("ZLM 配置补上录像保存目录：%s", target)
		return target, nil
	}
	current := filepath.Clean(strings.TrimSpace(value))
	if !filepath.IsAbs(current) {
		current = filepath.Join(vendor, current)
	}
	if resolved, err := filepath.EvalSymlinks(current); err == nil {
		current = resolved
	}
	if !recordPathWithin(vendor, current) {
		return current, nil
	}
	changed, err := replaceINIScalar(*lines, "protocol", "mp4_save_path", target)
	if err != nil {
		return "", err
	}
	if changed {
		note("ZLM 录像保存目录已固定为 %s（不再随版本目录变化）", target)
	}
	return target, nil
}

// ensureDownloadRoot 保证 `[api] downloadRoot` 覆盖录像目录。
//
// ⛔⛔ 这是「播不出来」的直接闸门：ZLM 的 downloadFile 只肯读 downloadRoot 下的
// 文件（不是 rootPath！rootPath 管静态资源，改动它会连带暴露别的文件）。
// 它是**多目录**配置，分号分隔 ⇒ 录像目录 + 历史 releases 目录可以并存。
//
// 历史 releases 目录仍然列进去：修好之前的录像物理上还在旧版本目录里，
// 列进来至少还能播（升级保留 2 个版本），等它们被清理后自然失效。
func ensureDownloadRoot(root, vendor string, recordDirs []string, lines []string) error {
	existing, ok := readINIScalar(lines, "api", "downloadRoot")
	if !ok {
		return nil
	}
	merged := mergeDownloadRoots(existing, vendor, root, recordDirs)
	if merged == strings.TrimSpace(existing) {
		return nil
	}
	if _, err := replaceINIScalar(lines, "api", "downloadRoot", merged); err != nil {
		return err
	}
	note("ZLM 下载根已包含录像目录：%s", merged)
	return nil
}

// mergeDownloadRoots 合并下载根：
//   - 丢掉落在程序目录里的相对项（`./www` 就是这个问题的源头），
//   - 保留现场自定义的绝对目录，
//   - 录像目录排最前，历史 releases 目录排最后。
func mergeDownloadRoots(existing, vendor, root string, recordDirs []string) string {
	seen := map[string]bool{}
	var kept []string
	add := func(p string) {
		p = filepath.Clean(p)
		if p == "." || p == string(os.PathSeparator) || seen[p] {
			return
		}
		seen[p] = true
		kept = append(kept, p)
	}
	for _, dir := range recordDirs {
		if strings.TrimSpace(dir) != "" {
			add(dir)
		}
	}
	for _, item := range strings.Split(existing, ";") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if !filepath.IsAbs(item) {
			item = filepath.Join(vendor, item)
			if recordPathWithin(vendor, item) {
				continue // 程序目录内的默认值：正是要被换掉的
			}
		}
		add(item)
	}
	if info, err := os.Stat(filepath.Join(root, "releases")); err == nil && info.IsDir() {
		add(filepath.Join(root, "releases"))
	}
	return strings.Join(kept, ";")
}

func recordPathWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// insertINIScalar 在**已存在**的段末尾追加一个键（段不存在则不动手）。
// 返回新行与是否真的插入了 —— ⛔ 插入会改变行长，不能原地 copy：
// 调用方必须用返回值替换自己的 lines。
func insertINIScalar(lines []string, section, key, value string) ([]string, bool) {
	start := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == "["+section+"]" {
			start = i
			break
		}
	}
	if start < 0 {
		return lines, false
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			end = i
			break
		}
	}
	last := start
	for i := start + 1; i < end; i++ {
		if strings.TrimSpace(lines[i]) != "" {
			last = i
		}
	}
	out := make([]string, 0, len(lines)+1)
	out = append(out, lines[:last+1]...)
	out = append(out, key+"="+value)
	out = append(out, lines[last+1:]...)
	return out, true
}

// writeFileAtomic 先写临时文件再 rename：升级过程中被中断也不会留下半份配置。
// ⛔ 权限沿用原文件：现场那份可能是 0600（ZLM secret 就在里面），
// 不能因为改一行配置就把它放宽到 0644。
func writeFileAtomic(path, content string, fallback os.FileMode) error {
	perm := fallback
	if info, err := os.Stat(path); err == nil {
		perm = info.Mode().Perm()
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".zlm-record-path-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.WriteString(content); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Chmod(file.Name(), perm); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func moveZLMRecordings(source, target string) error {
	info, err := os.Lstat(source)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(source)
		if err == nil && resolved == target {
			return nil
		}
		return fmt.Errorf("请将 ZLM 录像软链接 %s 配置为实际绝对路径后再升级", source)
	}
	if !info.IsDir() {
		return fmt.Errorf("ZLM 录像路径不是目录：%s", source)
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("ZLM 录像持久目录已存在，无法安全合并：%s", target)
	}
	if err := os.Rename(source, target); err != nil {
		return fmt.Errorf("迁移 ZLM 录像目录: %w", err)
	}
	// 保留旧发布目录的路径，供升级回滚时旧版 ZLM 使用。
	if err := os.Symlink(target, source); err != nil {
		return errors.Join(err, os.Rename(target, source))
	}
	return nil
}
