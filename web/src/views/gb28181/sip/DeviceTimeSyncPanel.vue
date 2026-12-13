<script setup lang="ts">
import { Activity, Globe, Info, RefreshCw, Settings2, ShieldCheck, TriangleAlert } from "lucide-vue-next";
import { computed } from "vue";
import type { DeviceTimeSyncStatus } from "@/api/gb28181";
import { useDevicesSize } from "@/hooks/useDevicesSize";
import {
  formatTimeSyncMoment,
  formatTimeSyncOffset,
  summarizeTimeSyncError,
  validateTimeSyncServers
} from "./serviceConfigState";

/**
 * 「设备校时」页签。
 *
 * ⛔ 这里讲的校时不是「让平台自己去对表」这么简单：GB28181 里设备的校时依据就是
 * 注册 / 心跳成功应答里的 Date 头，平台一发，现场设备就会改自己的系统时间，
 * 连带影响录像时间轴与报警时间。所以开关默认关闭、页签独立，并把「下发的到底是
 * 什么时间」直接摆在界面上。
 *
 * 平台本身不改系统时钟（那需要 root，绿色包 / 容器里不成立）：它只维护一个与
 * NTP 服务器的偏差，下发时相加。
 */
const props = defineProps<{
  enabled: boolean;
  /** 实际生效的服务器地址（后端已把「没配过」回填成默认值），所以这里永远是真值。 */
  ntpServer: string;
  status?: DeviceTimeSyncStatus;
  disabled?: boolean;
  saving?: boolean;
}>();

const emit = defineEmits<{
  (e: "update:enabled", value: boolean): void;
  (e: "update:ntpServer", value: string): void;
  (e: "syncNow"): void;
}>();

const { isMobile } = useDevicesSize();
const formLayout = computed(() => (isMobile.value ? "vertical" : "horizontal"));

const enabledModel = computed({
  get: () => props.enabled,
  set: (value: boolean) => emit("update:enabled", value)
});
const serverModel = computed({
  get: () => props.ntpServer,
  set: (value: string) => emit("update:ntpServer", value)
});

const serverError = computed(() => validateTimeSyncServers(props.ntpServer));
const status = computed(() => props.status);
const syncing = computed(() => props.saving || status.value?.syncing === true);
const synced = computed(() => status.value?.synced === true);
const effectiveServer = computed(() => status.value?.server?.trim() || "");
const lastSyncText = computed(() => formatTimeSyncMoment(status.value?.lastSyncAt) || "尚无记录");
const offsetText = computed(() => formatTimeSyncOffset(status.value?.offsetMs ?? 0));
const rttText = computed(() => `${status.value?.rttMs ?? 0} ms`);
const stateText = computed(() => {
  if (syncing.value) return "校时中…";
  if (!status.value || !status.value.lastSyncAt) return "尚未校时";
  return status.value.lastOk ? `同步成功` : "同步失败";
});
const stateTone = computed(() => {
  if (syncing.value || !status.value || !status.value.lastSyncAt) return "muted";
  return status.value.lastOk ? "success" : "danger";
});

/**
 * 失败提示的调性。
 *
 * 曾经成功过（synced=true）时只是「这一轮没取到」，下发时间还在用上次校准的偏差，
 * 属于正常磨损，用琥珀色；从来没成功过才是真的没校时，用红色。
 * ⛔ 一律用红色会让现场一直盯着一条红条，久了就没人看了。
 */
const alertTone = computed(() => (synced.value ? "warning" : "danger"));
const alertTitle = computed(() => summarizeTimeSyncError(status.value?.lastError));
const alertMeta = computed(() => {
  const parts: string[] = [];
  const at = formatTimeSyncMoment(status.value?.lastSyncAt);
  // 正在重试时这条提示讲的是「上一轮」，不这么写会和标题上的「校时中…」打架，
  // 让人以为这一轮已经失败了。
  if (at) parts.push(syncing.value ? `上一轮尝试 ${at}` : `最近一次尝试 ${at}`);
  parts.push(synced.value ? "仍在用上次校准的偏差" : "设备目前拿到的还是平台本机时间");
  return parts.join("，");
});

/**
 * 状态卡的六项指标。
 *
 * 顺序按现场排查时看的先后：先看「差多少」→「路通不通」→「从哪取的」→
 * 「上一次什么时候」，最后才是两个绝对时间（用来判断差的到底是平台还是设备）。
 * ⛔ 未同步时偏差 / 延迟必须显示「—」而不是 0：0 ms 会被读成「非常准」。
 */
const metrics = computed(() => [
  { label: "与服务器偏差", value: synced.value ? offsetText.value : "—", accent: true },
  { label: "网络往返延迟", value: synced.value ? rttText.value : "—", accent: false },
  { label: "实际取时服务器", value: effectiveServer.value || "—", accent: false },
  { label: "最近校时", value: lastSyncText.value, accent: false },
  { label: "平台当前时间", value: formatTimeSyncMoment(status.value?.platformTime) || "—", accent: false },
  { label: "下发给设备的时间", value: formatTimeSyncMoment(status.value?.effectiveTime) || "—", accent: false }
]);
</script>

<template>
  <div class="time-sync-panel">
    <a-card :bordered="false" class="uvp-system-panel uvp-system-panel--dense time-sync-card">
      <div class="time-sync-block__head">
        <div class="time-sync-block__title">
          <Settings2 :size="16" />
          <span>校时设置</span>
        </div>
        <span class="time-sync-block__hint">下发给设备的时间取自这里</span>
      </div>

      <a-form class="uvp-system-form time-sync-form" :layout="formLayout" :model="{ enabled, ntpServer }" auto-label-width>
        <a-row :gutter="24">
          <a-col :span="isMobile ? 24 : 9">
            <a-form-item
              field="deviceTimeSync"
              label="启用设备校时"
              tooltip="开启后平台在注册、心跳的成功应答里带上当前时间（Date 头），设备据此校准自己的时钟。默认关闭：开它会实际修改现场设备的系统时间，可能影响录像时间轴与报警时间。"
              data-field="deviceTimeSync"
            >
              <a-switch v-model="enabledModel" :loading="saving" :disabled="disabled">
                <template #checked>开启</template>
                <template #unchecked>关闭</template>
              </a-switch>
            </a-form-item>
          </a-col>
          <a-col :span="isMobile ? 24 : 15">
            <a-form-item
              field="deviceTimeSyncServer"
              label="校时服务器"
              tooltip="平台从这里取准时间，再按偏差下发给设备。可填多个（逗号分隔），按顺序尝试；内网环境填局域网时钟源的 IP 即可。"
              data-field="deviceTimeSyncServer"
              :validate-status="serverError ? 'error' : undefined"
              :help="serverError"
            >
              <a-input v-model="serverModel" class="time-sync-input" :disabled="disabled" aria-label="校时服务器">
                <template #prefix>
                  <Globe :size="14" />
                </template>
              </a-input>
            </a-form-item>
          </a-col>
        </a-row>
      </a-form>

      <ul class="time-sync-notes">
        <li>
          <Info :size="14" />
          <span>
            默认的 <code>ntp.ntsc.ac.cn</code> 是中国科学院国家授时中心的公开授时服务；现场访问不了公网时改成局域网时钟源（可填
            IP，如 <code>192.168.1.10</code>）。多个地址按填写顺序尝试。
          </span>
        </li>
        <li>
          <ShieldCheck :size="14" />
          <span
            >校时只改变下发给设备的时间，不会修改平台服务器自己的系统时钟；取不到时间会自动重试，关闭开关后应答里不再带 Date
            头。</span
          >
        </li>
      </ul>
    </a-card>

    <a-card :bordered="false" class="uvp-system-panel uvp-system-panel--dense time-sync-card">
      <div class="time-sync-block__head">
        <div class="time-sync-block__title">
          <Activity :size="16" />
          <span>校时状态</span>
          <span class="time-sync-status__badge" :data-tone="stateTone">{{ stateText }}</span>
        </div>
        <a-button class="uvp-page-action-btn" :loading="syncing" :disabled="disabled || !!serverError" @click="emit('syncNow')">
          <template #icon><RefreshCw :size="15" /></template>
          立即校时
        </a-button>
      </div>

      <div class="time-sync-metrics">
        <div
          v-for="item in metrics"
          :key="item.label"
          class="time-sync-status__item"
          :data-accent="item.accent ? 'true' : undefined"
        >
          <span class="time-sync-status__label">{{ item.label }}</span>
          <span class="time-sync-status__value">{{ item.value }}</span>
        </div>
      </div>

      <div v-if="status?.lastError" class="time-sync-alert" :data-tone="alertTone">
        <div class="time-sync-alert__head">
          <TriangleAlert :size="15" />
          <span class="time-sync-alert__title">{{ alertTitle }}</span>
          <span class="time-sync-alert__meta">{{ alertMeta }}</span>
        </div>
        <details class="time-sync-alert__details">
          <summary>查看原始错误</summary>
          <pre class="time-sync-alert__raw">{{ status.lastError }}</pre>
        </details>
      </div>
    </a-card>
  </div>
</template>

<style scoped lang="scss">
.time-sync-panel {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.time-sync-card:last-child {
  margin-bottom: 0;
}

.time-sync-block__head {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 16px;
}

.time-sync-block__title {
  display: inline-flex;
  gap: 8px;
  align-items: center;
  font-size: 14px;
  font-weight: 680;
  color: var(--uvp-text-primary);

  svg {
    color: var(--uvp-brand);
  }
}

.time-sync-block__hint {
  font-size: 12px;
  color: var(--uvp-text-tertiary);
}

/* 输入框里放的是真地址，等宽字体更好核对（也便于肉眼比对状态卡上的实际取时服务器）。 */
.time-sync-input :deep(.arco-input) {
  font-family: var(--uvp-font-mono);
  font-size: 13px;
}

.time-sync-form :deep(.arco-form-item) {
  margin-bottom: 8px;
}

.time-sync-notes {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 12px 14px;
  margin: 4px 0 0;
  list-style: none;
  background: var(--uvp-list-panel-bg);
  border: 1px solid var(--uvp-list-panel-border);
  border-radius: 10px;

  li {
    display: flex;
    gap: 8px;
    align-items: flex-start;
    font-size: 12px;
    line-height: 1.7;
    color: var(--uvp-text-tertiary);
  }

  svg {
    flex: none;
    margin-top: 3px;
    color: var(--uvp-text-disabled);
  }

  code {
    padding: 0 4px;
    font-family: var(--uvp-font-mono);
    color: var(--uvp-text-secondary);
    background: var(--uvp-table-header-bg);
    border-radius: 4px;
  }
}

/* 状态徽标：圆点 + 文字，颜色跟着成功/失败走。 */
.time-sync-status__badge {
  display: inline-flex;
  gap: 6px;
  align-items: center;
  height: 24px;
  padding: 0 10px;
  font-size: 12px;
  font-weight: 600;
  line-height: 1;
  color: var(--uvp-text-secondary);
  background: var(--uvp-table-header-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 999px;

  &::before {
    width: 6px;
    height: 6px;
    content: "";
    background: currentColor;
    border-radius: 50%;
    opacity: 0.75;
  }

  &[data-tone="success"] {
    color: var(--uvp-success);
    background: var(--uvp-success-soft);
    border-color: var(--uvp-success-border);
  }

  &[data-tone="danger"] {
    color: var(--uvp-danger);
    background: var(--uvp-danger-soft);
    border-color: var(--uvp-danger-border);
  }
}

.time-sync-metrics {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(168px, 1fr));
  gap: 10px;
}

.time-sync-status__item {
  display: flex;
  flex-direction: column;
  gap: 5px;
  min-width: 0;
  padding: 11px 14px;
  background: var(--uvp-list-panel-bg);
  border: 1px solid var(--uvp-list-panel-border);
  border-radius: 10px;

  &[data-accent="true"] {
    background: var(--uvp-brand-soft);
    border-color: color-mix(in srgb, var(--uvp-brand) 24%, transparent);
  }
}

.time-sync-status__label {
  font-size: 12px;
  color: var(--uvp-text-tertiary);
}

.time-sync-status__value {
  font-size: 14px;
  font-weight: 620;
  font-variant-numeric: tabular-nums;
  line-height: 1.4;
  color: var(--uvp-text-primary);
  word-break: break-all;
}

/* 失败提示：一句人话 + 时间，原始错误折进「查看原始错误」。
   ⛔ 别把整条 Go 报错直接怼在页面上 —— 现场看久了只会当成背景噪音。 */
.time-sync-alert {
  --alert-fg: var(--uvp-danger);
  --alert-bg: var(--uvp-danger-soft);
  --alert-border: var(--uvp-danger-border);

  padding: 10px 12px;
  margin-top: 12px;
  background: var(--alert-bg);
  border: 1px solid var(--alert-border);
  border-radius: 10px;

  &[data-tone="warning"] {
    --alert-fg: var(--uvp-warning);
    --alert-bg: var(--uvp-warning-soft);
    --alert-border: var(--uvp-warning-border);
  }
}

.time-sync-alert__head {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
  color: var(--alert-fg);

  svg {
    flex: none;
  }
}

.time-sync-alert__title {
  font-size: 13px;
  font-weight: 600;
}

.time-sync-alert__meta {
  font-size: 12px;
  color: var(--uvp-text-tertiary);
}

.time-sync-alert__details {
  margin-top: 6px;
  font-size: 12px;

  summary {
    width: fit-content;
    color: var(--uvp-text-tertiary);
    cursor: pointer;
    list-style: none;
  }

  summary::-webkit-details-marker {
    display: none;
  }

  summary::after {
    content: " ›";
  }

  &[open] summary::after {
    content: " ⌄";
  }
}

.time-sync-alert__raw {
  padding: 8px 10px;
  margin: 8px 0 0;
  overflow-x: auto;
  font-family: var(--uvp-font-mono);
  font-size: 12px;
  line-height: 1.6;
  color: var(--uvp-text-secondary);
  word-break: break-all;
  white-space: pre-wrap;
  background: var(--uvp-panel-bg);
  border-radius: 8px;
}
</style>
