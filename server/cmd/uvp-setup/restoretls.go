package main

import (
	"errors"
	"fmt"
	"path/filepath"

	"uvplatform.com/uvp-gb28181/internal/upgrade/tlsrecovery"
)

// runRestoreTLS 在服务启动时兜底恢复客户上传的 HTTPS 证书：
//
//	uvp-setup restore-tls --root <安装根> [--state <updater-state>]
//
// ⛔ 旧版升级助手替换整个 vendor 目录时会把 vendor\nginx\conf\uvp.crt / uvp.key
// 以及据其合成的 vendor\zlm\uvp-ssl.pem 一起删掉，控制脚本随即用包内自签证书
// 补位 ⇒ 客户现场配过的真证书丢失、HTTPS 回落成自签证书。执行升级的是客户机
// 当时安装的旧助手，所以由新版启动流程从该次升级的备份快照
// (updater-state\backups\<taskID>\program\vendor\...) 找回客户证书并同步 ZLM PEM；
// 当前已是客户证书时不动。
func runRestoreTLS(args []string) error {
	fs := newFlagSet("restore-tls")
	root := fs.String("root", "", "安装根目录")
	state := fs.String("state", "", "升级助手状态目录（默认 <root>/updater-state）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *root == "" {
		return errors.New("restore-tls 需要 --root")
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
	restored, err := tlsrecovery.RestoreFromBackup(absRoot, absState)
	if err != nil {
		return fmt.Errorf("恢复 HTTPS 证书失败: %w", err)
	}
	if restored {
		success("已从升级备份恢复客户上传的 HTTPS 证书")
	}
	return nil
}
