package models

import (
	"time"
)

// AlarmBindingSource 绑定来源。
type AlarmBindingSource string

const AlarmBindingSourceManual AlarmBindingSource = "manual"

// GbAlarmBinding is an explicit operator-selected video-to-alarm mapping. It
// has higher priority than Catalog-derived heuristics.
//
// ⛔ 报警输入不再是独立资源表：目标始终是 gb_channel 里 channel_type=134 的行，
// 所以这里存 alarm_channel_id（gb_channel.id），不再是 gb_alarm_resource.id。
type GbAlarmBinding struct {
	ID             uint               `gorm:"primaryKey" json:"id"`
	DeviceID       uint               `gorm:"column:device_id;not null;uniqueIndex:uk_alarm_binding_channel,priority:1;index:idx_alarm_binding_device" json:"deviceId"`
	ChannelCode    string             `gorm:"column:channel_code;size:20;not null;uniqueIndex:uk_alarm_binding_channel,priority:2" json:"channelCode"`
	AlarmChannelID uint               `gorm:"column:alarm_channel_id;not null;index:idx_alarm_binding_channel" json:"alarmChannelId"`
	Source         AlarmBindingSource `gorm:"column:source;size:16;not null;default:manual" json:"source"`
	CreatedAt      time.Time          `gorm:"column:created_at;not null" json:"createdAt"`
	UpdatedAt      time.Time          `gorm:"column:updated_at;not null" json:"updatedAt"`
}

func (GbAlarmBinding) TableName() string { return "gb_alarm_binding" }
