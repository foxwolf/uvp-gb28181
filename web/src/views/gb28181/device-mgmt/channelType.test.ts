import { describe, expect, it } from "vitest";
import { channelKind, channelTypeLabel, isPlayableChannelType, unplayableChannelHint } from "./channelType";

describe("channelType", () => {
  it("空类型码按视频通道处理（存量行/人工通道）", () => {
    expect(channelTypeLabel("")).toBe("视频通道");
    expect(channelKind("")).toBe("video");
    expect(isPlayableChannelType("")).toBe(true);
  });

  it("131/132 与 111-121 是可播放视频通道", () => {
    for (const code of ["131", "132", "111", "116", "121"]) {
      expect(isPlayableChannelType(code)).toBe(true);
    }
    expect(channelTypeLabel("134")).toBe("报警输入");
  });

  it("134/135/140 是报警通道且不可播放", () => {
    for (const code of ["134", "135", "140"]) {
      expect(channelKind(code)).toBe("alarm");
      expect(isPlayableChannelType(code)).toBe(false);
    }
    expect(unplayableChannelHint("134")).toBe("报警通道不支持视频播放");
  });

  it("136/137 是语音通道且不可播放", () => {
    for (const code of ["136", "137"]) {
      expect(channelKind(code)).toBe("voice");
      expect(isPlayableChannelType(code)).toBe(false);
    }
    expect(unplayableChannelHint("137")).toBe("语音通道不支持视频播放");
  });

  it("未知类型码不误判为视频", () => {
    expect(isPlayableChannelType("999")).toBe(false);
    expect(channelTypeLabel("999")).toBe("类型 999");
  });
});
