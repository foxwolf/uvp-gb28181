import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";
import DeviceTimeSyncPanel from "./DeviceTimeSyncPanel.vue";

/**
 * 「设备校时」页签的展示契约。
 *
 * 这里只测「界面上把什么摆给运维看」：偏差 / 下发时间 / 失败原因 / 非法地址禁用按钮。
 * 取时本身（SNTP 报文、偏差管理）由后端 timesync 包的单测覆盖，前端不重复测。
 */

const ButtonStub = {
  props: ["disabled", "loading"],
  emits: ["click"],
  template: `<button :disabled="disabled || loading" @click="$emit('click')"><slot name="icon" /><slot /></button>`
};

const SwitchStub = {
  props: ["modelValue", "disabled", "loading"],
  emits: ["update:modelValue"],
  template: `<button class="switch-stub" :disabled="disabled || loading" @click="$emit('update:modelValue', !modelValue)">{{ modelValue }}</button>`
};

const InputStub = {
  props: ["modelValue", "disabled"],
  emits: ["update:modelValue"],
  template: `<input type="text" :disabled="disabled" :value="modelValue" @input="$emit('update:modelValue', $event.target.value)" />`
};

function mountPanel(props: Record<string, unknown> = {}) {
  return mount(DeviceTimeSyncPanel, {
    props: { enabled: false, ntpServer: "", ...props },
    global: {
      stubs: {
        "a-card": { template: `<div><slot /></div>` },
        "a-form": { template: `<form><slot /></form>` },
        "a-row": { template: `<div><slot /></div>` },
        "a-col": { props: ["span"], template: `<div><slot /></div>` },
        "a-form-item": {
          props: ["field", "label", "tooltip", "validateStatus", "help"],
          template: `<label :data-field="field" :data-tooltip="tooltip" :data-validate-status="validateStatus">{{ label }}<slot />{{ help }}</label>`
        },
        "a-button": ButtonStub,
        "a-switch": SwitchStub,
        "a-input": InputStub
      }
    }
  });
}

/** 取状态卡里某一项的展示值。 */
function statusValue(wrapper: ReturnType<typeof mountPanel>, label: string): string {
  const item = wrapper.findAll(".time-sync-status__item").find(node => node.find(".time-sync-status__label").text() === label);
  return item ? item.find(".time-sync-status__value").text() : "";
}

describe("DeviceTimeSyncPanel", () => {
  it("从未校时过时把偏差和延迟显示成占位符，而不是 0", () => {
    const wrapper = mountPanel({ status: { server: "", synced: false, syncing: false, lastOk: false, offsetMs: 0, rttMs: 0 } });

    expect(wrapper.find(".time-sync-status__badge").text()).toBe("尚未校时");
    expect(wrapper.find(".time-sync-status__badge").attributes("data-tone")).toBe("muted");
    expect(statusValue(wrapper, "最近校时")).toBe("尚无记录");
    // 0 ms 会被误读成「非常准」，未同步时必须显示 —
    expect(statusValue(wrapper, "与服务器偏差")).toBe("—");
    expect(statusValue(wrapper, "网络往返延迟")).toBe("—");
  });

  it("同步成功时展示偏差、往返延迟与实际取时服务器", () => {
    const wrapper = mountPanel({
      status: {
        server: "ntp.ntsc.ac.cn:123",
        synced: true,
        syncing: false,
        lastOk: true,
        lastSyncAt: "2026-12-13T03:20:00Z",
        offsetMs: -1250,
        rttMs: 38,
        platformTime: "2026-12-13T03:20:00Z",
        effectiveTime: "2026-12-13T03:19:58Z"
      }
    });

    expect(wrapper.find(".time-sync-status__badge").text()).toBe("同步成功");
    expect(wrapper.find(".time-sync-status__badge").attributes("data-tone")).toBe("success");
    expect(statusValue(wrapper, "实际取时服务器")).toBe("ntp.ntsc.ac.cn:123");
    expect(statusValue(wrapper, "与服务器偏差")).toBe("-1.3 s");
    expect(statusValue(wrapper, "网络往返延迟")).toBe("38 ms");
    expect(statusValue(wrapper, "最近校时")).not.toBe("尚无记录");
  });

  it("同步失败时保留已校准的偏差，提示条讲人话、原始报错折进详情", () => {
    const wrapper = mountPanel({
      status: {
        server: "192.168.1.10",
        synced: true,
        syncing: false,
        lastOk: false,
        lastSyncAt: "2026-12-13T03:20:00Z",
        offsetMs: 800,
        rttMs: 12,
        lastError: "等待校时服务器 192.168.1.10:123 应答超时: read udp 10.0.0.2:5353->192.168.1.10:123: i/o timeout"
      }
    });

    expect(wrapper.find(".time-sync-status__badge").text()).toBe("同步失败");
    expect(wrapper.find(".time-sync-status__badge").attributes("data-tone")).toBe("danger");
    expect(statusValue(wrapper, "与服务器偏差")).toBe("+800 ms");

    const alert = wrapper.find(".time-sync-alert");
    // 标题是一句人话，不是一整段 Go 错误。
    expect(alert.find(".time-sync-alert__title").text()).toBe("连接超时，没等到服务器应答");
    expect(alert.find(".time-sync-alert__meta").text()).toContain("仍在用上次校准的偏差");
    // 原始错误仍然保留（现场靠它判断是 DNS 还是 UDP 被拦），只是放在折叠区里。
    expect(alert.find(".time-sync-alert__raw").text()).toContain("192.168.1.10:123");
  });

  it("从没成功过时提示条用红色，并说明设备拿到的还是平台本机时间", () => {
    const wrapper = mountPanel({
      status: {
        server: "",
        synced: false,
        syncing: false,
        lastOk: false,
        lastSyncAt: "2026-12-13T03:20:00Z",
        offsetMs: 0,
        rttMs: 0,
        lastError: "校时服务器 ntfs.example.com 拒绝服务（stratum=0）"
      }
    });

    const alert = wrapper.find(".time-sync-alert");
    expect(alert.attributes("data-tone")).toBe("danger");
    expect(alert.find(".time-sync-alert__title").text()).toBe("服务器拒绝提供时间（被限流或策略拒绝）");
    expect(alert.find(".time-sync-alert__meta").text()).toContain("平台本机时间");
  });

  it("正在重试时提示条说明这是上一轮的结果，避免和「校时中…」打架", () => {
    const wrapper = mountPanel({
      status: {
        server: "",
        synced: false,
        syncing: true,
        lastOk: false,
        lastSyncAt: "2026-12-13T04:38:34Z",
        offsetMs: 0,
        rttMs: 0,
        lastError: "等待校时服务器 ntp.ntsc.ac.cn:123 应答超时: i/o timeout（已重试 3 次）"
      }
    });

    expect(wrapper.find(".time-sync-status__badge").text()).toBe("校时中…");
    expect(wrapper.find(".time-sync-alert__meta").text()).toContain("上一轮尝试");
  });

  it("校时中时按钮转圈，状态显示校时中", () => {
    const wrapper = mountPanel({ saving: true });

    expect(wrapper.find(".time-sync-status__badge").text()).toBe("校时中…");
    expect(wrapper.find("button").attributes("disabled")).toBeDefined();
  });

  it("服务器地址非法时给出错误并禁用「立即校时」", () => {
    const wrapper = mountPanel({ ntpServer: "ntp.example.com:99999" });

    const field = wrapper.find("[data-field='deviceTimeSyncServer']");
    expect(field.attributes("data-validate-status")).toBe("error");
    expect(field.text()).toContain("端口必须是 1-65535");

    const syncButton = wrapper.findAll("button").find(node => node.text().includes("立即校时"));
    expect(syncButton?.attributes("disabled")).toBeDefined();
  });

  it("开关、输入框与「立即校时」把动作交给父组件", async () => {
    const wrapper = mountPanel({ enabled: true, ntpServer: "" });

    await wrapper.find(".switch-stub").trigger("click");
    expect(wrapper.emitted("update:enabled")?.[0]).toEqual([false]);

    await wrapper.find("input").setValue("ntp.aliyun.com");
    expect(wrapper.emitted("update:ntpServer")?.[0]).toEqual(["ntp.aliyun.com"]);

    const syncButton = wrapper.findAll("button").find(node => node.text().includes("立即校时"));
    await syncButton!.trigger("click");
    expect(wrapper.emitted("syncNow")).toBeTruthy();
  });
});
