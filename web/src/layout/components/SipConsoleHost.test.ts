import { flushPromises, mount } from "@vue/test-utils";
import { nextTick } from "vue";
import { createPinia, setActivePinia } from "pinia";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";

const api = vi.hoisted(() => ({
  fetchTraceHealth: vi.fn(),
  listTraceMessages: vi.fn(),
  getTraceMessage: vi.fn(),
  buildTraceStreamUrl: vi.fn(() => "/stream")
}));
vi.mock("@/api/gb28181-trace", () => api);
const logout = vi.hoisted(() => ({ cleanup: undefined as undefined | (() => void) }));
vi.mock("@/store/modules/user", () => ({
  registerUserLogoutCleanup: (callback: () => void) => {
    logout.cleanup = callback;
    return () => {
      logout.cleanup = undefined;
    };
  }
}));
vi.mock("@/hooks/usePermission", () => ({ hasPermission: () => true }));
import SipConsoleHost from "./SipConsoleHost.vue";
import { useSipConsoleStore } from "@/store/modules/sip-console";

class Source {
  static all: Source[] = [];
  closed = false;
  constructor() {
    Source.all.push(this);
  }
  addEventListener(_name: string, _listener: (event: { data: string }) => void) {
    void _name;
    void _listener;
  }
  close() {
    this.closed = true;
  }
}

describe("SIP floating console host", () => {
  beforeEach(() => {
    setActivePinia(createPinia());
    Source.all = [];
    vi.stubGlobal("EventSource", Source);
    api.fetchTraceHealth.mockResolvedValue({ code: 0, data: { state: "ready" } });
    api.listTraceMessages.mockResolvedValue({ code: 0, data: { items: [] } });
  });
  it("lives outside routing, keeps the connection minimized, closes and clears on logout", async () => {
    expect(readFileSync(resolve(process.cwd(), "src/layout/index.vue"), "utf8")).toMatch(/<SipConsoleHost\b/);
    const wrapper = mount(SipConsoleHost, { global: { stubs: { teleport: true, DetailPanel: true, TerminalView: true } } });
    const store = useSipConsoleStore();
    store.open({ deviceId: "device-a", name: "北门设备" });
    await flushPromises();
    expect(wrapper.get('[role="dialog"]').attributes("aria-modal")).toBe("false");
    expect(wrapper.text()).toContain("北门设备");
    await wrapper.get('[aria-label="收起 SIP 日志"]').trigger("click");
    expect(Source.all[0].closed).toBe(false);
    await wrapper.get('[aria-label="恢复 SIP 日志"]').trigger("click");
    expect(Source.all).toHaveLength(1);
    logout.cleanup?.();
    await flushPromises();
    expect(Source.all[0].closed).toBe(true);
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false);
    wrapper.unmount();
  });

  it("closes on Escape, releases the stream and leaves background Escape handlers untouched when closed", async () => {
    const wrapper = mount(SipConsoleHost, { global: { stubs: { teleport: true, DetailPanel: true, TerminalView: true } } });
    const store = useSipConsoleStore();
    store.open({ deviceId: "device-a", name: "北门设备" });
    await flushPromises();
    const backgroundKeydown = vi.fn();
    window.addEventListener("keydown", backgroundKeydown);
    try {
      document.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
      expect(store.device).not.toBeNull();
      backgroundKeydown.mockClear();
      const escape = new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true });
      document.dispatchEvent(escape);
      await flushPromises();
      expect(store.device).toBeNull();
      expect(wrapper.find('[role="dialog"]').exists()).toBe(false);
      expect(Source.all[0].closed).toBe(true);
      expect(escape.defaultPrevented).toBe(true);
      expect(backgroundKeydown).not.toHaveBeenCalled();
      document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
      expect(backgroundKeydown).toHaveBeenCalledTimes(1);
      wrapper.unmount();
      store.open({ deviceId: "device-b", name: "南门设备" });
      document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
      expect(store.device?.deviceId).toBe("device-b");
    } finally {
      window.removeEventListener("keydown", backgroundKeydown);
      wrapper.unmount();
    }
  });

  it("drags from the title area, clamps to the viewport, and exposes native resize", async () => {
    const source = readFileSync(resolve(process.cwd(), "src/layout/components/SipConsoleHost.vue"), "utf8");
    expect(source).toContain("right: 24px");
    expect(source).toContain("width: min(460px, calc(100vw - 296px))");
    expect(source).toContain("console-action--pause");
    expect(source).toContain("console-action--clear");
    expect(source).toContain("console-action--download");
    const wrapper = mount(SipConsoleHost, { global: { stubs: { DetailPanel: true, TerminalView: true } } });
    useSipConsoleStore().open({ deviceId: "device-a", name: "北门设备" });
    await flushPromises();
    const panel = document.body.querySelector<HTMLElement>('[role="dialog"]')!;
    vi.spyOn(panel, "getBoundingClientRect").mockReturnValue({
      x: 276,
      y: 100,
      left: 276,
      top: 100,
      right: 776,
      bottom: 600,
      width: 500,
      height: 500,
      toJSON: () => ({})
    } as DOMRect);
    const title = panel.querySelector<HTMLElement>(".console-heading")!;
    title.dispatchEvent(new MouseEvent("mousedown", { bubbles: true, button: 0, clientX: 300, clientY: 120 }));
    window.dispatchEvent(new MouseEvent("mousemove", { clientX: 500, clientY: 220 }));
    await nextTick();
    expect(panel.style.left).toBe("476px");
    expect(panel.style.top).toBe("200px");
    window.dispatchEvent(new MouseEvent("mousemove", { clientX: 2000, clientY: 2000 }));
    await nextTick();
    expect(panel.style.left).toBe("524px");
    expect(panel.style.top).toBe("268px");
    window.dispatchEvent(new MouseEvent("mouseup"));
    expect(source).toContain("resize: both");
    expect(source).toContain('@pointerdown="startDrag"');
    wrapper.unmount();
  });
});
