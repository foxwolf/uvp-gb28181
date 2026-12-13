import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { ref } from "vue";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const api = vi.hoisted(() => ({
  listCascadePlatforms: vi.fn(),
  fetchSipSetupStatus: vi.fn(),
  fetchSipNetworkInterfaces: vi.fn(),
  resolveCascadeQuickAccess: vi.fn(),
  createCascadePlatform: vi.fn(),
  updateCascadePlatform: vi.fn(),
  getCascadeShares: vi.fn(),
  deleteCascadePlatform: vi.fn(),
  pushCascadeCatalog: vi.fn(),
  setCascadePlatformEnabled: vi.fn()
}));
const permission = vi.hoisted(() => vi.fn());
const push = vi.hoisted(() => vi.fn());
vi.mock("@/api/gb28181", () => api);
vi.mock("@/hooks/usePermission", () => ({ hasPermission: permission }));
vi.mock("@/hooks/useDevicesSize", () => ({ useDevicesSize: () => ({ isMobile: ref(false) }) }));
vi.mock("@/hooks/useDictOptions", () => ({ useDictLabelMap: () => ref({}) }));
vi.mock("vue-router", () => ({ useRouter: () => ({ push }) }));
vi.mock("@arco-design/web-vue", () => ({ Message: { success: vi.fn(), warning: vi.fn(), error: vi.fn() } }));
import Cascade from "./index.vue";
import { Message } from "@arco-design/web-vue";

const payload = {
  serverId: "34020000002000000001",
  domain: "3402000000",
  ip: "192.168.1.10",
  port: 5080,
  transport: "tcp",
  password: "Secret123!"
};
const local = {
  serverId: "44010000002000000001",
  domain: "4401000000",
  listenIp: "0.0.0.0",
  advertiseIp: "192.168.1.20",
  port: 5090
};
const link = "http://192.168.1.10:8280/gb28181/qr#t=abcdefghijklmnopqrstuv";
const wrappers: VueWrapper[] = [];
function render() {
  const wrapper = mount(Cascade, {
    global: {
      stubs: {
        "a-modal": {
          props: ["visible"],
          template: '<div v-if="visible" data-dialog><slot name="title" /><slot /><slot name="footer" /></div>'
        },
        "a-button": { props: ["disabled", "loading"], template: '<button :disabled="disabled || loading"><slot /></button>' },
        "a-form": { template: "<form @submit.prevent><slot /></form>" },
        "a-form-item": { props: ["help"], template: "<div><slot /><span>{{ help }}</span></div>" },
        "a-table": { template: "<div />" },
        "a-alert": { template: "<div><slot /></div>" },
        "a-steps": { template: "<div><slot /></div>" },
        "a-step": true,
        "a-radio-group": true,
        "a-switch": true,
        "a-link": { template: "<a><slot /></a>" },
        "s-layout-search": { template: '<div><slot name="fields" /><slot name="actions" /></div>' },
        SNumberField: { props: ["modelValue"], template: "<span />" }
      }
    }
  });
  wrappers.push(wrapper);
  return wrapper;
}
async function identify(wrapper: VueWrapper) {
  await wrapper.get('[data-action="quick-access"]').trigger("click");
  await flushPromises();
  await wrapper.get('[data-test="quick-access-link"]').setValue(link);
  await wrapper
    .findAll("button")
    .find(button => button.text() === "识别")!
    .trigger("click");
  await flushPromises();
}

describe("级联快速接入与原表单集成", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    push.mockResolvedValue(undefined);
    permission.mockReturnValue(true);
    api.listCascadePlatforms.mockResolvedValue({ list: [] });
    api.fetchSipSetupStatus.mockResolvedValue({ code: 0, data: { config: local } });
    api.fetchSipNetworkInterfaces.mockResolvedValue({ code: 0, data: { items: [] } });
    api.resolveCascadeQuickAccess.mockResolvedValue({ code: 0, data: payload });
    api.createCascadePlatform.mockResolvedValue({ id: 1 });
  });
  afterEach(() => wrappers.splice(0).forEach(wrapper => wrapper.unmount()));

  it("识别不创建记录，确认时提交正确上下级身份并默认开启全部发布和权限开关", async () => {
    const wrapper = render();
    await identify(wrapper);
    expect(api.createCascadePlatform).not.toHaveBeenCalled();
    expect(wrapper.text()).toContain(payload.serverId);
    expect(wrapper.text()).toContain(local.serverId);
    expect(wrapper.get('[data-action="confirm-cascade"]').text()).toContain("保存并配置共享");
    await wrapper.get('[data-test="quick-access-name"]').setValue("测试上级");
    await wrapper.get('[data-action="confirm-cascade"]').trigger("click");
    await flushPromises();
    expect(api.createCascadePlatform).toHaveBeenCalledTimes(1);
    expect(api.createCascadePlatform).toHaveBeenCalledWith(
      expect.objectContaining({
        name: "测试上级",
        upstreamServerId: payload.serverId,
        upstreamDomain: payload.domain,
        host: payload.ip,
        port: payload.port,
        transport: "TCP",
        catalogBatchSize: 16,
        password: payload.password,
        localDeviceId: local.serverId,
        localDomain: local.domain,
        localSipIp: local.advertiseIp,
        localSipPort: local.port,
        mediaAdvertiseIp: "",
        authUsername: local.serverId,
        enabled: true,
        publishPlatform: true,
        publishCivil: true,
        publishGroup: false,
        ptzEnabled: true,
        recordingEnabled: true,
        deviceControlEnabled: true,
        configEnabled: true,
        maintenanceEnabled: true,
        upgradeEnabled: true,
        autoPushCatalog: true,
        rtcpKeepalive: true
      })
    );
    expect(api.resolveCascadeQuickAccess).toHaveBeenCalledTimes(1);
    expect(push).toHaveBeenCalledWith("/gb28181/cascade/1/resources");
  });

  it("手动新增未启用的平台也可直接配置共享，使用已持久化的平台 ID 并保留同步警告", async () => {
    api.createCascadePlatform.mockResolvedValueOnce({ platform: { id: 42 }, runtimeSynced: false, warning: "等待同步" });
    const wrapper = render();
    const vm = wrapper.vm as any;
    await vm.openCreate();
    Object.assign(vm.form, {
      name: "测试上级",
      upstreamServerId: payload.serverId,
      upstreamDomain: payload.domain,
      host: payload.ip,
      enabled: false
    });
    for (let step = 1; step <= 4; step++) vm.nextEditorStep();
    await flushPromises();
    await wrapper.get('[data-action="confirm-cascade"]').trigger("click");
    await flushPromises();
    expect(Message.warning).toHaveBeenCalledWith("等待同步");
    expect(push).toHaveBeenCalledWith("/gb28181/cascade/42/resources");
  });

  it("仅保存创建平台并刷新列表，不进入共享页", async () => {
    const wrapper = render();
    await identify(wrapper);
    await wrapper.get('[data-test="quick-access-name"]').setValue("测试上级");
    api.listCascadePlatforms.mockClear();
    await wrapper.get('[data-action="save-only"]').trigger("click");
    await flushPromises();
    expect(api.createCascadePlatform).toHaveBeenCalledTimes(1);
    expect(api.listCascadePlatforms).toHaveBeenCalledOnce();
    expect(wrapper.find("[data-dialog]").exists()).toBe(false);
    expect(push).not.toHaveBeenCalled();
  });

  it("缺少共享权限时只允许确认保存", async () => {
    permission.mockImplementation((key: string) => key !== "gb28181:cascade:share");
    const wrapper = render();
    await identify(wrapper);
    await wrapper.get('[data-test="quick-access-name"]').setValue("测试上级");
    expect(wrapper.find('[data-action="save-only"]').exists()).toBe(false);
    const confirm = wrapper.get('[data-action="confirm-cascade"]');
    expect(confirm.text()).toBe("确认保存");
    await confirm.trigger("click");
    await flushPromises();
    expect(api.createCascadePlatform).toHaveBeenCalledOnce();
    expect(push).not.toHaveBeenCalled();
  });

  it("平台已创建但共享页打开失败时提示从列表进入，不要求重复保存", async () => {
    push.mockRejectedValueOnce(new Error("页面加载失败"));
    const wrapper = render();
    await identify(wrapper);
    await wrapper.get('[data-test="quick-access-name"]').setValue("测试上级");
    await wrapper.get('[data-action="confirm-cascade"]').trigger("click");
    await flushPromises();
    expect(Message.warning).toHaveBeenCalledWith(expect.stringContaining("共享与目录"));
    expect(Message.error).not.toHaveBeenCalled();
    expect(wrapper.find("[data-dialog]").exists()).toBe(false);
  });

  it("编辑保留已关闭的开关，未返回的旧版权限也不会自动打开", async () => {
    const wrapper = render();
    const vm = wrapper.vm as any;
    const disabled = {
      enabled: false,
      publishPlatform: false,
      publishCivil: false,
      ptzEnabled: false,
      recordingEnabled: false,
      deviceControlEnabled: false,
      configEnabled: false,
      maintenanceEnabled: false,
      upgradeEnabled: false,
      autoPushCatalog: false,
      rtcpKeepalive: false
    };
    await vm.openEdit({ ...vm.form, ...disabled, maintenanceEnabled: undefined, upgradeEnabled: undefined });
    expect(vm.buildInput()).toMatchObject(disabled);
    await vm.openCreate();
    expect(vm.form.enabled).toBe(true);
    expect(vm.form.maintenanceEnabled).toBe(true);
  });

  it("新增时按协议推荐批次，手动改过后保留选择，再次新增时恢复自动", async () => {
    const wrapper = render();
    const vm = wrapper.vm as any;
    await vm.openCreate();
    await flushPromises();
    const batch = wrapper.get(".publish-grid select");
    expect(vm.form.catalogBatchSize).toBe(1);
    expect(batch.get('option[value="1"]').text()).toBe("1 条（推荐）");
    vm.form.transport = "TCP";
    await flushPromises();
    expect(vm.form.catalogBatchSize).toBe(16);
    expect(batch.get('option[value="16"]').text()).toBe("16 条（推荐）");
    expect(batch.get('option[value="1"]').text()).toBe("1 条");
    vm.form.transport = "UDP";
    await flushPromises();
    expect(vm.form.catalogBatchSize).toBe(1);
    await batch.setValue("8");
    vm.form.transport = "TCP";
    await flushPromises();
    expect(vm.buildInput().catalogBatchSize).toBe(8);
    await vm.openCreate();
    vm.form.transport = "TCP";
    await flushPromises();
    expect(vm.form.catalogBatchSize).toBe(16);
  });

  it.each([1, 8, 100])("编辑保留已有批次 %i，切换协议也不重置", async catalogBatchSize => {
    const wrapper = render();
    const vm = wrapper.vm as any;
    await vm.openEdit({ ...vm.form, transport: "TCP", catalogBatchSize });
    await flushPromises();
    expect(vm.form.catalogBatchSize).toBe(catalogBatchSize);
    vm.form.transport = "UDP";
    await flushPromises();
    expect(vm.buildInput().catalogBatchSize).toBe(catalogBatchSize);
  });

  it("确认页逐项反映发布与权限变更，区分注册状态且不展示密码", async () => {
    const wrapper = render();
    await identify(wrapper);
    const vm = wrapper.vm as any;
    const review = wrapper.get(".cascade-confirm");
    expect(review.text()).not.toContain(payload.password);
    expect(review.text()).toContain("保存后启用级联");
    expect(review.text()).toContain("按照通道共享");
    const states = () => Object.fromEntries(review.findAll("dl > div").map(row => [row.get("dt").text(), row.get("dd").text()]));
    expect(states()).toMatchObject({
      "RTCP 保活": "开启",
      发布平台目录: "发布",
      发布行政区划: "发布",
      自动推送目录: "开启",
      云台控制: "允许",
      录像查询与回放: "允许",
      录像与报警控制: "允许",
      设备配置: "允许",
      设备维护: "允许",
      设备升级: "允许"
    });
    Object.assign(vm.form, {
      enabled: false,
      publishGroup: true,
      publishCivil: false,
      rtcpKeepalive: false,
      maintenanceEnabled: false
    });
    await flushPromises();
    expect(review.text()).toContain("不向上级注册");
    expect(review.text()).toContain("按照目录共享");
    expect(states()).toMatchObject({ "RTCP 保活": "关闭", 发布行政区划: "不发布", 设备维护: "禁止", 设备升级: "允许" });
    await review.findAll("a")[3].trigger("click");
    expect(vm.editorStep).toBe(4);
  });

  it("快速接入识别为 UDP 时默认每批 1 条", async () => {
    api.resolveCascadeQuickAccess.mockResolvedValueOnce({ code: 0, data: { ...payload, transport: "udp" } });
    const wrapper = render();
    await identify(wrapper);
    expect(wrapper.get(".cascade-confirm").text()).toContain("每批最大目录条数1 条 / 批");
  });

  it("无法取得本地 SIP 端口时不使用默认端口创建，重试可恢复", async () => {
    api.fetchSipSetupStatus.mockResolvedValue({ code: 0, data: {} });
    const wrapper = render();
    await wrapper.get('[data-action="quick-access"]').trigger("click");
    await flushPromises();
    expect(wrapper.find("[data-dialog]").exists()).toBe(false);
    api.fetchSipSetupStatus.mockResolvedValue({ code: 0, data: { config: local } });
    await identify(wrapper);
    expect(wrapper.text()).toContain(String(local.port));
  });

  it("读取 SIP 配置失败时编辑沿用原端口且明确提示，空媒体地址保持自动", async () => {
    api.fetchSipSetupStatus.mockRejectedValueOnce(new Error("读取失败"));
    const wrapper = render();
    const vm = wrapper.vm as any;
    await vm.openEdit({ ...vm.form, localSipPort: 5077, mediaAdvertiseIp: "" });
    await flushPromises();
    expect(wrapper.text()).toContain("未能核实平台监听端口，保留原端口 5077");
    expect(vm.buildInput().localSipPort).toBe(5077);
    expect(vm.mediaMode).toBe("auto");
    expect(wrapper.get("details").element.open).toBe(false);
  });

  it("编辑保留已有媒体地址，同步平台端口，切回自动后明确清空覆盖值", async () => {
    const wrapper = render();
    const vm = wrapper.vm as any;
    await vm.openEdit({
      ...vm.form,
      id: 7,
      name: "测试上级",
      host: payload.ip,
      upstreamServerId: payload.serverId,
      upstreamDomain: payload.domain,
      localDeviceId: local.serverId,
      localDomain: local.domain,
      localSipIp: local.advertiseIp,
      localSipPort: 5060,
      mediaAdvertiseIp: "192.0.2.55",
      configRevision: 3
    });
    await flushPromises();
    expect(vm.form.localSipPort).toBe(local.port);
    expect(wrapper.get("details").element.open).toBe(true);
    expect(vm.buildInput().mediaAdvertiseIp).toBe("192.0.2.55");
    vm.mediaMode = "auto";
    vm.editorStep = 5;
    await flushPromises();
    expect(wrapper.find('[data-action="save-only"]').exists()).toBe(false);
    const confirm = wrapper.get('[data-action="confirm-cascade"]');
    expect(confirm.text()).toBe("确认保存");
    await confirm.trigger("click");
    await flushPromises();
    expect(push).not.toHaveBeenCalled();
    expect(api.updateCascadePlatform).toHaveBeenCalledWith(
      7,
      expect.objectContaining({ localSipPort: local.port, mediaAdvertiseIp: "" }),
      3
    );
  });

  it("保存失败保留草稿，可重试且不会再次识别", async () => {
    api.createCascadePlatform.mockRejectedValueOnce(new Error("保存失败"));
    const wrapper = render();
    await identify(wrapper);
    await wrapper.get('[data-test="quick-access-name"]').setValue("测试上级");
    await wrapper.get('[data-action="confirm-cascade"]').trigger("click");
    await flushPromises();
    expect(wrapper.find("[data-dialog]").exists()).toBe(true);
    expect(push).not.toHaveBeenCalled();
    expect(wrapper.get<HTMLInputElement>('[data-test="quick-access-name"]').element.value).toBe("测试上级");
    await wrapper.get('[data-action="confirm-cascade"]').trigger("click");
    await flushPromises();
    expect(api.createCascadePlatform).toHaveBeenCalledTimes(2);
    expect(api.resolveCascadeQuickAccess).toHaveBeenCalledTimes(1);
  });

  it("确认保存的在途重复点击只创建一条记录", async () => {
    let finish!: (value: unknown) => void;
    api.createCascadePlatform.mockReturnValueOnce(
      new Promise(done => {
        finish = done;
      })
    );
    const wrapper = render();
    await identify(wrapper);
    await wrapper.get('[data-test="quick-access-name"]').setValue("测试上级");
    const button = wrapper.get('[data-action="confirm-cascade"]');
    await button.trigger("click");
    expect(wrapper.get<HTMLButtonElement>('[data-action="save-only"]').element.disabled).toBe(true);
    await button.trigger("click");
    expect(api.createCascadePlatform).toHaveBeenCalledTimes(1);
    finish({ id: 1 });
    await flushPromises();
  });

  it("修改接入链接后不能保存旧识别结果", async () => {
    const wrapper = render();
    await identify(wrapper);
    await wrapper.get('[data-test="quick-access-link"]').setValue(link.replace(".10", ".11"));
    expect(wrapper.find('[data-action="confirm-cascade"]').exists()).toBe(false);
    expect(wrapper.text()).not.toContain(payload.serverId);
    expect(api.createCascadePlatform).not.toHaveBeenCalled();
  });

  it("取消后重新进入清除链接和旧结果", async () => {
    const wrapper = render();
    await identify(wrapper);
    await wrapper
      .findAll("button")
      .find(button => button.text() === "取消")!
      .trigger("click");
    await wrapper.get('[data-action="quick-access"]').trigger("click");
    await flushPromises();
    expect(wrapper.get<HTMLInputElement>('[data-test="quick-access-link"]').element.value).toBe("");
    expect(wrapper.find('[data-action="confirm-cascade"]').exists()).toBe(false);
    expect(api.createCascadePlatform).not.toHaveBeenCalled();
  });

  it("缺少管理权限时入口禁用，不允许通过快速接入保存", async () => {
    permission.mockImplementation((key: string) => key !== "gb28181:cascade:manage");
    const wrapper = render();
    await flushPromises();
    expect(wrapper.get<HTMLButtonElement>('[data-action="quick-access"]').element.disabled).toBe(true);
    await wrapper.get('[data-action="quick-access"]').trigger("click");
    expect(wrapper.find("[data-dialog]").exists()).toBe(false);
    expect(api.resolveCascadeQuickAccess).not.toHaveBeenCalled();
  });
});
