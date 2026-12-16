import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { flushPromises, mount } from "@vue/test-utils";
import { createPinia } from "pinia";
import { ref } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { Modal } from "@arco-design/web-vue";
import { beforeEach, describe, expect, it, vi } from "vitest";
import ChannelConfigWorkspace from "./ChannelConfigWorkspace.vue";

const api = vi.hoisted(() => ({
  getChannelVideoParams: vi.fn(),
  applyChannelVideoParams: vi.fn(),
  getChannelDeviceConfigs: vi.fn(),
  applyChannelDeviceConfigs: vi.fn(),
  createDeviceSnapshotSession: vi.fn(),
  getDeviceSnapshotSession: vi.fn(),
  controlDevice: vi.fn(),
  getDeviceStatus: vi.fn(),
  getPtzOperation: vi.fn()
}));
vi.mock("@/api/gb28181", () => api);

function mountWorkspace(props = {}, stubs = {}) {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/", component: { template: "<div/>" } }] });
  return mount(ChannelConfigWorkspace, {
    props: {
      channelId: 1,
      channelName: "后置摄像头",
      deviceCode: "device-1",
      online: true,
      channelOptions: [{ value: 1, label: "后置摄像头", online: true }],
      canRead: true,
      canApply: true,
      canControl: true,
      canSnapshot: true,
      canFormat: true,
      ...props
    },
    global: {
      plugins: [createPinia(), router],
      stubs: { DeviceControlPanel: true, DeviceStatusFactsPanel: true, StorageCardStatusPanel: true, ...stubs }
    }
  });
}

describe("通道配置工作区", () => {
  beforeEach(() => {
    vi.stubGlobal("ref", ref);
    api.getDeviceStatus.mockReset().mockResolvedValue({
      code: 0,
      data: { state: { recordState: "off", guardState: "disarmed" } }
    });
    api.getChannelDeviceConfigs.mockReset().mockResolvedValue({
      code: 0,
      data: { list: [{ configType: "BasicParam", payload: { name: "原名称" } }], reconcile: { state: "read_ok" } }
    });
  });

  it("按原型分三组，范围按真实查询和下发目标标注", async () => {
    const wrapper = mountWorkspace();
    await flushPromises();
    const groups = wrapper.findAll("nav [role='group']");
    expect(groups.map(group => group.attributes("aria-label"))).toEqual(["录像与抓拍", "报警设置", "设备管理"]);
    expect(groups.map(group => group.findAll("button").map(button => button.get("span").text()))).toEqual([
      ["录像计划", "图像抓拍"],
      ["报警录像"],
      ["基本参数", "设备控制", "设备状态", "存储卡管理"]
    ]);
    for (const key of ["record-plan", "snapshot", "alarm-record", "basic", "control", "status", "storage"]) {
      await wrapper.get(`[data-testid='channel-nav-${key}']`).trigger("click");
      const heading = wrapper.get(".channel-workspace-heading");
      expect(heading.get(".channel-workspace-scope").text()).toBe(key === "basic" ? "设备级回读 · 通道级下发" : "通道级");
      const config = !["snapshot", "status", "storage", "control"].includes(key);
      expect(heading.find("p").exists()).toBe(!config);
      expect(heading.find("button").exists()).toBe(config);
      if (key === "status") expect(heading.text()).toContain("报警");
    }
    wrapper.unmount();
  });

  it("导航展示各组读取提示，标题委托当前分组读取，离线禁止读取", async () => {
    const read = vi.fn();
    const reading = ref(false);
    const wrapper = mountWorkspace(
      {},
      {
        DeviceConfigDrawer: {
          setup: () => ({
            read,
            reading,
            observedAt: "14:32:08",
            dirtyGroups: ["basic"],
            groupHints: { basic: "未返回", "alarm-record": "超时" }
          }),
          template: "<div/>"
        }
      }
    );
    await flushPromises();
    expect(wrapper.get("[data-testid='channel-nav-alarm-record']").text()).toContain("超时");
    const basic = wrapper.get("[data-testid='channel-nav-basic']");
    expect(basic.text()).toContain("未返回");
    expect(basic.find(".channel-workspace-draft").exists()).toBe(true);
    await basic.trigger("click");
    const heading = wrapper.get(".channel-workspace-heading");
    expect(heading.text()).toContain("最近回读 14:32:08");
    await heading.get("button").trigger("click");
    expect(read).toHaveBeenCalledTimes(1);
    reading.value = true;
    await flushPromises();
    expect(heading.get("button").attributes("disabled")).toBeDefined();
    reading.value = false;
    await wrapper.setProps({ online: false });
    expect(heading.get("button").attributes("disabled")).toBeDefined();
    wrapper.unmount();
  });

  it("存储卡提示与配置提示共存，切换功能保留，收到空值时清除", async () => {
    const wrapper = mountWorkspace();
    await flushPromises();
    const storage = wrapper.get("[data-testid='channel-nav-storage']");
    await storage.trigger("click");
    const panel = wrapper.getComponent({ name: "StorageCardStatusPanel" });
    for (const hint of ["未装卡", "超时", "不支持", "只读"]) {
      panel.vm.$emit("hintChange", hint);
      await flushPromises();
      expect(storage.get(".channel-workspace-hint").text()).toBe(hint);
      expect(wrapper.get("[data-testid='channel-nav-alarm-record']").text()).toContain("未返回");
    }
    await wrapper.get("[data-testid='channel-nav-basic']").trigger("click");
    expect(storage.text()).toContain("只读");
    await storage.trigger("click");
    wrapper.getComponent({ name: "StorageCardStatusPanel" }).vm.$emit("hintChange", "");
    await flushPromises();
    expect(storage.find(".channel-workspace-hint").exists()).toBe(false);
    wrapper.unmount();
  });

  it("只有一套功能导航，切换后保留配置草稿", async () => {
    const wrapper = mountWorkspace();
    await flushPromises();
    expect(wrapper.findAll(".channel-workspace-link")).toHaveLength(7);
    await wrapper.get("[data-testid='channel-nav-basic']").trigger("click");
    await wrapper.get("[data-testid='dcg-field-name'] input").setValue("新的名称");
    await wrapper.get("[data-testid='channel-nav-status']").trigger("click");
    expect((wrapper.vm as any).dirtyCount).toBe(1);
    await wrapper.get("[data-testid='channel-nav-basic']").trigger("click");
    expect((wrapper.get("[data-testid='dcg-field-name'] input").element as HTMLInputElement).value).toBe("新的名称");
    expect(wrapper.find(".dcg-nav").exists()).toBe(false);
    wrapper.unmount();
  });

  it("关闭、换通道共用同一个确认，取消保留草稿，放弃才允许离开", async () => {
    const confirm = vi.spyOn(Modal, "confirm").mockReturnValue({} as any);
    const wrapper = mountWorkspace();
    await flushPromises();
    await wrapper.get("[data-testid='channel-nav-basic']").trigger("click");
    await wrapper.get("[data-testid='dcg-field-name'] input").setValue("新的名称");
    const first = (wrapper.vm as any).beforeLeave();
    const duplicate = (wrapper.vm as any).beforeLeave();
    expect(confirm).toHaveBeenCalledTimes(1);
    expect(duplicate).toBe(first);
    (confirm.mock.calls[0][0] as any).onCancel?.();
    expect(await first).toBe(false);
    expect((wrapper.vm as any).dirtyCount).toBe(1);
    const second = (wrapper.vm as any).beforeLeave();
    await (confirm.mock.calls[1][0] as any).onOk?.();
    expect(await second).toBe(true);
    wrapper.unmount();
  });

  it("按当前接入版本提前提示抓拍不可用，不影响其他配置", async () => {
    api.getChannelDeviceConfigs.mockResolvedValue({ code: 0, data: { registeredVersion: "2016", list: [] } });
    const wrapper = mountWorkspace();
    await flushPromises();
    const nav = wrapper.get("[data-testid='channel-nav-snapshot']");
    expect(nav.text()).toContain("不支持");
    await nav.trigger("click");
    expect(wrapper.text()).toContain("GB/T 28181-2016");
    expect(wrapper.text()).toContain("GB/T 28181-2022");
    expect(wrapper.find("[data-testid='snapshot-submit']").exists()).toBe(false);
    expect(wrapper.get("[data-testid='channel-nav-record-plan']").text()).not.toContain("不支持");
    wrapper.unmount();
  });

  it("仅有抓拍权限时按服务端明确的版本限制提示，不重复报错", async () => {
    api.createDeviceSnapshotSession.mockRejectedValueOnce({
      message: "Request failed with status code 409",
      response: { status: 409, data: { message: "图像抓拍配置仅支持 GB/T 28181-2022 设备" } }
    });
    const wrapper = mountWorkspace({ canRead: false });
    await wrapper.get("[data-testid='snapshot-submit']").trigger("click");
    await flushPromises();
    expect(wrapper.get("[data-testid='channel-nav-snapshot']").text()).toContain("不支持");
    expect(wrapper.text()).toContain("GB/T 28181-2022");
    expect(wrapper.text()).not.toMatch(/409|下发失败|Request failed|28181-2016/);
    expect(wrapper.find("[data-testid='snapshot-submit']").exists()).toBe(false);
    wrapper.unmount();
  });

  it("抓拍接收结果在配置和抓拍之间切换后仍保留", async () => {
    const session = { sessionId: "snap-1", state: "completed", receivedCount: 1, snapNum: 1, files: [] };
    api.createDeviceSnapshotSession.mockResolvedValue({ code: 0, data: session });
    api.getDeviceSnapshotSession.mockResolvedValue({ code: 0, data: session });
    const wrapper = mountWorkspace();
    await flushPromises();
    await wrapper.get("[data-testid='channel-nav-snapshot']").trigger("click");
    await wrapper.get("[data-testid='snapshot-submit']").trigger("click");
    await flushPromises();
    await wrapper.get("[data-testid='channel-nav-record-plan']").trigger("click");
    await wrapper.get("[data-testid='channel-nav-snapshot']").trigger("click");
    expect(wrapper.get("[data-testid='snapshot-status']").text()).toBe("已完成 1/1");
    expect(api.createDeviceSnapshotSession).toHaveBeenCalledTimes(1);
    wrapper.unmount();
  });

  it("只有抓拍权限时直接显示抓拍，配置与事实查询禁用", async () => {
    api.getChannelDeviceConfigs.mockClear();
    const wrapper = mountWorkspace({ canRead: false, canApply: false });
    await flushPromises();
    expect(wrapper.get("[data-testid='channel-nav-snapshot']").attributes("aria-current")).toBe("page");
    expect(wrapper.get("[data-testid='channel-nav-record-plan']").attributes("disabled")).toBeDefined();
    expect(api.getChannelDeviceConfigs).not.toHaveBeenCalled();
    expect(await (wrapper.vm as any).beforeLeave()).toBe(true);
    wrapper.unmount();
  });

  it("设备控制页按 device:control 权限放行，宿主统一通道选择器，无权限时导航置灰不挂载面板", async () => {
    const wrapper = mountWorkspace({ canRead: false, canApply: false, canSnapshot: false, canControl: true });
    await flushPromises();
    expect(wrapper.get("[data-testid='channel-nav-control']").attributes("aria-current")).toBe("page");
    expect(wrapper.get("[data-testid='channel-nav-record-plan']").attributes("disabled")).toBeDefined();
    expect(wrapper.get("[data-testid='channel-nav-snapshot']").attributes("disabled")).toBeDefined();
    const panel = wrapper.getComponent({ name: "DeviceControlPanel" });
    expect(panel.props()).toMatchObject({ channelId: 1, active: true, canControl: true, showPicker: false });
    wrapper.unmount();

    const denied = mountWorkspace({ canRead: true, canControl: false });
    await flushPromises();
    expect(denied.get("[data-testid='channel-nav-control']").attributes("disabled")).toBeDefined();
    await denied.get("[data-testid='channel-nav-control']").trigger("click");
    expect(denied.findComponent({ name: "DeviceControlPanel" }).exists()).toBe(false);
    denied.unmount();
  });

  /**
   * 底栏必须贴底（2026-11-03 按钮专题）。
   *
   * ⛔⛔ 高度链条断在 `.dcg-host--embedded` 上：它是 `display:block` 且 height 是 auto，
   *    而里面的 `.dcg-window--embedded` 写的是 `height:100%` —— 百分比拿 auto 算
   *    ⇒ 退化成 auto ⇒ 面板塌成"内容多高就多高"，`.dcg-actions` 停在内文下面，
   *    底下一大片空白（截图里下发键离窗口底边还有 400px）。
   * ⇒ 编辑区必须是 flex 列，且把剩余高度交给 `.dcg-host`。
   *   happy-dom 不算布局，所以这条只能断源码结构，真机效果靠这份结构兜住。
   */
  it("编辑区把确定高度传进配置面板，底部操作条才贴得住窗口底边", () => {
    const source = readFileSync(resolve(process.cwd(), "src/views/gb28181/device-mgmt/ChannelConfigWorkspace.vue"), "utf8");
    const editor = source.match(/\.channel-workspace-editor\s*\{([^}]*)\}/)?.[1] ?? "";
    expect(editor).toContain("display: flex");
    expect(editor).toContain("flex-direction: column");
    expect(editor).toContain("flex: 1");
    expect(editor).toContain("min-height: 0");

    const host = source.match(/\.channel-workspace-editor :deep\(\.dcg-host\)\s*\{([^}]*)\}/)?.[1] ?? "";
    expect(host, "少了给 .dcg-host 高度的规则").toContain("flex: 1 1 auto");
    expect(host).toContain("min-height: 0");
  });
});
