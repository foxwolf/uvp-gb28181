package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// runZLMRecordPath 把 ZLM 的**录像/截图落盘目录**钉到安装根的持久区
// （<根>/data/zlm-recordings、<根>/data/zlm-snapshots），并保证 ZLM 的
// downloadFile 接口能读到它们。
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
// ⛔⛔ 覆盖边界（老板 2026-12-06 追问「用户改过的设置会不会被升级覆盖」）：
// 这一步每次启动、每次升级都会跑，所以它**绝不能把人改过的值改回去**。判定只有
// 一条：值解析后**是否落在当前版本目录里**。
//   - 落在里面（含所有相对路径 —— cwd 就是版本目录，必然落在里面）⇒ 必须改，
//     不改就是"升级即丢文件"；
//   - 落在外面（现场自己挂的大盘/独立分区）⇒ 一个字都不动，只把它收进下载根。
//
// 这与 `ini-fill`（只增不改，见 inifill.go）的分工：ini-fill 管"新键补进来"，
// 本命令管"落盘位置不能随版本走"。config/zlm.ini 是持久副本，升级根本不换它。
//
// 历史包袱：Compose/旧打包形态用的是 `[record] filePath`（仍按老逻辑迁移+软链），
// 绿色包用的是 `[protocol] mp4_save_path` + `[api] snapRoot` + `[api] downloadRoot`。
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

// snapshotStorageDir 是 ZLM 抓图的持久落盘目录。
//
// 平台「图像库」的图另存在 data/gb-device-snapshots 下（由 snapshot 服务落盘），
// 这里的 snapRoot 只是 ZLM 抓帧时的中转文件。挪进 data 有两个作用：
// ①升级后旧路径不再可写/可读（ZLM 的 http 静态根也跟着换版本目录）；
// ②不再堆在版本目录里随升级一起被删，也不会被当成静态文件对外暴露。
func snapshotStorageDir(installRoot string) string {
	return filepath.Join(installRoot, "data", "zlm-snapshots")
}

// preserveZLMRecordPath 幂等地把配置改成「录像/截图落在持久区 + 下载根覆盖录像」。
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

	var recordDirs []string

	// 1) 旧形态 [record] filePath：整目录搬到持久区。
	// ⛔ 顺序要紧：「整体 rename 到 target」必须先搬再建目录，
	//   否则 target 已存在会让搬迁判定为"无法安全合并"。
	legacy, err := migrateLegacyRecordPath(root, vendor, recordStorageDir(root), lines)
	if err != nil {
		return err
	}
	recordDirs = append(recordDirs, legacy...)

	// 2) 绿色包的录像落盘目录。
	dir, err := pinStableDir(&lines, "protocol", "mp4_save_path", vendor, recordStorageDir(root), "录像")
	if err != nil {
		return err
	}
	if dir != "" {
		recordDirs = append(recordDirs, dir)
	}

	// 3) 截图落盘目录：同一个病（默认 ./www/snap 也跟着版本目录走）。
	if _, err := pinStableDir(&lines, "api", "snapRoot", vendor, snapshotStorageDir(root), "截图"); err != nil {
		return err
	}

	// 4) 下载根：只做加法。
	if err := ensureDownloadRoot(root, vendor, recordDirs, &lines); err != nil {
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

// pinStableDir 把 [section] key 从「落在版本目录里」改成 target（持久区），
// 返回**该配置实际指向的**目录（现场自己指的绝对盘则原样返回）。
//
// ⛔ 只改「落在版本目录里」的值：现场自己指了别的绝对盘（大容量存储），
// 那是他的选择，改了等于把人家的盘拔掉 —— 只把它交给调用方收进下载根。
//
// ⛔ 返回**原值**而不是 EvalSymlinks 后的真实路径：现场若写 `/data/media`
// （软链到 /mnt/big/media），ZLM 会把录像写成 `/data/media/record/…` 并存进库；
// 下载根若拿真实路径做前缀就永远匹配不上 ⇒ 录得进、播不出。
func pinStableDir(lines *[]string, section, key, vendor, target, label string) (string, error) {
	value, ok := readINIScalar(*lines, section, key)
	if !ok {
		// 老现场那份可能是手抄的、少了这个键：ZLM 缺键会退回内置默认
		//（相对版本目录的 ./www 一类）⇒ 段还在就把它补上，段不在就别硬造。
		if err := ensureStableDir(target, label); err != nil {
			return "", nil
		}
		updated, inserted := insertINIScalar(*lines, section, key, target)
		if !inserted {
			return "", nil
		}
		*lines = updated
		note("%s目录已固定为 %s（不再随版本目录变化）", label, target)
		return target, nil
	}
	raw := strings.TrimSpace(value)
	current := filepath.Clean(raw)
	if !filepath.IsAbs(current) {
		current = filepath.Join(vendor, current)
	}
	if resolved, err := filepath.EvalSymlinks(current); err == nil {
		current = resolved
	}
	if !recordPathWithin(vendor, current) {
		return filepath.Clean(raw), nil
	}
	if err := ensureStableDir(target, label); err != nil {
		// ⛔ 建不出目录就别改配置：改了等于让 ZLM 往一个写不进去的地方录
		//（录不了还看不出来）。留原值至少还能录，且不阻塞整套平台启动。
		return "", nil
	}
	written := target
	if strings.HasSuffix(raw, "/") || strings.HasSuffix(raw, `\`) {
		// ZLM 的 snapRoot 习惯带尾斜杠，保留原风格减少现场困惑。
		written += raw[len(raw)-1:]
	}
	changed, err := replaceINIScalar(*lines, section, key, written)
	if err != nil {
		return "", err
	}
	if changed {
		note("%s目录已固定为 %s（不再随版本目录变化）", label, written)
	}
	return target, nil
}

// ensureStableDir 建持久目录；失败只告警（由调用方保留原配置）。
func ensureStableDir(dir, label string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		warn("%s持久目录创建失败（%s），保持原配置：%v", label, dir, err)
		return err
	}
	return nil
}

// ensureDownloadRoot 保证 `[api] downloadRoot` 覆盖录像目录。
//
// ⛔⛔ 这是「播不出来」的直接闸门：ZLM 的 downloadFile 只肯读 downloadRoot 下的
// 文件（不是 rootPath！rootPath 管静态资源，改动它会连带暴露别的文件）。
// 它是**多目录**配置，分号分隔 ⇒ 录像目录 + 历史 www 目录可以并存。
func ensureDownloadRoot(root, vendor string, recordDirs []string, lines *[]string) error {
	existing, ok := readINIScalar(*lines, "api", "downloadRoot")
	merged := mergeDownloadRoots(existing, vendor, root, recordDirs)
	if ok {
		if merged == strings.TrimSpace(existing) {
			return nil
		}
		if _, err := replaceINIScalar(*lines, "api", "downloadRoot", merged); err != nil {
			return err
		}
		note("ZLM 下载根已包含录像目录：%s", merged)
		return nil
	}
	// ⛔ 缺键不能当"没事"：ZLM 的内置默认仍是 ./www（版本目录）⇒ 录像挪到
	//   data/ 之后**一条都播不出来**。段在就补，段不在就不硬造。
	if updated, inserted := insertINIScalar(*lines, "api", "downloadRoot", merged); inserted {
		*lines = updated
		note("ZLM 配置补上下载根：%s", merged)
	}
	return nil
}

// mergeDownloadRoots **只做加法**：现场原有项一个字都不动（连顺序都不变），
// 只在后面补上录像目录和历史版本里还存着录像的 www 目录。
//
// ⛔⛔ 为什么不删 `./www`（2026-12-06 老板追问后改口径）：真正的问题从来不是
// 「downloadRoot 里有 ./www」，而是「它**曾经是唯一一项**」。删它既不解决问题，
// 又可能切断其它走 downloadFile 的功能；而"用户改过的设置不能被升级覆盖"是硬
// 要求 ⇒ 唯一安全的做法是**不删只加**。
func mergeDownloadRoots(existing, vendor, root string, recordDirs []string) string {
	seen := map[string]bool{}
	var kept []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		kept = append(kept, p)
	}
	for _, item := range strings.Split(existing, ";") {
		add(item)
	}
	for _, dir := range recordDirs {
		add(dir)
	}
	for _, dir := range legacyWebRoots(root) {
		add(dir)
	}
	return strings.Join(kept, ";")
}

// legacyWebRoots 列出历史版本里还存着录像的 www 目录。
//
// ⛔ 只加 `…/vendor/zlm/www`（ZLM 的静态根，录像落在它下面的 record/ 里），
// 不把整个 releases/ 列进下载根 —— 那会把 MediaServer 二进制、配置模板
// 一起暴露成可下载文件。
func legacyWebRoots(root string) []string {
	entries, err := os.ReadDir(filepath.Join(root, "releases"))
	if err != nil {
		return nil
	}
	var dirs []string
	for _, entry := range entries {
		// ⛔ ReadDir 的 IsDir() 对符号链接返回 false ⇒ current 自动跳过。
		if !entry.IsDir() {
			continue
		}
		www := filepath.Join(root, "releases", entry.Name(), "vendor", "zlm", "www")
		if !hasAnyMediaDir(www) {
			continue
		}
		dirs = append(dirs, www)
	}
	return dirs
}

// hasAnyMediaDir 判断 www 下是否真的落过录像或截图：只给有内容的目录授权，
// 避免把每个空壳 release 都写进配置。
func hasAnyMediaDir(www string) bool {
	for _, sub := range []string{"record", "snap"} {
		if info, err := os.Stat(filepath.Join(www, sub)); err == nil && info.IsDir() {
			return true
		}
	}
	return false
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
