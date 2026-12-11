import { effectScope, nextTick, ref } from "vue";
import { flushPromises } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { TraceMessageDetail } from "@/api/gb28181-trace";

const api = vi.hoisted(() => ({
  fetchTraceHealth: vi.fn(),
  listTraceMessages: vi.fn(),
  getTraceMessage: vi.fn(),
  buildTraceStreamUrl: vi.fn(() => "/stream")
}));
vi.mock("@/api/gb28181-trace", () => api);
import { useDeviceSipFeed } from "./useDeviceSipFeed";

class FakeSource {
  static all: FakeSource[] = [];
  listeners = new Map<string, (event: { data: string }) => void>();
  closed = false;
  constructor() {
    FakeSource.all.push(this);
  }
  addEventListener(name: string, listener: (event: { data: string }) => void) {
    this.listeners.set(name, listener);
  }
  close() {
    this.closed = true;
  }
  send(name: string, data: unknown = {}) {
    this.listeners.get(name)?.({ data: JSON.stringify(data) });
  }
}

function message(id: string, time = "2026-12-11T06:00:00Z"): TraceMessageDetail {
  return {
    eventId: id,
    occurredAt: time,
    deviceId: "device-a",
    callId: "call",
    cseq: 1,
    cseqMethod: "INVITE",
    direction: "outbound",
    transport: "UDP",
    localAddr: "local",
    remoteAddr: "remote",
    method: "INVITE",
    statusCode: 0,
    businessCode: "realtime_play",
    businessType: "实时点播",
    malformed: false,
    payload: "INVITE sip:channel SIP/2.0\r\n\r\n",
    sensitive: false
  };
}

function summaryOf(detail: TraceMessageDetail) {
  const summary = { ...detail };
  delete (summary as Partial<TraceMessageDetail>).payload;
  return summary;
}

function setup() {
  const device = ref<string | null>("device-a");
  const scope = effectScope();
  const feed = scope.run(() => useDeviceSipFeed(device))!;
  return { device, feed, stop: () => scope.stop() };
}

describe("device SIP feed", () => {
  beforeEach(() => {
    FakeSource.all = [];
    vi.stubGlobal("EventSource", FakeSource);
    api.fetchTraceHealth.mockReset().mockResolvedValue({ code: 0, data: { state: "ready" } });
    api.listTraceMessages.mockReset().mockResolvedValue({ code: 0, data: { items: [] } });
    api.getTraceMessage.mockReset();
  });

  it("waits for ready then merges history with live records without replacing their payload", async () => {
    const history = message("same");
    const summary = summaryOf(history);
    api.listTraceMessages.mockResolvedValue({ code: 0, data: { items: [summary] } });
    const { feed, stop } = setup();
    await flushPromises();
    expect(api.listTraceMessages).not.toHaveBeenCalled();
    expect(api.buildTraceStreamUrl).toHaveBeenCalledWith({ deviceId: "device-a", includeChannels: true });
    FakeSource.all[0].send("message", history);
    FakeSource.all[0].send("ready");
    await flushPromises();
    expect(feed.messages.value).toHaveLength(1);
    expect(feed.messages.value[0].payload).toBe(history.payload);
    expect(feed.status.value).toBe("connected");
    stop();
    expect(FakeSource.all[0].closed).toBe(true);
  });

  it("keeps receiving while paused, preserves selected detail after trimming, and shares resumed data", async () => {
    const { feed, stop } = setup();
    await flushPromises();
    const source = FakeSource.all[0];
    source.send("ready");
    await flushPromises();
    source.send("message", message("first"));
    await feed.select(feed.messages.value[0]);
    feed.togglePause();
    for (let i = 0; i < 505; i++) source.send("message", message(`next-${String(i).padStart(4, "0")}`));
    expect(feed.messages.value).toHaveLength(500);
    expect(feed.displayMessages.value).toHaveLength(1);
    expect(feed.selected.value?.eventId).toBe("first");
    expect(feed.trimmed.value).toBeGreaterThan(0);
    feed.togglePause();
    expect(feed.displayMessages.value).toHaveLength(500);
    expect(api.getTraceMessage).not.toHaveBeenCalled();
    stop();
  });

  it("does not refill cleared data from an in-flight history request", async () => {
    let resolve!: (value: unknown) => void;
    api.listTraceMessages.mockReturnValueOnce(
      new Promise(r => {
        resolve = r;
      })
    );
    const { feed, stop } = setup();
    await flushPromises();
    FakeSource.all[0].send("ready");
    feed.clear();
    resolve({ code: 0, data: { items: [message("old")] } });
    await flushPromises();
    expect(feed.messages.value).toEqual([]);
    stop();
  });

  it("ignores stale details and old device events after switching devices", async () => {
    let resolve!: (value: unknown) => void;
    api.getTraceMessage.mockReturnValueOnce(
      new Promise(r => {
        resolve = r;
      })
    );
    const { device, feed, stop } = setup();
    await flushPromises();
    const source = FakeSource.all[0];
    const summary = summaryOf(message("old"));
    void feed.select(summary);
    device.value = "device-b";
    await nextTick();
    resolve({ code: 0, data: message("old") });
    source.send("message", message("late"));
    await flushPromises();
    expect(source.closed).toBe(true);
    expect(feed.messages.value).toEqual([]);
    expect(feed.selected.value).toBeNull();
    stop();
  });

  it("marks reconnect gaps, reloads history and handles server scope errors", async () => {
    const { feed, stop } = setup();
    await flushPromises();
    const source = FakeSource.all[0];
    source.send("ready");
    await flushPromises();
    source.send("error");
    expect(feed.status.value).toBe("reconnecting");
    source.send("ready");
    await flushPromises();
    expect(api.listTraceMessages).toHaveBeenCalledTimes(2);
    expect(feed.warning.value).toContain("中断");
    source.send("scope-error");
    expect(feed.status.value).toBe("error");
    expect(source.closed).toBe(true);
    stop();
  });

  it("never connects when collection is disabled or access is denied", async () => {
    api.fetchTraceHealth.mockResolvedValueOnce({ code: 0, data: { state: "disabled" } });
    const first = setup();
    await flushPromises();
    expect(first.feed.status.value).toBe("disabled");
    expect(FakeSource.all).toHaveLength(0);
    first.stop();
    api.fetchTraceHealth.mockRejectedValueOnce({ response: { status: 403 } });
    const second = setup();
    await flushPromises();
    expect(second.feed.status.value).toBe("forbidden");
    expect(FakeSource.all).toHaveLength(0);
    second.stop();
  });
});
