//go:build windows

package upgrade

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// persistentEntries are the installation-root children the upgrade must never
// replace. They hold the customer's configuration, data, logs and the helper's
// own task state; every other top-level entry belongs to the release payload.
//
// resource/ 不在这里：它混着程序自带的前端产物与客户上传的数据，
// 由 windows_resource.go 按条目合并（uploads 下除 seed 外保留）。
var persistentEntries = map[string]struct{}{
	"config":           {},
	"data":             {},
	"logs":             {},
	"run":              {},
	"updater":          {},
	"updater-gate":     {},
	"updater-state":    {},
	"updater-progress": {},
}

// helperEntry is the one persistent directory that still has to move forward:
// the helper binary itself ships with every release. It cannot be replaced in
// place while the helper is running (Windows locks the image), so the new image
// is staged as a sidecar and the control script swaps it on the next start.
// 常量与落盘动作在 helper_update.go 里（与 Unix 共用）。

// WindowsStandaloneAdapter upgrades a green-package Windows installation in
// place.
//
// The Unix adapter relies on a `current` symlink into a per-task release
// directory. That model cannot be reproduced here: creating directory symlinks
// on Windows needs SeCreateSymbolicLinkPrivilege, and the shipped control
// script resolves its binaries from the installation root, not from a link. So
// this adapter keeps the same durable workflow but swaps the payload inside the
// root:
//
//	Backup   → copy config/data (for the shared completeness check) plus a
//	           snapshot of every program entry
//	Migrate  → run the *candidate* uvp-server.exe -migrate-up against the live
//	           root, before anything is replaced
//	Activate → replace each program entry from the extracted package
//	Rollback → restore the snapshot, then the database
//
// The candidate is only ever executed during Migrate, so a broken artifact is
// rejected while the running installation is still intact.
type WindowsStandaloneAdapter struct {
	Layout         RegisteredLayout
	Runner         CommandRunner
	Probe          RuntimeIdentityProbe
	ExternalBackup *ExternalBackupRegistration
	BackupRunner   ExternalBackupRunner
}

func (a *WindowsStandaloneAdapter) runner() CommandRunner {
	if a.Runner != nil {
		return a.Runner
	}
	return OSCommandRunner{}
}

// runControl invokes the registered control script through cmd.exe. Go's
// CreateProcess cannot launch a .cmd image reliably, and quoting through
// cmd.exe is the only form that keeps a path with spaces intact.
func (a *WindowsStandaloneAdapter) runControl(ctx context.Context, args ...string) error {
	if err := a.Layout.validate(); err != nil {
		return err
	}
	if a.Layout.Control == "" {
		return errors.New("windows standalone control path is not registered")
	}
	if _, err := os.Stat(a.Layout.Control); err != nil {
		return fmt.Errorf("registered control script is unavailable: %w", err)
	}
	command := append([]string{"/c", a.Layout.Control}, args...)
	return a.runner().Run(ctx, "cmd.exe", command...)
}

func (a *WindowsStandaloneAdapter) Stop(ctx context.Context, _ TaskRecord) error {
	return a.runControl(ctx, standaloneUpgradeStopAction(a.Layout))
}

func (a *WindowsStandaloneAdapter) PreparePackage(ctx context.Context, record TaskRecord) error {
	if err := a.Layout.validate(); err != nil {
		return err
	}
	if record.StagingPath == "" || !filepath.IsAbs(record.StagingPath) {
		return errors.New("windows upgrade package path is missing or not absolute")
	}
	if _, err := os.Stat(record.StagingPath); err != nil {
		return fmt.Errorf("stat windows upgrade package: %w", err)
	}
	if err := validateSQLiteBackupSource(a.Layout, record); err != nil {
		return err
	}
	return validateExternalBackupPlan(a.Layout.State, record, a.ExternalBackup, a.BackupRunner)
}

// programEntries lists the release-owned top-level entries of an extracted
// package. Anything under persistentEntries is skipped; a payload that ships
// only persistent directories is rejected rather than silently "upgraded".
func programEntries(packageRoot string) ([]string, error) {
	items, err := os.ReadDir(packageRoot)
	if err != nil {
		return nil, err
	}
	var entries []string
	for _, item := range items {
		name := item.Name()
		if _, persistent := persistentEntries[name]; persistent {
			continue
		}
		if name == windowsResourceDir {
			// resource 由 activateWindowsResource 按条目合并，不能整目录替换
			// （否则会删掉 resource/public/uploads 里的客户上传数据）。
			continue
		}
		entries = append(entries, name)
	}
	if len(entries) == 0 {
		return nil, errors.New("upgrade package contains no program files")
	}
	return entries, nil
}

func (a *WindowsStandaloneAdapter) backupRoot(record TaskRecord) (string, error) {
	if record.TaskID == "" {
		return "", errors.New("upgrade task ID is required")
	}
	root := filepath.Join(a.Layout.State, "backups", record.TaskID)
	if !isWithin(a.Layout.State, root) {
		return "", errors.New("backup path escapes updater state")
	}
	return root, nil
}

func (a *WindowsStandaloneAdapter) Backup(ctx context.Context, record TaskRecord) error {
	if err := a.Layout.validate(); err != nil {
		return err
	}
	backupRoot, err := a.backupRoot(record)
	if err != nil {
		return err
	}
	if err := prepareBackupRoot(backupRoot, record); err != nil {
		return err
	}
	if err := prepareExternalBackup(ctx, a.Layout.State, record, a.ExternalBackup, a.BackupRunner); err != nil {
		return err
	}
	sqliteDatabase, err := registeredSQLiteDatabase(a.Layout, record)
	if err != nil {
		return err
	}
	if complete, err := validateBackupComplete(backupRoot, sqliteDatabase); err != nil {
		return err
	} else if complete {
		return validatePreparedExternalBackup(a.Layout.State, record, a.ExternalBackup)
	}
	for _, name := range []string{"config", "data"} {
		source := filepath.Join(a.Layout.Root, name)
		if _, err := os.Stat(source); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if name == "data" {
			excluded, err := sqliteSidecarExclusions(source, sqliteDatabase)
			if err != nil {
				return err
			}
			if err := copyTreeExcept(source, filepath.Join(backupRoot, name), excluded); err != nil {
				return fmt.Errorf("backup %s: %w", name, err)
			}
			continue
		}
		if err := copyTree(source, filepath.Join(backupRoot, name)); err != nil {
			return fmt.Errorf("backup %s: %w", name, err)
		}
	}
	integrity := ""
	if sqliteDatabase != "" {
		if err := SQLiteSnapshot(ctx, sqliteDatabase, filepath.Join(backupRoot, "database.sqlite")); err != nil {
			return fmt.Errorf("backup sqlite database: %w", err)
		}
		// See StandaloneAdapter.Backup: the read-back scan is deferred so the
		// stop window stays short, and restore verifies before it swaps bytes.
		integrity = backupIntegrityPending
	}
	// Snapshot the program entries too: Rollback has no release directory to
	// switch back to, so these bytes are the only way to restore the previous
	// installation.
	snapshot := filepath.Join(backupRoot, "program")
	if err := os.MkdirAll(snapshot, 0o700); err != nil {
		return fmt.Errorf("create program snapshot: %w", err)
	}
	for _, name := range a.snapshotEntries() {
		source := filepath.Join(a.Layout.Root, name)
		if _, err := os.Stat(source); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := copyPath(source, filepath.Join(snapshot, name)); err != nil {
			return fmt.Errorf("snapshot %s: %w", name, err)
		}
	}
	if err := snapshotWindowsResource(a.Layout.Root, snapshot); err != nil {
		return err
	}
	return writeBackupCompleteState(backupRoot, integrity)
}

// snapshotEntries is every top-level entry that Activate may replace.
func (a *WindowsStandaloneAdapter) snapshotEntries() []string {
	var names []string
	items, err := os.ReadDir(a.Layout.Root)
	if err != nil {
		return nil
	}
	for _, item := range items {
		name := item.Name()
		if _, persistent := persistentEntries[name]; persistent {
			continue
		}
		if name == windowsResourceDir {
			// resource 由 snapshotWindowsResource 单独快照（只留程序条目）。
			continue
		}
		names = append(names, name)
	}
	return names
}

// Migrate runs the candidate backend against the live installation. The
// candidate is extracted into updater state, its config is overlaid with the
// live one, and it is started with the installation root as the working
// directory: uvp-gb28181 resolves app.BasePath from the working directory, so
// the live config and database are used while the new binary is exercised.
func (a *WindowsStandaloneAdapter) Migrate(ctx context.Context, record TaskRecord) error {
	if err := a.Layout.validate(); err != nil {
		return err
	}
	if record.StagingPath == "" || !filepath.IsAbs(record.StagingPath) {
		return errors.New("windows migration staging path is missing or not absolute")
	}
	if record.TaskID == "" {
		return errors.New("windows migration task ID is required")
	}
	candidate, err := a.stageCandidate(record)
	if err != nil {
		return err
	}
	binary := filepath.Join(candidate, "bin", serverBinaryFile)
	if _, err := os.Stat(binary); err != nil {
		return fmt.Errorf("candidate backend binary is unavailable: %w", err)
	}
	command := []string{"/c", a.Layout.Control, "migrate", binary}
	runner, ok := a.runner().(CommandDirRunner)
	if !ok {
		return errors.New("windows migration runner does not support a working directory")
	}
	if err := runner.RunDir(ctx, a.Layout.Root, "cmd.exe", command...); err != nil {
		return fmt.Errorf("run candidate migration: %w", err)
	}
	return nil
}

// stageCandidate extracts the artifact into a per-task directory under updater
// state and returns the package root.
func (a *WindowsStandaloneAdapter) stageCandidate(record TaskRecord) (string, error) {
	root := filepath.Join(a.Layout.State, "candidate", record.TaskID)
	if !isWithin(a.Layout.State, root) {
		return "", errors.New("candidate staging path escapes updater state")
	}
	if err := os.RemoveAll(root); err != nil {
		return "", fmt.Errorf("clear candidate staging: %w", err)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", fmt.Errorf("create candidate staging: %w", err)
	}
	if err := extractPackage(record.StagingPath, root); err != nil {
		return "", fmt.Errorf("extract candidate package: %w", err)
	}
	packageRoot, err := extractedPackageRoot(root)
	if err != nil {
		return "", fmt.Errorf("resolve candidate package root: %w", err)
	}
	return packageRoot, nil
}

func (a *WindowsStandaloneAdapter) Activate(ctx context.Context, record TaskRecord) error {
	if err := a.Layout.validate(); err != nil {
		return err
	}
	// Windows locks the running nginx image: stop it only at replacement.
	if standaloneUpgradeStopAction(a.Layout) == "stop-for-upgrade" {
		if err := a.runControl(ctx, "stop-frontend"); err != nil {
			return err
		}
	}
	// 绿色包是原地覆盖，vendor\zlm\config.ini 就躺在安装根里 ⇒ 旧位置 =
	// 安装根自身。必须在 replacePath 之前搬走，否则新包那份会把现场设置盖掉。
	if err := preserveZLMConfig(a.Layout.Root, a.Layout.Root); err != nil {
		return err
	}
	packageRoot, err := a.stageCandidate(record)
	if err != nil {
		return err
	}
	entries, err := programEntries(packageRoot)
	if err != nil {
		return err
	}
	for _, name := range entries {
		source := filepath.Join(packageRoot, name)
		target := filepath.Join(a.Layout.Root, name)
		if !isWithin(a.Layout.Root, target) {
			return fmt.Errorf("package entry %q escapes installation root", name)
		}
		if name == windowsVendorDir {
			// vendor 整目录换新，但里面混着客户上传的 HTTPS 证书/ZLM PEM，
			// 替换前后按路径保住（见 windows_vendor.go）。
			if err := replaceWindowsVendor(source, target, a.Layout.Root); err != nil {
				return fmt.Errorf("replace %s: %w", name, err)
			}
			continue
		}
		if err := replacePath(source, target); err != nil {
			return fmt.Errorf("replace %s: %w", name, err)
		}
	}
	if err := activateWindowsResource(packageRoot, a.Layout.Root); err != nil {
		return err
	}
	// 助手镜像不能就地替换（Windows 锁住正在运行的映像），落成旁挂文件，
	// 由控制脚本在下次启动助手时换上（ctl.ps1 的 Install-UpdaterImage）。
	if _, err := stageHelperImage(packageRoot, a.Layout.Root, HelperWindowsImage); err != nil {
		return err
	}
	// 解包、写回证书和旁挂助手时已同步文件。这里只同步重命名所在的目录，
	// 不能递归打开仍在服务的 run/updater.sock 或其他运行时文件。
	if err := syncDirectory(a.Layout.Root); err != nil {
		return fmt.Errorf("sync activated installation: %w", err)
	}
	return nil
}

func (a *WindowsStandaloneAdapter) Validate(ctx context.Context, record TaskRecord) error {
	if err := a.runControl(ctx, "start"); err != nil {
		return err
	}
	if err := a.runControl(ctx, "status"); err != nil {
		return err
	}
	if err := a.validateReleaseIdentity(record); err != nil {
		return err
	}
	return validateRuntimeIdentity(ctx, a.Layout, record, a.Probe)
}

// validateReleaseIdentity reads version.json from the installation root. The
// Unix adapter resolves it through the current link; here the root is the
// release.
func (a *WindowsStandaloneAdapter) validateReleaseIdentity(record TaskRecord) error {
	if record.Version == "" && record.BuildID == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(a.Layout.Root, "version.json"))
	if err != nil {
		return fmt.Errorf("read active release identity: %w", err)
	}
	var identity struct {
		Version string `json:"version"`
		BuildID string `json:"build_id"`
	}
	if err := json.Unmarshal(data, &identity); err != nil {
		return fmt.Errorf("decode active release identity: %w", err)
	}
	if record.Version != "" && identity.Version != record.Version {
		return fmt.Errorf("active release version %q does not match task %q", identity.Version, record.Version)
	}
	if record.BuildID != "" && identity.BuildID != record.BuildID {
		return fmt.Errorf("active release build ID %q does not match task %q", identity.BuildID, record.BuildID)
	}
	return nil
}

func (a *WindowsStandaloneAdapter) Commit(_ context.Context, _ TaskRecord) error { return nil }

// CurrentTarget reports the running release. A flat Windows installation is
// the root itself, so there is no separate target to switch back to; Rollback
// uses the program snapshot instead.
func (a *WindowsStandaloneAdapter) CurrentTarget() (string, error) {
	if err := a.Layout.validate(); err != nil {
		return "", err
	}
	return "", nil
}

func (a *WindowsStandaloneAdapter) Rollback(ctx context.Context, record TaskRecord) error {
	if err := a.runControl(ctx, standaloneUpgradeStopAction(a.Layout)); err != nil {
		return err
	}
	if _, err := a.programSnapshot(record); err != nil {
		return err
	}
	if err := restoreRollbackDatabase(ctx, a.Layout, record); err != nil {
		return err
	}
	if standaloneUpgradeStopAction(a.Layout) == "stop-for-upgrade" {
		if err := a.runControl(ctx, "stop-frontend"); err != nil {
			return err
		}
	}
	if err := a.restoreProgramSnapshot(record); err != nil {
		return err
	}
	if err := a.runControl(ctx, "start"); err != nil {
		return err
	}
	return validateRollbackRuntime(ctx, a.Layout, record, a.Probe)
}

// 旧助手使用重命名还原程序，失败后快照可能已被搬空。必须在恢复数据库或
// 删除现场文件前拒绝这样的快照，不能把缺失的旧文件当作新版新增文件。
func (a *WindowsStandaloneAdapter) programSnapshot(record TaskRecord) (string, error) {
	backupRoot, err := a.backupRoot(record)
	if err != nil {
		return "", err
	}
	snapshot := filepath.Join(backupRoot, "program")
	for _, name := range []string{"version.json", filepath.Join("bin", serverBinaryFile)} {
		info, err := os.Lstat(filepath.Join(snapshot, name))
		if err != nil {
			return "", fmt.Errorf("incomplete program snapshot: %w", err)
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return "", fmt.Errorf("invalid program snapshot entry %q", name)
		}
	}
	return snapshot, nil
}

func (a *WindowsStandaloneAdapter) restoreProgramSnapshot(record TaskRecord) error {
	snapshot, err := a.programSnapshot(record)
	if err != nil {
		return err
	}
	items, err := os.ReadDir(snapshot)
	if err != nil {
		return fmt.Errorf("read program snapshot: %w", err)
	}
	// Remove payload entries that did not exist before the upgrade, so an
	// additional directory from the new release cannot linger.
	for _, name := range a.snapshotEntries() {
		if _, err := os.Stat(filepath.Join(snapshot, name)); errors.Is(err, os.ErrNotExist) {
			if removeErr := os.RemoveAll(filepath.Join(a.Layout.Root, name)); removeErr != nil {
				return fmt.Errorf("remove new entry %s: %w", name, removeErr)
			}
		}
	}
	for _, item := range items {
		name := item.Name()
		if name == windowsResourceDir {
			// 旧助手不备份 resource。仅在有快照时按条目恢复，保留用户上传。
			if err := restoreWindowsResource(a.Layout.Root, snapshot); err != nil {
				return err
			}
			continue
		}
		target := filepath.Join(a.Layout.Root, name)
		if !isWithin(a.Layout.Root, target) {
			return fmt.Errorf("snapshot entry %q escapes installation root", name)
		}
		if err := replacePath(filepath.Join(snapshot, name), target); err != nil {
			return fmt.Errorf("restore %s: %w", name, err)
		}
	}
	// 快照文件在备份时已同步，恢复只做重命名，与激活使用相同的同步边界。
	return syncDirectory(a.Layout.Root)
}
