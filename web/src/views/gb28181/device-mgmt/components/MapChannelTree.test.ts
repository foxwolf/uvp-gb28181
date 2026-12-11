import { readFileSync } from "node:fs";
import { resolve as resolvePath } from "node:path";
import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";
import MapChannelTree from "./MapChannelTree.vue";

const getMapChannelTree = vi.fn();

vi.mock("../api", () => ({
  getMapChannelTree: (...args: unknown[]) => getMapChannelTree(...args)
}));

const channelTree = {
  devices: [
    {
      deviceId: "34020000002000000001",
      name: "执法仪原始名",
      alias: "巡逻一组",
      online: true,
      channels: [
        {
          id: 11,
          channelId: "37011200001310000001",
          deviceId: "34020000002000000001",
          name: "通道 一",
          alias: "",
          status: 1,
          longitude: 117.05,
          latitude: 36.685,
          positionSource: "mobile"
        },
        {
          id: 12,
          channelId: "37011200001310000002",
          deviceId: "34020000002000000001",
          name: "通道 二",
          alias: "西门",
          status: 0,
          longitude: 117.06,
          latitude: 36.686,
          positionSource: "manual"
        }
      ]
    },
    {
      deviceId: "34020000002000000002",
      name: "执法仪 B",
      alias: "",
      online: false,
      channels: [
        {
          id: 21,
          channelId: "37011200001310000009",
          deviceId: "34020000002000000002",
          name: "单兵通道",
          alias: "",
          status: 0,
          longitude: 117.1,
          latitude: 36.7,
          positionSource: "catalog"
        }
      ]
    }
  ],
  total: 3,
  truncated: false,
  noCoordCount: 2
};

function mountTree(props: Record<string, unknown> = {}) {
  return mount(MapChannelTree, {
    props: { status: "", ...props },
    global: {
      stubs: {
        "a-spin": { template: "<div><slot /></div>" },
        "a-tooltip": { props: ["content"], template: '<span :data-tooltip="content"><slot /></span>' },
        // 分页器桩成真按钮：点一下发 change(current + 1)，用于验证"翻页真的换了一批设备"
        "a-pagination": {
          props: ["current", "pageSize", "total", "disabled"],
          emits: ["change"],
          template: `<div class="stub-pagination" :data-current="current"><button data-testid="page-next" :disabled="disabled" @click="$emit('change', current + 1)">下一页</button></div>`
        }
      }
    }
  });
}

describe("MapChannelTree", () => {
  beforeEach(() => {
    getMapChannelTree.mockReset().mockResolvedValue({ code: 0, data: structuredClone(channelTree) });
  });

  it("只渲染后端给的可定位通道，不再报未设置位置的数量", async () => {
    const wrapper = mountTree();
    await flushPromises();

    // 设备名走 alias 优先，编码作为副标题
    expect(wrapper.text()).toContain("巡逻一组");
    expect(wrapper.text()).toContain("34020000002000000001");
    expect(wrapper.text()).toContain("2 点");
    // 通道默认展开：点位目录折叠起来等于多点一次
    expect(wrapper.text()).toContain("通道 一");
    expect(wrapper.text()).toContain("西门");
    // 2026-12-11 老板要求去掉这条提示：底部只留「共 N 台」+ 分页器
    expect(wrapper.text()).not.toContain("未设置位置");
    expect(wrapper.text()).not.toContain("点位过多");
    expect(wrapper.get(".device-total").text()).toContain("共 2 台");

    // 无坐标的通道根本不进树（后端保证）
    // 左栏已无「范围」下拉：查询只带关键词与状态，不能凭空带目录筛选参数
    expect(getMapChannelTree).toHaveBeenCalledWith({ q: undefined, status: undefined });
    wrapper.unmount();
  });

  it("点通道触发 locate，点设备触发 focus", async () => {
    const wrapper = mountTree();
    await flushPromises();

    const rows = wrapper.findAll(".mct-channel-row");
    expect(rows).toHaveLength(3);
    await rows[0].get(".directory-node").trigger("click");
    expect(wrapper.emitted("locate")?.[0]?.[0]).toMatchObject({
      id: 11,
      deviceId: "34020000002000000001",
      longitude: 117.05,
      latitude: 36.685
    });
    expect(wrapper.emitted("focus")).toBeUndefined();

    await wrapper.findAll(".directory-row-device")[1].get(".directory-device-node").trigger("click");
    expect(wrapper.emitted("focus")?.[0]?.[0]).toMatchObject({ deviceId: "34020000002000000002" });
    wrapper.unmount();
  });

  it("收起设备后不再显示它的通道", async () => {
    const wrapper = mountTree();
    await flushPromises();
    expect(wrapper.findAll(".mct-channel-row")).toHaveLength(3);

    await wrapper.findAll(".directory-row-device")[0].get(".twist-button").trigger("click");
    expect(wrapper.findAll(".mct-channel-row")).toHaveLength(1);
    wrapper.unmount();
  });

  it("搜索走后端并做防抖，搜索时强制展开被收起过的设备", async () => {
    const wrapper = mountTree();
    await flushPromises();
    getMapChannelTree.mockClear();

    await wrapper.get("[data-testid='map-channel-search']").setValue("西");
    await wrapper.get("[data-testid='map-channel-search']").setValue("西门");
    await new Promise(resolve => setTimeout(resolve, 100));
    expect(getMapChannelTree).not.toHaveBeenCalled();

    await new Promise(resolve => setTimeout(resolve, 260));
    await flushPromises();
    expect(getMapChannelTree).toHaveBeenCalledTimes(1);
    expect(getMapChannelTree).toHaveBeenCalledWith(expect.objectContaining({ q: "西门" }));
    // 关键词与顶部搜索框共用一份：输入就要同步出去，否则地图和左栏会各筛各的
    expect(wrapper.emitted("update:keyword")?.at(-1)?.[0]).toBe("西门");

    // 搜到的东西不能被"之前收起的设备"藏起来
    await wrapper.findAll(".directory-row-device")[0].get(".twist-button").trigger("click");
    expect(wrapper.findAll(".mct-channel-row")).toHaveLength(3);
    await wrapper.get("[data-testid='map-channel-search']").setValue("西门子");
    await new Promise(resolve => setTimeout(resolve, 320));
    await flushPromises();
    expect(wrapper.findAll(".mct-channel-row")).toHaveLength(3);
    wrapper.unmount();
  });

  it("通道行必须比设备行再缩进一级（否则看上去像同一层）", () => {
    // 设备行开头是 22px 的展开箭头，通道行没有箭头 ⇒ padding-left 若也写 22px，
    // 通道图标会**和设备图标对齐**，层级感直接消失（老板截图反馈过）。
    const source = readFileSync(
      resolvePath(process.cwd(), "src/views/gb28181/device-mgmt/components/MapChannelTree.vue"),
      "utf8"
    );
    const block = source.match(/\.mct-channel-row\s*\{([^}]*)\}/);
    expect(block, "必须存在 .mct-channel-row 样式块").not.toBeNull();
    const padding = Number(block![1].match(/padding-left:\s*(\d+)px/)![1]);
    expect(padding).toBeGreaterThan(22);
  });

  it("设备多时按页渲染，底部分页条给出总台数并可翻页", async () => {
    // 一台设备带一路通道，共 12 台 ⇒ 每页 10 台，第二页剩 2 台。
    const devices = Array.from({ length: 12 }, (_, index) => {
      const deviceId = `340200000020000000${String(index).padStart(2, "0")}`;
      return {
        deviceId,
        name: `设备 ${index + 1}`,
        alias: "",
        online: true,
        channels: [
          {
            id: 100 + index,
            channelId: `3701120000131000${String(index).padStart(4, "0")}`,
            deviceId,
            name: `通道 ${index + 1}`,
            alias: "",
            status: 1,
            longitude: 117,
            latitude: 36,
            positionSource: "manual"
          }
        ]
      };
    });
    getMapChannelTree.mockResolvedValueOnce({ code: 0, data: { devices, total: 12, truncated: false, noCoordCount: 0 } });
    const wrapper = mountTree();
    await flushPromises();

    expect(wrapper.findAll(".directory-row-device")).toHaveLength(10);
    expect(wrapper.get(".device-total").text()).toContain("共 12 台");

    await wrapper.get("[data-testid='page-next']").trigger("click");
    expect(wrapper.findAll(".directory-row-device")).toHaveLength(2);
    expect(wrapper.text()).toContain("设备 12");
    expect(wrapper.text()).not.toContain("设备 1 ");
    wrapper.unmount();
  });

  it("设备不足一页时分页器禁用", async () => {
    const wrapper = mountTree();
    await flushPromises();
    expect(wrapper.get("[data-testid='page-next']").attributes("disabled")).toBeDefined();
    wrapper.unmount();
  });

  it("状态变化会带进查询", async () => {
    const wrapper = mountTree();
    await flushPromises();
    expect(getMapChannelTree).toHaveBeenCalledWith({ q: undefined, status: undefined });

    getMapChannelTree.mockClear();
    await wrapper.setProps({ status: "online" });
    await flushPromises();
    expect(getMapChannelTree).toHaveBeenCalledWith(expect.objectContaining({ status: "online" }));
    wrapper.unmount();
  });

  it("截断时明确提示，空态区分“搜索无结果”和“还没采点”", async () => {
    getMapChannelTree.mockResolvedValueOnce({
      code: 0,
      data: { devices: [], total: 1000, truncated: true, noCoordCount: 0 }
    });
    const wrapper = mountTree();
    await flushPromises();
    expect(wrapper.text()).toContain("点位过多，仅显示前 1000 个");
    expect(wrapper.text()).toContain("还没有设置位置信息的通道");

    getMapChannelTree.mockResolvedValueOnce({ code: 0, data: { devices: [], total: 0, truncated: false, noCoordCount: 0 } });
    await wrapper.get("[data-testid='map-channel-search']").setValue("没有这个");
    await new Promise(resolve => setTimeout(resolve, 320));
    await flushPromises();
    expect(wrapper.text()).toContain("没有匹配的可定位通道");
    wrapper.unmount();
  });
});
