package controllers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"

	"uvplatform.com/uvp-gb28181/app/controllers"
	gbconfig "uvplatform.com/uvp-gb28181/app/gb28181/config"
	"uvplatform.com/uvp-gb28181/app/gb28181/timesync"
	"uvplatform.com/uvp-gb28181/app/global/app"
	"uvplatform.com/uvp-gb28181/app/logcleanup"
)

const (
	positionHistoryConfigKey              = "gb28181.position_history.enabled"
	positionHistoryRetentionDaysConfigKey = "gb28181.position_history.retention_days"
	defaultPositionHistoryRetentionDays   = 7
	sdpExtensionConfigKey                 = gbconfig.SDPExtensionConfigKey
	ptzDefaultSpeedLevelConfigKey         = "gb28181.ptz.default_speed_level"
	defaultPTZSpeedLevel                  = 6

	// 云端录像（含设备录像缓存）默认保留天数。一处配置、全平台生效：
	// 录像文件与缓存任务的过期时间都由它推导。
	cloudRecordingRetentionDaysConfigKey = "gb28181.cloud_recording.retention_days"
	defaultCloudRecordingRetentionDays   = 7
	minCloudRecordingRetentionDays       = 1
	maxCloudRecordingRetentionDays       = 365
)

// PositionHistoryConfig 是国标服务配置页面的位置历史配置。
type PositionHistoryConfig struct {
	Enabled       bool `json:"enabled"`
	RetentionDays int  `json:"retentionDays"`
}

// CloudRecordingRetentionConfig 是国标服务配置页面的「云端录像默认保留天数」。
// 设备录像下载产生的服务器缓存文件同样跟随这个天数过期，避免两处各配一套。
type CloudRecordingRetentionConfig struct {
	RetentionDays int `json:"retentionDays"`
}

// SDPExtensionConfig controls WVP-compatible extended media payloads in
// newly created Play and Playback SDP offers.
type SDPExtensionConfig struct {
	Enabled bool `json:"enabled"`
}

// DeviceTimeSyncConfig 控制 SIP 成功应答是否附带 Date 头（设备据此校时），
// 以及平台向哪个 NTP 服务器取时。
//
// ⛔ 它只决定「下发给设备的时间」，不改平台系统时钟：改系统时钟要 root，
// 绿色包和容器里都不成立，还会连带改掉录像文件时间轴与日志时间。
type DeviceTimeSyncConfig struct {
	Enabled bool `json:"enabled"`
	// NTPServer 是用户填的原始串（可多个，逗号分隔，按序主备）；空串表示用默认值。
	NTPServer string `json:"ntpServer"`
	// Status 只在响应里出现：最近一次取时结果，供页面展示偏差与失败原因。
	Status *timesync.Status `json:"status,omitempty"`

	// ntpServerPresent 记录请求里是否带了 ntpServer：老前端只发 {enabled}，
	// 少了这个判断，一次保存就会把用户配好的服务器地址静默抹掉。
	ntpServerPresent bool
}

// UnmarshalJSON 兼容两种客户端：新前端发 {enabled, ntpServer}，
// 老前端（以及只关心开关的第三方聚合客户端）只发 {enabled}。
// status 是只读字段，但也要认 —— 否则「GET 出来再 PUT 回去」这种 round-trip
// 会把它丢掉，调用方还得自己判断。
func (c *DeviceTimeSyncConfig) UnmarshalJSON(data []byte) error {
	var decoded struct {
		Enabled   *bool            `json:"enabled"`
		NTPServer *string          `json:"ntpServer"`
		Status    *timesync.Status `json:"status"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	if decoded.Enabled != nil {
		c.Enabled = *decoded.Enabled
	}
	if decoded.NTPServer != nil {
		c.NTPServer = strings.TrimSpace(*decoded.NTPServer)
		c.ntpServerPresent = true
	}
	c.Status = decoded.Status
	return nil
}

type SyncChannelsOnOnlineConfig struct {
	Enabled bool `json:"enabled"`
}

type OnlineOnHeartbeatConfig struct {
	Enabled bool `json:"enabled"`
}

type SaveAlarmMessagesConfig struct {
	Enabled bool `json:"enabled"`
}

// AlarmPopupConfig 控制「设备告警实时弹出」。
//
// 与 SaveAlarmMessages 是两件事：那个决定要不要落库，这个决定要不要推给前端浮层。
// 默认开启（见 gbconfig.AlarmPopupEnabledFrom），现场嫌打扰才关。
type AlarmPopupConfig struct {
	Enabled bool `json:"enabled"`
}

type SIPCommandTimeoutConfig struct {
	TimeoutSec int `json:"timeoutSec"`
}

type PreallocationModeConfig struct {
	Enabled bool `json:"enabled"`
}

type IgnoreChannelOfflineStatusNotifyConfig struct {
	Enabled bool `json:"enabled"`
}

type DefaultChannelStreamTransportConfig struct {
	Transport string `json:"transport"`
}

type DefaultPlaybackProtocolConfig struct {
	Protocol string `json:"protocol"`
}

type GlobalSubscriptionConfig struct {
	Items []string `json:"items"`
}

// ChannelTypeFilterConfig 是「全局过滤通道类型」。
//
// Types 里的类型码在 Catalog 入库时直接丢弃（不建通道、不建目录节点）。
// 空列表 = 全部入库；允许的范围见 gbconfig.IsSupportedChannelTypeFilterCode。
type ChannelTypeFilterConfig struct {
	Types []string `json:"types"`
}

type DefaultChannelAudioConfig struct {
	Enabled bool `json:"enabled"`
}

// PTZDefaultSpeedConfig 是云台控制界面初始使用的 1-10 档速度。
type PTZDefaultSpeedConfig struct {
	Level int `json:"level"`
}

// SIPLogUpdateResult 是 SIP 原始报文 Trace 开关及运行时应用结果。
// 保留天数不在这里配置：唯一入口是系统配置的日志清理页签，由它写入
// gbconfig.SIPTraceRetentionDaysConfigKey 并负责重载 SIP 运行时。
type SIPLogUpdateResult struct {
	Enabled    bool   `json:"enabled"`
	Applied    bool   `json:"applied"`
	ApplyError string `json:"applyError,omitempty"`
}

type SIPTraceReloader func() error
type SIPTraceRuntimeProvider func() bool
type PlayAuthTTLUpdater func(time.Duration) error

type VideoShareConfig struct {
	DefaultEnabled bool `json:"defaultEnabled"`
	TTLSeconds     int  `json:"ttlSeconds"`
	fieldsPresent  bool
}

func (v *VideoShareConfig) UnmarshalJSON(data []byte) error {
	var decoded struct {
		DefaultEnabled *bool `json:"defaultEnabled"`
		TTLSeconds     *int  `json:"ttlSeconds"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	if decoded.DefaultEnabled == nil || decoded.TTLSeconds == nil {
		return errors.New("videoShare requires defaultEnabled and ttlSeconds")
	}
	v.DefaultEnabled = *decoded.DefaultEnabled
	v.TTLSeconds = *decoded.TTLSeconds
	v.fieldsPresent = true
	return nil
}

// currentDeviceTimeSyncConfig 组装响应里的设备校时配置。
// Status 每次现算：页面上的「平台时间 / 校时时间 / 偏差」必须是最新值。
//
// NTPServer 回显的是**实际生效的地址**（没配过就是默认的阿里云），
// 不是配置里的原始字符串。前端输入框直接把它当值显示，不必再用 placeholder
// 提示默认值 —— 那样用户永远分不清「框里空的」到底是没配还是配错了。
func currentDeviceTimeSyncConfig() DeviceTimeSyncConfig {
	status := timesync.Default().Status()
	return DeviceTimeSyncConfig{
		Enabled:   gbconfig.DeviceTimeSyncEnabled(),
		NTPServer: strings.Join(gbconfig.DeviceTimeSyncNTPServers(), ","),
		Status:    &status,
	}
}

func currentVideoShareConfig() *VideoShareConfig {
	return &VideoShareConfig{
		DefaultEnabled: gbconfig.VideoShareDefaultEnabled(),
		TTLSeconds:     gbconfig.CurrentVideoShareTTLSeconds(),
		fieldsPresent:  true,
	}
}

var playAuthRuntimeReady atomic.Bool

// ServiceConfig is the single public contract for all dynamic GB service
// configuration. Keeping the aggregate here also gives OpenAPI consumers one
// stable resource instead of exposing every internal configuration family.
type ServiceConfig struct {
	PositionHistory                  PositionHistoryConfig                  `json:"positionHistory"`
	CloudRecordingRetention          CloudRecordingRetentionConfig          `json:"cloudRecordingRetention"`
	SDPExtension                     SDPExtensionConfig                     `json:"sdpExtension"`
	DeviceTimeSync                   DeviceTimeSyncConfig                   `json:"deviceTimeSync"`
	SyncChannelsOnOnline             SyncChannelsOnOnlineConfig             `json:"syncChannelsOnOnline"`
	OnlineOnHeartbeat                OnlineOnHeartbeatConfig                `json:"onlineOnHeartbeat"`
	SaveAlarmMessages                SaveAlarmMessagesConfig                `json:"saveAlarmMessages"`
	AlarmPopup                       AlarmPopupConfig                       `json:"alarmPopup"`
	SIPCommandTimeout                SIPCommandTimeoutConfig                `json:"sipCommandTimeout"`
	PreallocationMode                PreallocationModeConfig                `json:"preallocationMode"`
	IgnoreChannelOfflineStatusNotify IgnoreChannelOfflineStatusNotifyConfig `json:"ignoreChannelOfflineStatusNotify"`
	PTZDefaultSpeed                  PTZDefaultSpeedConfig                  `json:"ptzDefaultSpeed"`
	DefaultChannelStreamTransport    DefaultChannelStreamTransportConfig    `json:"defaultChannelStreamTransport"`
	DefaultPlaybackProtocol          DefaultPlaybackProtocolConfig          `json:"defaultPlaybackProtocol"`
	GlobalSubscriptions              GlobalSubscriptionConfig               `json:"globalSubscriptions"`
	ChannelTypeFilter                ChannelTypeFilterConfig                `json:"channelTypeFilter"`
	DefaultChannelAudio              DefaultChannelAudioConfig              `json:"defaultChannelAudio"`
	PlaybackSettings                 gbconfig.PlaybackSettings              `json:"playbackSettings"`
	FixedAddressPlayback             gbconfig.FixedAddressPlaybackSettings  `json:"fixedAddressPlayback"`
	PlayAuth                         gbconfig.PlayAuthSettings              `json:"playAuth"`
	PushAuth                         gbconfig.PushAuthSettings              `json:"pushAuth"`
	VideoShare                       *VideoShareConfig                      `json:"videoShare,omitempty"`
	RecordCacheTailToleranceSec      int                                    `json:"recordCacheTailToleranceSec"`
	SIPLog                           SIPLogUpdateResult                     `json:"sipLog"`
	Cascade                          *gbconfig.CascadeSettings              `json:"cascade,omitempty"`
	recordCacheTailTolerancePresent  bool
	videoSharePresent                bool
	// alarmPopupPresent 记录请求里是否带了 alarmPopup：老前端（或第三方聚合客户端）
	// 不带这个键时，零值 false 会把「默认开启」的弹窗静默关掉，必须保留现值。
	alarmPopupPresent bool
	// pushAuthPresent 同理，且后果更重：漏判会让「默认开启」的推流鉴权被一次
	// 不带该键的保存静默关成「任何人都能推」。
	pushAuthPresent bool
	// deviceTimeSyncPresent 记录请求里有没有整个 deviceTimeSync 键：缺了它时
	// 「零值 = 关」会顺手把用户配好的 NTP 服务器地址一起抹掉。
	deviceTimeSyncPresent bool
}

// UnmarshalJSON remembers whether the optional compatibility field was sent.
// Older clients may submit the aggregate without it; those requests retain the
// current value instead of turning the tolerance into an unintended zero.
func (s *ServiceConfig) UnmarshalJSON(data []byte) error {
	type serviceConfigAlias ServiceConfig
	var decoded serviceConfigAlias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	*s = ServiceConfig(decoded)
	_, s.recordCacheTailTolerancePresent = fields["recordCacheTailToleranceSec"]
	_, s.videoSharePresent = fields["videoShare"]
	_, s.alarmPopupPresent = fields["alarmPopup"]
	_, s.pushAuthPresent = fields["pushAuth"]
	_, s.deviceTimeSyncPresent = fields["deviceTimeSync"]
	return nil
}

func (sc *ServiceConfigController) GetServiceConfig(c *gin.Context) {
	if sc.playbackCompatibility != nil {
		unlock := sc.playbackCompatibility.Lock()
		defer unlock()
	}
	sc.Success(c, sc.currentServiceConfig())
}

func (sc *ServiceConfigController) currentServiceConfig() ServiceConfig {
	position := PositionHistoryConfig{Enabled: false, RetentionDays: defaultPositionHistoryRetentionDays}
	if app.ConfigYml != nil {
		if app.ConfigYml.Get(positionHistoryConfigKey) != nil {
			position.Enabled = app.ConfigYml.GetBool(positionHistoryConfigKey)
		}
		if days := app.ConfigYml.GetInt(positionHistoryRetentionDaysConfigKey); days >= 1 && days <= 365 {
			position.RetentionDays = days
		}
	}
	cloud := defaultCloudRecordingRetentionDays
	if app.ConfigYml != nil {
		if days := app.ConfigYml.GetInt(cloudRecordingRetentionDaysConfigKey); days >= 1 && days <= 365 {
			cloud = days
		}
	}
	cascade := gbconfig.CurrentCascadeSettings()
	return ServiceConfig{
		PositionHistory: position, CloudRecordingRetention: CloudRecordingRetentionConfig{RetentionDays: cloud},
		SDPExtension:         SDPExtensionConfig{Enabled: gbconfig.SDPExtensionEnabled()},
		DeviceTimeSync:       currentDeviceTimeSyncConfig(),
		SyncChannelsOnOnline: SyncChannelsOnOnlineConfig{Enabled: gbconfig.SyncChannelsOnOnline()}, OnlineOnHeartbeat: OnlineOnHeartbeatConfig{Enabled: gbconfig.OnlineOnHeartbeat()},
		SaveAlarmMessages: SaveAlarmMessagesConfig{Enabled: gbconfig.SaveAlarmMessages()}, AlarmPopup: AlarmPopupConfig{Enabled: gbconfig.AlarmPopupEnabled()}, SIPCommandTimeout: SIPCommandTimeoutConfig{TimeoutSec: gbconfig.SIPCommandTimeoutSec()},
		PreallocationMode: PreallocationModeConfig{Enabled: gbconfig.PreallocationMode()}, IgnoreChannelOfflineStatusNotify: IgnoreChannelOfflineStatusNotifyConfig{Enabled: gbconfig.IgnoreChannelOfflineStatusNotify()},
		PTZDefaultSpeed: PTZDefaultSpeedConfig{Level: currentPTZDefaultSpeedLevel()}, DefaultChannelStreamTransport: DefaultChannelStreamTransportConfig{Transport: gbconfig.CurrentDefaultChannelStreamTransport()},
		DefaultPlaybackProtocol: DefaultPlaybackProtocolConfig{Protocol: gbconfig.CurrentDefaultPlaybackProtocol()}, GlobalSubscriptions: GlobalSubscriptionConfig{Items: gbconfig.GlobalSubscriptionItems()},
		ChannelTypeFilter:   ChannelTypeFilterConfig{Types: gbconfig.ChannelTypeFilter()},
		DefaultChannelAudio: DefaultChannelAudioConfig{Enabled: gbconfig.DefaultChannelAudioEnabled()}, PlaybackSettings: gbconfig.CurrentPlaybackSettings(), FixedAddressPlayback: sc.fixedPlaybackSettings(),
		PlayAuth: gbconfig.CurrentPlayAuthSettings(), PushAuth: gbconfig.CurrentPushAuthSettings(), VideoShare: currentVideoShareConfig(), RecordCacheTailToleranceSec: gbconfig.CurrentRecordCacheTailToleranceSec(), SIPLog: SIPLogUpdateResult{Enabled: gbconfig.SIPTraceEnabled(), Applied: sc.sipTraceApplied(gbconfig.SIPTraceEnabled())},
		Cascade: &cascade,
	}
}

func (sc *ServiceConfigController) UpdateServiceConfig(c *gin.Context) {
	var request ServiceConfig
	if err := c.ShouldBindJSON(&request); err != nil {
		sc.Fail(c, "保存国标服务配置失败：请求格式无效", err, http.StatusBadRequest)
		return
	}
	if app.ConfigYml == nil {
		sc.Fail(c, "配置服务尚未初始化", nil, http.StatusServiceUnavailable)
		return
	}
	if sc.playbackCompatibility != nil {
		unlock := sc.playbackCompatibility.Lock()
		defer unlock()
		if err := sc.playbackCompatibility.Validate(request.FixedAddressPlayback); err != nil {
			sc.Fail(c, err.Error(), err, http.StatusConflict)
			return
		}
	}
	current := sc.currentServiceConfig()
	if !request.recordCacheTailTolerancePresent {
		request.RecordCacheTailToleranceSec = gbconfig.CurrentRecordCacheTailToleranceSec()
	}
	if !request.videoSharePresent {
		request.VideoShare = current.VideoShare
	} else if request.VideoShare == nil {
		sc.Fail(c, "保存国标服务配置失败：视频分享配置无效", nil, http.StatusBadRequest)
		return
	}
	// 老客户端不带 alarmPopup 时保留现值，别让零值把默认开启的弹窗关掉。
	if !request.alarmPopupPresent {
		request.AlarmPopup = AlarmPopupConfig{Enabled: gbconfig.AlarmPopupEnabled()}
	}
	// 推流鉴权同理：不带这个键就保留现值，否则一次老前端保存会把「必须带密钥」
	// 静默降级成「任何人都能推」。
	if !request.pushAuthPresent {
		request.PushAuth = gbconfig.CurrentPushAuthSettings()
	}
	// 设备校时：整个键缺失时保留开关与服务器；带了键但没带 ntpServer
	// （老前端只认开关）时至少保住用户配好的地址。
	if !request.deviceTimeSyncPresent {
		request.DeviceTimeSync.Enabled = gbconfig.DeviceTimeSyncEnabled()
		request.DeviceTimeSync.NTPServer = gbconfig.DeviceTimeSyncNTPServerRaw()
	} else if !request.DeviceTimeSync.ntpServerPresent {
		request.DeviceTimeSync.NTPServer = gbconfig.DeviceTimeSyncNTPServerRaw()
	}
	if err := validateServiceConfig(request); err != nil {
		sc.Fail(c, "保存国标服务配置失败："+err.Error(), err, http.StatusBadRequest)
		return
	}
	sc.playbackSettingsMu.Lock()
	defer sc.playbackSettingsMu.Unlock()
	unlock := logcleanup.LockConfig()
	previous := sc.currentServiceConfig()
	if request.Cascade == nil {
		request.Cascade = previous.Cascade
	}
	applyServiceConfig(request)
	if err := app.ConfigYml.SaveConfig(); err != nil {
		applyServiceConfig(previous)
		unlock()
		sc.Fail(c, "保存国标服务配置失败", err, http.StatusInternalServerError)
		return
	}
	if sc.playAuthTTLUpdater != nil && previous.PlayAuth.TTLSeconds != request.PlayAuth.TTLSeconds {
		if err := sc.playAuthTTLUpdater(time.Duration(request.PlayAuth.TTLSeconds) * time.Second); err != nil {
			applyServiceConfig(previous)
			_ = app.ConfigYml.SaveConfig()
			unlock()
			sc.Fail(c, "国标服务配置已保存，但播放鉴权有效期未应用", err, http.StatusInternalServerError)
			return
		}
	}
	unlock()
	if previous.SIPLog.Enabled != request.SIPLog.Enabled {
		if sc.reload != nil {
			if err := sc.reload(); err != nil {
				request.SIPLog.Applied = false
				request.SIPLog.ApplyError = err.Error()
			}
		}
	}
	request.FixedAddressPlayback = sc.fixedPlaybackSettings()
	// 校时配置有变化（或调用方带了 ?sync=1）时立刻取一次时：用户改完服务器
	// 点「保存」就能知道通不通，不必等后台 10 分钟那一轮。
	forceSync := forceTimeSyncRequested(c)
	if forceSync || previous.DeviceTimeSync.Enabled != request.DeviceTimeSync.Enabled ||
		previous.DeviceTimeSync.NTPServer != request.DeviceTimeSync.NTPServer {
		triggerDeviceTimeSync(c.Request.Context(), request.DeviceTimeSync.Enabled, request.DeviceTimeSync.NTPServer, forceSync)
	}
	request.DeviceTimeSync.Status = currentDeviceTimeSyncConfig().Status
	sc.SuccessWithMessage(c, "国标服务配置已更新", request)
}

func validateServiceConfig(v ServiceConfig) error {
	if err := gbconfig.ValidateDeviceTimeSyncNTPServers(v.DeviceTimeSync.NTPServer); err != nil {
		return err
	}
	if v.Cascade != nil {
		if err := gbconfig.ValidateCascadeSettings(*v.Cascade); err != nil {
			return err
		}
	}
	if err := gbconfig.ValidatePlaybackSettings(v.PlaybackSettings); err != nil {
		return err
	}
	if err := gbconfig.ValidateFixedAddressPlaybackSettings(v.FixedAddressPlayback); err != nil {
		return err
	}
	if err := gbconfig.ValidatePlayAuthSettings(v.PlayAuth, v.FixedAddressPlayback); err != nil {
		return err
	}
	if v.VideoShare == nil || !v.VideoShare.fieldsPresent || !gbconfig.ValidVideoShareTTLSeconds(v.VideoShare.TTLSeconds) {
		return errors.New("分享链接有效期必须为正整数分钟")
	}
	if err := gbconfig.ValidateRecordCacheTailToleranceSec(v.RecordCacheTailToleranceSec); err != nil {
		return err
	}
	if v.PositionHistory.RetentionDays < 1 || v.PositionHistory.RetentionDays > 365 || v.CloudRecordingRetention.RetentionDays < 1 || v.CloudRecordingRetention.RetentionDays > 365 {
		return errors.New("保留天数必须为1-365")
	}
	if v.PTZDefaultSpeed.Level < 1 || v.PTZDefaultSpeed.Level > 10 {
		return errors.New("云台默认速度必须为1-10")
	}
	if !gbconfig.IsSupportedChannelStreamTransport(v.DefaultChannelStreamTransport.Transport) {
		return errors.New("默认流传输方式无效")
	}
	if !gbconfig.IsSupportedPlaybackProtocol(v.DefaultPlaybackProtocol.Protocol) {
		return errors.New("默认播放协议无效")
	}
	seenSubscriptions := make(map[string]struct{}, len(v.GlobalSubscriptions.Items))
	for _, item := range v.GlobalSubscriptions.Items {
		if !gbconfig.IsSupportedGlobalSubscriptionItem(item) {
			return errors.New("全局订阅项目无效")
		}
		if _, exists := seenSubscriptions[item]; exists {
			return errors.New("全局订阅项目不能重复")
		}
		seenSubscriptions[item] = struct{}{}
	}
	if v.SIPCommandTimeout.TimeoutSec < 1 || v.SIPCommandTimeout.TimeoutSec > gbconfig.MaxSIPCommandTimeoutSec {
		return errors.New("SIP命令超时时间无效")
	}
	seenChannelTypes := make(map[string]struct{}, len(v.ChannelTypeFilter.Types))
	for _, code := range v.ChannelTypeFilter.Types {
		if !gbconfig.IsSupportedChannelTypeFilterCode(code) {
			return errors.New("过滤通道类型无效")
		}
		if _, exists := seenChannelTypes[code]; exists {
			return errors.New("过滤通道类型不能重复")
		}
		seenChannelTypes[code] = struct{}{}
	}
	return nil
}

func applyServiceConfig(v ServiceConfig) {
	if v.Cascade != nil {
		app.ConfigYml.Set(gbconfig.CascadeUserAgentConfigKey, v.Cascade.UserAgent)
		app.ConfigYml.Set(gbconfig.CascadePlatformNameConfigKey, v.Cascade.PlatformName)
		app.ConfigYml.Set(gbconfig.CascadeManufacturerConfigKey, v.Cascade.Manufacturer)
		app.ConfigYml.Set(gbconfig.CascadeModelConfigKey, v.Cascade.Model)
		app.ConfigYml.Set(gbconfig.CascadeCivilCodeConfigKey, v.Cascade.CivilCode)
		app.ConfigYml.Set(gbconfig.CascadeAddressConfigKey, v.Cascade.Address)
	}
	app.ConfigYml.Set(positionHistoryConfigKey, v.PositionHistory.Enabled)
	app.ConfigYml.Set(positionHistoryRetentionDaysConfigKey, v.PositionHistory.RetentionDays)
	app.ConfigYml.Set(cloudRecordingRetentionDaysConfigKey, v.CloudRecordingRetention.RetentionDays)
	app.ConfigYml.Set(gbconfig.SDPExtensionConfigKey, v.SDPExtension.Enabled)
	app.ConfigYml.Set(gbconfig.DeviceTimeSyncEnabledConfigKey, v.DeviceTimeSync.Enabled)
	app.ConfigYml.Set(gbconfig.DeviceTimeSyncNTPServerConfigKey, v.DeviceTimeSync.NTPServer)
	app.ConfigYml.Set(gbconfig.SyncChannelsOnOnlineConfigKey, v.SyncChannelsOnOnline.Enabled)
	app.ConfigYml.Set(gbconfig.OnlineOnHeartbeatConfigKey, v.OnlineOnHeartbeat.Enabled)
	app.ConfigYml.Set(gbconfig.SaveAlarmMessagesConfigKey, v.SaveAlarmMessages.Enabled)
	app.ConfigYml.Set(gbconfig.AlarmPopupEnabledConfigKey, v.AlarmPopup.Enabled)
	app.ConfigYml.Set(gbconfig.SIPCommandTimeoutSecConfigKey, v.SIPCommandTimeout.TimeoutSec)
	app.ConfigYml.Set(gbconfig.PreallocationModeConfigKey, v.PreallocationMode.Enabled)
	app.ConfigYml.Set(gbconfig.IgnoreChannelOfflineStatusNotifyConfigKey, v.IgnoreChannelOfflineStatusNotify.Enabled)
	app.ConfigYml.Set(ptzDefaultSpeedLevelConfigKey, v.PTZDefaultSpeed.Level)
	app.ConfigYml.Set(gbconfig.DefaultChannelStreamTransportConfigKey, v.DefaultChannelStreamTransport.Transport)
	app.ConfigYml.Set(gbconfig.DefaultPlaybackProtocolConfigKey, v.DefaultPlaybackProtocol.Protocol)
	app.ConfigYml.Set(gbconfig.GlobalSubscriptionItemsConfigKey, v.GlobalSubscriptions.Items)
	app.ConfigYml.Set(gbconfig.ChannelTypeFilterConfigKey, v.ChannelTypeFilter.Types)
	app.ConfigYml.Set(gbconfig.DefaultChannelAudioEnabledConfigKey, v.DefaultChannelAudio.Enabled)
	app.ConfigYml.Set(gbconfig.PlayRequestTimeoutMsConfigKey, v.PlaybackSettings.PlayTimeoutMs)
	app.ConfigYml.Set(gbconfig.DefaultChannelOnDemandLiveConfigKey, v.PlaybackSettings.OnDemandLive)
	app.ConfigYml.Set(gbconfig.DefaultChannelCloudRecordingConfigKey, v.PlaybackSettings.CloudRecordingEnabled)
	app.ConfigYml.Set(gbconfig.FixedAddressEnabledConfigKey, v.FixedAddressPlayback.FixedAddressEnabled)
	app.ConfigYml.Set(gbconfig.AutoOnDemandEnabledConfigKey, v.FixedAddressPlayback.AutoOnDemandEnabled)
	app.ConfigYml.Set(gbconfig.PlayAuthEnabledConfigKey, v.PlayAuth.Enabled)
	app.ConfigYml.Set(gbconfig.PlayAuthBindClientIPConfigKey, v.PlayAuth.BindClientIP)
	app.ConfigYml.Set(gbconfig.PlayAuthTTLSecondsConfigKey, v.PlayAuth.TTLSeconds)
	app.ConfigYml.Set(gbconfig.PushAuthEnabledConfigKey, v.PushAuth.Enabled)
	app.ConfigYml.Set(gbconfig.VideoShareDefaultEnabledConfigKey, v.VideoShare.DefaultEnabled)
	app.ConfigYml.Set(gbconfig.VideoShareTTLSecondsConfigKey, v.VideoShare.TTLSeconds)
	app.ConfigYml.Set(gbconfig.RecordCacheTailToleranceSecConfigKey, v.RecordCacheTailToleranceSec)
	app.ConfigYml.Set(gbconfig.SIPTraceEnabledConfigKey, v.SIPLog.Enabled)
}

func SetPlayAuthRuntimeReady(ready bool) {
	playAuthRuntimeReady.Store(ready)
}

// forceTimeSyncRequested 判调用方是否要求「无论配置有没有变，都立刻取一次时」。
//
// 前端「立即校时」按钮就是这么用的：它走同一个 PUT（避免为一次动作再开一条
// 路由和一套权限），但带上 ?sync=1 让后端跳过去重判断。关闭状态下也允许触发 ——
// 用户往往想先测服务器通不通，再决定要不要开启。
func forceTimeSyncRequested(c *gin.Context) bool {
	if c == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(c.Query("sync"))) {
	case "1", "true", "yes":
		return true
	}
	return false
}

// triggerDeviceTimeSync 异步跑一次取时，不阻塞保存响应
// （服务器不通时单台重试下来可能要好几秒）。
//
// baseCtx 必须来自 HTTP 请求：取时比这次请求活得久，用 WithoutCancel 保留
// 请求上下文里的日志/追踪字段，又不让它随响应结束被取消。
// （本包禁止直接使用 context.Background()，见 logging_http_test.go 的守卫。）
func triggerDeviceTimeSync(baseCtx context.Context, enabled bool, rawServer string, force bool) {
	if !enabled && !force {
		return
	}
	servers := gbconfig.SplitDeviceTimeSyncNTPServers(rawServer)
	if len(servers) == 0 {
		servers = []string{gbconfig.DefaultDeviceTimeSyncNTPServer}
	}
	go func() {
		// 预算按服务器台数算（每台 3 次尝试），再多留 5 秒余量。
		// ⛔ 别拍一个固定的小值：那会在第一台服务器超时时就把 ctx 掐掉，用户点
		// 「立即校时」只会看到一个 "context deadline exceeded"，看不出是服务器不通。
		budget := timesync.RoundBudget(len(servers)) + 5*time.Second
		ctx, cancel := context.WithTimeout(context.WithoutCancel(baseCtx), budget)
		defer cancel()
		timesync.Default().EnsureSync(ctx, servers)
	}()
}

// ServiceConfigController 提供国标服务配置页面使用的单项动态配置接口。
// 这里不复用 /api/config/update，避免页面提交时覆盖系统和安全配置。
type ServiceConfigController struct {
	controllers.Common
	reload                SIPTraceReloader
	runtimeEnabled        SIPTraceRuntimeProvider
	playAuthTTLUpdater    PlayAuthTTLUpdater
	playbackSettingsMu    sync.Mutex
	playbackCompatibility *PlaybackCompatibility
}

func (sc *ServiceConfigController) SetPlaybackCompatibility(policy *PlaybackCompatibility) {
	sc.playbackCompatibility = policy
}

func (sc *ServiceConfigController) fixedPlaybackSettings() gbconfig.FixedAddressPlaybackSettings {
	if sc.playbackCompatibility != nil {
		return sc.playbackCompatibility.Settings()
	}
	return gbconfig.CurrentFixedAddressPlaybackSettings()
}

func NewServiceConfigController() *ServiceConfigController {
	return &ServiceConfigController{}
}

func (sc *ServiceConfigController) SetSIPTraceReloader(reload SIPTraceReloader) {
	sc.reload = reload
}

func (sc *ServiceConfigController) SetSIPTraceRuntimeProvider(provider SIPTraceRuntimeProvider) {
	sc.runtimeEnabled = provider
}

func (sc *ServiceConfigController) SetPlayAuthTTLUpdater(updater PlayAuthTTLUpdater) {
	sc.playAuthTTLUpdater = updater
}

func (sc *ServiceConfigController) sipTraceApplied(enabled bool) bool {
	return sc.runtimeEnabled == nil || sc.runtimeEnabled() == enabled
}

func currentPTZDefaultSpeedLevel() int {
	if app.ConfigYml != nil {
		if level := app.ConfigYml.GetInt(ptzDefaultSpeedLevelConfigKey); level >= 1 && level <= 10 {
			return level
		}
	}
	return defaultPTZSpeedLevel
}

// CloudRecordingRetentionDays 返回云端录像及录像缓存统一使用的保留天数。
// 未配置或配置非法时使用默认值，供运行时服务装配读取。
func CloudRecordingRetentionDays() int {
	if app.ConfigYml != nil {
		if days := app.ConfigYml.GetInt(cloudRecordingRetentionDaysConfigKey); days >= minCloudRecordingRetentionDays && days <= maxCloudRecordingRetentionDays {
			return days
		}
	}
	return defaultCloudRecordingRetentionDays
}
