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
    api.listFirmwareUpgrades.mockResolvedValue({ code: 0, data: { list: [upgrade("accepted")] } });
    api.listMaintenanceOperations.mockResolvedValue({
      code: 0,
      data: { list: [{ operationId: "r1", status: "sent", responseRequired: true }] }
    });
    await activity.refresh(31);
    expect(activity.reason(31, "reboot")).toContain("升级");
    expect(activity.reason(31, "upgrade")).toContain("重启");
  });
  it("把库里的「结果未知」恢复出来也不拦任何操作", async () => {
    const { activity, api } = fixture();
    api.listFirmwareUpgrades.mockResolvedValue({ code: 0, data: { list: [upgrade("unknown")] } });
    api.listMaintenanceOperations.mockResolvedValue({
      code: 0,
      data: { list: [{ operationId: "r1", status: "sent", responseRequired: true }] }
    });
    await activity.refresh(31);
    expect(activity.reason(31, "reboot")).toContain("重启");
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
  it("「结果未知」不挡升级也不挡重启，刷新回来仍然不挡", async () => {
    const { activity, api } = fixture();
    api.listFirmwareUpgrades.mockResolvedValue({ code: 0, data: { list: [upgrade("unknown")] } });
    await activity.refresh(31);
    expect(activity.reason(31, "upgrade")).toBe("");
    expect(activity.reason(31, "reboot")).toBe("");

    // 确认只是为了让弹窗重开时直接进表单，不再承担"解锁"职责。
    activity.acknowledgeUpgrade(31);
    expect(activity.acknowledgedUpgradeId(31)).toBe("u1");
    await activity.refresh(31);
    expect(activity.reason(31, "upgrade")).toBe("");
  });
  it("确认之后新发起的升级任务必须重新上锁", () => {
    const { activity } = fixture();
    activity.rememberUpgrade(31, upgrade("unknown"));
    activity.acknowledgeUpgrade(31);
    activity.rememberUpgrade(31, { operationId: "u2", deviceId: 31, status: "accepted", firmware: "v3" } as UpgradeOperation);
    expect(activity.reason(31, "upgrade")).toContain("正在进行");
  });
  it("本地提交结果未知（没有任务记录）也能靠确认解锁", () => {
    const { activity } = fixture();
    activity.markUncertain(31, "upgrade");
    expect(activity.reason(31, "upgrade")).toContain("结果未知");
    activity.acknowledgeUpgrade(31);
    expect(activity.reason(31, "upgrade")).toBe("");
  });
  it("设备补发「已受理/已发/排队」时才锁，且不经确认越过", () => {
    const { activity } = fixture();
    for (const status of ["queued", "sent", "accepted"]) {
      activity.rememberUpgrade(31, upgrade(status));
      expect(activity.reason(31, "reboot"), status).toContain("升级");
      expect(activity.reason(31, "upgrade"), status).toContain("升级");
      activity.acknowledgeUpgrade(31);
      expect(activity.reason(31, "reboot"), status).toContain("升级");
    }
  });
});
