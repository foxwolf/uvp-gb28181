import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";
import CascadeQuickAccess from "./CascadeQuickAccess.vue";

const resolve = vi.hoisted(() => vi.fn());
vi.mock("@/api/gb28181", () => ({ resolveCascadeQuickAccess: resolve }));
const link = "http://192.168.1.10:8280/gb28181/qr#t=abcdefghijklmnopqrstuv";
const payload = {
  serverId: "34020000002000000001",
  domain: "3402000000",
  ip: "192.168.1.10",
  port: 5060,
  transport: "udp",
  password: "Secret123!"
};
const render = () =>
  mount(CascadeQuickAccess, {
    props: { disabled: false },
    global: {
      stubs: {
        "a-button": { props: ["loading", "disabled"], template: '<button :disabled="disabled || loading"><slot /></button>' },
        "a-form-item": { props: ["help"], template: "<div><slot /><span>{{ help }}</span></div>" },
        "a-alert": { template: "<div><slot /></div>" }
      }
    }
  });

describe("级联快速接入识别", () => {
  beforeEach(() => resolve.mockReset());

  it.each([
    "",
    "http://192.168.1.10",
    "abcdefghijklmnopqrstuv",
    "http://upstream/gb28181/qr?t=abcdefghijklmnopqrstuv",
    "javascript:alert(1)",
    "http://user:pass@upstream/gb28181/qr#t=abcdefghijklmnopqrstuv"
  ])("非法链接 %s 不发出兑换请求", async value => {
    const wrapper = render();
    await wrapper.get("input").setValue(value);
    await wrapper.get("button").trigger("click");
    expect(resolve).not.toHaveBeenCalled();
    expect(wrapper.text()).toContain("完整接入链接");
    wrapper.unmount();
  });

  it("只识别一次并向父表单返回六项参数，重复点击不会消费接入码", async () => {
    let finish!: (value: unknown) => void;
    resolve.mockReturnValue(
      new Promise(done => {
        finish = done;
      })
    );
    const wrapper = render();
    await wrapper.get("input").setValue(link);
    await wrapper.get("button").trigger("click");
    await wrapper.get("button").trigger("click");
    expect(resolve).toHaveBeenCalledTimes(1);
    finish({ code: 0, data: payload });
    await flushPromises();
    expect(wrapper.emitted("resolved")).toEqual([[payload]]);
    await wrapper.get("button").trigger("click");
    expect(resolve).toHaveBeenCalledTimes(1);
    expect(wrapper.text()).toContain("已识别");
    expect(wrapper.text()).not.toContain(payload.password);
    wrapper.unmount();
  });

  it("修改链接使已识别结果失效", async () => {
    resolve.mockResolvedValue({ code: 0, data: payload });
    const wrapper = render();
    await wrapper.get("input").setValue(link);
    await wrapper.get("button").trigger("click");
    await flushPromises();
    await wrapper.get("input").setValue(link.replace("192.168.1.10", "192.168.1.11"));
    expect(wrapper.emitted("invalidated")).toBeTruthy();
    expect(wrapper.text()).not.toContain("已识别");
    wrapper.unmount();
  });

  it("切换链接后不应用旧请求晚到的响应", async () => {
    let finish!: (value: unknown) => void;
    resolve.mockReturnValue(
      new Promise(done => {
        finish = done;
      })
    );
    const wrapper = render();
    await wrapper.get("input").setValue(link);
    await wrapper.get("button").trigger("click");
    await wrapper.get("input").setValue(link.replace("192.168.1.10", "192.168.1.11"));
    finish({ code: 0, data: payload });
    await flushPromises();
    expect(wrapper.emitted("resolved")).toBeUndefined();
    wrapper.unmount();
  });

  it("关闭后不回填晚到响应", async () => {
    let finish!: (value: unknown) => void;
    resolve.mockReturnValue(
      new Promise(done => {
        finish = done;
      })
    );
    const wrapper = render();
    await wrapper.get("input").setValue(link);
    await wrapper.get("button").trigger("click");
    wrapper.unmount();
    finish({ code: 0, data: payload });
    await flushPromises();
    expect(wrapper.emitted("resolved")).toBeUndefined();
  });

  it("显示本级后端的脱敏错误，允许换链接重试", async () => {
    resolve.mockRejectedValue({ response: { data: { message: "接入码已失效，请重新复制链接" } } });
    const wrapper = render();
    await wrapper.get("input").setValue(link);
    await wrapper.get("button").trigger("click");
    await flushPromises();
    expect(wrapper.text()).toContain("接入码已失效");
    expect(wrapper.emitted("resolved")).toBeUndefined();
    resolve.mockResolvedValue({ code: 0, data: payload });
    await wrapper.get("input").setValue(link.replace("abcdefghijklmnopqrstuv", "ABCDEFGHIJKLMNOPQRSTUV"));
    await wrapper.get("button").trigger("click");
    await flushPromises();
    expect(wrapper.emitted("resolved")).toEqual([[payload]]);
    wrapper.unmount();
  });
});
