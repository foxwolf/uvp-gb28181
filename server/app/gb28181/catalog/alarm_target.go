package catalog

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"

	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

type AlarmTargetStatus string

const (
	AlarmTargetResolved    AlarmTargetStatus = "resolved"
	AlarmTargetAmbiguous   AlarmTargetStatus = "ambiguous"
	AlarmTargetUnavailable AlarmTargetStatus = "unavailable"
)

type AlarmTargetSource string

const (
	AlarmTargetSourceManual       AlarmTargetSource = "manual"
	AlarmTargetSourceDirectParent AlarmTargetSource = "direct_parent"
	AlarmTargetSourceUniqueDevice AlarmTargetSource = "unique_device"
)

type AlarmTargetResolution struct {
	Status     AlarmTargetStatus    `json:"status"`
	Source     AlarmTargetSource    `json:"source,omitempty"`
	Target     *gbmodels.GbChannel  `json:"target,omitempty"`
	Candidates []gbmodels.GbChannel `json:"candidates,omitempty"`
}

// ResolveAlarmTarget maps a playback channel to a concrete 134 alarm input.
// Catalog does not guarantee a one-to-one video/alarm relationship, so every
// non-unique result is explicit and callers must not pick a candidate silently.
//
// ⛔ 告警输入与视频通道共用 gb_channel 表，靠 channel_type 区分。历史上它们
// 存在 gb_alarm_resource 里；那次拆分导致通道列表看不到告警通道，已统一。
func ResolveAlarmTarget(ctx context.Context, db *gorm.DB, deviceID uint, deviceCode, channelCode string) (AlarmTargetResolution, error) {
	if db == nil {
		return AlarmTargetResolution{}, fmt.Errorf("catalog: alarm target database is nil")
	}
	deviceCode = strings.TrimSpace(deviceCode)
	channelCode = strings.TrimSpace(channelCode)
	if deviceID == 0 && deviceCode == "" {
		return AlarmTargetResolution{}, fmt.Errorf("catalog: alarm target device is empty")
	}
	if channelCode == "" {
		return AlarmTargetResolution{}, fmt.Errorf("catalog: alarm target channel is empty")
	}
	if deviceCode == "" {
		var device gbmodels.GbDevice
		result := db.WithContext(ctx).Select("device_id").Where("id = ?", deviceID).Limit(1).Find(&device)
		if result.Error != nil {
			return AlarmTargetResolution{}, result.Error
		}
		deviceCode = strings.TrimSpace(device.DeviceID)
	}
	if deviceCode == "" {
		return AlarmTargetResolution{Status: AlarmTargetUnavailable}, nil
	}

	alarms, err := loadAlarmInputs(db.WithContext(ctx), deviceCode)
	if err != nil {
		return AlarmTargetResolution{}, err
	}
	if len(alarms) == 0 {
		return AlarmTargetResolution{Status: AlarmTargetUnavailable}, nil
	}

	if deviceID != 0 {
		var boundIDs []uint
		if err := db.WithContext(ctx).Model(&gbmodels.GbAlarmBinding{}).
			Where("device_id = ? AND channel_code = ?", deviceID, channelCode).
			Pluck("alarm_channel_id", &boundIDs).Error; err != nil {
			return AlarmTargetResolution{}, err
		}
		if len(boundIDs) > 0 {
			byID := make(map[uint]gbmodels.GbChannel, len(alarms))
			for _, alarm := range alarms {
				byID[alarm.ID] = alarm
			}
			manuallyBound := make([]gbmodels.GbChannel, 0, len(boundIDs))
			for _, id := range boundIDs {
				if alarm, ok := byID[id]; ok {
					manuallyBound = append(manuallyBound, alarm)
				}
			}
			if result, ok := resolvedAlarmCandidates(manuallyBound, AlarmTargetSourceManual); ok {
				return result, nil
			}
		}
	}

	var direct []gbmodels.GbChannel
	for _, alarm := range alarms {
		if alarmParentDeclares(alarm.ParentID, channelCode) {
			direct = append(direct, alarm)
		}
	}
	if len(direct) > 0 {
		result, _ := resolvedAlarmCandidates(direct, AlarmTargetSourceDirectParent)
		return result, nil
	}

	result, _ := resolvedAlarmCandidates(alarms, AlarmTargetSourceUniqueDevice)
	return result, nil
}

// loadAlarmInputs 取该设备下全部在目录中的报警输入通道（134）。
func loadAlarmInputs(db *gorm.DB, deviceCode string) ([]gbmodels.GbChannel, error) {
	var alarms []gbmodels.GbChannel
	err := db.Model(&gbmodels.GbChannel{}).
		Where("device_id = ? AND channel_type = ?", deviceCode, gbmodels.ChannelTypeAlarmInput).
		Where("catalog_present = ?", true).
		Order("channel_id").
		Find(&alarms).Error
	return alarms, err
}

// alarmParentDeclares 判 ParentID 原样串（2022 允许多父，'/' 分隔）里是否声明了该父编码。
func alarmParentDeclares(rawParentIDs, parentCode string) bool {
	for _, code := range strings.Split(rawParentIDs, "/") {
		if strings.TrimSpace(code) == parentCode {
			return true
		}
	}
	return false
}

func resolvedAlarmCandidates(candidates []gbmodels.GbChannel, source AlarmTargetSource) (AlarmTargetResolution, bool) {
	if len(candidates) == 0 {
		return AlarmTargetResolution{}, false
	}
	if len(candidates) > 1 {
		return AlarmTargetResolution{Status: AlarmTargetAmbiguous, Source: source, Candidates: candidates}, true
	}
	target := candidates[0]
	return AlarmTargetResolution{Status: AlarmTargetResolved, Source: source, Target: &target, Candidates: candidates}, true
}
