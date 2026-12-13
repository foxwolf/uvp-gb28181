import { describe, expect, it } from "vitest";
import {
  cascadeServiceConfigLabels,
  createStaticServiceConfigDraft,
  formatTimeSyncMoment,
  formatTimeSyncOffset,
  normalizePlayAuthConfig,
  shouldContinueTimeSyncPoll,
  splitTimeSyncServers,
  summarizeTimeSyncError,
  timeSyncServiceConfigLabels,
  validateCascadeSettings,
  validateTimeSyncServers,
  playbackServiceConfigLabels,
  staticServiceConfigLabels,
  resolveVideoShareTTLSeconds,
  videoShareTTLChoiceFromSeconds
} from "./serviceConfigState";

describe("static service config draft", () => {
  it("matches the reference controls without SIP access identity fields", () => {
    const draft = createStaticServiceConfigDraft();
    expect(draft.videoShare).toEqual({ defaultEnabled: false, ttlChoice: "300", customMinutes: 5 });
    expect(draft.defaultChannelStreamTransport).toBe("TCP-Passive");
    expect(draft.globalSubscriptionItems).toEqual([]);
    expect(draft.defaultChannelAudioEnabled).toBe(true);
    expect(draft.cloudRecordingRetentionDays).toBe(7);

    // 不再锁死清单条数：同期还有别的配置项在往这里加，锁数字会让并行开发互相
    // 打断。改为逐项断言「必须有 / 必须没有」，漏项与误加同样能发现。
    expect(staticServiceConfigLabels).not.toContain("扫码配网地址");
    expect(staticServiceConfigLabels).not.toContain("抓拍回传地址");
    expect(draft).not.toHaveProperty("qrProvisionBaseUrl");
    expect(draft).not.toHaveProperty("snapshotUploadBaseUrl");
    expect(staticServiceConfigLabels).toContain("设备告警实时弹出");
    // 弹窗与落库是两个独立开关，弹窗默认开启（后端缺省即 true）
    expect(draft.alarmPopup).toBe(true);
    expect(draft.saveAlarmMessages).toBe(false);
    expect(staticServiceConfigLabels).toContain("云端录像默认保留天数（天）");
    expect(staticServiceConfigLabels).toContain("新通道默认流传输模式");
    expect(staticServiceConfigLabels).toContain("全局订阅项目");
    expect(staticServiceConfigLabels).toContain("全局通道开启音频");
    expect(staticServiceConfigLabels).toContain("扩展 SDP 兼容模式");
    // 设备校时已拆成独立页签：它会真的改现场设备的系统时间，风险等级和
    // 「国标相关」里那些纯平台侧开关不同，不能再混在一起。
    expect(staticServiceConfigLabels).not.toContain("设备校时");
    expect(timeSyncServiceConfigLabels).toEqual(["启用设备校时", "校时服务器", "立即校时"]);
    expect(draft.deviceTimeSync).toBe(false);
    expect(draft.deviceTimeSyncServer).toBe("");
    expect(staticServiceConfigLabels).toContain("云台默认速度");
    expect(staticServiceConfigLabels).toContain("忽略通道离线/异常通知");
    expect(staticServiceConfigLabels).toContain("心跳恢复设备在线状态");
    expect(staticServiceConfigLabels).toContain("SIP 命令超时时间（秒）");
    expect(staticServiceConfigLabels).toContain("录像缓存尾部容差（秒）");
    expect(draft.positionHistoryRetentionDays).toBe(7);
    expect(staticServiceConfigLabels).not.toContain("SIP 日志保留天数（天）");
    expect(draft.ptzSpeed).toBe(6);
    expect(draft.syncChannelsOnOnline).toBe(true);
    expect(draft.ignoreChannelOfflineStatusNotify).toBe(false);
    expect(draft.sipTimeoutSec).toBe(10);
    expect(draft).not.toHaveProperty("notifyCacheMaxLength");
    expect(draft).not.toHaveProperty("useRequestIpAsStreamIp");
    expect(draft).not.toHaveProperty("useDeviceSourceIpAsReplyIp");
    expect(draft).not.toHaveProperty("broadcastMissingGbId");
    expect(staticServiceConfigLabels).not.toContain("使用来源请求ip作为streamIp");
    expect(staticServiceConfigLabels).not.toContain("是否使用设备来源IP作为回复IP");
    expect(staticServiceConfigLabels).not.toContain("缺少国标ID是否给所有上级发送消息");
    expect(staticServiceConfigLabels).not.toContain("设置notify缓存队列最大长度");
    expect(playbackServiceConfigLabels).toHaveLength(10);
    expect(playbackServiceConfigLabels).not.toContain("推流是否录制");
    // 「推流鉴权」原先在「参考实现有、我们不要」的清单里；2026-12-05 明确要求加上
    // （默认开启，未登记的推流一律拒绝），所以改为「必须有」。
    expect(playbackServiceConfigLabels).toContain("推流鉴权");
    expect(cascadeServiceConfigLabels).toEqual(["User-Agent", "平台名称", "厂商", "型号", "行政区划", "安装地址"]);
    expect(draft.playback.fixedAddressEnabled).toBe(true);
    expect(draft.playback.autoOnDemandEnabled).toBe(false);
    expect(draft.playback.authEnabled).toBe(false);
    expect(draft.playback.authBindClientIP).toBe(false);
    expect(draft.playback.authTTLSeconds).toBe(120);
    // 推流鉴权默认开启：后端缺省即 true，前端初值必须一致，否则一进页面就显示「有改动」。
    expect(draft.playback.pushAuthEnabled).toBe(true);
    expect(draft.playback).not.toHaveProperty("autoInvite");
    expect(draft.playback.playTimeoutMs).toBe(15000);
    expect(draft.playback.onDemandLive).toBe(true);
    expect(draft.playback.cloudRecordingEnabled).toBe(false);
    expect(playbackServiceConfigLabels).toContain("按需直播");
    expect(playbackServiceConfigLabels).toContain("固定播放地址");
    expect(playbackServiceConfigLabels).toContain("自动点播");
    expect(playbackServiceConfigLabels).toContain("播放鉴权");
    expect(playbackServiceConfigLabels).toContain("绑定客户端 IP");
    expect(playbackServiceConfigLabels).toContain("凭证有效期（秒）");
    expect(playbackServiceConfigLabels).not.toContain("是否开启无人观看自动停止");
    expect(draft.playback).not.toHaveProperty("recordPushStream");
    expect(draft.playback).not.toHaveProperty("pushAuth");
    expect(draft.cascade).toEqual({
      userAgent: "UVP-GB28181",
      platformName: "UVP GB28181",
      manufacturer: "UVP",
      model: "UVP-GB28181",
      civilCode: "",
      address: ""
    });
    expect(draft.cascade).not.toHaveProperty("parentInviteTimeoutMs");
    expect(staticServiceConfigLabels).not.toContain("SIP平台 ID");
    expect(staticServiceConfigLabels).not.toContain("SIP端口");
    expect(staticServiceConfigLabels).not.toContain("SIP域");
    expect(staticServiceConfigLabels).not.toContain("SIP密码");
  });

  it("resolves the global video-share expiry options and validates custom minutes", () => {
    expect([180, 300, 1800, 3600].map(seconds => videoShareTTLChoiceFromSeconds(seconds).ttlChoice)).toEqual([
      "180",
      "300",
      "1800",
      "3600"
    ]);
    expect(videoShareTTLChoiceFromSeconds(420)).toEqual({ ttlChoice: "custom", customMinutes: 7 });
    expect(resolveVideoShareTTLSeconds("custom", 7)).toBe(420);
    for (const invalid of [0, -1, 1.5, Number.MAX_SAFE_INTEGER]) {
      expect(resolveVideoShareTTLSeconds("custom", invalid)).toBeUndefined();
    }
  });

  it("validates shared cascade identity and administrative codes before saving", () => {
    const valid = createStaticServiceConfigDraft().cascade;
    for (const civilCode of ["", "34", "3402", "340200", "34020001"]) {
      expect(validateCascadeSettings({ ...valid, civilCode })).toEqual({});
    }
    expect(validateCascadeSettings({ ...valid, userAgent: "UVP\r\nInjected: true" })).toHaveProperty("userAgent");
    expect(validateCascadeSettings({ ...valid, platformName: "  " })).toHaveProperty("platformName");
    expect(validateCascadeSettings({ ...valid, civilCode: "34020x" })).toHaveProperty("civilCode");
    expect(validateCascadeSettings({ ...valid, civilCode: "340" })).toHaveProperty("civilCode");
    expect(validateCascadeSettings({ ...valid, userAgent: "a".repeat(129) })).toHaveProperty("userAgent");
    expect(validateCascadeSettings({ ...valid, address: "a".repeat(257) })).toHaveProperty("address");
  });

  it("splits and validates time sync servers the same way the backend does", () => {
    expect(splitTimeSyncServers("ntp.ntsc.ac.cn，10.0.0.5 ; ntp.aliyun.com")).toEqual([
      "ntp.ntsc.ac.cn",
      "10.0.0.5",
      "ntp.aliyun.com"
    ]);
    // 留空 = 用后端默认的国家授时中心，不算错误。
    expect(validateTimeSyncServers("")).toBeUndefined();
    expect(validateTimeSyncServers("ntp.ntsc.ac.cn,10.0.0.5:123")).toBeUndefined();
    expect(validateTimeSyncServers("[::1]:123")).toBeUndefined();
    expect(validateTimeSyncServers("http://ntp.example.com")).toBeTruthy();
    expect(validateTimeSyncServers("10.0.0.5:70000")).toContain("1-65535");
    expect(validateTimeSyncServers("a.example,a.example")).toContain("重复");
    expect(validateTimeSyncServers("::1")).toContain("IPv6");
    expect(validateTimeSyncServers("a,b,c,d,e")).toContain("最多");
  });

  it("formats time sync moments and offsets for the status card", () => {
    expect(formatTimeSyncMoment(undefined)).toBe("");
    expect(formatTimeSyncMoment("not-a-date")).toBe("");
    // 用本地时区构造，避免用例依赖运行机器的时区。
    const local = new Date(2026, 11, 13, 11, 20, 31);
    expect(formatTimeSyncMoment(local.toISOString())).toBe("2026-12-13 11:20:31");
    expect(formatTimeSyncOffset(0)).toBe("0 ms");
    expect(formatTimeSyncOffset(412)).toBe("+412 ms");
    expect(formatTimeSyncOffset(-412)).toBe("-412 ms");
    expect(formatTimeSyncOffset(1500)).toBe("+1.5 s");
    expect(formatTimeSyncOffset(-1250)).toBe("-1.3 s");
  });

  it("summarizes the raw SNTP error into one readable line", () => {
    // 这些原文都来自后端 timesync 的真实报错，压缩后的标题要能对上。
    expect(
      summarizeTimeSyncError(
        "等待校时服务器 ntp.ntsc.ac.cn:123 应答超时: read udp 192.168.10.106:59113->1.82.219.234:123: i/o timeout（已重试 3 次）"
      )
    ).toBe("连接超时，没等到服务器应答");
    expect(summarizeTimeSyncError("校时服务器 10.0.0.5 拒绝服务（stratum=0）")).toContain("拒绝");
    expect(summarizeTimeSyncError("校时服务器 10.0.0.5 自身尚未同步（stratum=16）")).toContain("没校准");
    expect(summarizeTimeSyncError("校对服务器地址格式无效")).toContain("无效");
    expect(summarizeTimeSyncError("dial udp: lookup ntp.example.com: no such host")).toContain("解析");
    // 认不出来的原样兜底成「校时失败」，绝不能返回空串让提示条只剩一个图标。
    expect(summarizeTimeSyncError("something odd happened")).toBe("校时失败");
    expect(summarizeTimeSyncError("")).toBe("");
    expect(summarizeTimeSyncError(undefined)).toBe("");
  });

  it("keeps polling the time sync status until the server finishes, even when a read fails", () => {
    const running = { server: "", synced: false, syncing: true, lastOk: false, offsetMs: 0, rttMs: 0 };
    const done = { ...running, syncing: false };

    // 取时没结束（或者这一轮还在重试）就继续查。
    expect(shouldContinueTimeSyncPoll(running, 1, 22)).toBe(true);
    // ⛔ 回读本身失败（status 为 undefined）也算「没结束」：停在这里界面会永久
    // 停在上一帧的「校时中…」，用户看到的就是「一直转圈」。
    expect(shouldContinueTimeSyncPoll(undefined, 1, 22)).toBe(true);
    // 后端给出结论就立刻停，不再无谓地拉全量配置。
    expect(shouldContinueTimeSyncPoll(done, 1, 22)).toBe(false);
    // 兜底上限：真出意外也不会无限轮询。
    expect(shouldContinueTimeSyncPoll(running, 22, 22)).toBe(false);
  });

  it("disables IP binding whenever playback auth is disabled", () => {
    expect(normalizePlayAuthConfig({ authEnabled: false, authBindClientIP: true, authTTLSeconds: 300 })).toEqual({
      authEnabled: false,
      authBindClientIP: false,
      authTTLSeconds: 300
    });
    expect(normalizePlayAuthConfig({ authEnabled: true, authBindClientIP: true, authTTLSeconds: 300 })).toEqual({
      authEnabled: true,
      authBindClientIP: true,
      authTTLSeconds: 300
    });
    expect(normalizePlayAuthConfig({ authEnabled: true, authBindClientIP: false })).toEqual({
      authEnabled: true,
      authBindClientIP: false,
      authTTLSeconds: 120
    });
  });
});
