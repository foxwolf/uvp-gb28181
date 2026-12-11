<script setup lang="ts">
import { computed, nextTick, onScopeDispose, ref, watch } from "vue";
import { useRouter } from "vue-router";
import {
  Activity,
  ArrowDown,
  ArrowDownLeft,
  ArrowUpRight,
  Download,
  Eraser,
  List,
  Maximize2,
  Minus,
  Pause,
  Play,
  RefreshCcw,
  Terminal,
  X
} from "@lucide/vue";
import { useSipConsoleStore } from "@/store/modules/sip-console";
import { registerUserLogoutCleanup } from "@/store/modules/user";
import { hasPermission } from "@/hooks/usePermission";
import { useDeviceSipFeed, type FeedMessage, type FeedStatus } from "@/views/gb28181/sip-log-v2/useDeviceSipFeed";
import { formatFullTime, messageBusinessLabel } from "@/views/gb28181/sip-log-v2/helpers";
import DetailPanel from "@/views/gb28181/sip-log-v2/components/DetailPanel.vue";
import TerminalView from "@/views/gb28181/sip-log-v2/components/TerminalView.vue";
import { clampPanelPosition, movePanelPosition } from "./floatingPanelGeometry";

const store = useSipConsoleStore();
const router = useRouter();
const deviceId = computed(() => store.device?.deviceId ?? null);
const feed = useDeviceSipFeed(deviceId);
const {
  displayMessages,
  selected,
  selectedId,
  detailLoading,
  detailError,
  status,
  error,
  warning,
  historyLoading,
  paused,
  pending,
  trimmed
} = feed;
const mode = ref<"summary" | "terminal">("summary");
const follow = ref(true);
const listRef = ref<HTMLElement | null>(null);
const consoleRef = ref<HTMLElement | null>(null);
const panelPosition = ref<{ left: number | null; top: number | null }>({ left: null, top: null });
const panelStyle = computed(() => ({
  left: panelPosition.value.left === null ? undefined : `${panelPosition.value.left}px`,
  right: panelPosition.value.left === null ? undefined : "auto",
  top: panelPosition.value.top === null ? undefined : `${panelPosition.value.top}px`,
  bottom: panelPosition.value.top === null ? undefined : "auto"
}));
let dragStart: { pointerX: number; pointerY: number; left: number; top: number } | null = null;
let dragPanel: HTMLElement | null = null;
let resizeObserver: ResizeObserver | null = null;
const unregister = registerUserLogoutCleanup(() => store.close());
onScopeDispose(unregister);
function keepPanelInViewport() {
  const panel = consoleRef.value;
  if (!panel) return;
  const rect = panel.getBoundingClientRect();
  const currentLeft = panelPosition.value.left ?? rect.left;
  const currentTop = panelPosition.value.top ?? rect.top;
  panelPosition.value = clampPanelPosition(
    { left: currentLeft, top: currentTop },
    {
      width: rect.width,
      height: rect.height,
      viewportWidth: window.innerWidth,
      viewportHeight: window.innerHeight
    }
  );
}
function startDrag(event: MouseEvent | PointerEvent) {
  if (event.button !== 0 || (event.target as HTMLElement).closest("button")) return;
  const panel = consoleRef.value ?? (event.currentTarget as HTMLElement | null)?.closest<HTMLElement>(".sip-console");
  if (!panel) return;
  const rect = panel.getBoundingClientRect();
  dragPanel = panel;
  dragStart = { pointerX: event.clientX, pointerY: event.clientY, left: rect.left, top: rect.top };
  panelPosition.value = { left: rect.left, top: rect.top };
  window.addEventListener("pointermove", onDragMove);
  window.addEventListener("pointerup", stopDrag);
  window.addEventListener("pointercancel", stopDrag);
  window.addEventListener("mousemove", onDragMove);
  window.addEventListener("mouseup", stopDrag);
  event.preventDefault();
}
function onDragMove(event: MouseEvent) {
  const panel = dragPanel;
  if (!dragStart || !panel) return;
  const rect = panel.getBoundingClientRect();
  panelPosition.value = movePanelPosition(
    { left: dragStart.left, top: dragStart.top },
    { left: dragStart.pointerX, top: dragStart.pointerY },
    { left: event.clientX, top: event.clientY },
    { width: rect.width, height: rect.height, viewportWidth: window.innerWidth, viewportHeight: window.innerHeight }
  );
}
function stopDrag() {
  dragStart = null;
  dragPanel = null;
  window.removeEventListener("pointermove", onDragMove);
  window.removeEventListener("pointerup", stopDrag);
  window.removeEventListener("pointercancel", stopDrag);
  window.removeEventListener("mousemove", onDragMove);
  window.removeEventListener("mouseup", stopDrag);
}
watch(
  consoleRef,
  panel => {
    resizeObserver?.disconnect();
    resizeObserver = null;
    if (!panel || typeof ResizeObserver === "undefined") return;
    resizeObserver = new ResizeObserver(keepPanelInViewport);
    resizeObserver.observe(panel);
  },
  { flush: "post" }
);
window.addEventListener("resize", keepPanelInViewport);
function handleEscape(event: KeyboardEvent) {
  if (event.key !== "Escape" || !store.device || event.isComposing) return;
  event.preventDefault();
  event.stopImmediatePropagation();
  stopDrag();
  store.close();
}
window.addEventListener("keydown", handleEscape, true);
onScopeDispose(() => {
  stopDrag();
  resizeObserver?.disconnect();
  window.removeEventListener("resize", keepPanelInViewport);
  window.removeEventListener("keydown", handleEscape, true);
});
const statusText: Record<FeedStatus, string> = {
  idle: "未连接",
  checking: "检查服务",
  connecting: "连接中",
  connected: "实时接收",
  reconnecting: "重连中",
  disabled: "采集未开启",
  forbidden: "无访问权限",
  error: "连接失败"
};
const unavailable = computed(() => ["disabled", "forbidden", "error"].includes(status.value));
const inbound = computed(() => displayMessages.value.filter(message => message.direction === "inbound").length);
const canExport = computed(() => hasPermission("gb28181:sip:trace:export"));

watch(deviceId, () => {
  follow.value = true;
  mode.value = "summary";
});
watch(
  () => [displayMessages.value.length, displayMessages.value.at(-1)?.eventId, store.minimized, mode.value, follow.value],
  async () => {
    if (!follow.value || paused.value) return;
    await nextTick();
    if (listRef.value) listRef.value.scrollTop = listRef.value.scrollHeight;
  }
);
function onScroll() {
  const el = listRef.value;
  if (el) follow.value = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
}
function choose(message: FeedMessage) {
  follow.value = false;
  void feed.select(message);
}
function step(delta: number) {
  const index = displayMessages.value.findIndex(message => message.eventId === selectedId.value);
  const target = displayMessages.value[index + delta];
  if (target) choose(target);
}
function isFailure(message: FeedMessage) {
  return message.malformed || (message.statusCode >= 400 && ![401, 407].includes(message.statusCode));
}
function download() {
  if (!canExport.value) return;
  const text = [
    "# SIP 日志（脱敏）；仅包含当前缓冲，历史原文按需加载，缺失原文以摘要标明。",
    ...feed.messages.value.map(
      message =>
        `[${formatFullTime(message.occurredAt)}] ${message.direction === "inbound" ? "设备 → 平台" : "平台 → 设备"} ${message.transport} ${message.deviceId} Call-ID=${message.callId} CSeq=${message.cseq} ${message.cseqMethod}\n${message.payload ?? `[原文未加载] ${message.method} ${message.statusCode || ""} ${messageBusinessLabel(message)}`}`
    )
  ].join("\n\n");
  const url = URL.createObjectURL(new Blob([text], { type: "text/plain;charset=utf-8" }));
  const link = document.createElement("a");
  link.href = url;
  link.download = `sip-${deviceId.value}-${Date.now()}.log`;
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
function configure() {
  void router.push({ path: "/gb28181/sip/config", query: { focus: "sipLogEnabled" } });
}
</script>

<template>
  <Teleport to="body">
    <section
      v-if="store.device"
      ref="consoleRef"
      class="sip-console"
      :class="{ minimized: store.minimized }"
      :style="panelStyle"
      role="dialog"
      aria-modal="false"
      aria-label="设备 SIP 日志"
    >
      <header class="console-head" @pointerdown="startDrag" @mousedown="startDrag">
        <Activity :size="18" class="console-icon" />
        <div class="console-heading">
          <strong>{{ store.device.name }} · SIP 日志</strong>
          <span v-if="!store.minimized" class="device-code">{{ store.device.deviceId }} · 含所属通道</span>
        </div>
        <span class="connection" :class="status"><i />{{ statusText[status] }}</span>
        <a-button v-if="store.minimized" type="text" size="small" aria-label="恢复 SIP 日志" @click="store.minimized = false"
          ><Maximize2 :size="15"
        /></a-button>
        <a-button v-else type="text" size="small" aria-label="收起 SIP 日志" @click="store.minimized = true"
          ><Minus :size="15"
        /></a-button>
        <a-button type="text" size="small" aria-label="关闭 SIP 日志" @click="store.close()"><X :size="16" /></a-button>
      </header>
      <div v-show="!store.minimized" class="console-content">
        <div class="console-toolbar">
          <div class="view-switch" aria-label="日志视图">
            <a-button
              size="mini"
              :type="mode === 'summary' ? 'primary' : 'text'"
              :aria-pressed="mode === 'summary'"
              @click="mode = 'summary'"
              ><List :size="13" />时序摘要</a-button
            >
            <a-button
              size="mini"
              :type="mode === 'terminal' ? 'primary' : 'text'"
              :aria-pressed="mode === 'terminal'"
              @click="mode = 'terminal'"
              ><Terminal :size="13" />原始终端</a-button
            >
          </div>
          <span class="toolbar-spacer" />
          <a-button class="console-action console-action--pause" size="mini" :disabled="unavailable" @click="feed.togglePause()"
            ><Play v-if="paused" :size="13" /><Pause v-else :size="13" />{{
              paused ? `恢复${pending ? ` (${pending})` : ""}` : "暂停显示"
            }}</a-button
          >
          <a-button
            class="console-action console-action--clear"
            size="mini"
            aria-label="清空窗口日志"
            title="仅清空当前窗口"
            @click="feed.clear()"
            ><Eraser :size="13"
          /></a-button>
          <a-button
            v-if="canExport"
            class="console-action console-action--download"
            size="mini"
            aria-label="下载窗口日志"
            title="下载当前缓冲的脱敏日志"
            :disabled="!displayMessages.length"
            @click="download"
            ><Download :size="13"
          /></a-button>
        </div>
        <div v-if="unavailable" class="console-empty">
          <Activity :size="28" />
          <strong>{{ statusText[status] }}</strong>
          <span>{{
            status === "disabled"
              ? "请在国标服务配置中开启 SIP 日志采集。"
              : status === "forbidden"
                ? "仅系统管理员且具有 SIP 日志接口权限的账号可查看。"
                : error
          }}</span>
          <a-button v-if="status === 'disabled'" size="small" @click="configure">前往配置</a-button>
          <a-button v-if="status !== 'forbidden'" size="small" @click="feed.reconnect()"
            ><RefreshCcw :size="13" />重新连接</a-button
          >
        </div>
        <template v-else>
          <div v-if="warning || trimmed" class="console-warning" role="status">
            <span v-if="warning">{{ warning }}</span>
            <span v-if="trimmed">缓冲达到上限，已移除 {{ trimmed }} 条较早记录。</span>
          </div>
          <div class="feed-pane">
            <div v-if="mode === 'summary'" ref="listRef" class="summary-list" aria-label="SIP 时序摘要" @scroll="onScroll">
              <div v-if="!displayMessages.length" class="waiting">
                <Activity :size="24" />
                <span>{{
                  status === "connected"
                    ? historyLoading
                      ? "正在载入最近 5 分钟日志…"
                      : "等待设备 SIP 报文…"
                    : statusText[status] + "…"
                }}</span>
                <small>可继续操作设备，收发报文将在这里出现</small>
              </div>
              <button
                v-for="message in displayMessages"
                :key="message.eventId"
                type="button"
                class="summary-row"
                :class="{
                  selected: selectedId === message.eventId,
                  failure: isFailure(message),
                  inbound: message.direction === 'inbound'
                }"
                :aria-pressed="selectedId === message.eventId"
                :title="`Call-ID: ${message.callId || '无'} · CSeq: ${message.cseq} ${message.cseqMethod}`"
                @click="choose(message)"
              >
                <time>{{ formatFullTime(message.occurredAt).split(" ").at(-1) }}</time>
                <span class="direction"
                  ><ArrowDownLeft v-if="message.direction === 'inbound'" :size="14" /><ArrowUpRight v-else :size="14" />{{
                    message.direction === "inbound" ? "设备 → 平台" : "平台 → 设备"
                  }}</span
                >
                <strong>{{
                  message.statusCode ? `${message.statusCode} ${message.cseqMethod || message.method}` : message.method
                }}</strong>
                <span class="business">{{ messageBusinessLabel(message) }}</span>
                <small>{{ message.deviceId === deviceId ? "设备" : message.deviceId }} · CSeq {{ message.cseq }}</small>
              </button>
            </div>
            <TerminalView
              v-else
              :messages="displayMessages"
              :follow="follow && !paused"
              @select="choose"
              @follow="follow = $event"
            />
            <a-button v-if="!follow" class="follow-button" size="mini" @click="follow = true"
              ><ArrowDown :size="12" />回到底部</a-button
            >
          </div>
          <div class="detail-meta">
            <span v-if="selectedId"
              >Call-ID：{{ selected?.callId || displayMessages.find(m => m.eventId === selectedId)?.callId || "无" }}</span
            >
            <span v-else>点击上方报文查看原文、SDP 或 XML</span>
          </div>
          <div v-if="detailError" class="console-warning" role="alert">{{ detailError }}</div>
          <DetailPanel :message="selected" :loading="detailLoading" initial-tab="raw" @step="step" />
        </template>
        <footer class="console-footer">
          <span
            >{{ displayMessages.length }} 条 · 收 {{ inbound }} / 发 {{ displayMessages.length - inbound
            }}<template v-if="historyLoading"> · 补查中</template></span
          >
          <span>脱敏显示 · 历史原文按需加载</span>
        </footer>
      </div>
    </section>
  </Teleport>
</template>

<style scoped>
.sip-console {
  position: fixed;
  top: 88px;
  right: 24px;
  z-index: 1050;
  display: flex;
  flex-direction: column;
  width: min(460px, calc(100vw - 296px));
  min-width: 380px;
  max-width: calc(100vw - 296px);
  height: min(710px, calc(100dvh - 112px));
  min-height: 360px;
  max-height: calc(100dvh - 112px);
  overflow: hidden;
  color: var(--uvp-text-primary);
  resize: both;
  background: var(--uvp-panel-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: var(--uvp-panel-radius);
  box-shadow: var(--uvp-workspace-shadow);
}
.console-head {
  display: flex;
  flex-shrink: 0;
  gap: 10px;
  align-items: center;
  min-height: 62px;
  padding: 8px 12px 8px 18px;
  touch-action: none;
  cursor: grab;
  user-select: none;
  background: var(--uvp-list-toolbar-bg);
  border-bottom: 1px solid var(--uvp-panel-border);
}
.console-head:active {
  cursor: grabbing;
}
.console-icon {
  flex-shrink: 0;
  color: var(--uvp-brand);
}
.console-heading {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}
.console-heading strong {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 13px;
  white-space: nowrap;
}
.device-code {
  font-size: 11px;
  color: var(--uvp-text-tertiary);
}
.connection {
  display: inline-flex;
  flex-shrink: 0;
  gap: 5px;
  align-items: center;
  font-size: 11px;
  color: var(--uvp-text-tertiary);
}
.connection i {
  width: 6px;
  height: 6px;
  background: currentColor;
  border-radius: 50%;
}
.connection.connected {
  color: var(--uvp-success);
}
.connection.error,
.connection.forbidden {
  color: var(--uvp-danger);
}
.console-content {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-height: 0;
}
.console-toolbar {
  display: flex;
  flex-shrink: 0;
  flex-wrap: wrap;
  gap: 6px;
  align-items: center;
  padding: 10px 12px;
  border-bottom: 1px solid var(--uvp-panel-border);
}
.view-switch {
  display: inline-flex;
  gap: 3px;
  padding: 3px;
  background: var(--uvp-list-toolbar-bg);
  border-radius: 7px;
}
.toolbar-spacer {
  flex: 1;
}
.console-toolbar :deep(.arco-btn),
.console-empty :deep(.arco-btn) {
  display: inline-flex;
  gap: 5px;
  align-items: center;
}
.console-toolbar :deep(.console-action) {
  border-style: solid;
  border-width: 1px;
}
.console-toolbar :deep(.console-action--pause) {
  color: var(--uvp-brand);
  background: var(--uvp-brand-soft);
  border-color: var(--uvp-brand);
}
.console-toolbar :deep(.console-action--pause:hover:not(:disabled)) {
  background: var(--uvp-brand-soft);
}
.console-toolbar :deep(.console-action--clear) {
  color: var(--uvp-warning);
  background: var(--uvp-warning-soft);
  border-color: var(--uvp-warning);
}
.console-toolbar :deep(.console-action--clear:hover:not(:disabled)) {
  background: var(--uvp-warning-soft);
}
.console-toolbar :deep(.console-action--download) {
  color: var(--uvp-success);
  background: var(--uvp-success-soft);
  border-color: var(--uvp-success);
}
.console-toolbar :deep(.console-action--download:hover:not(:disabled)) {
  background: var(--uvp-success-soft);
}
.console-warning {
  display: flex;
  flex-shrink: 0;
  flex-direction: column;
  gap: 3px;
  padding: 7px 14px;
  font-size: 11px;
  color: var(--uvp-warning);
  background: var(--uvp-list-toolbar-bg);
  border-bottom: 1px solid var(--uvp-panel-border);
}
.feed-pane {
  position: relative;
  flex: 1;
  min-height: 130px;
  overflow: hidden;
}
.summary-list {
  height: 100%;
  overflow: auto;
}
.summary-row {
  box-sizing: border-box;
  display: grid;
  grid-template-columns: 92px 110px minmax(110px, 1fr) 100px;
  gap: 4px 10px;
  align-items: center;
  width: 100%;
  min-height: 54px;
  padding: 9px 14px;
  font-size: 12px;
  color: var(--uvp-text-secondary);
  text-align: left;
  cursor: pointer;
  background: transparent;
  border: 0;
  border-bottom: 1px solid var(--uvp-panel-border);
}
.summary-row:hover {
  background: var(--uvp-list-toolbar-bg);
}
.summary-row.selected {
  background: var(--uvp-brand-soft);
  box-shadow: inset 3px 0 var(--uvp-brand);
}
.summary-row:focus-visible {
  outline: 2px solid var(--uvp-brand);
  outline-offset: -2px;
}
.summary-row time {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 11px;
  color: var(--uvp-text-tertiary);
}
.direction {
  display: flex;
  gap: 4px;
  align-items: center;
  color: var(--uvp-brand);
}
.inbound .direction {
  color: var(--uvp-success);
}
.summary-row strong {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 12px;
  color: var(--uvp-text-primary);
}
.summary-row.failure strong {
  color: var(--uvp-danger);
}
.summary-row small {
  grid-column: 2 / -1;
  font-size: 10px;
  color: var(--uvp-text-tertiary);
}
.business {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.follow-button {
  position: absolute;
  right: 16px;
  bottom: 10px;
  box-shadow: var(--uvp-panel-shadow);
}
.detail-meta {
  flex-shrink: 0;
  padding: 7px 14px;
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 11px;
  color: var(--uvp-text-tertiary);
  white-space: nowrap;
  border-top: 1px solid var(--uvp-panel-border);
}
.console-content :deep(.detail-pane) {
  flex: 0 0 39%;
  min-height: 150px;
  border-width: 1px 0 0;
  border-radius: 0;
}
.console-footer {
  display: flex;
  flex-shrink: 0;
  flex-wrap: wrap;
  gap: 4px 12px;
  align-items: center;
  justify-content: space-between;
  min-height: 30px;
  padding: 5px 14px;
  font-size: 10px;
  color: var(--uvp-text-tertiary);
  background: var(--uvp-list-toolbar-bg);
  border-top: 1px solid var(--uvp-panel-border);
}
.waiting,
.console-empty {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 10px;
  align-items: center;
  justify-content: center;
  height: 100%;
  padding: 20px;
  color: var(--uvp-text-tertiary);
  text-align: center;
}
.waiting small {
  font-size: 11px;
}
.minimized {
  width: min(430px, calc(100vw - 296px));
  min-width: 0;
  height: auto;
  min-height: 0;
  max-height: none;
  resize: none;
}
.minimized .console-head {
  min-height: 44px;
  border: 0;
}

@media (width <= 700px) {
  .sip-console {
    top: 72px;
    right: 8px;
    left: 8px;
    width: calc(100vw - 16px);
    min-width: 280px;
    max-width: calc(100vw - 16px);
    height: min(710px, calc(100dvh - 84px));
    min-height: 320px;
    max-height: calc(100dvh - 84px);
  }
  .sip-console.minimized {
    width: calc(100vw - 16px);
    height: auto;
  }
  .console-head {
    gap: 6px;
    padding-left: 12px;
  }
  .connection {
    font-size: 10px;
  }
  .summary-row {
    grid-template-columns: 82px 105px minmax(90px, 1fr);
    padding: 8px 10px;
  }
  .summary-row .business {
    display: none;
  }
  .console-content :deep(.detail-pane) {
    min-height: 125px;
  }
  .feed-pane {
    min-height: 90px;
  }
}
</style>
