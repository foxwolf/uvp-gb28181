<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { Empty as AEmpty, Message, Modal } from "@arco-design/web-vue";
import {
  Activity,
  CalendarDays,
  Camera,
  CircleQuestionMark,
  CircleSlash,
  Clock3,
  HardDrive,
  LockKeyhole,
  RefreshCw,
  Settings2,
  ShieldCheck,
  Siren
} from "@lucide/vue";
import DeviceConfigDrawer from "./DeviceConfigDrawer.vue";
import DeviceControlPanel from "./DeviceControlPanel.vue";
import DeviceStatusFactsPanel from "./DeviceStatusFactsPanel.vue";
import SnapshotConfigPanel from "./SnapshotConfigPanel.vue";
import StorageCardStatusPanel from "./StorageCardStatusPanel.vue";
import type { FactChannelOption } from "./deviceFactChannel";

const props = defineProps<{
  channelId: number;
  channelName: string;
  deviceCode: string;
  online: boolean;
  channelOptions: FactChannelOption[];
  canRead: boolean;
  canApply: boolean;
  canControl: boolean;
  canSnapshot: boolean;
  canViewLibrary?: boolean;
  channelCode?: string;
  canFormat: boolean;
}>();

const CONFIG_GROUPS = ["record-plan", "alarm-record", "basic"];
const sections = [
  {
    label: "录像与抓拍",
    items: [
      { key: "record-plan", label: "录像计划", icon: CalendarDays },
      { key: "snapshot", label: "图像抓拍", icon: Camera, description: "发起一次抓拍任务，按设定张数与间隔接收设备上传的图片。" }
    ]
  },
  {
    label: "报警设置",
    items: [{ key: "alarm-record", label: "报警录像", icon: Siren }]
  },
  {
    label: "设备管理",
    items: [
      { key: "basic", label: "基本参数", icon: Settings2 },
      {
        key: "control",
        label: "设备控制",
        icon: ShieldCheck,
        description: "向设备下发录制、布防/撤防与报警复位命令，结果以设备应答为准。"
      },
      { key: "status", label: "设备状态", icon: Activity, description: "录像状态按当前通道查询，报警状态由所属设备返回。" },
      { key: "storage", label: "存储卡管理", icon: HardDrive, description: "查询存储容量与运行状态，按需维护存储卡。" }
    ]
  }
];
const selectedKey = defineModel<string>("activeKey");
const activeKey = computed(
  () =>
    selectedKey.value ??
    (props.canRead ? "record-plan" : props.canSnapshot ? "snapshot" : props.canControl ? "control" : "status")
);
const activeItem = computed(() => sections.flatMap(section => section.items).find(item => item.key === activeKey.value)!);
const isConfig = computed(() => CONFIG_GROUPS.includes(activeKey.value));
const configKey = ref("record-plan");
const snapshotVisited = ref(false);
const controlVisited = ref(false);
const drawer = ref<InstanceType<typeof DeviceConfigDrawer> | null>(null);
const storageHint = ref<string>("");
// 仅抓拍接口对接入版本有硬性要求，其他配置仍以各自的回读结果为准。
const snapshotRejected = ref(false);
const snapshotUnavailable = computed(
  () => props.canSnapshot && (drawer.value?.registeredVersion === "2016" || snapshotRejected.value)
);
const hints = computed<Record<string, string>>(() => ({
  ...drawer.value?.groupHints,
  storage: storageHint.value,
  snapshot: snapshotUnavailable.value ? "不支持" : ""
}));
/** 各功能页的读/写权限码不同：抓拍看 snapshot，设备控制看 control，其余看读权限（ptz:view）。 */
function isNavDisabled(key: string) {
  if (key === "snapshot") return !props.canSnapshot;
  if (key === "control") return !props.canControl;
  return !props.canRead;
}
const hintIcons: Record<string, typeof Clock3> = { 超时: Clock3, 不支持: CircleSlash, 未装卡: HardDrive, 只读: LockKeyhole };
watch(
  activeKey,
  key => {
    if (CONFIG_GROUPS.includes(key)) configKey.value = key;
    if (key === "snapshot") snapshotVisited.value = true;
    if (key === "control") controlVisited.value = true;
  },
  { immediate: true }
);

const observedTime = computed(() => {
  const value = drawer.value?.observedAt;
  if (!value) return "";
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? value : date.toLocaleTimeString("zh-CN", { hour12: false });
});
const dirtyCount = computed(() => drawer.value?.dirtyCount ?? 0);
const busy = computed(() => drawer.value?.busy ?? false);
let leaveConfirmation: Promise<boolean> | null = null;
function beforeLeave(): Promise<boolean> {
  if (leaveConfirmation) return leaveConfirmation;
  if (busy.value) {
    Message.warning("正在下发配置，请稍后再切换或关闭");
    return Promise.resolve(false);
  }
  if (!dirtyCount.value) return Promise.resolve(true);
  leaveConfirmation = new Promise<boolean>(resolve => {
    Modal.confirm({
      title: "放弃未下发的修改？",
      content: `当前通道有 ${dirtyCount.value} 项修改尚未下发。离开后这些修改将丢失。`,
      okText: "放弃修改并离开",
      cancelText: "继续编辑",
      onOk: () => resolve(true),
      onCancel: () => resolve(false),
      onClose: () => resolve(false)
    });
  }).finally(() => {
    leaveConfirmation = null;
  });
  return leaveConfirmation;
}

defineExpose({ beforeLeave, dirtyCount, busy });
</script>

<template>
  <div class="channel-workspace">
    <nav class="channel-workspace-nav" aria-label="通道配置功能">
      <div
        v-for="section in sections"
        :key="section.label"
        class="channel-workspace-section"
        role="group"
        :aria-label="section.label"
      >
        <span class="channel-workspace-section-label">{{ section.label }}</span>
        <a-button
          v-for="item in section.items"
          :key="item.key"
          type="text"
          html-type="button"
          class="channel-workspace-link"
          :class="{ 'is-active': activeKey === item.key }"
          :aria-current="activeKey === item.key ? 'page' : undefined"
          :disabled="isNavDisabled(item.key)"
          :data-testid="`channel-nav-${item.key}`"
          @click="selectedKey = item.key"
        >
          <component :is="item.icon" class="channel-workspace-icon" :size="16" aria-hidden="true" />
          <span>{{ item.label }}</span>
          <span
            v-if="hints[item.key]"
            class="channel-workspace-hint"
            :class="{ 'is-timeout': hints[item.key] === '超时' }"
            :title="hints[item.key]"
            :aria-label="hints[item.key]"
          >
            <component :is="hintIcons[hints[item.key]] ?? CircleQuestionMark" :size="13" aria-hidden="true" />
            <span>{{ hints[item.key] }}</span>
          </span>
          <span
            v-if="drawer?.dirtyGroups?.includes(item.key)"
            class="channel-workspace-draft"
            title="有未下发的修改"
            aria-label="有未下发的修改"
          />
        </a-button>
      </div>
    </nav>
    <section class="channel-workspace-main" :aria-label="activeItem.label">
      <header class="channel-workspace-heading">
        <div class="channel-workspace-heading-title">
          <h3>{{ activeItem.label }}</h3>
          <!-- BasicParam 单组读取使用设备编码，ApplyDeviceConfig 下发使用通道编码。 -->
          <a-tag class="channel-workspace-scope" :color="activeKey === 'basic' ? 'orange' : 'blue'">
            {{ activeKey === "basic" ? "设备级回读 · 通道级下发" : "通道级" }}
          </a-tag>
          <span v-if="isConfig && (!canApply || !online)">{{ online ? "只读" : "通道离线" }}</span>
        </div>
        <div v-if="isConfig && canRead" class="channel-workspace-read">
          <span v-if="observedTime" :title="drawer?.observedAt">最近回读 {{ observedTime }}</span>
          <a-button
            size="small"
            type="outline"
            status="success"
            html-type="button"
            data-testid="channel-config-read"
            :loading="drawer?.reading"
            :disabled="!online || busy || drawer?.reading"
            @click="drawer?.read()"
          >
            <template #icon><RefreshCw :size="14" /></template>
            {{ drawer?.reading ? "读取中…" : "重新读取" }}
          </a-button>
        </div>
        <p v-else-if="activeItem.description && !(activeKey === 'snapshot' && snapshotUnavailable)">
          {{ activeItem.description }}
        </p>
      </header>
      <div v-if="canRead" v-show="isConfig" class="channel-workspace-editor">
        <DeviceConfigDrawer
          ref="drawer"
          embedded
          config-only
          nav-side
          external-navigation
          :visible="true"
          :group-keys="CONFIG_GROUPS"
          :active-group-key="configKey"
          :device-code="deviceCode"
          :online="online"
          :channel-id="channelId"
          :channel-name="channelName"
          :can-read="canRead"
          :can-apply="canApply && online"
        />
      </div>
      <div v-show="!isConfig" class="channel-workspace-facts">
        <a-empty v-if="activeKey === 'snapshot' && snapshotUnavailable" class="snapshot-unavailable" role="status">
          <template #image><CircleSlash :size="30" /></template>
          <strong>当前接入版本不支持图像抓拍</strong>
          <p>
            <template v-if="drawer?.registeredVersion === '2016'">当前设备以 GB/T 28181-2016 接入。</template>请切换到以 GB/T
            28181-2022 接入的设备通道。
          </p>
        </a-empty>
        <SnapshotConfigPanel
          v-if="snapshotVisited && canSnapshot && !snapshotUnavailable"
          v-show="activeKey === 'snapshot'"
          :channel-id="channelId"
          :channel-options="channelOptions"
          :show-picker="false"
          :can-snapshot="canSnapshot"
          :can-view-library="canViewLibrary"
          :device-code="deviceCode"
          :channel-code="channelCode"
          @version-unsupported="snapshotRejected = true"
        />
        <DeviceControlPanel
          v-if="controlVisited && canControl"
          v-show="activeKey === 'control'"
          :channel-id="channelId"
          :channel-options="channelOptions"
          :active="activeKey === 'control'"
          :can-control="canControl"
          :show-picker="false"
        />
        <DeviceStatusFactsPanel
          v-if="activeKey === 'status' && canRead"
          :channel-id="channelId"
          :channel-options="channelOptions"
          :active="true"
          :show-picker="false"
          :can-view="canRead"
        />
        <StorageCardStatusPanel
          v-if="activeKey === 'storage' && canRead"
          :channel-id="channelId"
          :channel-options="channelOptions"
          :active="true"
          :show-picker="false"
          :can-view="canRead"
          :can-format="canFormat"
          :device-label="deviceCode"
          @hint-change="storageHint = $event"
        />
      </div>
    </section>
  </div>
</template>

<style scoped lang="scss">
.channel-workspace {
  display: grid;
  flex: 1;
  grid-template-columns: clamp(176px, 22cqw, 194px) minmax(0, 1fr);
  min-height: 0;
  color: var(--uvp-text-primary);
}
.channel-workspace-nav {
  display: flex;
  flex-direction: column;
  padding: 18px 10px;
  overflow-y: auto;
  background: var(--color-fill-1);
  border-right: 1px solid var(--uvp-panel-border);
}
.channel-workspace-section {
  display: grid;
  gap: 4px;
}
.channel-workspace-section + .channel-workspace-section {
  padding-top: 17px;
  margin-top: 17px;
  border-top: 1px solid var(--uvp-panel-border);
}
.channel-workspace-section-label {
  padding: 0 10px 4px;
  font-size: 12px;
  font-weight: 500;
  line-height: 18px;
  color: var(--uvp-text-tertiary);
}
.channel-workspace-link.arco-btn {
  display: flex;
  gap: 7px;
  align-items: center;
  justify-content: flex-start;
  min-height: 40px;
  padding: 0 9px;
  font-size: 13px;
  color: var(--uvp-text-secondary);
  border-radius: 6px;
}
.channel-workspace-link:hover:not(:disabled),
.channel-workspace-link.is-active {
  color: var(--uvp-brand);
  background: var(--uvp-brand-soft, rgb(59 130 246 / 10%));
}
.channel-workspace-link.is-active {
  font-weight: 600;
}
.channel-workspace-link:focus-visible {
  outline: 2px solid var(--uvp-brand);
  outline-offset: 2px;
}
.channel-workspace-link:disabled {
  cursor: not-allowed;
  opacity: 0.45;
}
.channel-workspace-hint {
  display: inline-flex;
  padding: 0 4px;
  margin-left: auto;
  font-size: 11px;
  font-weight: 400;
  line-height: 18px;
  color: var(--uvp-text-secondary);
  background: var(--color-fill-3);
  border-radius: 4px;

  &.is-timeout {
    color: var(--uvp-warning);
    background: var(--uvp-warning-soft);
  }
  svg {
    display: none;
  }
}
.channel-workspace-hint + .channel-workspace-draft {
  margin-left: 0;
}
.channel-workspace-draft {
  width: 5px;
  height: 5px;
  margin-left: auto;
  background: var(--uvp-warning);
  border-radius: 50%;
}
.channel-workspace-main {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
}
.channel-workspace-heading {
  display: flex;
  flex: none;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
  justify-content: space-between;
  padding: 18px 22px 0;
  font-size: 12px;
  color: var(--uvp-text-tertiary);
}
.channel-workspace-heading-title,
.channel-workspace-read {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
}
.channel-workspace-read {
  margin-left: auto;
  font-variant-numeric: tabular-nums;
}
.channel-workspace-heading h3 {
  margin: 0;
  font-size: 16px;
  font-weight: 600;
  line-height: 28px;
  color: var(--uvp-text-primary);
}
.channel-workspace-heading p {
  flex-basis: 100%;
  margin: 0;
  line-height: 1.6;
}

/* ⛔⛔ 编辑区必须把高度**传到** DeviceConfigDrawer 里，否则底栏会浮在半截。
 *   链条：`.channel-config-shell`（定高 min(680px, 100dvh-160px)）→ `.channel-workspace`（flex:1）
 *   → `.channel-workspace-main`（flex 列）→ `.channel-workspace-editor`（flex:1，高度确定）
 *   → `.dcg-host--embedded`（`display:block`，**height 是 auto**）
 *   → `.dcg-window--embedded`（`height:100%`）。
 *   最后那一跳的百分比是拿**父级高度属性**算的，而它是 auto ⇒ `100%` 退化成 auto
 *   ⇒ 面板塌成"内容有多高就多高"，`.dcg-actions` 跟着停在内容下面，底下一大片空白
 *   （2026-11-03 截图即此：动作条悬在对话框腰上，下发键离窗口底边还有 400px）。
 *   给 host 一个确定的 flex 高度就闭合了，与上一级用的是同一个机制。
 * ⚠️ 只在这里加，**不要**去改 `.dcg-host--embedded`：播放控制台侧栏里那份是"内容撑高"，
 *   改成 100% 会把那边的滚动边界一起挪走。 */
.channel-workspace-editor {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-height: 0;
}
.channel-workspace-editor :deep(.dcg-host) {
  flex: 1 1 auto;
  min-height: 0;
}
.channel-workspace-facts {
  flex: 1;
  min-height: 0;
  padding: 18px 22px;
  overflow-y: auto;
}
.snapshot-unavailable {
  display: grid;
  gap: 8px;
  align-content: center;
  height: 100%;
  strong {
    font-size: 15px;
    color: var(--uvp-text-primary);
  }
  p {
    margin: 12px 0 0;
    line-height: 1.7;
    color: var(--uvp-text-secondary);
  }
}

@container channel-dialog (width <= 684px) {
  .channel-workspace {
    grid-template-columns: 144px minmax(0, 1fr);
  }
  .channel-workspace-nav {
    padding-inline: 8px;
  }
  .channel-workspace-link.arco-btn {
    gap: 5px;
    padding-inline: 6px;
  }
  .channel-workspace-hint {
    padding: 0;
    background: transparent;
    svg {
      display: block;
    }
  }
  .channel-workspace-hint span,
  .channel-workspace-read > span {
    display: none;
  }
  .channel-workspace-heading {
    padding: 14px 14px 0;
  }
  .channel-workspace-facts {
    padding: 14px;
  }
}

@container channel-dialog (width <= 565px) {
  .channel-workspace {
    grid-template-rows: auto minmax(0, 1fr);
    grid-template-columns: minmax(0, 1fr);
  }
  .channel-workspace-nav {
    gap: 4px;
    padding: 9px 12px;
    border-right: 0;
    border-bottom: 1px solid var(--uvp-panel-border);
  }
  .channel-workspace-section {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    & + & {
      padding: 0;
      margin: 0;
      border: 0;
    }
  }
  .channel-workspace-section-label {
    min-width: 66px;
    padding: 0;
    font-size: 11px;
  }
  .channel-workspace-link.arco-btn {
    gap: 3px;
    min-height: 31px;
    padding-inline: 5px;
    font-size: 12px;
  }
  .channel-workspace-icon {
    width: 14px;
  }
}

@container channel-dialog (width <= 444px) {
  .channel-workspace-icon {
    display: none;
  }
  .channel-workspace-nav {
    padding-inline: 7px;
  }
  .channel-workspace-section {
    gap: 2px;
  }
  .channel-workspace-section-label {
    min-width: 60px;
  }
  .channel-workspace-link.arco-btn {
    gap: 2px;
    padding-inline: 3px;
    font-size: clamp(11px, 3.2cqw, 12px);
  }
  .channel-workspace-heading h3 {
    font-size: 15px;
  }
}
</style>
