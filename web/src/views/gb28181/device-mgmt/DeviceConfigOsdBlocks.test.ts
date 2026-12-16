import { enableAutoUnmount, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it } from "vitest";
import { nextTick } from "vue";
import DeviceConfigOsdBlocks from "./DeviceConfigOsdBlocks.vue";
import type { ConfigTextItem } from "./deviceConfigGroups";

enableAutoUnmount(afterEach);

const first = { text: "北门", x: 44, y: 58 };
const props = {
  layout: "row" as const,
  canvasLinked: true,
  canvas: { width: 704, height: 576 },
  timeEnable: true,
  timeType: "",
  timeX: "44",
  timeY: "58",
  textEnable: true,
  items: [first],
  maxItems: 8
};

const id = (key: string) => `[data-testid="osd-${key}"]`;

describe("播放控制台 OSD 行版", () => {
  it("设备默认仍提交空串，精确坐标可展开和收起，画面拖动后读数跟随父组件", async () => {
    const wrapper = mount(DeviceConfigOsdBlocks, { props: { ...props, timeType: "1" } });
    expect(wrapper.get(id("fmt-follow")).text()).toBe("设备默认");
    await wrapper.get(id("fmt-select")).setValue("");
    expect(wrapper.emitted("update:timeType")).toEqual([[""]]);
    expect(wrapper.find(id("pos-exact")).exists()).toBe(false);
    await wrapper.get(id("pos-toggle")).trigger("click");
    await wrapper.get(id("time-x")).setValue(" 123 ");
    expect(wrapper.emitted("update:timeX")).toEqual([["123"]]);
    await wrapper.get(id("pos-toggle")).trigger("click");
    expect(wrapper.find(id("pos-exact")).exists()).toBe(false);
    await wrapper.get(id("edit-toggle")).trigger("click");
    expect(wrapper.emitted("toggleEdit")).toHaveLength(1);
    await wrapper.setProps({ editing: true, timeX: "321", timeY: "234" });
    expect(wrapper.get(id("time-pos")).text()).toBe("X 321 · Y 234");
    expect(wrapper.get(id("edit-toggle")).text()).toContain("完成调整");
  });

  it("以设备画布定位时间戳的四角，给右侧和底部留出内容空间", async () => {
    const wrapper = mount(DeviceConfigOsdBlocks, { props });
    const buttons = wrapper.get(id("block-time")).findAll(".osd-corner");
    expect(buttons.map(button => button.text())).toEqual(["左上", "右上", "左下", "右下"]);
    for (const button of buttons) await button.trigger("click");
    const xs = wrapper.emitted<[string]>("update:timeX")!.map(([value]) => Number(value));
    const ys = wrapper.emitted<[string]>("update:timeY")!.map(([value]) => Number(value));
    expect(xs).toEqual([xs[0], xs[1], xs[0], xs[1]]);
    expect(ys).toEqual([ys[0], ys[0], ys[2], ys[2]]);
    expect(xs[0]).toBeGreaterThan(0);
    expect(ys[0]).toBeGreaterThan(0);
    expect(xs[1]).toBeGreaterThan(352);
    expect(xs[1]).toBeLessThan(560);
    expect(ys[2]).toBeGreaterThan(288);
    expect(ys[2]).toBeLessThan(550);
    expect(wrapper.emitted("locate")?.at(-1)).toEqual([{ kind: "time", index: -1 }]);
    await wrapper.setProps({ canvas: { width: 1920, height: 1080 } });
    await buttons[3].trigger("click");
    expect(Number(wrapper.emitted("update:timeX")?.at(-1)?.[0])).toBeGreaterThan(704);
    expect(Number(wrapper.emitted("update:timeY")?.at(-1)?.[0])).toBeGreaterThan(576);
  });

  it("新增后聚焦并联动画面，输入实时更新，只有明确落点才置为已定位", async () => {
    const wrapper = mount(DeviceConfigOsdBlocks, {
      attachTo: document.body,
      props: { ...props, "onUpdate:items": (items: ConfigTextItem[]) => void wrapper.setProps({ items }) }
    });
    await wrapper.get(id("add")).trigger("click");
    await nextTick();
    const input = wrapper.get<HTMLInputElement>(id("text-1"));
    expect(document.activeElement).toBe(input.element);
    expect(wrapper.emitted("locate")).toEqual([[{ kind: "item", index: 1 }]]);
    expect(wrapper.emitted("toggleEdit")).toBeUndefined();
    input.element.value = "南门";
    await input.trigger("input");
    expect(wrapper.props("items")[1]).toEqual({ text: "南门", x: 0, y: 0, placed: false });
    await wrapper.setProps({ focusKey: "item-1", editing: true });
    const buttons = wrapper.get(id("text-row-1")).findAll(".osd-corner");
    expect(buttons.map(button => button.text())).toEqual(["左上", "右上", "左下", "右下"]);
    await buttons[3].trigger("click");
    const [unchanged, placed] = wrapper.props("items");
    expect(unchanged).toEqual(first);
    expect(placed).toMatchObject({ text: "南门", placed: true });
    expect(placed.x).toBeGreaterThan(352);
    expect(placed.x).toBeLessThan(670);
    expect(placed.y).toBeLessThan(550);
    expect(wrapper.emitted("locate")).toHaveLength(2);
    await wrapper.setProps({ items: [first, { ...placed, text: "门".repeat(32) }] });
    await buttons[3].trigger("click");
    expect(wrapper.props("items")[1].x).toBeLessThan(placed.x);
    expect(wrapper.props("items")[1].x).toBeGreaterThanOrEqual(0);
  });

  it("文字默认只显示单行控件，点击定位仅展开当前行，再次点击收起", async () => {
    const wrapper = mount(DeviceConfigOsdBlocks, { props: { ...props, items: [first, { ...first, text: "南门" }] } });
    const card = wrapper.get(id("block-text"));
    expect(card.findAll(".osd-corners")).toHaveLength(0);
    await card.get(id("locate-0")).trigger("click");
    expect(wrapper.emitted("locate")?.at(-1)).toEqual([{ kind: "item", index: 0 }]);
    await wrapper.setProps({ focusKey: "item-0", editing: true });
    expect(card.get(id("text-row-0")).findAll(".osd-corner")).toHaveLength(4);
    await card.get(id("locate-1")).trigger("click");
    expect(wrapper.emitted("locate")?.at(-1)).toEqual([{ kind: "item", index: 1 }]);
    await wrapper.setProps({ focusKey: "item-1" });
    expect(card.findAll(".osd-corners")).toHaveLength(1);
    expect(card.get(id("locate-1")).attributes("aria-expanded")).toBe("true");
    await card.get(id("locate-1")).trigger("click");
    expect(wrapper.emitted("toggleEdit")).toHaveLength(1);
    await wrapper.setProps({ focusKey: "", editing: false });
    expect(card.findAll(".osd-corners")).toHaveLength(0);
  });

  it("无设备画布时禁用四角，仍能请求画面定位", async () => {
    const wrapper = mount(DeviceConfigOsdBlocks, { props: { ...props, canvas: null } });
    await wrapper.get(id("locate-0")).trigger("click");
    await wrapper.setProps({ focusKey: "item-0", editing: true });
    expect(wrapper.findAll(".osd-corner:disabled")).toHaveLength(8);
    expect(wrapper.emitted("locate")).toEqual([[{ kind: "item", index: 0 }]]);
  });

  it("禁用态所有交互都锁定，包括精确坐标开关和快捷定位", async () => {
    const wrapper = mount(DeviceConfigOsdBlocks, { props });
    await wrapper.get(id("pos-toggle")).trigger("click");
    await wrapper.setProps({ disabled: true });
    for (const control of wrapper.findAll("button,input,select")) {
      expect(control.attributes("disabled"), control.html()).toBeDefined();
      await control.trigger("click");
    }
    for (const event of ["locate", "toggleEdit", "update:items", "update:timeX", "update:timeY"]) {
      expect(wrapper.emitted(event)).toBeUndefined();
    }
  });

  it("侧栏保留原文案、无画布的精确输入和添加行为", async () => {
    const wrapper = mount(DeviceConfigOsdBlocks, { props: { ...props, layout: "stack", canvasLinked: false } });
    expect(wrapper.get(id("fmt-follow")).text()).toContain("跟设备走");
    expect(wrapper.find(id("pos-exact")).exists()).toBe(true);
    expect(wrapper.find(".osd-corner").exists()).toBe(false);
    await wrapper.get(id("add")).trigger("click");
    expect(wrapper.emitted("locate")).toBeUndefined();
  });
});
