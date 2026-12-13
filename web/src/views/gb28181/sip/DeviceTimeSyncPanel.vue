<script setup lang="ts">
import { Clock3, RefreshCw } from "lucide-vue-next";
import { computed } from "vue";
import type { DeviceTimeSyncStatus } from "@/api/gb28181";
import { useDevicesSize } from "@/hooks/useDevicesSize";
import { formatTimeSyncMoment, formatTimeSyncOffset, validateTimeSyncServers } from "./serviceConfigState";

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
</script>

<template>
  <div class="time-sync-panel">
    <a-card :bordered="false" class="uvp-system-panel uvp-system-panel--dense mb-4">
      <a-form class="uvp-system-form" :layout="formLayout" :model="{ enabled, ntpServer }" auto-label-width>
        <a-row :gutter="24">
          <a-col :span="isMobile ? 24 : 12">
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
          <a-col :span="isMobile ? 24 : 12">
            <a-form-item
              field="deviceTimeSyncServer"
              label="校时服务器"
              tooltip="平台从这里取的准时间再下发给设备。可填多个（逗号分隔），按顺序尝试。留空则使用默认的国家授时中心。"
              data-field="deviceTimeSyncServer"
              :validate-status="serverError ? 'error' : undefined"
              :help="serverError"
            >
              <a-input
                v-model="serverModel"
                placeholder="ntp.ntsc.ac.cn"
                allow-clear
                :disabled="disabled"
                aria-label="校时服务器"
              />
            </a-form-item>
          </a-col>
        </a-row>
      </a-form>
    </a-card>

    <a-card :bordered="false" class="uvp-system-panel uvp-system-panel--dense mb-4">
      <div class="time-sync-status">
        <div class="time-sync-status__head">
          <div class="time-sync-status__title">
            <Clock3 :size="16" />
            <span>校时状态</span>
            <span class="time-sync-status__badge" :data-tone="stateTone">{{ stateText }}</span>
          </div>
          <a-button class="uvp-page-action-btn" :loading="syncing" :disabled="disabled || !!serverError" @click="emit('syncNow')">
            <template #icon><RefreshCw :size="15" /></template>
            立即校时
          </a-button>
        </div>

        <a-row :gutter="[24, 12]" class="time-sync-status__grid">
          <a-col :span="isMobile ? 24 : 8">
            <div class="time-sync-status__item">
              <span class="time-sync-status__label">最近校时</span>
              <span class="time-sync-status__value">{{ lastSyncText }}</span>
            </div>
          </a-col>
          <a-col :span="isMobile ? 24 : 8">
            <div class="time-sync-status__item">
              <span class="time-sync-status__label">实际取时服务器</span>
              <span class="time-sync-status__value">{{ effectiveServer || "—" }}</span>
            </div>
          </a-col>
          <a-col :span="isMobile ? 24 : 8">
            <div class="time-sync-status__item">
              <span class="time-sync-status__label">与服务器偏差</span>
              <span class="time-sync-status__value">{{ synced ? offsetText : "—" }}</span>
            </div>
          </a-col>
          <a-col :span="isMobile ? 24 : 8">
            <div class="time-sync-status__item">
              <span class="time-sync-status__label">平台当前时间</span>
              <span class="time-sync-status__value">{{ formatTimeSyncMoment(status?.platformTime) || "—" }}</span>
            </div>
          </a-col>
          <a-col :span="isMobile ? 24 : 8">
            <div class="time-sync-status__item">
              <span class="time-sync-status__label">下发给设备的时间</span>
              <span class="time-sync-status__value">{{ formatTimeSyncMoment(status?.effectiveTime) || "—" }}</span>
            </div>
          </a-col>
          <a-col :span="isMobile ? 24 : 8">
            <div class="time-sync-status__item">
              <span class="time-sync-status__label">网络往返延迟</span>
              <span class="time-sync-status__value">{{ synced ? rttText : "—" }}</span>
            </div>
          </a-col>
        </a-row>

        <p v-if="status?.lastError" class="time-sync-status__error">{{ status.lastError }}</p>
      </div>
    </a-card>

    <div class="time-sync-hint">
      <p>
        默认服务器
        <code>ntp.ntsc.ac.cn</code>
        是中国科学院国家授时中心的公开网络授时服务。现场内网访问不了公网时，改成局域网里的时钟源地址（可填 IP，如
        <code>192.168.1.10</code>）。
      </p>
      <p>
        校时<strong>只改变下发给设备的时间</strong>，不会修改平台服务器自己的系统时钟；平台本机时间不准时，偏差值会如实显示在上面。关闭开关后，应答里不再带
        Date 头，设备不会被调整。
      </p>
    </div>
  </div>
</template>

<style scoped lang="scss">
.time-sync-status__head {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 16px;
}

.time-sync-status__title {
  display: inline-flex;
  gap: 8px;
  align-items: center;
  font-weight: 600;
  color: var(--color-text-1);
}

.time-sync-status__badge {
  display: inline-flex;
  align-items: center;
  height: 22px;
  padding: 0 8px;
  font-size: 12px;
  font-weight: 500;
  line-height: 1;
  color: var(--color-text-2);
  background: var(--color-fill-2);
  border-radius: 4px;

  &[data-tone="success"] {
    color: rgb(var(--green-6));
    background: rgba(var(--green-6), 0.12);
  }

  &[data-tone="danger"] {
    color: rgb(var(--red-6));
    background: rgba(var(--red-6), 0.12);
  }
}

.time-sync-status__grid {
  row-gap: 12px;
}

.time-sync-status__item {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.time-sync-status__label {
  font-size: 12px;
  color: var(--color-text-3);
}

.time-sync-status__value {
  font-size: 14px;
  font-variant-numeric: tabular-nums;
  color: var(--color-text-1);
  word-break: break-all;
}

.time-sync-status__error {
  margin: 12px 0 0;
  font-size: 13px;
  color: rgb(var(--red-6));
  word-break: break-all;
}

.time-sync-hint {
  padding: 0 4px;
  font-size: 13px;
  line-height: 1.8;
  color: var(--color-text-3);

  p {
    margin: 0 0 6px;
  }

  code {
    padding: 0 4px;
    color: var(--color-text-2);
    background: var(--color-fill-2);
    border-radius: 3px;
  }

  strong {
    color: var(--color-text-2);
  }
}
</style>
