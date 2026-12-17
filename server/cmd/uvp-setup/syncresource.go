package main

import (
	"errors"
	"fmt"
	"path/filepath"

	"uvplatform.com/uvp-gb28181/internal/upgrade/resourcebundle"
)

// runSyncResource 在服务启动时兜底修复「升级后网页仍是旧版」：
//
//	uvp-setup sync-resource --root <安装根> [--state <updater-state>]
//
// ⛔ 执行升级的是客户机上当时安装的 uvp-updater。若它还是旧版本（没有 resource
// 按条目合并逻辑），升级会把整个 resource 当持久目录跳过 —— 后端已是新版本，
// resource/public 里的网页文件却是旧版本，页面持续提示「前端与服务端版本不一致」
// 且刷新无效。新助手要等下一次启动才能换上，所以由控制脚本每次启动调用本命令兜底：
// 按 <state>/tasks.json 的任务记录（version + build_id）与安装根 version.json 匹配
// <state>/candidate/<taskID>/ 下的候选包（Activate 会把候选包顶层 version.json
// 搬走，所以不能只看候选包内的 version.json），匹配后按同一套条目规则把前端等
// 程序资源同步到安装根（保留 uploads 用户数据），并按 build_id 记录已同步，
// 后续启动不重复拷贝。
func runSyncResource(args []string) error {
	fs := newFlagSet("sync-resource")
	root := fs.String("root", "", "安装根目录")
	state := fs.String("state", "", "升级助手状态目录（默认 <root>/updater-state）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *root == "" {
		return errors.New("sync-resource 需要 --root")
	}
	absRoot, err := resolvePath(*root)
	if err != nil {
		return err
	}
	absState := filepath.Join(absRoot, "updater-state")
	if *state != "" {
		absState, err = resolvePath(*state)
		if err != nil {
			return err
		}
	}
	synced, err := resourcebundle.SyncFromCandidate(absRoot, absState)
	if err != nil {
		return fmt.Errorf("同步升级包前端资源失败: %w", err)
	}
	if synced {
		success("升级包前端资源已同步到当前版本")
	}
	return nil
}
