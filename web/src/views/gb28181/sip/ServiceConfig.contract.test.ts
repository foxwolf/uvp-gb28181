import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";

const source = readFileSync(resolve(process.cwd(), "src/views/gb28181/sip/ServiceConfig.vue"), "utf8");

describe("SIP 服务配置中的日志保留期入口", () => {
  it("保留采集开关，保留期入口已下线（唯一入口在系统配置日志清理页签）", () => {
    expect(source).toContain('field="sipLogEnabled"');
    expect(source).not.toContain('label="SIP 日志保留天数"');
    expect(source).not.toContain("logCleanupPageRoute");
    expect(source).not.toContain("sipLogRetentionDays");
  });

  it("聚合保存不再携带 SIP 保留期，避免覆盖日志清理页的配置", () => {
    // 锚点用前缀匹配：saveConfig 现在带 forceTimeSync 参数（「立即校时」复用同一条
    // 保存路径），写死空参数列表会让这段断言静默失效（indexOf 返回 -1 后 slice 出空串）。
    const saveStart = source.indexOf("async function saveConfig(");
    expect(saveStart).toBeGreaterThan(-1);
    const saveBody = source.slice(saveStart, source.indexOf("async function loadServiceConfig()"));
    expect(saveBody).toContain("sipLog: {");
    expect(saveBody).not.toContain("retentionDays: latestSipLogConfig");
    // ⚠️ 只断言「保存成功路径」不额外拉全量配置：失败分支里回读固定播放地址的
    // `await fetchServiceConfig()` 是既有设计（节点模式可能已被别的页面改过），
    // 拿整个函数体去断言会把那条既有行为一起判红（这条断言在本改动之前就是红的）。
    const successPath = saveBody.slice(0, saveBody.indexOf("} catch (error: any) {"));
    expect(successPath).not.toContain("await fetchServiceConfig()");
  });

  it("聚合保存失败时显示后端原始业务消息", () => {
    expect(source).toContain('Message.error(error?.message || "保存国标服务配置失败")');
  });
});
