import type { CascadeSettingsConfig, DeviceTimeSyncStatus } from "@/api/gb28181";

export interface StaticServiceConfigDraft {
  videoShare: {
    defaultEnabled: boolean;
    ttlChoice: "180" | "300" | "1800" | "3600" | "custom";
    customMinutes: number;
  };
  defaultChannelStreamTransport: "UDP" | "TCP-Active" | "TCP-Passive";
  globalSubscriptionItems: Array<"catalog" | "mobile_position" | "alarm" | "ptz_precise_position">;
  /** 全局过滤通道类型：命中的类型码在入库时直接丢弃。空数组 = 全部入库。 */
  channelTypeFilter: string[];
  defaultChannelAudioEnabled: boolean;
  saveMobilePositionHistory: boolean;
  positionHistoryRetentionDays: number;
  sdpExtension: boolean;
  deviceTimeSync: boolean;
  /** 校时服务器（NTP）。可填多个，逗号分隔，按序主备；空串 = 用后端默认值。 */
  deviceTimeSyncServer: string;
  ptzSpeed: number;
  syncChannelsOnOnline: boolean;
  sipLogEnabled: boolean;
  cloudRecordingRetentionDays: number;
  ignoreChannelOfflineStatusNotify: boolean;
  onlineOnHeartbeat: boolean;
  saveAlarmMessages: boolean;
  // 设备告警实时弹出（右侧浮层）。与 saveAlarmMessages 相互独立：
  // 不落库也能弹，落库也可以不弹。默认开启。
  alarmPopup: boolean;
  sipTimeoutSec: number;
  preallocationMode: boolean;
  recordCacheTailToleranceSec: number;
  playback: {
    defaultProtocol: "ws-flv" | "http-flv" | "hls" | "webrtc";
    fixedAddressEnabled: boolean;
    autoOnDemandEnabled: boolean;
    authEnabled: boolean;
    authBindClientIP: boolean;
    authTTLSeconds: number;
    /** 推流鉴权：管「谁能往平台推流」，与播放鉴权方向相反。默认开启。 */
    pushAuthEnabled: boolean;
    playTimeoutMs: number;
    cloudRecordingEnabled: boolean;
    onDemandLive: boolean;
  };
  cascade: CascadeSettingsConfig;
}

export const staticServiceConfigLabels = [
  "新通道默认流传输模式",
  "全局订阅项目",
  "过滤通道类型",
  "全局通道开启音频",
  "保存移动位置历史轨迹",
  "位置历史保留天数（天）",
  "扩展 SDP 兼容模式",
  "云台默认速度",
  "设备上线时同步通道",
  "是否开启SIP日志",
  "云端录像默认保留天数（天）",
  "忽略通道离线/异常通知",
  "心跳恢复设备在线状态",
  "是否存储报警消息",
  "设备告警实时弹出",
  "SIP 命令超时时间（秒）",
  "预分配模式",
  "录像缓存尾部容差（秒）"
] as const;

export const playbackServiceConfigLabels = [
  "默认播放协议",
  "固定播放地址",
  "自动点播",
  "播放鉴权",
  "绑定客户端 IP",
  "凭证有效期（秒）",
  "推流鉴权",
  "点播超时时间（毫秒）",
  "云端录像",
  "按需直播"
] as const;

export const cascadeServiceConfigLabels = ["User-Agent", "平台名称", "厂商", "型号", "行政区划", "安装地址"] as const;

// 设备校时独立成页签：它会影响现场设备的系统时间（进而影响录像时间轴与报警
// 时间），和「国标相关」里那些纯平台侧开关的风险等级不同，放在一起容易被顺手打开。
export const timeSyncServiceConfigLabels = ["启用设备校时", "校时服务器", "立即校时"] as const;

export function createCascadeSettingsDraft(): CascadeSettingsConfig {
  return {
    userAgent: "UVP-GB28181",
    platformName: "UVP GB28181",
    manufacturer: "UVP",
    model: "UVP-GB28181",
    civilCode: "",
    address: ""
  };
}

export function validateCascadeSettings(settings: CascadeSettingsConfig): Partial<Record<keyof CascadeSettingsConfig, string>> {
  const errors: Partial<Record<keyof CascadeSettingsConfig, string>> = {};
  const fields = ["userAgent", "platformName", "manufacturer", "model", "address"] as const;
  for (const field of fields) {
    const value = settings[field];
    if (field !== "address" && !value.trim()) errors[field] = "不能为空";
    const max = field === "address" ? 256 : 128;
    if ([...value].length > max) errors[field] = `最多 ${max} 个字符`;
    if (/[\u0000-\u001f\u007f-\u009f]/.test(value)) errors[field] = "不能包含控制字符";
  }
  if (settings.civilCode && !/^(?:\d{2}|\d{4}|\d{6}|\d{8})$/.test(settings.civilCode)) {
    errors.civilCode = "请输入 2、4、6 或 8 位数字";
  }
  return errors;
}

export function createStaticServiceConfigDraft(): StaticServiceConfigDraft {
  return {
    videoShare: { defaultEnabled: false, ttlChoice: "300", customMinutes: 5 },
    defaultChannelStreamTransport: "TCP-Passive",
    globalSubscriptionItems: [],
    channelTypeFilter: [],
    defaultChannelAudioEnabled: true,
    saveMobilePositionHistory: false,
    positionHistoryRetentionDays: 7,
    sdpExtension: false,
    deviceTimeSync: false,
    deviceTimeSyncServer: "",
    ptzSpeed: 6,
    syncChannelsOnOnline: true,
    sipLogEnabled: false,
    cloudRecordingRetentionDays: 7,
    ignoreChannelOfflineStatusNotify: false,
    onlineOnHeartbeat: true,
    saveAlarmMessages: false,
    alarmPopup: true,
    sipTimeoutSec: 10,
    preallocationMode: false,
    recordCacheTailToleranceSec: 2,
    playback: {
      defaultProtocol: "ws-flv",
      fixedAddressEnabled: true,
      autoOnDemandEnabled: false,
      authEnabled: false,
      authBindClientIP: false,
      authTTLSeconds: 120,
      // 推流鉴权默认开启：与后端 gb28181.push.auth.enabled 的缺省值一致。
      pushAuthEnabled: true,
      playTimeoutMs: 15000,
      cloudRecordingEnabled: false,
      onDemandLive: true
    },
    cascade: createCascadeSettingsDraft()
  };
}

export type VideoShareTTLChoice = StaticServiceConfigDraft["videoShare"]["ttlChoice"];

const maxVideoShareMinutes = Math.floor(Number.MAX_SAFE_INTEGER / 60);

export function videoShareTTLChoiceFromSeconds(
  seconds: number
): Pick<StaticServiceConfigDraft["videoShare"], "ttlChoice" | "customMinutes"> {
  if ([180, 300, 1800, 3600].includes(seconds)) {
    return { ttlChoice: String(seconds) as VideoShareTTLChoice, customMinutes: seconds / 60 };
  }
  return { ttlChoice: "custom", customMinutes: seconds / 60 };
}

export function resolveVideoShareTTLSeconds(choice: VideoShareTTLChoice, customMinutes: number): number | undefined {
  if (choice !== "custom") return Number(choice);
  if (!Number.isSafeInteger(customMinutes) || customMinutes < 1 || customMinutes > maxVideoShareMinutes) return undefined;
  return customMinutes * 60;
}

export interface PlayAuthDraft {
  authEnabled: boolean;
  authBindClientIP: boolean;
  authTTLSeconds?: number;
}

export function normalizePlayAuthConfig(config: PlayAuthDraft): Required<PlayAuthDraft> {
  return {
    authEnabled: config.authEnabled,
    authBindClientIP: config.authEnabled && config.authBindClientIP,
    authTTLSeconds: Number.isInteger(config.authTTLSeconds) ? config.authTTLSeconds! : 120
  };
}

// ===== 设备校时 =====

/** 与后端 MaxDeviceTimeSyncNTPServers 保持一致。 */
export const MAX_TIME_SYNC_SERVERS = 4;

/**
 * 把用户输入切成服务器列表。中英文逗号、分号、空白都当分隔符 ——
 * 现场从文档里复制地址时常混着用。
 */
export function splitTimeSyncServers(raw: string): string[] {
  return raw
    .split(/[,，;；\s]+/)
    .map(item => item.trim())
    .filter(Boolean);
}

/**
 * 校时服务器输入校验。
 *
 * ⛔ 真源在后端（gbconfig.ValidateDeviceTimeSyncNTPServers）：这里只是让用户
 * 在点保存之前就看到错误，别在前端「发明」后端不认的规则。返回 undefined 表示通过。
 */
export function validateTimeSyncServers(raw: string): string | undefined {
  const servers = splitTimeSyncServers(raw);
  if (servers.length === 0) return undefined; // 留空 = 用默认的阿里云
  if (servers.length > MAX_TIME_SYNC_SERVERS) return `最多填写 ${MAX_TIME_SYNC_SERVERS} 个服务器`;
  const seen = new Set<string>();
  for (const server of servers) {
    if ([...server].length > 253) return "服务器地址最多 253 个字符";
    if (!/^[A-Za-z0-9.\-_:%[\]]+$/.test(server)) return `服务器「${server}」包含非法字符`;
    if (seen.has(server.toLowerCase())) return `服务器「${server}」重复`;
    seen.add(server.toLowerCase());
    // 先认 [IPv6] 与 [IPv6]:port —— 它们内部的冒号不是端口分隔符。
    const bracketed = server.match(/^\[[^[\]]+\](?::(\d+))?$/);
    if (bracketed) {
      if (bracketed[1] !== undefined && !isValidPort(bracketed[1])) {
        return `服务器「${server}」的端口必须是 1-65535`;
      }
      continue;
    }
    const colonCount = (server.match(/:/g) ?? []).length;
    if (colonCount === 0) continue; // 纯主机名/IPv4，交给 DNS 与运行时补 123
    if (colonCount > 1) return `服务器「${server}」格式无效（IPv6 请写成 [地址]:端口）`;
    const port = server.slice(server.indexOf(":") + 1);
    if (!isValidPort(port)) return `服务器「${server}」的端口必须是 1-65535`;
  }
  return undefined;
}

function isValidPort(raw: string): boolean {
  if (!/^\d+$/.test(raw)) return false;
  const port = Number(raw);
  return Number.isInteger(port) && port >= 1 && port <= 65535;
}

/** 把 ISO 时间格式化成「YYYY-MM-DD HH:mm:ss」（本地时区），空值返回空串。 */
export function formatTimeSyncMoment(value?: string): string {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "";
  const pad = (input: number) => String(input).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(
    date.getMinutes()
  )}:${pad(date.getSeconds())}`;
}

/**
 * 偏差展示：小于 1 秒用毫秒，秒级以上带符号保留一位小数。
 * 正数 = 平台慢了（下发时间往后拨），负数 = 平台快了。
 */
export function formatTimeSyncOffset(offsetMs: number): string {
  if (!Number.isFinite(offsetMs)) return "--";
  const sign = offsetMs > 0 ? "+" : offsetMs < 0 ? "-" : "";
  const absolute = Math.abs(offsetMs);
  if (absolute < 1000) return `${sign}${absolute} ms`;
  return `${sign}${(absolute / 1000).toFixed(1)} s`;
}

/**
 * 把后端那条冗长的原始报错压成一句人话，放在提示条标题上。
 *
 * ⛔ 原始错误必须照样保留（里面有「read udp 192.168.10.106:59113->1.82.219.234:123」
 * 这种判断「是 DNS 还是 UDP 被拦」的关键信息），只是不该让它当标题 ——
 * 一整条 Go 错误文本挂在页面上，用户只会觉得「这玩意儿一直在报错」。
 */
export function summarizeTimeSyncError(raw?: string): string {
  const detail = (raw || "").trim();
  if (!detail) return "";
  const rules: Array<[RegExp, string]> = [
    [/拒绝服务|stratum=0/i, "服务器拒绝提供时间（被限流或策略拒绝）"],
    [/尚未同步|stratum=[1-9]/i, "服务器自己的时间还没校准"],
    [/格式无效|未配置校时服务器/i, "校时服务器地址无效"],
    [/应答超时|i\/o timeout|deadline exceeded|timeout/i, "连接超时，没等到服务器应答"],
    [/no such host|lookup |server misbehaving/i, "域名解析失败"],
    [/connection refused|network is unreachable|connect: /i, "连不上服务器"]
  ];
  for (const [pattern, text] of rules) {
    if (pattern.test(detail)) return text;
  }
  return "校时失败";
}

/**
 * 「立即校时」之后还要不要继续回读状态。
 *
 * 判据只有两条：取时没结束就继续；回读失败（status 为 undefined）也算没结束 ——
 * ⛔ 这里最容易写错成 `status?.syncing`：那样一次网络抖动就会让轮询停掉，界面
 * 永久停在上一帧的「校时中…」，用户看到的就是「一直转圈」。
 */
export function shouldContinueTimeSyncPoll(status: DeviceTimeSyncStatus | undefined, pollCount: number, limit: number): boolean {
  if (pollCount >= limit) return false;
  return status === undefined || status.syncing === true;
}
