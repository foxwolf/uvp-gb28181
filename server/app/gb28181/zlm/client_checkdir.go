package zlm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// ErrDirCheckUnsupported 表示当前媒体节点上的 ZLM 版本还没有 /index/api/checkDir
// 探针接口（老版本 MediaServer 对未知路径落到静态文件处理，返回 404）。
// 调用方必须按「不支持的节点版本」处理，而不是当成目录本身有问题。
var ErrDirCheckUnsupported = errors.New("zlm dir check unsupported")

// DirCheckResult 是 ZLM /index/api/checkDir 返回的目录检查事实。
// 它只描述目标机器上的事实，业务策略（例如录像目录必须在下载根内）
// 由平台 service 层判定。
type DirCheckResult struct {
	OK             bool   `json:"ok"`               // 路径可用于落盘（合法 + 存在/已创建 + 目录 + 可写）
	Path           string `json:"path"`             // 规范化后的绝对路径
	Exists         bool   `json:"exists"`           // 检查后目录是否存在（本次新建也记为 true）
	Created        bool   `json:"created"`          // 是否本次自动创建
	IsDir          bool   `json:"is_dir"`           // 是否是目录
	Writable       bool   `json:"writable"`         // 是否实测可写
	UnderExeDir    bool   `json:"under_exe_dir"`    // 是否落在 ZLM 程序目录内
	InDownloadRoot bool   `json:"in_download_root"` // 是否在 api.downloadRoot 覆盖范围内
	Reason         string `json:"reason"`           // 失败原因（中文）
}

// CheckDir 调 ZLM 的目录探针，检查 path 在媒体节点所在机器上是否可用于落盘。
// create=true 时允许 ZLM 自动创建缺失目录。
func (c *Client) CheckDir(ctx context.Context, path string, create bool) (*DirCheckResult, error) {
	params := map[string]string{"path": path}
	if create {
		params["create"] = "1"
	}
	status, body, err := c.fetchControl(ctx, c.http, "checkDir", params)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		return nil, fmt.Errorf("%w: HTTP %d", ErrDirCheckUnsupported, status)
	}
	var r struct {
		baseResp
		Data *DirCheckResult `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("ZLM 响应解析失败 checkDir: %w, bodyLen=%d", err, len(body))
	}
	if r.Code != 0 {
		return nil, fmt.Errorf("checkDir code=%d msg=%s", r.Code, r.Msg)
	}
	if r.Data == nil {
		return nil, errors.New("checkDir 响应缺少 data")
	}
	return r.Data, nil
}
