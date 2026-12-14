import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";

const source = readFileSync(resolve(process.cwd(), "src/views/gb28181/sip/ServiceConfig.vue"), "utf8");

/**
 * 「过滤通道类型」是 2026-12-13 与「告警通道并入 gb_channel」配套的全局开关。
 *
 * ⛔ 这里锁三件事：
 *  1. 表单项真的渲染出来了（field 名与后端 JSON 键一致）；
 *  2. 保存请求真的带上了 `channelTypeFilter.types`（漏了等于开关点了不生效）；
 *  3. 选项里**不许**出现视频类型码（131/132/111-121）——
 *     勾掉它们是静默丢监控点位，不给入口。
 */
describe("国标服务配置 · 过滤通道类型", () => {
  it("表单与保存负载都已接线", () => {
    expect(source).toContain('field="channelTypeFilter"');
    expect(source).toContain('v-model="draft.channelTypeFilter"');
    expect(source).toContain("channelTypeFilter: { types: draft.channelTypeFilter }");
  });

  it("选项只开放非视频类型", () => {
    for (const code of ["134", "135", "140", "136", "137", "200", "215", "216"]) {
      expect(source).toContain(`value: "${code}"`);
    }
    for (const code of ["131", "132", "111", "116", "121"]) {
      expect(source).not.toContain(`value: "${code}"`);
    }
  });
});
