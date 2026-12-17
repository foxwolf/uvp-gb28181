package upgrade

import "strings"

// ReleaseUpgradeLauncherLock 在 -migrate-up 阶段先释放的 Windows 单机版启动器文件。
//
// 背景（2026-12-17 客户机 1.2.0 升级现场）：Windows 绿色包的托盘启动器
// `UVP-GB28181.exe` 常驻托盘时，升级助手替换安装根里的同名 exe 会被系统
// 拒绝（正在运行的映像不能删）⇒ 激活失败；自动回滚恢复快照又要先删同一个
// 文件 ⇒ 再失败 ⇒ 门禁卡在 recovery，整套服务起不来。
//
// 旧版本装在客户机上的 ctl.ps1 / 助手不认识托盘，没法靠它们先退出托盘；
// 但 -migrate-up 跑的已经是**新包里的候选后端**，是替换动作之前唯一必然
// 执行到的新代码 ⇒ 由它把旧托盘退出，后续 Activate 才能安全替换同名 exe。
// 退出后在 run\tray-respawn.flag 留标记，新包的 ctl.ps1 在收尾 start 时
// 按标记把托盘以 --quiet 拉回来（见 Windows ctl.ps1 的 Restore-TrayIfNeeded）。
const (
	// upgradeLauncherImage 是 Windows 绿色包根目录下托盘启动器的文件名。
	upgradeLauncherImage = "UVP-GB28181.exe"
	// upgradeLauncherControl 用来确认当前目录确实是绿色包安装根（而不是
	// 开发目录或其它文件夹）。
	upgradeLauncherControl = "uvp-gb28181-ctl.ps1"
	// upgradeLauncherRespawnFlag 与 Windows ctl.ps1 的 $TrayRespawnFlag 同名。
	upgradeLauncherRespawnFlag = "tray-respawn.flag"
)

// launcherPathKey 归一化 Windows 路径用于比较：去首尾空白与引号、`\\?\`
// 长路径前缀、`/` 归一成 `\`、合并重复分隔符、去末尾分隔符、转小写。
// 仅用于「进程映像路径是否就是安装根的启动器」这一判断，不用于打开文件。
func launcherPathKey(path string) string {
	path = strings.TrimSpace(path)
	path = strings.Trim(path, `"`)
	if strings.HasPrefix(path, `\\?\`) {
		path = path[4:]
	}
	path = strings.ReplaceAll(path, "/", `\`)
	for strings.Contains(path, `\\`) {
		path = strings.ReplaceAll(path, `\\`, `\`)
	}
	path = strings.TrimRight(path, `\`)
	return strings.ToLower(path)
}

// isStandaloneLauncherImage 判断进程映像路径是否就是 root 下的
// UVP-GB28181.exe（大小写不敏感，路径分隔符两种写法都认）。
func isStandaloneLauncherImage(image, root string) bool {
	root = launcherPathKey(root)
	if root == "" {
		return false
	}
	return launcherPathKey(image) == root+`\`+strings.ToLower(upgradeLauncherImage)
}
