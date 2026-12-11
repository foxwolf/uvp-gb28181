import { flushPromises, mount } from "@vue/test-utils";
import { Message } from "@arco-design/web-vue";
import { afterEach, describe, expect, it, vi } from "vitest";
import OpenAPISecretDialog from "./OpenAPISecretDialog.vue";

const stubs = {
  "a-modal": { props: ["visible"], template: "<div v-if='visible'><slot /></div>" },
  "a-alert": { template: "<div><slot /></div>" },
  "a-button": { template: "<button v-bind='$attrs'><slot /></button>" }
};

function mountDialog(accessKey = "uvp_0123456789abcdef0123456789abcdef", secretKey = "sk-one-time-secret") {
  return mount(OpenAPISecretDialog, {
    props: { visible: true, accessKey, secretKey, operation: "create" },
    global: { stubs }
  });
}

describe("OpenAPISecretDialog 一次性密钥复制", () => {
  const originalClipboard = Object.getOwnPropertyDescriptor(navigator, "clipboard");
  const originalExecCommand = Object.getOwnPropertyDescriptor(document, "execCommand");

  afterEach(() => {
    if (originalClipboard) Object.defineProperty(navigator, "clipboard", originalClipboard);
    else Reflect.deleteProperty(navigator, "clipboard");
    if (originalExecCommand) Object.defineProperty(document, "execCommand", originalExecCommand);
    else Reflect.deleteProperty(document, "execCommand");
    document.body.replaceChildren();
    vi.restoreAllMocks();
  });

  // ⛔ 回归锚点：局域网 http（isSecureContext=false）下 navigator.clipboard 是 undefined，
  //    旧实现直接 return ⇒ 复制按钮「点了没反应」。必须走 execCommand 兜底。
  it("非安全上下文（无 navigator.clipboard）下 AK 复制按钮仍能复制", async () => {
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: undefined });
    const execCommand = vi.fn().mockReturnValue(true);
    Object.defineProperty(document, "execCommand", { configurable: true, value: execCommand });
    const success = vi.spyOn(Message, "success");
    const error = vi.spyOn(Message, "error");

    const wrapper = mountDialog();
    await wrapper.find('button[aria-label="复制 AK"]').trigger("click");
    await flushPromises();

    expect(execCommand).toHaveBeenCalledWith("copy");
    expect(success).toHaveBeenCalledWith("AK已复制");
    expect(error).not.toHaveBeenCalled();
    expect(document.body.querySelector("textarea")).toBeNull();
  });

  it("非安全上下文下 SK 复制按钮仍能复制", async () => {
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: undefined });
    const execCommand = vi.fn().mockReturnValue(true);
    Object.defineProperty(document, "execCommand", { configurable: true, value: execCommand });
    const success = vi.spyOn(Message, "success");

    const wrapper = mountDialog();
    await wrapper.find('button[aria-label="复制 SK"]').trigger("click");
    await flushPromises();

    expect(execCommand).toHaveBeenCalledWith("copy");
    expect(success).toHaveBeenCalledWith("SK已复制");
  });

  it("安全上下文下优先使用 Clipboard API", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    const execCommand = vi.fn().mockReturnValue(true);
    Object.defineProperty(document, "execCommand", { configurable: true, value: execCommand });
    const success = vi.spyOn(Message, "success");

    const wrapper = mountDialog();
    await wrapper.find('button[aria-label="复制 SK"]').trigger("click");
    await flushPromises();

    expect(writeText).toHaveBeenCalledWith("sk-one-time-secret");
    expect(execCommand).not.toHaveBeenCalled();
    expect(success).toHaveBeenCalledWith("SK已复制");
  });

  it("两条复制通道都失败时提示手动复制", async () => {
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: undefined });
    Object.defineProperty(document, "execCommand", { configurable: true, value: vi.fn().mockReturnValue(false) });
    const error = vi.spyOn(Message, "error");
    const success = vi.spyOn(Message, "success");

    const wrapper = mountDialog();
    await wrapper.find('button[aria-label="复制 AK"]').trigger("click");
    await flushPromises();

    expect(error).toHaveBeenCalledWith("复制失败，请手动复制");
    expect(success).not.toHaveBeenCalled();
  });
});
