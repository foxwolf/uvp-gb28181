import { createPinia, setActivePinia } from "pinia";
import { flushPromises, mount } from "@vue/test-utils";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@/views/gb28181/components/PlayConsoleLinked.vue", () => ({
  default: {
    name: "PlayConsoleLinked",
    props: ["visible", "channel", "displayMode", "openSeq"],
    emits: ["update:visible", "update:displayMode"],
    template: `
      <div v-if="visible" data-testid="global-playback-console" :data-mode="displayMode" :data-open-seq="openSeq">
        <span>{{ channel?.name }}</span>
        <button data-testid="host-minimize" @click="$emit('update:displayMode', 'minimized')" />
        <button data-testid="host-close" @click="$emit('update:visible', false)" />
      </div>
    `
  }
}));

import PlaybackConsoleHost from "./PlaybackConsoleHost.vue";
import { usePlaybackConsoleStore } from "@/store/modules/playback-console";

describe("global playback console host", () => {
  let pinia: ReturnType<typeof createPinia>;

  beforeEach(() => {
    pinia = createPinia();
    setActivePinia(pinia);
  });

  it("挂在路由出口之外，并把最小化和关闭动作写回全局单例", async () => {
    const layoutSource = readFileSync(resolve(process.cwd(), "src/layout/index.vue"), "utf8");
    expect(layoutSource).toContain('import PlaybackConsoleHost from "@/layout/components/PlaybackConsoleHost.vue"');
    // ⚠️ 这里原本写死 `<PlaybackConsoleHost />`，而布局实际给了 `v-if="!mustChangePassword"`
    //    （强制改密时不该挂控制台）—— 断言跟着写法漂移成了假红。要守的是"挂在路由出口之外"，
    //    不是"标签里没有属性"。
    expect(layoutSource).toMatch(/<PlaybackConsoleHost\b[^>]*\/>/);

    const store = usePlaybackConsoleStore();
    const wrapper = mount(PlaybackConsoleHost, { global: { plugins: [pinia] } });
    store.open({ id: 1, deviceId: "device-1", channelId: "channel-1", name: "北门", status: 1 });
    await flushPromises();

    expect(wrapper.get("[data-testid='global-playback-console']").text()).toContain("北门");
    // 点播请求序号必须透传到控制台：控制台开着同一通道时，只有它能表达"这是新的一次点播"。
    expect(wrapper.get("[data-testid='global-playback-console']").attributes("data-open-seq")).toBe("1");
    store.open({ id: 1, deviceId: "device-1", channelId: "channel-1", name: "北门", status: 1 });
    await flushPromises();
    expect(wrapper.get("[data-testid='global-playback-console']").attributes("data-open-seq")).toBe("2");

    await wrapper.get("[data-testid='host-minimize']").trigger("click");
    expect(store.displayMode).toBe("minimized");

    await wrapper.get("[data-testid='host-close']").trigger("click");
    expect(store.visible).toBe(false);
    expect(store.channel).toBeNull();
  });

  /**
   * 全屏下浏览器**不派发** Esc 的 keydown（只退出全屏），页面没机会关控制台。
   * 唯一解是 Chrome/Edge 的 Keyboard Lock：全屏时锁住 Escape，浏览器改成「长按 Esc 退全屏」，
   * Esc 就能正常送达页面，控制台照 `esc-to-close` 关掉、墙保持全屏。
   */
  it("全屏时锁住 Esc 交给控制台，关掉/最小化/退全屏后立刻解锁", async () => {
    const lock = vi.fn<(keyCodes?: string[]) => Promise<void>>(async () => undefined);
    const unlock = vi.fn();
    Object.defineProperty(navigator, "keyboard", { configurable: true, value: { lock, unlock } });

    const fullscreenElement = document.createElement("div");
    let currentFullscreen: Element | null = fullscreenElement;
    Object.defineProperty(document, "fullscreenElement", { configurable: true, get: () => currentFullscreen });

    const wrapper = mount(PlaybackConsoleHost, { global: { plugins: [pinia] } });

    try {
      const store = usePlaybackConsoleStore();
      store.open({ id: 1, deviceId: "device-1", channelId: "channel-1", name: "北门", status: 1 });
      await flushPromises();
      expect(lock).toHaveBeenCalledTimes(1);
      expect(lock).toHaveBeenCalledWith(["Escape"]);

      // 最小化时控制台自己关了 `esc-to-close`，锁着 Esc 会让它彻底没反应 ⇒ 必须解锁
      store.minimize();
      await flushPromises();
      expect(unlock).toHaveBeenCalledTimes(1);

      store.restore();
      await flushPromises();
      expect(lock).toHaveBeenCalledTimes(2);

      // 用户按住 Esc 退出全屏（或自己点了全屏开关）后必须解锁，
      // 否则整个浏览器都得长按 Esc 才能退出全屏
      currentFullscreen = null;
      document.dispatchEvent(new Event("fullscreenchange"));
      await flushPromises();
      expect(unlock).toHaveBeenCalledTimes(2);

      store.close();
      await flushPromises();
      // 已经退过全屏，不再重复解锁
      expect(unlock).toHaveBeenCalledTimes(2);
    } finally {
      wrapper.unmount();
      delete (navigator as unknown as Record<string, unknown>).keyboard;
      delete (document as unknown as Record<string, unknown>).fullscreenElement;
    }
  });

  /**
   * 拿不到 Keyboard Lock 的环境（Firefox / Safari / **http + 局域网 IP 的非安全上下文**）：
   * 浏览器照样自己吃掉那一下 Esc 并退出全屏，页面既拦不住也收不到事件。
   * 兜底口径：既然是"整页全屏（视频墙）"被退掉，就顺手把控制台一起关掉，
   * 别留下一个浮在普通页面上的控制台（用户还得再按一次 Esc）。
   */
  it("拿不到 Keyboard Lock 时，整页全屏被 Esc 退掉会顺手关掉控制台", async () => {
    let current: Element | null = document.documentElement;
    Object.defineProperty(document, "fullscreenElement", { configurable: true, get: () => current });
    const wrapper = mount(PlaybackConsoleHost, { global: { plugins: [pinia] } });

    try {
      const store = usePlaybackConsoleStore();
      store.open({ id: 1, deviceId: "device-1", channelId: "channel-1", name: "北门", status: 1 });
      await flushPromises();
      expect(wrapper.find("[data-testid='global-playback-console']").exists()).toBe(true);

      // 浏览器吃掉 Esc ⇒ 只给我们一个 fullscreenchange
      current = null;
      document.dispatchEvent(new Event("fullscreenchange"));
      await flushPromises();
      expect(store.visible).toBe(false);
    } finally {
      wrapper.unmount();
      delete (document as unknown as Record<string, unknown>).fullscreenElement;
    }
  });

  it("播放窗自己的元素全屏退掉时不动控制台", async () => {
    let current: Element | null = document.createElement("div");
    Object.defineProperty(document, "fullscreenElement", { configurable: true, get: () => current });
    const wrapper = mount(PlaybackConsoleHost, { global: { plugins: [pinia] } });

    try {
      const store = usePlaybackConsoleStore();
      store.open({ id: 1, deviceId: "device-1", channelId: "channel-1", name: "北门", status: 1 });
      await flushPromises();

      current = null;
      document.dispatchEvent(new Event("fullscreenchange"));
      await flushPromises();
      // 用户只是想退出单个播放窗的全屏，控制台该留着
      expect(store.visible).toBe(true);
    } finally {
      wrapper.unmount();
      delete (document as unknown as Record<string, unknown>).fullscreenElement;
    }
  });
});
