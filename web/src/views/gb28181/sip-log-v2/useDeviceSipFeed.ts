import { computed, onScopeDispose, ref, shallowRef, watch, type Ref } from "vue";
import {
  buildTraceStreamUrl,
  fetchTraceHealth,
  getTraceMessage,
  listTraceMessages,
  type TraceMessageSummary,
  type TraceMessageDetail
} from "@/api/gb28181-trace";
import { compareOccurredAt } from "./helpers";

export type FeedMessage = TraceMessageSummary & { payload?: string; sensitive?: boolean };
export type FeedStatus = "idle" | "checking" | "connecting" | "connected" | "reconnecting" | "disabled" | "forbidden" | "error";
const MAX_RECORDS = 500;
const MAX_BYTES = 8 * 1024 * 1024;

export function useDeviceSipFeed(deviceId: Ref<string | null>) {
  const messages = shallowRef<FeedMessage[]>([]);
  const displayMessages = shallowRef<FeedMessage[]>([]);
  const selected = shallowRef<TraceMessageDetail | null>(null);
  const selectedId = ref("");
  const detailLoading = ref(false);
  const detailError = ref("");
  const status = ref<FeedStatus>("idle");
  const error = ref("");
  const warning = ref("");
  const historyLoading = ref(false);
  const paused = ref(false);
  const trimmed = ref(0);
  const received = ref(0);
  const pausedAt = ref(0);
  const pending = computed(() => (paused.value ? received.value - pausedAt.value : 0));
  let source: EventSource | null = null;
  let epoch = 0;
  let revision = 0;
  let detailSeq = 0;
  let historySeq = 0;
  let clearedAt = 0;
  let disposed = false;

  function closeSource() {
    source?.close();
    source = null;
  }

  function merge(incoming: FeedMessage[]) {
    const byId = new Map(messages.value.map(message => [message.eventId, message]));
    for (const message of incoming) {
      if (!message?.eventId || !Number.isFinite(Date.parse(message.occurredAt))) continue;
      const previous = byId.get(message.eventId);
      byId.set(message.eventId, { ...previous, ...message, payload: message.payload ?? previous?.payload });
    }
    const ordered = [...byId.values()].sort(
      (a, b) => compareOccurredAt(a.occurredAt, b.occurredAt) || a.eventId.localeCompare(b.eventId)
    );
    let bytes = 0;
    let start = ordered.length;
    while (start > 0 && ordered.length - start < MAX_RECORDS) {
      const size = (ordered[start - 1].payload?.length ?? 0) * 2 + 1024;
      if (bytes + size > MAX_BYTES) break;
      bytes += size;
      start--;
    }
    trimmed.value += start;
    messages.value = ordered.slice(start);
    if (!paused.value) displayMessages.value = messages.value;
  }

  function clear() {
    revision++;
    detailSeq++;
    historySeq++;
    historyLoading.value = false;
    clearedAt = Date.now();
    messages.value = [];
    displayMessages.value = [];
    selected.value = null;
    selectedId.value = "";
    detailLoading.value = false;
    detailError.value = "";
    trimmed.value = 0;
    received.value = 0;
    pausedAt.value = 0;
  }

  function togglePause() {
    paused.value = !paused.value;
    if (paused.value) pausedAt.value = received.value;
    else displayMessages.value = messages.value;
  }

  function forbidden(cause: unknown) {
    return (cause as { response?: { status?: number } })?.response?.status === 403;
  }

  async function loadHistory(id: string, generation: number) {
    const bufferVersion = revision;
    const sequence = ++historySeq;
    const to = Date.now();
    historyLoading.value = true;
    try {
      const result = await listTraceMessages({
        deviceId: id,
        includeChannels: true,
        limit: MAX_RECORDS,
        from: new Date(Math.max(to - 5 * 60_000, clearedAt)).toISOString(),
        to: new Date(to + 1).toISOString()
      });
      if (epoch !== generation || revision !== bufferVersion || sequence !== historySeq || disposed) return;
      if (result.code !== 0) throw new Error("history unavailable");
      merge(result.data.items);
      if (result.data.nextCursor) warning.value = "历史记录超过显示上限，仅载入最近 500 条；完整历史请到 SIP 日志页查看。";
    } catch (cause) {
      if (epoch !== generation || revision !== bufferVersion || sequence !== historySeq || disposed) return;
      if (forbidden(cause)) {
        status.value = "forbidden";
        closeSource();
      } else warning.value = "历史补查失败，实时日志仍继续接收；当前记录可能不完整。";
    } finally {
      if (epoch === generation && sequence === historySeq) historyLoading.value = false;
    }
  }

  async function connect() {
    const generation = ++epoch;
    closeSource();
    clear();
    clearedAt = 0;
    paused.value = false;
    warning.value = "";
    error.value = "";
    const id = deviceId.value;
    if (!id || disposed) {
      status.value = "idle";
      return;
    }
    status.value = "checking";
    try {
      const result = await fetchTraceHealth();
      if (generation !== epoch || disposed) return;
      if (result.code !== 0) throw new Error("health unavailable");
      if (result.data.state === "disabled") {
        status.value = "disabled";
        return;
      }
      if (result.data.state === "degraded" || result.data.currentGap || result.data.dropped) {
        warning.value = "日志采集或存储存在缺口，当前记录可能不完整。";
      }
      status.value = "connecting";
      const es = new EventSource(buildTraceStreamUrl({ deviceId: id, includeChannels: true }));
      source = es;
      const current = () => generation === epoch && source === es && !disposed;
      es.addEventListener("ready", () => {
        if (!current()) return;
        status.value = "connected";
        void loadHistory(id, generation);
      });
      es.addEventListener("message", (event: MessageEvent) => {
        if (!current()) return;
        try {
          const message = JSON.parse(event.data) as FeedMessage;
          if (!message?.eventId || !Number.isFinite(Date.parse(message.occurredAt))) return;
          received.value++;
          merge([message]);
        } catch {
          /* Ignore malformed events without disturbing the stream. */
        }
      });
      es.addEventListener("error", () => {
        if (!current()) return;
        status.value = "reconnecting";
        warning.value = "连接曾中断，重连后补查最近 5 分钟；中断期间记录可能不完整。";
        // EventSource cannot expose HTTP status; recheck access/collection to avoid endless 403 retries.
        void fetchTraceHealth()
          .then(health => {
            if (!current()) return;
            if (health.data.state === "disabled") {
              status.value = "disabled";
              closeSource();
            }
          })
          .catch(cause => {
            if (current() && forbidden(cause)) {
              status.value = "forbidden";
              closeSource();
            }
          });
      });
      es.addEventListener("gap", () => {
        if (current()) warning.value = "实时接收存在丢弃，当前记录可能不完整；完整历史请到 SIP 日志页查看。";
      });
      es.addEventListener("scope-error", () => {
        if (!current()) return;
        status.value = "error";
        error.value = "设备归属查询失败，请重新连接。";
        closeSource();
      });
    } catch (cause) {
      if (generation !== epoch || disposed) return;
      status.value = forbidden(cause) ? "forbidden" : "error";
      error.value = "SIP 日志服务暂不可用，请重新连接。";
    }
  }

  async function select(message: FeedMessage) {
    const sequence = ++detailSeq;
    const generation = epoch;
    selectedId.value = message.eventId;
    selected.value = null;
    detailError.value = "";
    detailLoading.value = false;
    if (message.payload !== undefined) {
      selected.value = { ...message, payload: message.payload, sensitive: Boolean(message.sensitive) };
      return;
    }
    detailLoading.value = true;
    try {
      const result = await getTraceMessage(message.eventId);
      if (sequence !== detailSeq || generation !== epoch || disposed) return;
      if (result.code !== 0) throw new Error("detail unavailable");
      selected.value = result.data;
      // Hydrate both views without resurrecting an evicted record or changing a paused snapshot.
      const hydrate = (items: FeedMessage[]) =>
        items.map(item => (item.eventId === message.eventId ? { ...item, ...result.data } : item));
      messages.value = hydrate(messages.value);
      displayMessages.value = hydrate(displayMessages.value);
    } catch {
      if (sequence === detailSeq && generation === epoch && !disposed)
        detailError.value = "报文读取失败或已过期，请重新选择重试。";
    } finally {
      if (sequence === detailSeq && generation === epoch) detailLoading.value = false;
    }
  }

  watch(
    deviceId,
    () => {
      void connect();
    },
    { immediate: true }
  );
  onScopeDispose(() => {
    disposed = true;
    epoch++;
    closeSource();
  });
  return {
    messages,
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
    trimmed,
    togglePause,
    clear,
    select,
    reconnect: connect
  };
}
