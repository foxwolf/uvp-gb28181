<script setup lang="ts">
import { onBeforeUnmount, onMounted, watch } from "vue";
import { storeToRefs } from "pinia";
import { usePlaybackConsoleStore, type PlaybackConsoleDisplayMode } from "@/store/modules/playback-console";
import PlayConsoleLinked from "@/views/gb28181/components/PlayConsoleLinked.vue";

const consoleStore = usePlaybackConsoleStore();
const { visible, channel, displayMode, openSeq } = storeToRefs(consoleStore);

function handleVisibleChange(nextVisible: boolean) {
  if (!nextVisible) consoleStore.close();
}

function handleDisplayModeChange(mode: PlaybackConsoleDisplayMode) {
  consoleStore.setDisplayMode(mode);
}

/**
 * 全屏时让那一下 Esc 先归控制台，而不是直接掉出全屏。
 *
 * ⛔ 别想着在页面里挂 `keydown` 拦 Esc —— 浏览器在**原生全屏**下压根不派发 Esc 的
 *    按键事件（Chrome / Firefox 都一样，Fullscreen 规范把「按 Esc 退全屏」留给 UA，
 *    且不可取消）。所以全屏里那一下 Esc 只会退出全屏，挂在 body 上的控制台连事件都
 *    收不到，「Esc 先关控制台」默认是做不到的。
 * ⭐ 唯一可行的是 Chrome/Edge 的 Keyboard Lock：全屏期间 `navigator.keyboard.lock(['Escape'])`
 *    之后，浏览器不再抢 Esc，而是改成「长按 Esc 退出全屏」，Esc 正常派发给页面 ——
 *    控制台自己的 `esc-to-close` 就能关掉它，墙保持全屏。用户想退出全屏时按住 Esc 即可。
 * ⚠️ 该 API 只在**安全上下文**（https / localhost）且 Chrome/Edge 上可用，
 *    拿不到就静默退回浏览器默认行为（Esc 直接退全屏），不影响其它功能。
 */
type KeyboardLockApi = {
  lock: (keyCodes?: string[]) => Promise<void>;
  unlock: () => void;
};

function resolveKeyboardLock(): KeyboardLockApi | null {
  const keyboard = (navigator as Navigator & { keyboard?: Partial<KeyboardLockApi> }).keyboard;
  return keyboard && typeof keyboard.lock === "function" && typeof keyboard.unlock === "function"
    ? (keyboard as KeyboardLockApi)
    : null;
}

let escapeLocked = false;
// 锁是异步的，且开关会连着变（展开→最小化→再展开）；串行化，避免"刚解锁又锁上"的竞态
let escapeSyncQueue: Promise<void> = Promise.resolve();

async function syncEscapeLockOnce() {
  const keyboard = resolveKeyboardLock();
  if (!keyboard) return;
  // 最小化时控制台自己把 `esc-to-close` 关掉了（见 PlayConsoleLinked 模板），
  // 这时候锁住 Esc 会让它彻底没反应 —— 所以最小化态不锁。
  const shouldLock = visible.value && displayMode.value !== "minimized" && Boolean(document.fullscreenElement);
  if (shouldLock === escapeLocked) return;
  if (!shouldLock) {
    escapeLocked = false;
    try {
      keyboard.unlock();
    } catch {
      // 浏览器已经自己解锁了（例如全屏已经退出），不阻断
    }
    return;
  }
  try {
    await keyboard.lock(["Escape"]);
  } catch {
    // 没拿到用户激活 / 浏览器不支持：保持浏览器默认（Esc 退全屏）
    escapeLocked = false;
    return;
  }
  escapeLocked = true;
  // 等锁的这段时间里可能已经关了控制台或退了全屏，补一次同步
  if (!visible.value || displayMode.value === "minimized" || !document.fullscreenElement) {
    escapeLocked = false;
    try {
      keyboard.unlock();
    } catch {
      // 同上
    }
  }
}

function requestEscapeLockSync() {
  escapeSyncQueue = escapeSyncQueue.then(syncEscapeLockOnce).catch(() => undefined);
}

watch([visible, displayMode], requestEscapeLockSync);

/** 上一帧的全屏元素。`fullscreenchange` 触发时 `fullscreenElement` 已经是新值，
 *  要靠它分辨「刚退掉的是整页全屏（视频墙）还是播放窗自己的元素全屏」。 */
let lastFullscreenElement: Element | null = null;

function handleFullscreenChange() {
  const exitedElement = lastFullscreenElement;
  lastFullscreenElement = document.fullscreenElement;
  requestEscapeLockSync();
  if (document.fullscreenElement) return;
  /**
   * 拿不到 Keyboard Lock 时的兜底（Firefox / Safari / **http + 局域网 IP 的非安全上下文**）。
   *
   * 这些环境里浏览器照样会自己吃掉那一下 Esc 并退出全屏，页面拦不住、也收不到事件。
   * 既然用户按 Esc 的本意是"先关控制台"，这里就顺手把它一起收掉：
   * 否则留下一个浮在普通页面上的控制台，用户还得再按一次 Esc 才能关掉。
   * ⛔ 只认「整页全屏」（视频墙）退出的这一种：播放窗自己请求的元素全屏退掉时不能动控制台
   *    （用户只是想退出单个播放窗的全屏，控制台该留着）。
   */
  if (exitedElement === document.documentElement && !resolveKeyboardLock() && visible.value) {
    consoleStore.close();
  }
}

onMounted(() => {
  lastFullscreenElement = document.fullscreenElement;
  // 进/退全屏都要重算：退全屏后必须解锁，否则整个浏览器都被按住 Esc 才能退出
  document.addEventListener("fullscreenchange", handleFullscreenChange);
});

onBeforeUnmount(() => {
  document.removeEventListener("fullscreenchange", handleFullscreenChange);
  escapeLocked = false;
  try {
    resolveKeyboardLock()?.unlock();
  } catch {
    // 组件卸载时浏览器可能已经不在全屏，忽略
  }
});
</script>

<template>
  <PlayConsoleLinked
    :visible="visible"
    :channel="channel"
    :display-mode="displayMode"
    :open-seq="openSeq"
    @update:visible="handleVisibleChange"
    @update:display-mode="handleDisplayModeChange"
  />
</template>
