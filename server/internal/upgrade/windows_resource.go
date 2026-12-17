package upgrade

import "uvplatform.com/uvp-gb28181/internal/upgrade/resourcebundle"

// resource 的「程序产物 / 用户数据」分界与合并规则在 resourcebundle 包
// （uvp-setup 也要用同一套实现）。这里只保留升级适配器的调用入口：
//   - resource/ 混着程序自带的前端产物与客户上传的数据（resource/public/uploads）；
//   - 升级时按条目替换（保留用户上传数据），不能再把 resource 当持久目录整块跳过。

// windowsResourceDir 是安装根下混放程序产物与用户数据的目录名。
const windowsResourceDir = resourcebundle.ResourceDirName

// snapshotWindowsResource 快照现场 resource 程序条目，供回滚恢复。
func snapshotWindowsResource(root, snapshotRoot string) error {
	return resourcebundle.Snapshot(root, snapshotRoot)
}

// activateWindowsResource 用新包替换现场 resource 程序条目，保留 uploads 用户数据。
func activateWindowsResource(packageRoot, root string) error {
	return resourcebundle.Activate(packageRoot, root)
}

// restoreWindowsResource 把 resource 从快照还原。
func restoreWindowsResource(root, snapshotRoot string) error {
	return resourcebundle.Restore(root, snapshotRoot)
}
