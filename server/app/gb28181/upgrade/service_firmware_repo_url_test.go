package upgrade

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"uvplatform.com/uvp-gb28181/app/deviceaccess"
	"uvplatform.com/uvp-gb28181/app/gb28181/firmware"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

// repoFirmwareService 满足 upgrade.FirmwareRepositoryService 的最小实现。
type repoFirmwareService struct{ record gbmodels.GbFirmwareRepository }

func (m *repoFirmwareService) GetByFirmwareID(_ *gin.Context, _ string) (*gbmodels.GbFirmwareRepository, error) {
	return &m.record, nil
}

func (m *repoFirmwareService) GetByFirmwareIDWithDept(_ context.Context, _ string, _ uint64) (*gbmodels.GbFirmwareRepository, error) {
	return &m.record, nil
}

// 固件仓库模式必须把站内的相对下载路径补成设备可达的绝对地址。
// 历史缺陷：直接把 /api/... 相对路径塞进 FileURL，MANSCDP 校验拒绝后
// 被当成未知错误映射成 HTTP 502，现场只看到「FileURL 必须为不含用户凭据的
// HTTP(S) 地址」，完全看不出真正原因。
func TestExecuteFirmwareRepositoryModeSendsAbsoluteFileURL(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	sender := &fakeSender{}
	service, db := newUpgradeService(t, sender, &now)
	service.SetFirmwareRepositoryServices(
		&repoFirmwareService{record: gbmodels.GbFirmwareRepository{FirmwareID: "fw-1", Version: "v2.3.4", Manufacturer: "UVP"}},
		&mockDownloadTokenService{token: "tok123", downloadURL: firmware.DownloadRoutePath + "tok123"},
		"",
	)
	ctx := deviceaccess.WithBaseURL(context.Background(), "http://192.168.10.9:5177")
	request := upgradeRequest("repo-absolute")
	request.FirmwareID = "fw-1"
	request.Firmware, request.FileURL, request.Manufacturer = "", "", ""

	op, _, err := service.Execute(ctx, upgradeTarget(), request)
	require.NoError(t, err)
	require.Equal(t, gbmodels.FirmwareUpgradeSent, op.Status)
	require.Len(t, sender.bodies, 1)

	want := "http://192.168.10.9:5177" + firmware.DownloadRoutePath + "tok123"
	require.Contains(t, string(sender.bodies[0]), "<FileURL>"+want+"</FileURL>")

	var stored gbmodels.GbDeviceFirmwareUpgrade
	require.NoError(t, db.First(&stored, "operation_id = ?", op.OperationID).Error)
	require.Equal(t, want, stored.FileURL)
}

// 拿不到设备可达基址时必须明确失败（503 语义），而不是先发一个坏 URL。
func TestExecuteFirmwareRepositoryModeRequiresReachableBase(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	sender := &fakeSender{}
	service, db := newUpgradeService(t, sender, &now)
	service.SetFirmwareRepositoryServices(
		&repoFirmwareService{record: gbmodels.GbFirmwareRepository{FirmwareID: "fw-1", Version: "v2.3.4", Manufacturer: "UVP"}},
		&mockDownloadTokenService{token: "tok123", downloadURL: firmware.DownloadRoutePath + "tok123"},
		"",
	)
	request := upgradeRequest("repo-no-base")
	request.FirmwareID = "fw-1"
	request.Firmware, request.FileURL, request.Manufacturer = "", "", ""

	_, _, err := service.Execute(context.Background(), upgradeTarget(), request)
	require.ErrorIs(t, err, ErrServiceUnavailable)
	require.Empty(t, sender.bodies)
	var count int64
	require.NoError(t, db.Model(&gbmodels.GbDeviceFirmwareUpgrade{}).Count(&count).Error)
	require.Zero(t, count, "基址缺失时不应留下升级记录")
}

// 显式配置的基址优先于请求上下文；配置了非法基址要直接报错。
func TestFirmwareDownloadBasePrecedence(t *testing.T) {
	service := &Service{downloadBaseURL: " http://vms.example.com:51000 "}
	base, err := service.firmwareDownloadBase(deviceaccess.WithBaseURL(context.Background(), "http://192.168.10.9:5177"))
	require.NoError(t, err)
	require.Equal(t, "http://vms.example.com:51000", base)

	broken := &Service{downloadBaseURL: "localhost:51000"}
	_, err = broken.firmwareDownloadBase(context.Background())
	require.ErrorIs(t, err, ErrServiceUnavailable)
}

// 手填模式的非法 URL 属于参数问题（400），不能再落到「未知错误 → 502」。
func TestExecuteManualModeInvalidFileURLIsArgumentError(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	service, _ := newUpgradeService(t, &fakeSender{}, &now)
	request := upgradeRequest("manual-bad-host")
	request.FileURL = "http://:5060/fw.bin"

	_, _, err := service.Execute(context.Background(), upgradeTarget(), request)
	require.ErrorIs(t, err, ErrInvalidArgument)
	require.False(t, errors.Is(err, ErrServiceUnavailable))
	require.True(t, strings.Contains(err.Error(), "FileURL"))
}
