package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/node"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/service"
)

// storagePathConfigClient 同时实现 ZLMConfigClient 与 ZLMDirChecker，
// 让 NewConfigService 自动装配目录探针。
type storagePathConfigClient struct {
	getReturn  map[string]string
	sets       []map[string]string
	checkFunc  func(path string, create bool) (*service.DirCheckResult, error)
	checked    []string
	checkCalls int
	createArgs []bool
}

func (c *storagePathConfigClient) GetServerConfig(context.Context, *node.Node) (map[string]string, error) {
	out := make(map[string]string, len(c.getReturn))
	for k, v := range c.getReturn {
		out[k] = v
	}
	return out, nil
}

func (c *storagePathConfigClient) SetServerConfig(_ context.Context, _ *node.Node, params map[string]string) error {
	copied := make(map[string]string, len(params))
	for k, v := range params {
		copied[k] = v
		if c.getReturn != nil {
			c.getReturn[k] = v
		}
	}
	c.sets = append(c.sets, copied)
	return nil
}

func (c *storagePathConfigClient) CheckDir(_ context.Context, _ *node.Node, path string, create bool) (*service.DirCheckResult, error) {
	c.checkCalls++
	c.checked = append(c.checked, path)
	c.createArgs = append(c.createArgs, create)
	if c.checkFunc == nil {
		return &service.DirCheckResult{OK: true, Path: path}, nil
	}
	return c.checkFunc(path, create)
}

func newStoragePathConfig(t *testing.T, cli service.ZLMConfigClient) (*service.ConfigService, int64) {
	t.Helper()
	reg := fakeRegistry(t, node.Node{
		Name: "n1", Host: "zlm", APIPort: 18080, APISecret: "s",
		MediaServerUUID: "uuid-a", State: node.StateActive,
	})
	return service.NewConfigService(reg, cli), reg.List()[0].ID
}

func TestConfigUpdate_SnapRootPassesProbeAndWritesNormalizedPath(t *testing.T) {
	cli := &storagePathConfigClient{
		getReturn: map[string]string{},
		checkFunc: func(path string, create bool) (*service.DirCheckResult, error) {
			require.True(t, create, "缺失目录应允许 ZLM 自动创建")
			return &service.DirCheckResult{OK: true, Path: "/data/zlm-snapshots", Created: true, Writable: true, Exists: true, IsDir: true}, nil
		},
	}
	svc, id := newStoragePathConfig(t, cli)
	resp, err := svc.Update(context.Background(), id, service.UpdateConfigReq{Changes: map[string]string{
		"api.snapRoot": "/data/zlm-snapshots/",
	}})
	require.NoError(t, err)
	require.Equal(t, []string{"api.snapRoot"}, resp.Applied)
	require.Equal(t, []string{"/data/zlm-snapshots/"}, cli.checked)
	require.Equal(t, []bool{true}, cli.createArgs)
	require.Equal(t, "/data/zlm-snapshots", cli.sets[0]["api.snapRoot"], "应回写探针规范化后的绝对路径")
	require.Contains(t, resp.Hints, "已自动创建截图目录：/data/zlm-snapshots")
}

func TestConfigUpdate_MP4SavePathMustBeInDownloadRoot(t *testing.T) {
	cli := &storagePathConfigClient{
		getReturn: map[string]string{},
		checkFunc: func(path string, _ bool) (*service.DirCheckResult, error) {
			return &service.DirCheckResult{OK: true, Path: path, InDownloadRoot: false, Writable: true, IsDir: true}, nil
		},
	}
	svc, id := newStoragePathConfig(t, cli)
	_, err := svc.Update(context.Background(), id, service.UpdateConfigReq{Changes: map[string]string{
		"protocol.mp4_save_path": "/data/outside",
	}})
	require.ErrorIs(t, err, service.ErrInvalidConfigValue)
	require.ErrorContains(t, err, "路径配置错误：")
	require.ErrorContains(t, err, "api.downloadRoot")
	require.Empty(t, cli.sets, "不在下载根内不得下发")
}

func TestConfigUpdate_MP4SavePathInsideDownloadRootApplied(t *testing.T) {
	cli := &storagePathConfigClient{
		getReturn: map[string]string{},
		checkFunc: func(path string, _ bool) (*service.DirCheckResult, error) {
			return &service.DirCheckResult{OK: true, Path: "/data/zlm-recordings", InDownloadRoot: true, Writable: true, IsDir: true}, nil
		},
	}
	svc, id := newStoragePathConfig(t, cli)
	resp, err := svc.Update(context.Background(), id, service.UpdateConfigReq{Changes: map[string]string{
		"protocol.mp4_save_path": "/data/zlm-recordings/",
	}})
	require.NoError(t, err)
	require.Equal(t, []string{"protocol.mp4_save_path"}, resp.Applied)
	require.Equal(t, "/data/zlm-recordings", cli.sets[0]["protocol.mp4_save_path"])
}

func TestConfigUpdate_RejectsPathUnderExeDir(t *testing.T) {
	cli := &storagePathConfigClient{
		getReturn: map[string]string{},
		checkFunc: func(path string, _ bool) (*service.DirCheckResult, error) {
			return &service.DirCheckResult{OK: true, Path: path, InDownloadRoot: true, UnderExeDir: true, Writable: true, IsDir: true}, nil
		},
	}
	svc, id := newStoragePathConfig(t, cli)
	_, err := svc.Update(context.Background(), id, service.UpdateConfigReq{Changes: map[string]string{
		"protocol.mp4_save_path": "/opt/uvp/releases/abc/vendor/zlm/www",
	}})
	require.ErrorIs(t, err, service.ErrInvalidConfigValue)
	require.ErrorContains(t, err, "不能位于媒体程序目录内")
	require.Empty(t, cli.sets)
}

func TestConfigUpdate_PathProbeNotOKReportsReason(t *testing.T) {
	cli := &storagePathConfigClient{
		getReturn: map[string]string{},
		checkFunc: func(string, bool) (*service.DirCheckResult, error) {
			return &service.DirCheckResult{OK: false, Reason: "必须是绝对路径"}, nil
		},
	}
	svc, id := newStoragePathConfig(t, cli)
	_, err := svc.Update(context.Background(), id, service.UpdateConfigReq{Changes: map[string]string{
		"api.snapRoot": "./snap",
	}})
	require.ErrorIs(t, err, service.ErrInvalidConfigValue)
	require.ErrorContains(t, err, "路径配置错误：")
	require.ErrorContains(t, err, "必须是绝对路径")
	require.Empty(t, cli.sets)
}

func TestConfigUpdate_PathProbeUnsupportedFailsClosed(t *testing.T) {
	cli := &storagePathConfigClient{
		getReturn: map[string]string{},
		checkFunc: func(string, bool) (*service.DirCheckResult, error) {
			return nil, service.ErrDirCheckUnsupported
		},
	}
	svc, id := newStoragePathConfig(t, cli)
	_, err := svc.Update(context.Background(), id, service.UpdateConfigReq{Changes: map[string]string{
		"api.snapRoot": "/data/snap",
	}})
	require.ErrorIs(t, err, service.ErrDirCheckUnsupported)
	require.ErrorContains(t, err, "目录检查失败：")
	require.ErrorContains(t, err, "checkDir")
	require.Empty(t, cli.sets)
}

func TestConfigUpdate_PathProbeTransportFailureFailsClosed(t *testing.T) {
	cli := &storagePathConfigClient{
		getReturn: map[string]string{},
		checkFunc: func(string, bool) (*service.DirCheckResult, error) {
			return nil, errors.New("dial tcp 10.0.0.2:8080: connect: connection refused")
		},
	}
	svc, id := newStoragePathConfig(t, cli)
	_, err := svc.Update(context.Background(), id, service.UpdateConfigReq{Changes: map[string]string{
		"api.snapRoot": "/data/snap",
	}})
	require.ErrorIs(t, err, service.ErrDirCheckFailed)
	require.ErrorContains(t, err, "目录检查失败：")
	require.Empty(t, cli.sets)
}

func TestConfigUpdate_EmptyStoragePathRejectedBeforeProbe(t *testing.T) {
	cli := &storagePathConfigClient{getReturn: map[string]string{}}
	svc, id := newStoragePathConfig(t, cli)
	_, err := svc.Update(context.Background(), id, service.UpdateConfigReq{Changes: map[string]string{
		"api.snapRoot": "   ",
	}})
	require.ErrorIs(t, err, service.ErrInvalidConfigValue)
	require.ErrorContains(t, err, "路径配置错误：")
	require.Zero(t, cli.checkCalls)
	require.Empty(t, cli.sets)
}

func TestConfigUpdate_StoragePathFailureDoesNotPartialSet(t *testing.T) {
	cli := &storagePathConfigClient{
		getReturn: map[string]string{},
		checkFunc: func(string, bool) (*service.DirCheckResult, error) {
			return &service.DirCheckResult{OK: false, Reason: "目录不存在"}, nil
		},
	}
	svc, id := newStoragePathConfig(t, cli)
	_, err := svc.Update(context.Background(), id, service.UpdateConfigReq{Changes: map[string]string{
		"hook.timeoutSec": "12",
		"api.snapRoot":    "/data/snap",
	}})
	require.ErrorIs(t, err, service.ErrInvalidConfigValue)
	require.Empty(t, cli.sets, "路径校验失败时整批配置都不得下发")
}
