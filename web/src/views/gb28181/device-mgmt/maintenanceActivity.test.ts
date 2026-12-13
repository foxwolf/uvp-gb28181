import { describe, expect, it, vi } from "vitest";
import { createMaintenanceActivity } from "./maintenanceActivity";
import type { DeviceOperationResult, UpgradeOperation } from "./api";

function fixture() {
  const api = {
    listMaintenanceOperations: vi.fn().mockResolvedValue({ code: 0, data: { list: [] } }),
    listFirmwareUpgrades: vi.fn().mockResolvedValue({ code: 0, data: { list: [] } })
  };
  return { api, activity: createMaintenanceActivity(api as any) };
}
const upgrade = (status: string) => ({ operationId: "u1", deviceId: 31, status, firmware: "v2" }) as UpgradeOperation;

describe("maintenance activity across operation surfaces", () => {
  it("keeps upgrade blocking reboot after the surface closes and isolates devices", async () => {
    const { activity, api } = fixture();
    activity.rememberUpgrade(31, upgrade("accepted"));
    expect(activity.reason(31, "reboot")).toContain("升级");
    expect(activity.reason(32, "reboot")).toBe("");
    api.listFirmwareUpgrades.mockResolvedValue({ code: 0, data: { list: [upgrade("succeeded")] } });
    await activity.refresh(31);
    expect(activity.reason(31, "reboot")).toBe("");
  });
  it("does not lose a known in-flight operation if it is absent from the fetched page", async () => {
    const { activity } = fixture();
    activity.rememberUpgrade(31, upgrade("accepted"));
    await activity.refresh(31);
    expect(activity.reason(31, "reboot")).toContain("升级");
  });
  it("does not unlock an uncertain submission on closing or an empty GET", async () => {
    const { activity } = fixture();
    activity.markUncertain(31, "upgrade");
    await activity.refresh(31);
    expect(activity.reason(31, "upgrade")).toContain("结果未知");
    expect(activity.reason(31, "reboot")).toContain("结果未知");
  });
  it("holds actions on a read failure and allows an explicit successful refresh", async () => {
    const { activity, api } = fixture();
    api.listMaintenanceOperations.mockRejectedValueOnce(new Error("network"));
    expect(await activity.refresh(31)).toBe(false);
    expect(activity.reason(31, "upgrade")).toContain("未能核查");
    expect(await activity.refresh(31)).toBe(true);
    expect(activity.reason(31, "upgrade")).toBe("");
  });
  it("ignores a read started before a newer POST result", async () => {
    const { activity, api } = fixture();
    let resolve!: (value: unknown) => void;
    api.listFirmwareUpgrades.mockReturnValueOnce(
      new Promise(r => {
        resolve = r;
      })
    );
    const pending = activity.refresh(31);
    activity.rememberUpgrade(31, upgrade("accepted"));
    resolve({ code: 0, data: { list: [upgrade("succeeded")] } });
    await pending;
    expect(activity.reason(31, "reboot")).toContain("升级");
  });
  it("restores remote upgrade and reboot locks without an open dialog", async () => {
    const { activity, api } = fixture();
    api.listFirmwareUpgrades.mockResolvedValue({ code: 0, data: { list: [upgrade("unknown")] } });
    api.listMaintenanceOperations.mockResolvedValue({
      code: 0,
      data: { list: [{ operationId: "r1", status: "sent", responseRequired: true }] }
    });
    await activity.refresh(31);
    expect(activity.reason(31, "reboot")).toContain("升级");
    expect(activity.reason(31, "upgrade")).toContain("重启");
  });
  it("does not call a sent reboot with no required response a running task", () => {
    const { activity } = fixture();
    activity.rememberReboot(31, {
      operationId: "r1",
      action: "teleboot",
      status: "sent",
      responseRequired: false
    } as DeviceOperationResult);
    expect(activity.reason(31, "upgrade")).toBe("");
  });
  it("不再在设备卡片上挂「维护结果待确认」，但真在跑的任务照样提示", () => {
    const { activity } = fixture();
    activity.rememberUpgrade(31, upgrade("unknown"));
    activity.markUncertain(31, "upgrade");
    expect(activity.label(31)).toBe("");
    expect(activity.isTracked(31)).toBe(true);
    activity.rememberUpgrade(31, upgrade("accepted"));
    expect(activity.label(31)).toBe("升级处理中");
  });
  it("确认过「结果未知」之后允许重新升级，刷新不会把这把锁重新加上", async () => {
    const { activity, api } = fixture();
    api.listFirmwareUpgrades.mockResolvedValue({ code: 0, data: { list: [upgrade("unknown")] } });
    await activity.refresh(31);
    expect(activity.reason(31, "upgrade")).toContain("尚未确认完成");
    expect(activity.reason(31, "reboot")).toContain("升级");

    activity.acknowledgeUpgrade(31);
    expect(activity.acknowledgedUpgradeId(31)).toBe("u1");
    expect(activity.reason(31, "upgrade")).toBe("");
    expect(activity.reason(31, "reboot")).toBe("");

    await activity.refresh(31);
    expect(activity.reason(31, "upgrade")).toBe("");
  });
  it("确认之后新发起的升级任务必须重新上锁", () => {
    const { activity } = fixture();
    activity.rememberUpgrade(31, upgrade("unknown"));
    activity.acknowledgeUpgrade(31);
    activity.rememberUpgrade(31, { operationId: "u2", deviceId: 31, status: "accepted", firmware: "v3" } as UpgradeOperation);
    expect(activity.reason(31, "upgrade")).toContain("尚未确认完成");
  });
  it("本地提交结果未知（没有任务记录）也能靠确认解锁", () => {
    const { activity } = fixture();
    activity.markUncertain(31, "upgrade");
    expect(activity.reason(31, "upgrade")).toContain("结果未知");
    activity.acknowledgeUpgrade(31);
    expect(activity.reason(31, "upgrade")).toBe("");
  });
  it("未知升级挡住重启时给出「未确认/已确认」两种判定，供重启弹窗开出口", async () => {
    const { activity, api } = fixture();
    api.listFirmwareUpgrades.mockResolvedValue({ code: 0, data: { list: [upgrade("unknown")] } });
    await activity.refresh(31);
    expect(activity.isUpgradeBlocking(31)).toBe(true);
    expect(activity.hasAcknowledgedUnknownUpgrade(31)).toBe(false);

    activity.acknowledgeUpgrade(31);
    expect(activity.isUpgradeBlocking(31)).toBe(false);
    expect(activity.hasAcknowledgedUnknownUpgrade(31)).toBe(true);
    expect(activity.reason(31, "reboot")).toBe("");
  });
  it("确认为未知后记录变成「已受理」时锁必须回来（刷机中不能靠确认重启）", () => {
    const { activity } = fixture();
    activity.rememberUpgrade(31, upgrade("unknown"));
    activity.acknowledgeUpgrade(31);
    expect(activity.reason(31, "reboot")).toBe("");
    // 设备补发了「已受理」：说明它确实在跑，确认立即失效。
    activity.rememberUpgrade(31, upgrade("accepted"));
    expect(activity.reason(31, "reboot")).toContain("升级");
    expect(activity.isUpgradeBlocking(31)).toBe(true);
    expect(activity.hasAcknowledgedUnknownUpgrade(31)).toBe(false);
  });
  it("真在跑的任务不能被一次确认越过", () => {
    const { activity } = fixture();
    activity.rememberUpgrade(31, upgrade("accepted"));
    activity.acknowledgeUpgrade(31);
    expect(activity.reason(31, "reboot")).toContain("升级");
  });
});
