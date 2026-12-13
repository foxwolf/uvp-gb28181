import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { createDirectoryState, readDirectoryViewPreference, type DirectoryState } from "../directoryState";
import DirectoryPanel from "./DirectoryPanel.vue";

const listDirectoryTree = vi.fn();
const directoryPreferences = new Map<string, string>();
Object.defineProperty(window, "localStorage", {
  configurable: true,
  value: {
    getItem: (key: string) => directoryPreferences.get(key) ?? null,
    setItem: (key: string, value: string) => directoryPreferences.set(key, String(value))
  }
});

vi.mock("../api", () => ({
  listDirectoryTree: (...args: unknown[]) => listDirectoryTree(...args)
}));

const administrativeTree = [
  {
    key: "administrative:area:370000",
    name: "山东省",
    type: "area",
    code: "370000",
    readOnly: true,
    count: 2,
    onlineCount: 1,
    depth: 0,
    children: [
      {
        key: "administrative:area:370100",
        name: "济南市",
        type: "area",
        code: "370100",
        readOnly: true,
        count: 2,
        onlineCount: 1,
        depth: 1,
        children: [
          {
            key: "device:31",
            name: "门岗 NVR",
            type: "device",
            code: "34020000002000000031",
            readOnly: true,
            count: 2,
            onlineCount: 1,
            depth: 2,
            device: { id: 31, deviceId: "34020000002000000031", alias: "", name: "门岗 NVR", online: true }
          }
        ]
      }
    ]
  },
  {
    key: "administrative:unknown",
    name: "未知区域",
    type: "unknown",
    readOnly: true,
    count: 1,
    onlineCount: 0,
    depth: 0,
    children: []
  }
];

const departmentTree = [
  {
    key: "department:dept:10",
    name: "保卫部",
    type: "organization",
    readOnly: true,
    count: 1,
    onlineCount: 1,
    depth: 0,
    children: [
      {
        key: "device:31",
        name: "门岗 NVR",
        type: "device",
        code: "34020000002000000031",
        readOnly: true,
        count: 0,
        onlineCount: 0,
        depth: 1,
        device: { id: 31, deviceId: "34020000002000000031", alias: "", name: "门岗 NVR", online: true }
      }
    ]
  }
];

function mountPanel(state = createDirectoryState(), selectedDeviceId: number | null = null) {
  return mount(DirectoryPanel, {
    props: { modelValue: state, selectedDeviceId },
    global: {
      stubs: {
        // a-spin 只关心「遮罩有没有亮」：把 loading 落到 data-loading 上，
        // 用例才能断言「后台增量同步转圈但**不**亮遮罩」这条契约。
        "a-spin": { props: ["loading"], template: '<div :data-loading="String(loading)"><slot /></div>' },
        // 提示从原生 title 换成了 a-tooltip（原生 title 在暗色下是刺眼的浏览器灰块，
        // 且任何 CSS 都改不动）。stub 把 content 落到 data-tooltip 上，好让用例继续
        // 断言「目录编码只在提示里出现、行内不显示」这条契约。
        "a-tooltip": { props: ["content"], template: '<span :data-tooltip="content"><slot /></span>' },
        // 「设备」开关：点一下就把当前模型取反并抛 change，够用例断言开/关两种树形态。
        "a-switch": {
          props: ["modelValue"],
          emits: ["change"],
          template: "<button @click=\"$emit('change', !modelValue)\">{{ modelValue }}</button>"
        }
      }
    }
  });
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>(done => {
    resolve = done;
  });
  return { promise, resolve };
}

describe("DirectoryPanel", () => {
  beforeEach(() => {
    listDirectoryTree.mockReset();
    directoryPreferences.clear();
    listDirectoryTree.mockImplementation((view: string) =>
      Promise.resolve({
        code: 0,
        data: { list: view === "department" ? departmentTree : view === "business" ? [] : administrativeTree }
      })
    );
  });

  it("selects a populated business group and renders channel status and source", async () => {
    const channel = {
      key: "business:catalog:3",
      name: "摄像头",
      type: "channel",
      count: 1,
      onlineCount: 0,
      depth: 1,
      readOnly: true
    };
    const group = {
      key: "business:catalog:2",
      name: "校园",
      type: "biz_group",
      count: 1,
      onlineCount: 0,
      depth: 0,
      readOnly: true,
      meta: { sourceName: "下级平台" },
      children: [channel]
    };
    listDirectoryTree.mockResolvedValue({ code: 0, data: { list: [{ ...group, key: "empty", count: 0, children: [] }, group] } });
    const wrapper = mountPanel(createDirectoryState("business"));
    await flushPromises();
    const updates = wrapper.emitted("update:modelValue")!;
    const state = updates[updates.length - 1][0] as DirectoryState;
    expect(state.selectedKey.business).toBe(group.key);
    await wrapper.setProps({ modelValue: state });
    expect(wrapper.emitted("select")![0][0]).toEqual(group);
    expect(wrapper.text()).toContain("下级平台");
    const leaf = wrapper.get('[data-node-key="business:catalog:3"]');
    expect(leaf.find(".channel-node-icon").exists()).toBe(true);
    expect(leaf.find(".node-count").exists()).toBe(false);
    expect(leaf.get(".channel-status").text()).toBe("离线");
    await (wrapper.vm as any).sync();
    await flushPromises();
    expect(wrapper.emitted("select")).toHaveLength(1);
  });

  it("shows three directory tabs in the agreed order and defaults to administrative", async () => {
    const wrapper = mountPanel();
    await flushPromises();

    expect(listDirectoryTree).toHaveBeenCalledWith("administrative", expect.objectContaining({ sync: 1 }));
    expect(wrapper.findAll(".directory-switch [role='tab']").map(tab => tab.attributes("data-view"))).toEqual([
      "administrative",
      "department",
      "business"
    ]);
    expect(wrapper.get("[data-view='administrative']").classes()).toContain("active");
    expect(wrapper.text()).toContain("行政区划");
    expect(wrapper.text()).toContain("部门目录");
    expect(wrapper.text()).toContain("业务分组");
    expect(wrapper.text()).not.toContain("综合目录");
    expect(wrapper.text()).not.toContain("自定义分组");
    expect(wrapper.find("[data-action='create-root']").exists()).toBe(false);
    expect(wrapper.find("[data-action='rename']").exists()).toBe(false);
    await wrapper.get("[data-view='department']").trigger("click");
    expect(readDirectoryViewPreference()).toBe("department");
    wrapper.unmount();
  });

  it("renders readable administrative names and selectable device leaves", async () => {
    const state = createDirectoryState();
    state.expandedKeys.administrative = ["administrative:area:370000", "administrative:area:370100"];
    const wrapper = mountPanel(state, 31);
    await flushPromises();

    expect(wrapper.text()).toContain("山东省");
    expect(wrapper.text()).toContain("未知区域");
    expect(wrapper.text()).not.toContain("370000");
    // 契约不变：行内只显示名称，完整编码只出现在**悬浮提示**里（现在由 a-tooltip 承载）
    const areaRow = wrapper.get('[data-node-key="administrative:area:370000"]');
    expect(areaRow.element.parentElement?.getAttribute("data-tooltip")).toContain("370000");
    const device = wrapper.get('[data-node-key="device:31"]');
    expect(device.attributes("aria-selected")).toBe("true");
    expect(device.text()).toContain("门岗 NVR");
    // 右侧显示「通道在线数/总数」，设备是否在线在悬浮提示里（行内不再重复「在线」字样）。
    expect(device.get(".device-node-count").text()).toBe("1/2");
    expect(device.element.parentElement?.getAttribute("data-tooltip")).toContain("设备在线");
    expect(device.element.parentElement?.getAttribute("data-tooltip")).toContain("通道在线 1/2");
    await device.get(".directory-node").trigger("click");
    expect(wrapper.emitted("deviceSelect")?.[0]?.[0]).toMatchObject({ id: 31, deviceId: "34020000002000000031" });
    expect(wrapper.emitted("select")).toBeUndefined();
    wrapper.unmount();
  });

  it("selects a department node whose subtree contains its assigned devices", async () => {
    const state = createDirectoryState("department");
    state.expandedKeys.department = ["department:dept:10"];
    const wrapper = mountPanel(state);
    await flushPromises();

    expect(listDirectoryTree).toHaveBeenCalledWith("department", expect.objectContaining({ sync: 1 }));
    const department = wrapper.get('[data-node-key="department:dept:10"]');
    expect(department.text()).toContain("保卫部");
    await department.get(".directory-node").trigger("click");
    expect(wrapper.emitted("select")?.[0]?.[0]).toMatchObject({ key: "department:dept:10", name: "保卫部" });
    const emitted = wrapper.emitted("update:modelValue")?.at(-1)?.[0] as DirectoryState;
    expect(emitted.selectedKey.department).toBe("department:dept:10");
    expect(wrapper.get('[data-node-key="device:31"]').text()).toContain("门岗 NVR");
    wrapper.unmount();
  });

  it("merges background deltas without changing selection or expansion", async () => {
    const state = createDirectoryState();
    state.expandedKeys.administrative = ["administrative:area:370000", "administrative:area:370100"];
    listDirectoryTree.mockResolvedValueOnce({ code: 0, data: { reset: true, revision: "v1", list: administrativeTree } });
    const wrapper = mountPanel(state, 31);
    await flushPromises();
    const device = administrativeTree[0].children![0].children![0];
    listDirectoryTree.mockResolvedValueOnce({
      code: 0,
      data: {
        reset: false,
        revision: "v2",
        roots: administrativeTree.map(node => node.key),
        removed: [],
        upserts: [{ node: { ...device, device: { ...device.device, online: false } }, children: [] }]
      }
    });
    const updatesBefore = wrapper.emitted("update:modelValue")?.length || 0;
    await (wrapper.vm as any).sync();
    await flushPromises();

    expect(listDirectoryTree).toHaveBeenLastCalledWith("administrative", expect.objectContaining({ since: "v1", sync: 1 }));
    const deviceRow = wrapper.get('[data-node-key="device:31"]');
    // 设备行的右侧是「通道在线数/通道总数」，设备自身的在线/离线只由行首圆点 + aria-label 表达。
    expect(deviceRow.get(".device-node-count").text()).toBe("1/2");
    expect(deviceRow.get(".device-node-count").attributes("aria-label")).toContain("设备离线");
    expect(deviceRow.get(".device-node-icon").classes()).not.toContain("online");
    expect(deviceRow.attributes("aria-selected")).toBe("true");
    expect(wrapper.emitted("update:modelValue")?.length || 0).toBe(updatesBefore);
    wrapper.unmount();
  });

  it("invalidates in-flight deltas when the linked resource filters change", async () => {
    vi.useFakeTimers();
    const old = deferred<any>();
    listDirectoryTree.mockReturnValueOnce(old.promise);
    const wrapper = mountPanel();
    await wrapper.setProps({ resourceFilter: { assetKind: "channel", q: "Gate", status: "online" } });
    listDirectoryTree.mockResolvedValueOnce({ code: 0, data: { reset: true, revision: "filtered", list: [] } });
    await vi.advanceTimersByTimeAsync(300);
    await flushPromises();
    old.resolve({ code: 0, data: { list: administrativeTree, revision: "old", reset: true } });
    await flushPromises();

    expect(wrapper.text()).not.toContain("山东省");
    expect(wrapper.text()).toContain("暂无匹配");
    expect(listDirectoryTree).toHaveBeenLastCalledWith(
      "administrative",
      expect.objectContaining({ assetKind: "channel", q: "Gate", status: "online", since: undefined })
    );
    wrapper.unmount();
    vi.useRealTimers();
  });

  it("does not reload the tree when only the resource kind changes and no filter is set", async () => {
    vi.useFakeTimers();
    const wrapper = mountPanel();
    await flushPromises();
    const callsBefore = listDirectoryTree.mock.calls.length;

    // 从设备列表点某台设备的「通道」：assetKind device → channel，
    // 关键词和状态本来就是空的 —— 后端这时压根不看 assetKind，树不会有任何变化。
    await wrapper.setProps({ resourceFilter: { assetKind: "channel", q: "", status: undefined } });
    await vi.advanceTimersByTimeAsync(300);
    await flushPromises();

    expect(listDirectoryTree).toHaveBeenCalledTimes(callsBefore);
    expect(wrapper.text()).toContain("山东省");
    wrapper.unmount();
    vi.useRealTimers();
  });

  it("still reloads when the keyword is kept and only the resource kind changes", async () => {
    vi.useFakeTimers();
    const wrapper = mountPanel();
    await wrapper.setProps({ resourceFilter: { assetKind: "device", q: "Gate", status: undefined } });
    await vi.advanceTimersByTimeAsync(300);
    await flushPromises();
    const callsBefore = listDirectoryTree.mock.calls.length;

    // 有关键词时 assetKind 会决定匹配哪张表（设备名/编号 vs 通道名/编号），必须重载。
    await wrapper.setProps({ resourceFilter: { assetKind: "channel", q: "Gate", status: undefined } });
    await vi.advanceTimersByTimeAsync(300);
    await flushPromises();

    expect(listDirectoryTree.mock.calls.length).toBeGreaterThan(callsBefore);
    expect(listDirectoryTree).toHaveBeenLastCalledWith(
      "administrative",
      expect.objectContaining({ assetKind: "channel", q: "Gate" })
    );
    wrapper.unmount();
    vi.useRealTimers();
  });

  it("keeps the latest department tree when an older refresh finishes last", async () => {
    const first = deferred<any>();
    const second = deferred<any>();
    listDirectoryTree.mockReset();
    listDirectoryTree.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    const wrapper = mountPanel(createDirectoryState("department"));
    const refresh = (wrapper.vm as any).refresh("department");

    second.resolve({ code: 0, data: { list: [{ ...departmentTree[0], name: "最新部门" }] } });
    await flushPromises();
    expect(wrapper.text()).toContain("最新部门");
    first.resolve({ code: 0, data: { list: [{ ...departmentTree[0], name: "过期部门" }] } });
    await refresh;
    await flushPromises();

    expect(wrapper.text()).toContain("最新部门");
    expect(wrapper.text()).not.toContain("过期部门");
    wrapper.unmount();
  });

  it("hides device leaves when the device switch is turned off and remembers the choice", async () => {
    const state = createDirectoryState();
    state.expandedKeys.administrative = ["administrative:area:370000", "administrative:area:370100"];
    const wrapper = mountPanel(state, 31);
    await flushPromises();

    // 默认开着：与历史行为一致，设备叶子在树里可直接点选
    expect(wrapper.get(".directory-device-switch").text()).toContain("设备");
    expect(wrapper.find('[data-node-key="device:31"]').exists()).toBe(true);

    await wrapper.get('[data-testid="directory-device-toggle"]').trigger("click");
    await flushPromises();

    expect(wrapper.find('[data-node-key="device:31"]').exists()).toBe(false);
    expect(directoryPreferences.get("uvp.gb28181.device-mgmt.directory-device-nodes")).toBe("0");
    // 设备没了，它所在的目录还得在 —— 点目录照样按 key 过滤右侧列表
    const jinan = wrapper.get('[data-node-key="administrative:area:370100"]');
    expect(jinan.text()).toContain("济南市");
    // ⛔ 只有设备、没有子目录的目录不能再留一个点了没反应的折叠箭头（看着像加载失败）
    expect(jinan.get(".twist-button").classes()).toContain("hidden");

    wrapper.unmount();
  });

  it("restores the hidden-device preference on the next mount", async () => {
    directoryPreferences.set("uvp.gb28181.device-mgmt.directory-device-nodes", "0");
    const state = createDirectoryState();
    state.expandedKeys.administrative = ["administrative:area:370000", "administrative:area:370100"];
    const wrapper = mountPanel(state, 31);
    await flushPromises();

    expect(wrapper.find('[data-node-key="device:31"]').exists()).toBe(false);
    expect(wrapper.text()).toContain("山东省");
    wrapper.unmount();
  });

  it("keeps the refresh icon spinning for a minimum time even when the request is instant", async () => {
    const wrapper = mountPanel();
    await flushPromises();
    const icon = () => wrapper.get("[aria-label='刷新目录'] svg").classes();
    const mask = () => wrapper.get(".directory-tree-wrap").attributes("data-loading");
    expect(icon()).not.toContain("spin");

    // 接口是 mock：几十毫秒就回来。若严格跟着 loading 走，图标只会闪一下，
    // 用户看到的就是「点了没反应」——所以要有人为撑住的最短可见时长（600ms）。
    await wrapper.get("[aria-label='刷新目录']").trigger("click");
    await flushPromises();
    expect(icon()).toContain("spin");
    expect(mask()).toBe("true");
    expect(wrapper.get("[aria-label='刷新目录']").attributes("aria-busy")).toBe("true");

    await new Promise(resolve => setTimeout(resolve, 700));
    expect(icon()).not.toContain("spin");
    expect(mask()).toBe("false");
    expect(wrapper.get("[aria-label='刷新目录']").attributes("aria-busy")).toBe("false");
    wrapper.unmount();
  });

  it("spins the icon for background syncs without dimming the tree", async () => {
    const wrapper = mountPanel();
    await flushPromises();
    const icon = () => wrapper.get("[aria-label='刷新目录'] svg").classes();
    const mask = () => wrapper.get(".directory-tree-wrap").attributes("data-loading");
    const delta = deferred<any>();
    listDirectoryTree.mockReturnValueOnce(delta.promise);

    const syncing = (wrapper.vm as any).sync();
    await wrapper.vm.$nextTick();
    // 10s 轮询的增量同步：图标转起来给「还在同步」的暗示，但⛔ 不能亮遮罩 ——
    // 每 10 秒把树盖一层灰，用户点目录会被打断。
    expect(icon()).toContain("spin");
    expect(mask()).toBe("false");

    delta.resolve({ code: 0, data: { reset: true, revision: "v9", list: administrativeTree } });
    await syncing;
    await flushPromises();
    expect(icon()).not.toContain("spin");
    expect(mask()).toBe("false");
    wrapper.unmount();
  });
});
