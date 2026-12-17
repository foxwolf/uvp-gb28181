package upgrade

import "uvplatform.com/uvp-gb28181/internal/upgrade/resourcebundle"

// 路径替换/复制的唯一实现在 resourcebundle（uvp-setup 也要用同一套，不能带 upgrade 的重依赖）。
func replacePath(source, target string) error {
	return resourcebundle.ReplacePath(source, target)
}

func copyPath(source, destination string) error {
	return resourcebundle.CopyPath(source, destination)
}
