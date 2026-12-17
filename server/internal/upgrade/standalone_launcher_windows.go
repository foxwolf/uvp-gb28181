//go:build windows

package upgrade

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ReleaseUpgradeLauncherLock 在 -migrate-up（升级助手在替换程序之前调用的
// 候选后端）里，退出仍占用安装根 UVP-GB28181.exe 的旧托盘进程，并落下
// 「升级收尾把托盘拉回来」的标记。
//
// 只在「当前目录看起来是 Windows 绿色包安装根」时动作：根下有控制脚本
// uvp-gb28181-ctl.ps1、updater-state 目录和待替换的 UVP-GB28181.exe。
// 其余场景（开发机、别的子命令 cwd）直接返回，不做任何事。
func ReleaseUpgradeLauncherLock() error {
	root, err := os.Getwd()
	if err != nil {
		return nil
	}
	if !isStandaloneUpgradeRoot(root) {
		return nil
	}
	target := filepath.Join(root, upgradeLauncherImage)
	if info, err := os.Stat(target); err != nil || info.IsDir() {
		return nil
	}
	pids, err := findProcessesByImage(target)
	if err != nil {
		return fmt.Errorf("查找占用 %s 的托盘进程失败: %w", upgradeLauncherImage, err)
	}
	if len(pids) == 0 {
		return nil
	}
	var failed []string
	for _, pid := range pids {
		if err := terminateProcessAndWait(pid, target); err != nil {
			failed = append(failed, fmt.Sprintf("PID %d: %v", pid, err))
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("旧版托盘启动器仍在运行，无法替换 %s（请右键托盘图标「退出」后重试）：%s",
			upgradeLauncherImage, strings.Join(failed, "; "))
	}
	runDir := filepath.Join(root, "run")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return fmt.Errorf("创建 run 目录失败（无法安排托盘恢复）: %w", err)
	}
	if err := os.WriteFile(filepath.Join(runDir, upgradeLauncherRespawnFlag), []byte("1"), 0o644); err != nil {
		return fmt.Errorf("写入托盘恢复标记失败: %w", err)
	}
	return nil
}

func isStandaloneUpgradeRoot(root string) bool {
	control, err := os.Stat(filepath.Join(root, upgradeLauncherControl))
	if err != nil || !control.Mode().IsRegular() {
		return false
	}
	state, err := os.Stat(filepath.Join(root, "updater-state"))
	if err != nil || !state.IsDir() {
		return false
	}
	return true
}

// findProcessesByImage 枚举进程，返回映像路径就是 target 的那些 PID。
// 打不开的进程（权限不足/受保护/已退出）直接跳过。
func findProcessesByImage(target string) ([]uint32, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = windows.CloseHandle(snapshot) }()
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snapshot, &entry); err != nil {
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return nil, nil
		}
		return nil, err
	}
	self := uint32(os.Getpid())
	var pids []uint32
	for {
		pid := entry.ProcessID
		if pid != 0 && pid != self {
			if image, ok := processImagePath(pid); ok && isStandaloneLauncherImage(image, filepath.Dir(target)) {
				pids = append(pids, pid)
			}
		}
		if err := windows.Process32Next(snapshot, &entry); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				break
			}
			return pids, err
		}
	}
	return pids, nil
}

func processImagePath(pid uint32) (string, bool) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", false
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(handle, 0, &buf[0], &size); err != nil {
		return "", false
	}
	return windows.UTF16ToString(buf[:size]), true
}

// terminateProcessAndWait 结束进程并等它真正退出、目标文件不再被锁住。
func terminateProcessAndWait(pid uint32, target string) error {
	handle, err := windows.OpenProcess(
		windows.PROCESS_TERMINATE|windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION,
		false, pid)
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return nil // 进程已经不在了
		}
		return err
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	if err := windows.TerminateProcess(handle, 1); err != nil && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return err
	}
	const waitLimit = 10 * time.Second
	event, err := windows.WaitForSingleObject(handle, uint32(waitLimit/time.Millisecond))
	if err != nil {
		return err
	}
	if event != windows.WAIT_OBJECT_0 {
		return errors.New("等待进程退出超时")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if pathUnlockedForDelete(target) {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("进程已结束，但文件仍被占用")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// pathUnlockedForDelete 以 DELETE 访问打开一次目标文件来确认映像锁已释放。
func pathUnlockedForDelete(path string) bool {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	handle, err := windows.CreateFile(ptr, windows.DELETE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return false
	}
	_ = windows.CloseHandle(handle)
	return true
}
