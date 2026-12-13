import { Pagination, Select, Tooltip } from "@arco-design/web-vue";
import { enableAutoUnmount, flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { BusinessNode, CascadeChannelProjection } from "@/api/gb28181";
import type { ChannelVO } from "@/views/gb28181/device-mgmt/api";

const api = vi.hoisted(() => ({ list: vi.fn(), devices: vi.fn() }));
vi.mock("@/views/gb28181/device-mgmt/api", () => ({ listChannels: api.list, listDevices: api.devices }));

import BusinessChannelPicker from "./BusinessChannelPicker.vue";

const root: BusinessNode = {
  code: "34020000002150000001",
  name: "业务根",
  kind: "group",
  parentCode: "",
  sort: 0
};
const target: BusinessNode = {
  code: "34020000002160000002",
  name: "运营一组",
  kind: "organization",
  parentCode: root.code,
  sort: 0
};
const other: BusinessNode = {
  ...target,
  code: "34020000002160000003",
  name: "运营二组"
};

function channel(overrides: Partial<ChannelVO> = {}): ChannelVO {
  const id = overrides.id ?? 41;
  return {
    id,
    channelId: `3402000000131${String(id).padStart(7, "0")}`,
    deviceId: "34020000002000000001",
    name: `摄像机${id}`,
    alias: "",
    status: 0,
    ...overrides
  } as ChannelVO;
}

function shared(overrides: Partial<CascadeChannelProjection> = {}): CascadeChannelProjection {
  return {
    sourceDeviceId: 8,
    sourceChannelId: 41,
    publishedChannelId: "34020000001310000999",
    name: "已重编号通道",
    parentOverride: "34020000002160000999",
    ptzAllowed: true,
    active: true,
    ...overrides
  };
}

function mountPicker(props: Partial<InstanceType<typeof BusinessChannelPicker>["$props"]> = {}) {
  return mount(BusinessChannelPicker, {
    attachTo: document.body,
    // 真实 Arco 会在 nextTick 按受控值恢复勾选，全局桩没有这个行为。
    global: {
      stubs: { "a-checkbox": false, "a-input": false, "a-select": false, "a-option": false, "a-tag": false, "a-button": false }
    },
    props: {
      platformName: "上级平台 A",
      directory: false,
      targetPath: "",
      targetCode: "",
      channels: [],
      bindings: [],
      nodes: [root, target, other],
      ...props
    }
  });
}

const directory = { directory: true, targetCode: target.code, targetPath: "业务根 / 运营一组" };
const rowSelector = (id: number) => `[data-action='pick-channel'][data-id='${id}']`;
const pick = (id: number) => `${rowSelector(id)} input`;
const pickPage = "[data-action='pick-page'] input";
const only = "[data-action='only-unshared'] input";
const search = "input[data-action='search-input']";
const nextPage = ".uvp-pagination-bar .arco-pagination-item-next";
const page = (list: ChannelVO[], total = list.length) => ({ code: 0, data: { list, total } });

enableAutoUnmount(afterEach);

describe("inline local channel picker", () => {
  beforeEach(() => {
    api.list.mockReset().mockResolvedValue(page([channel()]));
    api.devices.mockReset().mockResolvedValue({ code: 0, data: { list: [], total: 0 } });
  });

  it("loads local rows for the parent and applies the source projection immediately without dialog actions", async () => {
    const row = channel({ alias: " 前门 ", deviceAlias: "东门 NVR", status: 1 });
    api.list.mockResolvedValue(page([row]));
    const wrapper = mountPicker();
    await flushPromises();

    expect(wrapper.emitted("loaded")).toEqual([[[row]]]);
    expect(wrapper.text()).toContain("本地通道");
    expect(wrapper.text()).toContain("仅看本页未选");
    expect(wrapper.text()).toContain("所属设备");
    expect(wrapper.text()).toContain("东门 NVR");
    expect(wrapper.text()).toContain(row.channelId);
    expect(wrapper.get(".picker-header .arco-tag").text()).toBe("1");
    expect(wrapper.get(".picker-list .arco-badge").text()).toBe("在线");
    expect(wrapper.find("[data-testid='picker-target'], [data-action='apply'], [data-action='cancel']").exists()).toBe(false);
    await wrapper.get(`${rowSelector(41)} .picker-info strong`).trigger("click");
    expect(wrapper.emitted("apply")).toEqual([
      [
        [
          {
            sourceDeviceId: 0,
            sourceDeviceCode: row.deviceId,
            sourceChannelId: 41,
            publishedChannelId: row.channelId,
            name: "前门",
            parentOverride: "",
            ptzAllowed: false,
            active: true
          }
        ]
      ]
    ]);
  });

  it("keeps the row and page checked when the parent declines unsharing, and allows retry", async () => {
    const wrapper = mountPicker({ channels: [shared()] });
    await flushPromises();
    for (const selector of [rowSelector(41), "[data-action='pick-page']", `${rowSelector(41)} .picker-device`]) {
      await wrapper.get(selector).trigger("click");
      await flushPromises();
      expect(wrapper.get<HTMLInputElement>(pick(41)).element.checked).toBe(true);
      expect(wrapper.get<HTMLInputElement>(pickPage).element.checked).toBe(true);
      expect(wrapper.get(rowSelector(41)).classes()).toContain("arco-checkbox-checked");
    }
    expect(wrapper.emitted("unshare")).toEqual([[[41]], [[41]], [[41]]]);
    expect(wrapper.emitted("apply")).toBeUndefined();
    await wrapper.setProps({ channels: [] });
    expect(wrapper.get<HTMLInputElement>(pick(41)).element.checked).toBe(false);
    expect(wrapper.get<HTMLInputElement>(pickPage).element.checked).toBe(false);
  });

  it("reflects the parent draft, unchecks active rows and restores inactive projections without overwriting published fields", async () => {
    const projection = shared({ id: 9, active: false });
    const wrapper = mountPicker({ channels: [projection] });
    await flushPromises();
    expect(wrapper.get<HTMLInputElement>(pick(41)).element.checked).toBe(false);
    await wrapper.get(pick(41)).setValue(true);
    expect(wrapper.emitted("apply")).toEqual([[[{ ...projection, active: true }]]]);
    await wrapper.setProps({ channels: [shared({ active: undefined })] });
    expect(wrapper.get<HTMLInputElement>(pick(41)).element.checked).toBe(true);
    await wrapper.get(pick(41)).setValue(false);
    expect(wrapper.emitted("unshare")).toEqual([[[41]]]);
    await wrapper.setProps({ channels: [] });
    expect(wrapper.get<HTMLInputElement>(pick(41)).element.checked).toBe(false);
    expect(api.list).toHaveBeenCalledTimes(1);
  });

  it("checks only valid additions on a mixed page and unshares only that page when fully checked", async () => {
    api.list.mockResolvedValue(page([channel(), channel({ id: 42 }), channel({ id: 43, channelId: "bad" })]));
    const channels = [shared(), shared({ sourceChannelId: 90 })];
    const wrapper = mountPicker({ channels });
    await flushPromises();
    const all = wrapper.get<HTMLInputElement>(pickPage);
    expect(wrapper.get("[data-action='pick-page']").classes()).toContain("arco-checkbox-indeterminate");
    expect(wrapper.get<HTMLInputElement>(pick(43)).element.disabled).toBe(true);
    expect(wrapper.findAllComponents(Tooltip).some(tip => tip.props("content")?.includes("20 位数字"))).toBe(true);
    await wrapper.get(rowSelector(43)).trigger("click");
    await all.setValue(true);
    expect(wrapper.emitted("apply")).toEqual([[[expect.objectContaining({ sourceChannelId: 42 })]]]);
    await wrapper.setProps({ channels: [...channels, shared({ sourceChannelId: 42 })] });
    expect(wrapper.get("[data-action='pick-page']").classes()).not.toContain("arco-checkbox-indeterminate");
    expect(all.element.checked).toBe(true);
    await all.setValue(false);
    expect(wrapper.emitted("unshare")).toEqual([[[41, 42]]]);
  });

  it("locates current, other and ungrouped shares in directory mode; page check only adds unshared rows", async () => {
    api.list.mockResolvedValue(page([41, 42, 43, 44].map(id => channel({ id }))));
    const channels = [41, 42, 43].map(sourceChannelId => shared({ sourceChannelId }));
    const wrapper = mountPicker({
      ...directory,
      channels,
      bindings: [
        { sourceChannelId: 41, nodeCode: target.code },
        { sourceChannelId: 42, nodeCode: other.code }
      ]
    });
    await flushPromises();
    expect(wrapper.get("[data-testid='picker-target']").text()).toContain(directory.targetPath);
    expect(wrapper.text()).toContain("勾选即加入");
    expect(wrapper.text()).toContain("仅看本页未共享");
    expect(wrapper.text()).toContain("当前归属");
    expect(wrapper.text()).toContain("运营二组");
    expect(wrapper.text()).toContain("待归类");
    for (const id of [41, 42, 43]) {
      const locate = wrapper.get(`[data-action='locate'][data-id='${id}']`);
      expect(locate.element.matches("a.arco-link[href='#']")).toBe(true);
      expect(locate.find("input").exists()).toBe(false);
      const click = new MouseEvent("click", { bubbles: true, cancelable: true });
      locate.get(".picker-info").element.dispatchEvent(click);
      expect(click.defaultPrevented).toBe(true);
    }
    expect(wrapper.emitted("locate")).toEqual([[41], [42], [43]]);
    const all = wrapper.get<HTMLInputElement>(pickPage);
    expect(wrapper.get("[data-action='pick-page']").classes()).not.toContain("arco-checkbox-indeterminate");
    await all.setValue(true);
    expect(wrapper.emitted("apply")).toEqual([[[expect.objectContaining({ sourceChannelId: 44 })]]]);
    await wrapper.setProps({ channels: [...channels, shared({ sourceChannelId: 44 })] });
    expect(all.element.disabled).toBe(true);
    expect(all.element.checked).toBe(false);
    expect(wrapper.emitted("unshare")).toBeUndefined();
  });

  it("blocks additions without a directory target, but keeps navigation available and responds to target changes", async () => {
    api.list.mockResolvedValue(page([channel(), channel({ id: 42 })]));
    const wrapper = mountPicker({ directory: true, channels: [shared()] });
    await flushPromises();
    expect(wrapper.text()).toContain("请在共享目录中选择添加位置");
    expect(wrapper.get<HTMLInputElement>(pick(42)).element.disabled).toBe(true);
    expect(wrapper.get<HTMLInputElement>(pickPage).element.disabled).toBe(true);
    await wrapper.get("[data-action='locate']").trigger("click");
    expect(wrapper.emitted("locate")).toEqual([[41]]);
    expect(wrapper.emitted("apply")).toBeUndefined();
    await wrapper.setProps(directory);
    await wrapper.get(pick(42)).setValue(true);
    expect(wrapper.emitted("apply")).toHaveLength(1);
  });

  it.each([false, true])("disables editing but not filtering while read-only or saving (directory=%s)", async mode => {
    api.list.mockResolvedValue(page([channel(), channel({ id: 42 })]));
    const wrapper = mountPicker({ ...directory, directory: mode, disabled: true, channels: [shared()] });
    await flushPromises();
    for (const item of wrapper.findAll<HTMLInputElement>(`[data-action='pick-channel'] input, ${pickPage}`)) {
      expect(item.element.disabled).toBe(true);
    }
    expect(wrapper.get<HTMLInputElement>(pickPage).element.disabled).toBe(true);
    expect(wrapper.get<HTMLInputElement>(search).element.disabled).toBe(false);
    expect(wrapper.emitted("apply")).toBeUndefined();
    expect(wrapper.emitted("unshare")).toBeUndefined();
  });

  it("uses standard pagination and combines only search and status from page one", async () => {
    api.list.mockResolvedValueOnce(page([channel()], 22)).mockResolvedValueOnce(page([channel({ id: 50 })], 22));
    const wrapper = mountPicker({ channels: [shared()] });
    await flushPromises();
    const pager = wrapper.getComponent(Pagination);
    expect(pager.props()).toMatchObject({
      pageSize: 10,
      pageSizeOptions: [10, 20, 50, 100],
      showTotal: true,
      showPageSize: true,
      showJumper: true,
      simple: false
    });
    await wrapper.get(nextPage).trigger("click");
    await flushPromises();
    expect(api.list).toHaveBeenLastCalledWith(expect.objectContaining({ page: 2, pageSize: 10 }));
    expect(wrapper.find(pick(50)).exists()).toBe(true);
    pager.vm.$emit("update:pageSize", 20);
    await flushPromises();
    expect(api.list).toHaveBeenCalledTimes(3);
    expect(api.list).toHaveBeenLastCalledWith(expect.objectContaining({ page: 1, pageSize: 20 }));
    const status = wrapper.get(".picker-fields").getComponent(Select);
    expect(status.props("allowClear")).toBe(true);
    status.vm.$emit("update:modelValue", "online");
    await wrapper.get(search).setValue(" 大门 ");
    await wrapper.get(search).trigger("keydown", { key: "Enter" });
    await flushPromises();
    expect(api.list).toHaveBeenLastCalledWith({ q: "大门", status: "online", page: 1, pageSize: 20 });
    expect(wrapper.get<HTMLInputElement>(pick(41)).element.checked).toBe(true);
    await wrapper.get(".arco-input-clear-btn").trigger("click");
    await flushPromises();
    expect(api.list).toHaveBeenLastCalledWith(expect.objectContaining({ q: undefined, status: "online" }));
    await wrapper.get("[data-action='status-select'] .arco-select-view-clear-btn").trigger("click");
    await flushPromises();
    expect(api.list).toHaveBeenLastCalledWith({ q: undefined, status: undefined, page: 1, pageSize: 20 });
  });

  it("reloads the last valid page just once when the server total shrinks", async () => {
    api.list.mockResolvedValueOnce(page([channel()], 11)).mockResolvedValueOnce(page([], 1));
    const wrapper = mountPicker();
    await flushPromises();
    await wrapper.get(nextPage).trigger("click");
    await flushPromises();
    expect(api.list.mock.calls.map(([params]) => params.page)).toEqual([1, 2, 1]);
    expect(wrapper.find(pick(41)).exists()).toBe(true);
  });

  it("clears all filters from the empty state in a single request", async () => {
    api.list.mockResolvedValueOnce(page([channel()])).mockResolvedValue(page([]));
    const wrapper = mountPicker();
    await flushPromises();
    await wrapper.get(only).setValue(true);
    await wrapper.get(search).setValue("无匹配");
    await wrapper.get(search).trigger("keydown", { key: "Enter" });
    await flushPromises();
    expect(wrapper.get(".arco-empty").text()).toContain("没有符合条件的通道");
    await wrapper.get(".arco-btn[data-action='reset']").trigger("click");
    await flushPromises();
    expect(wrapper.get<HTMLInputElement>(only).element.checked).toBe(false);
    expect(wrapper.get<HTMLInputElement>(search).element.value).toBe("");
    expect(api.list).toHaveBeenCalledTimes(3);
    expect(api.list).toHaveBeenLastCalledWith(expect.objectContaining({ q: undefined, page: 1 }));
  });

  it.each([false, true])("filters only the current page without loading or changing totals (directory=%s)", async mode => {
    api.list.mockResolvedValueOnce(page([channel()], 601)).mockResolvedValue(page([channel({ id: 7 }), channel({ id: 8 })], 601));
    const channels = [shared({ sourceChannelId: 7 })];
    const wrapper = mountPicker({ directory: mode, targetCode: mode ? target.code : "", channels });
    await flushPromises();
    await wrapper.get(nextPage).trigger("click");
    await flushPromises();
    await wrapper.get(only).setValue(true);
    await flushPromises();
    expect(api.list).toHaveBeenCalledTimes(2);
    expect(wrapper.find(pick(7)).exists()).toBe(false);
    expect(wrapper.find("[data-action='locate']").exists()).toBe(false);
    await wrapper.get(pickPage).setValue(true);
    expect(wrapper.emitted("apply")).toEqual([[[expect.objectContaining({ sourceChannelId: 8 })]]]);
    await wrapper.setProps({ channels: [...channels, shared({ sourceChannelId: 8 })] });
    expect(wrapper.text()).toContain(mode ? "本页没有未共享通道" : "本页没有未选通道");
    expect(wrapper.get(".arco-pagination-total").text()).toContain("601");
    expect(wrapper.get(".arco-pagination-item-active").text()).toBe("2");
    expect(wrapper.getComponent(Pagination).props("pageSize")).toBe(10);
    expect(wrapper.get(nextPage).classes()).not.toContain("arco-pagination-item-disabled");
    await wrapper.get(only).setValue(false);
    expect(wrapper.find(mode ? "[data-action='locate']" : pick(7)).exists()).toBe(true);
    expect(api.list).toHaveBeenCalledTimes(2);
    expect(wrapper.emitted("loaded")).toHaveLength(2);
  });

  it("shows the device ID below its alias or name without duplicating a fallback ID", async () => {
    api.list.mockResolvedValue(
      page([
        channel({ deviceAlias: "北区", deviceName: "NVR" }),
        channel({ id: 42, deviceName: "南区 NVR" }),
        channel({ id: 43 }),
        channel({ id: 44, deviceName: channel().deviceId })
      ])
    );
    const wrapper = mountPicker();
    await flushPromises();
    expect(wrapper.find('[data-action="device-select"]').exists()).toBe(false);
    expect(api.devices).not.toHaveBeenCalled();
    expect(api.list.mock.calls[0][0]).not.toHaveProperty("deviceId");
    const cells = wrapper.findAll(".picker-list .picker-device");
    expect(cells.map(cell => cell.get("code").text())).toEqual(Array(4).fill(channel().deviceId));
    expect(cells[0].get("strong").text()).toBe("北区");
    expect(cells[1].get("strong").text()).toBe("南区 NVR");
    expect(cells.slice(2).map(cell => cell.text())).toEqual([channel().deviceId, channel().deviceId]);
    await wrapper.setProps(directory);
    expect(wrapper.get(".picker-list .picker-device").text()).toBe("未共享");
  });

  it("shows offline only for explicit zero status", async () => {
    api.list.mockResolvedValue(page([channel(), channel({ id: 42, status: -1 }), channel({ id: 43, status: undefined })]));
    const wrapper = mountPicker();
    await flushPromises();
    expect(wrapper.findAll(".picker-list .arco-badge").map(item => item.text())).toEqual(["离线", "未知", "未知"]);
  });

  it("distinguishes errors from an empty list and retries", async () => {
    api.list.mockRejectedValueOnce(new Error("接口超时")).mockResolvedValueOnce(page([]));
    const wrapper = mountPicker();
    await flushPromises();
    expect(wrapper.get("[role='alert']").text()).toContain("通道加载失败：接口超时");
    expect(wrapper.emitted("loaded")).toBeUndefined();
    await wrapper.get(".arco-btn[data-action='retry']").trigger("click");
    await flushPromises();
    expect(wrapper.text()).toContain("当前账号没有可访问的本地通道");
    expect(wrapper.emitted("loaded")).toEqual([[[]]]);
  });

  it("does not render or emit stale rows after a faster filter request or unmount", async () => {
    let finish!: (result: ReturnType<typeof page>) => void;
    api.list.mockReturnValueOnce(new Promise(resolve => (finish = resolve)));
    const onLoaded = vi.fn();
    const wrapper = mountPicker({ onLoaded });
    await wrapper.vm.$nextTick();
    expect(wrapper.find(".arco-spin").exists()).toBe(true);
    const status = wrapper.get(".picker-fields").getComponent(Select);
    status.vm.$emit("update:modelValue", "offline");
    await flushPromises();
    finish(page([channel({ id: 50 })]));
    await flushPromises();
    expect(wrapper.find(pick(50)).exists()).toBe(false);
    expect(wrapper.emitted("loaded")).toEqual([[[channel()]]]);
    api.list.mockReturnValueOnce(new Promise(resolve => (finish = resolve)));
    status.vm.$emit("update:modelValue", "online");
    await wrapper.vm.$nextTick();
    wrapper.unmount();
    finish(page([channel({ id: 52 })]));
    await flushPromises();
    expect(onLoaded).toHaveBeenCalledTimes(1);
  });
});
