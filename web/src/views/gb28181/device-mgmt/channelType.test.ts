import { describe, expect, it } from "vitest";
import { channelKind, channelTypeLabel } from "./channelType";

describe("channelType", () => {
  it("空类型码按视频通道处理（存量行/人工通道）", () => {
    expect(channelTypeLabel("")).toBe("视频通道");
    expect(channelKind("")).toBe("video");
  });

  it("131/132 与 111-121 识别为视频通道", () => {
    for (const code of ["131", "132", "111", "116", "121"]) {
      expect(channelKind(code)).toBe("video");
    }
    expect(channelTypeLabel("134")).toBe("报警输入");
  });

  it("134/135/140 是报警通道", () => {
    for (const code of ["134", "135", "140"]) {
      expect(channelKind(code)).toBe("alarm");
    }
    expect(channelTypeLabel("134")).toBe("报警输入");
  });

  it("136/137 是语音通道", () => {
    for (const code of ["136", "137"]) {
      expect(channelKind(code)).toBe("voice");
    }
    expect(channelTypeLabel("137")).toBe("语音输出");
  });

  it("未知类型码不误判为视频", () => {
    expect(channelKind("999")).toBe("other");
    expect(channelTypeLabel("999")).toBe("类型 999");
  });
});
