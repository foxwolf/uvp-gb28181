//go:build !windows

package upgrade

// ReleaseUpgradeLauncherLock 只在 Windows 单机版升级需要（Windows 会锁住
// 正在运行的托盘 exe）；其它平台保留空实现，便于统一在 -migrate-up 入口调用。
func ReleaseUpgradeLauncherLock() error { return nil }
