/**
 * 国标类型码（20 位编码第 11-13 位）在通道列表里的展示与能力判定。
 *
 * ⛔ 与后端 `app/gb28181/models/gb_channel.go` 的 IsPlayableChannelType
 * 必须同源：那边拒绝点播，这边隐藏/禁用播放入口。两边不一致会出现
 * 「按钮能点但后端报错」或「明明能播却没有按钮」。
 */

export type ChannelKind = "video" | "alarm" | "voice" | "other";

const ALARM_CODES = new Set(["134", "135", "140"]);
const VOICE_CODES = new Set(["136", "137"]);
const VIDEO_CODES = new Set(["131", "132", "111", "112", "113", "114", "115", "116", "118", "119", "120", "121"]);

/** 类型码 → 短标签；空串 = 存量/人工通道，按视频通道展示。 */
export function channelTypeLabel(typeCode?: string | null): string {
  const code = (typeCode ?? "").trim();
  switch (code) {
    case "":
      return "视频通道";
    case "131":
      return "摄像机";
    case "132":
      return "网络摄像机";
    case "134":
      return "报警输入";
    case "135":
    case "140":
      return "报警输出";
    case "136":
      return "语音输入";
    case "137":
      return "语音输出";
    default:
      return VIDEO_CODES.has(code) ? "视频通道" : `类型 ${code}`;
  }
}

export function channelKind(typeCode?: string | null): ChannelKind {
  const code = (typeCode ?? "").trim();
  if (code === "" || VIDEO_CODES.has(code)) return "video";
  if (ALARM_CODES.has(code)) return "alarm";
  if (VOICE_CODES.has(code)) return "voice";
  return "other";
}

/**
 * 是否可能出视频流（可点播）。
 * 与后端 `models.IsPlayableChannelType` 的集合保持一致。
 */
export function isPlayableChannelType(typeCode?: string | null): boolean {
  const code = (typeCode ?? "").trim();
  return code === "" || VIDEO_CODES.has(code);
}

/** 不可播放时给按钮的说明文案。 */
export function unplayableChannelHint(typeCode?: string | null): string {
  const kind = channelKind(typeCode);
  if (kind === "alarm") return "报警通道不支持视频播放";
  if (kind === "voice") return "语音通道不支持视频播放";
  return "该类型通道不支持视频播放";
}
