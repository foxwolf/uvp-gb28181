import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { defineComponent } from "vue";
import dayjs from "dayjs";

const api = vi.hoisted(() => ({
  listRecordingFiles: vi.fn(),
  listRecordingFileDates: vi.fn(),
  issueRecordingAccess: vi.fn(),
  contentURL: vi.fn((id: string, capability: string) => `/content/${id}?cap=${capability}`)
}));
const enqueueDownload = vi.hoisted(() => vi.fn());
const account = vi.hoisted(() => ({ permissions: ["gb28181:recording:download"] as string[] }));

vi.mock("../api", async importOriginal => ({ ...(await importOriginal<typeof import("../api")>()), ...api }));
vi.mock("../recordingDownloadService", () => ({ recordingDownloadCoordinator: { enqueue: enqueueDownload } }));
vi.mock("@/store/modules/user", () => ({ useUserStoreHook: () => ({ account }), registerUserLogoutCleanup: vi.fn() }));

import ChannelBrowseView from "./ChannelBrowseView.vue";

const source = readFileSync(
  resolve(process.cwd(), "src/views/gb28181/cloud-recordings/components/ChannelBrowseView.vue"),
  "utf8"
);

const treeStub = defineComponent({
  name: "ChannelSourceTree",
  emits: ["select", "selectGroup", "favoriteSaved"],
  template:
    "<div><button data-testid='pick-channel' @click=\"$emit('select', { id: 9, name: '东门', alias: '', channelId: '34020000001320000001', deviceId: '34020000001110000001' })\">东门</button></div>"
});

const rangeStub = defineComponent({
  name: "a-range-picker",
  props: ["modelValue"],
  emits: ["update:modelValue", "picker-value-change"],
  setup() {
    return {
      markedProbe: dayjs().startOf("month"),
      plainProbe: dayjs().startOf("month").add(1, "month")
    };
  },
  template: `<div data-testid="range-picker">
    <span data-testid="cell-marked"><slot name="cell" :date="markedProbe" /></span>
    <span data-testid="cell-unmarked"><slot name="cell" :date="plainProbe" /></span>
  </div>`
});

const stubs = {
  ChannelSourceTree: treeStub,
  "a-range-picker": rangeStub,
  "a-button": { template: "<button><slot /></button>" }
};

function segment(id: string, startTime: string, availability = "available") {
  return {
    id,
    fileKey: `key-${id}`,
    channelId: "9",
    channelCode: "34020000001320000001",
    channelName: "东门",
    deviceId: "34020000001110000001",
    deviceName: "一号 NVR",
    node: { id: "8", name: "边缘节点 A", state: "online" },
    fileName: `${id}.mp4`,
    startTime,
    endTime: new Date(Date.parse(startTime) + 30 * 60 * 1000).toISOString(),
    timeLen: 1800,
    fileSize: 104857600,
    source: "hook",
    metadataState: "complete",
    availability,
    recordDate: null,
    discoveredAt: null,
    lastSeenAt: null,
    missingAt: null
  };
}

function pageResult(list: unknown[], total = list.length) {
  return { code: 0, message: "", data: { list, total, page: 1, pageSize: 100 } };
}

describe("channel browse view", () => {
  beforeEach(() => {
    api.listRecordingFiles.mockReset();
    api.listRecordingFileDates.mockReset();
    api.listRecordingFileDates.mockResolvedValue({ data: { dates: [] } });
    api.issueRecordingAccess.mockReset();
    api.contentURL.mockClear();
    api.issueRecordingAccess.mockResolvedValue({ data: { capability: "cap-1" } });
    enqueueDownload.mockReset();
    account.permissions = ["gb28181:recording:download"];
  });

  it("asks the user to pick a channel before querying", async () => {
    const wrapper = mount(ChannelBrowseView, { global: { stubs } });
    await flushPromises();

    expect(wrapper.get("[data-testid='channel-browse-hint']").text()).toContain("从左侧设备树选择一路通道");
    expect(api.listRecordingFiles).not.toHaveBeenCalled();
  });

  it("queries by channel primary key and lists segments in chronological order", async () => {
    api.listRecordingFiles.mockResolvedValue(
      pageResult([segment("2", "2026-12-05T10:30:00Z"), segment("1", "2026-12-05T10:00:00Z")])
    );
    const wrapper = mount(ChannelBrowseView, { global: { stubs } });
    await wrapper.get("[data-testid='pick-channel']").trigger("click");
    await flushPromises();

    expect(api.listRecordingFiles).toHaveBeenCalledTimes(1);
    const query = api.listRecordingFiles.mock.calls[0][0];
    expect(query.channelId).toBe("9");
    expect(query.page).toBe(1);
    expect(query.pageSize).toBe(100);
    expect(query.start).toBeTruthy();
    expect(query.end).toBeTruthy();

    // 后端是 start_time DESC，界面上必须反过来（早 → 晚），播完才能顺着接下一段。
    const items = wrapper.findAll("[data-testid^='channel-segment-']");
    expect(items).toHaveLength(2);
    // 段卡显示的是**本地时间**，所以期望值也按本地时区格式化，别写死 UTC 小时数。
    expect(items[0].text()).toContain(dayjs("2026-12-05T10:00:00Z").format("HH:mm:ss"));
    expect(items[1].text()).toContain(dayjs("2026-12-05T10:30:00Z").format("HH:mm:ss"));
  });

  it("issues a one-shot access capability and mounts the video", async () => {
    api.listRecordingFiles.mockResolvedValue(pageResult([segment("1", "2026-12-05T10:00:00Z")]));
    const wrapper = mount(ChannelBrowseView, { global: { stubs } });
    await wrapper.get("[data-testid='pick-channel']").trigger("click");
    await flushPromises();

    await wrapper.get("[data-testid='channel-segment-0']").trigger("click");
    await flushPromises();

    expect(api.issueRecordingAccess).toHaveBeenCalledWith("1", "play");
    expect(api.contentURL).toHaveBeenCalledWith("1", "cap-1");
    expect(wrapper.get("[data-testid='channel-browse-video']").attributes("src")).toBe("/content/1?cap=cap-1");
  });

  it("disables segments the node cannot serve", async () => {
    api.listRecordingFiles.mockResolvedValue(
      pageResult([segment("1", "2026-12-05T10:00:00Z", "node_offline"), segment("2", "2026-12-05T10:30:00Z")])
    );
    const wrapper = mount(ChannelBrowseView, { global: { stubs } });
    await wrapper.get("[data-testid='pick-channel']").trigger("click");
    await flushPromises();

    const items = wrapper.findAll("[data-testid^='channel-segment-']");
    // 反转后顺序是 [可播(10:30), 节点离线(10:00)]
    expect(items[0].attributes("disabled")).toBeUndefined();
    expect(items[1].attributes("disabled")).toBeDefined();
    expect(items[1].text()).toContain("节点离线");
  });

  it("chains the next playable segment when one ends", async () => {
    api.listRecordingFiles.mockResolvedValue(
      pageResult([segment("2", "2026-12-05T10:30:00Z"), segment("1", "2026-12-05T10:00:00Z")])
    );
    const wrapper = mount(ChannelBrowseView, { global: { stubs } });
    await wrapper.get("[data-testid='pick-channel']").trigger("click");
    await flushPromises();

    await wrapper.get("[data-testid='channel-segment-0']").trigger("click");
    await flushPromises();
    await wrapper.get("[data-testid='channel-browse-video']").trigger("ended");
    await flushPromises();

    expect(api.issueRecordingAccess).toHaveBeenNthCalledWith(2, "2", "play");
  });

  it("左侧设备树与播放区直接相连，共用一张闭合边框卡片", () => {
    const rootRule = /\.channel-browse\s*\{([^}]*)\}/s.exec(source)?.[1] ?? "";
    expect(rootRule).toMatch(/gap:\s*0/);
    expect(rootRule).toMatch(/border:\s*1px solid var\(--uvp-list-panel-border\)/);
    expect(rootRule).toMatch(/border-radius:\s*12px/);

    const treeRule = /\.channel-browse__tree\s*\{([^}]*)\}/s.exec(source)?.[1] ?? "";
    expect(treeRule).toMatch(/border-right:\s*1px solid var\(--uvp-list-panel-border\)/);
    expect(treeRule).not.toMatch(/\bborder:\s*1px/);
    expect(treeRule).not.toMatch(/border-radius/);

    const bodyRule = /\.channel-browse__body\s*\{([^}]*)\}/s.exec(source)?.[1] ?? "";
    expect(bodyRule).not.toMatch(/border:\s*1px/);
    expect(bodyRule).not.toMatch(/border-radius/);
  });

  it("不再对外暴露刷新入口（按通道没有顶部刷新按钮）", () => {
    expect(source).not.toMatch(/defineExpose\(\{\s*refresh/);
  });

  it("只按月查询当前展示月份有录像的日期，并在日期格上打点", async () => {
    const monthStart = dayjs().startOf("month");
    const nextMonthStart = monthStart.add(1, "month");
    api.listRecordingFiles.mockResolvedValue(pageResult([segment("1", "2026-12-05T10:00:00Z")]));
    api.listRecordingFileDates.mockResolvedValue({ data: { dates: [monthStart.format("YYYY-MM-DD")] } });
    const wrapper = mount(ChannelBrowseView, { global: { stubs } });

    await wrapper.get("[data-testid='pick-channel']").trigger("click");
    await flushPromises();

    expect(api.listRecordingFileDates).toHaveBeenCalledTimes(1);
    expect(api.listRecordingFileDates).toHaveBeenCalledWith({
      channelId: "9",
      startDate: monthStart.format("YYYY-MM-DD"),
      endDate: nextMonthStart.format("YYYY-MM-DD")
    });
    expect(wrapper.find("[data-testid='cell-marked'] .recording-date-dot").exists()).toBe(true);
    expect(wrapper.find("[data-testid='cell-unmarked'] .recording-date-dot").exists()).toBe(false);

    // 翻到其他月份时才查那个月，不预扫整年
    const picker = wrapper.findComponent(rangeStub);
    picker.vm.$emit("picker-value-change", [
      nextMonthStart.format("YYYY-MM-DDTHH:mm:ssZ"),
      nextMonthStart.format("YYYY-MM-DDTHH:mm:ssZ")
    ]);
    await flushPromises();
    expect(api.listRecordingFileDates).toHaveBeenCalledTimes(2);
    expect(api.listRecordingFileDates.mock.calls[1][0]).toEqual({
      channelId: "9",
      startDate: nextMonthStart.format("YYYY-MM-DD"),
      endDate: nextMonthStart.add(1, "month").format("YYYY-MM-DD")
    });
  });

  it("段内下载按钮交给云端下载协调器，且不会顺带开始播放", async () => {
    api.listRecordingFiles.mockResolvedValue(pageResult([segment("1", "2026-12-05T10:00:00Z")]));
    const wrapper = mount(ChannelBrowseView, { global: { stubs } });
    await wrapper.get("[data-testid='pick-channel']").trigger("click");
    await flushPromises();

    await wrapper.get("[data-testid='channel-download-0']").trigger("click");
    await flushPromises();

    expect(enqueueDownload).toHaveBeenCalledWith({ fileId: "1", fileName: "1.mp4" });
    expect(api.issueRecordingAccess).not.toHaveBeenCalled();
  });

  it("无下载权限或不可访问的段，下载按钮禁用", async () => {
    api.listRecordingFiles.mockResolvedValue(
      pageResult([segment("1", "2026-12-05T10:00:00Z", "node_offline"), segment("2", "2026-12-05T10:30:00Z")])
    );
    account.permissions = [];
    const wrapper = mount(ChannelBrowseView, { global: { stubs } });
    await wrapper.get("[data-testid='pick-channel']").trigger("click");
    await flushPromises();

    // 反转后顺序是 [可播(10:30), 节点离线(10:00)]：无权限时两者都禁用
    expect(wrapper.get("[data-testid='channel-download-0']").attributes("disabled")).toBeDefined();
    expect(wrapper.get("[data-testid='channel-download-1']").attributes("disabled")).toBeDefined();
    await wrapper.get("[data-testid='channel-download-0']").trigger("click");
    expect(enqueueDownload).not.toHaveBeenCalled();

    account.permissions = ["gb28181:recording:download"];
    const allowed = mount(ChannelBrowseView, { global: { stubs } });
    await allowed.get("[data-testid='pick-channel']").trigger("click");
    await flushPromises();
    expect(allowed.get("[data-testid='channel-download-0']").attributes("disabled")).toBeUndefined();
    expect(allowed.get("[data-testid='channel-download-1']").attributes("disabled")).toBeDefined();
  });

  it("surfaces query failures instead of an empty list", async () => {
    api.listRecordingFiles.mockRejectedValue({ response: { status: 503 } });
    const wrapper = mount(ChannelBrowseView, { global: { stubs } });
    await wrapper.get("[data-testid='pick-channel']").trigger("click");
    await flushPromises();

    expect(wrapper.get("[data-testid='channel-browse-error']").text()).toContain("录像节点暂不可用");
  });
});
