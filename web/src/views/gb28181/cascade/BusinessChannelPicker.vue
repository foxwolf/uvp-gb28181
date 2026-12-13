<template>
  <section class="business-channel-picker" :aria-label="`${platformName} 本地通道`">
    <header class="picker-header">
      <h2>
        <Video :size="18" />本地通道 <a-tag color="arcoblue" size="small">{{ localTotal }}</a-tag>
      </h2>
      <a-checkbox v-model="onlyUnshared" data-action="only-unshared">
        {{ directory ? "仅看本页未共享" : "仅看本页未选" }}
      </a-checkbox>
    </header>
    <div class="picker-fields">
      <a-input
        v-model="keyword"
        class="picker-search"
        allow-clear
        :input-attrs="{ 'data-action': 'search-input', 'aria-label': '搜索通道' }"
        placeholder="通道名称 / 编号"
        @press-enter.prevent="commitSearch"
        @clear="commitSearch"
      >
        <template #prefix><Search :size="16" /></template>
      </a-input>
      <a-select
        v-model="deviceId"
        data-action="device-select"
        aria-label="所属设备"
        placeholder="全部设备"
        allow-search
        allow-clear
        :options="deviceOptions"
      />
      <a-select v-model="status" data-action="status-select" aria-label="在线状态" placeholder="全部状态" allow-clear>
        <a-option value="online">在线</a-option>
        <a-option value="offline">离线</a-option>
      </a-select>
    </div>
    <a-tooltip v-if="directory" :content="targetCode" :disabled="!targetCode">
      <div class="picker-target" data-testid="picker-target">
        <Folder :size="16" />
        <span v-if="targetCode"
          >勾选即加入　<strong>{{ targetPath || targetCode }}</strong></span
        >
        <span v-else>请在共享目录中选择添加位置</span>
      </div>
    </a-tooltip>
    <div class="picker-row picker-head">
      <a-checkbox
        data-action="pick-page"
        :aria-label="directory ? '添加本页未共享通道' : '全选本页'"
        :model-value="pageChecked"
        :indeterminate="!directory && !pageChecked && selected.length > 0"
        :disabled="locked || (!available.length && !pageChecked)"
        @change="togglePage"
      />
      <span>通道名称</span>
      <span class="picker-device">{{ directory ? "当前归属" : "所属设备" }}</span>
      <span>状态</span>
    </div>
    <div v-if="loading" class="picker-state" role="status"><a-spin tip="正在加载通道…" /></div>
    <div v-else-if="loadError" class="picker-state" role="alert">
      通道加载失败：{{ loadError }}
      <a-button type="text" size="small" data-action="retry" @click="loadChannels">重试</a-button>
    </div>
    <div v-else-if="!items.length" class="picker-state">
      <a-empty v-if="onlyUnshared && rows.length" :description="directory ? '本页没有未共享通道' : '本页没有未选通道'" />
      <template v-else-if="query || deviceId || status">
        <a-empty description="没有符合条件的通道" />
        <a-button type="text" size="small" data-action="reset" @click="resetFilters">清除筛选</a-button>
      </template>
      <a-empty v-else description="当前账号没有可访问的本地通道" />
    </div>
    <div v-else :key="`rows-${page}`" class="picker-list">
      <a-tooltip
        v-for="{ channel, name, device, shared, locate, here, folder, path, reason } in items"
        :key="channel.id"
        :content="
          locate ? `${name} · ${path}，点击定位` : reason || `${name} · ${channel.channelId} · ${device} (${channel.deviceId})`
        "
      >
        <component
          :is="locate ? ALink : ACheckbox"
          v-bind="
            locate
              ? { href: '#', onClick: withModifiers(() => emit('locate', channel.id), ['prevent']) }
              : { modelValue: shared, disabled: locked || !!reason, onChange: () => toggleChannel(channel) }
          "
          class="picker-row"
          :class="{ 'is-selected': here }"
          :data-action="locate ? 'locate' : 'pick-channel'"
          :data-id="channel.id"
          :aria-label="locate ? `定位到${folder}：${name}` : name"
        >
          <CircleCheck v-if="locate" :size="16" class="picker-locate" />
          <span class="picker-channel">
            <span class="picker-camera"><Cctv :size="18" /></span>
            <span class="picker-info">
              <strong>{{ name }}</strong>
              <code>{{ channel.channelId }}</code>
              <small>{{ device }}{{ directory ? ` · ${folder}` : "" }}</small>
            </span>
          </span>
          <span class="picker-device">{{ directory ? folder : device }}</span>
          <a-badge
            :status="channel.status === 1 ? 'success' : 'normal'"
            :text="channel.status === 1 ? '在线' : channel.status === 0 ? '离线' : '未知'"
          />
        </component>
      </a-tooltip>
    </div>
    <footer class="picker-footer">
      <span>共 {{ total }} 路通道</span>
      <a-pagination
        simple
        size="small"
        :current="page"
        :total="total"
        :page-size="PAGE_SIZE"
        :disabled="loading"
        @change="changePage"
      />
    </footer>
  </section>
</template>

<script setup lang="ts">
import {
  Badge as ABadge,
  Button as AButton,
  Checkbox as ACheckbox,
  Empty as AEmpty,
  Input as AInput,
  Link as ALink,
  Option as AOption,
  Pagination as APagination,
  Select as ASelect,
  Spin as ASpin,
  Tag as ATag,
  Tooltip as ATooltip
} from "@arco-design/web-vue";
import { Cctv, CircleCheck, Folder, Search, Video } from "@lucide/vue";
import { computed, onMounted, onUnmounted, ref, shallowRef, watch, withModifiers } from "vue";
import type { BusinessBinding, BusinessNode, CascadeChannelProjection } from "@/api/gb28181";
import { listChannels, listDevices, type ChannelVO } from "@/views/gb28181/device-mgmt/api";
import { formatBusinessNodePath } from "./businessGroupState";

defineOptions({ name: "BusinessChannelPicker" });

const PAGE_SIZE = 6;
const props = defineProps<{
  platformName: string;
  targetPath: string;
  targetCode: string;
  channels: CascadeChannelProjection[];
  bindings: BusinessBinding[];
  nodes: BusinessNode[];
  disabled?: boolean;
  directory: boolean;
}>();
const emit = defineEmits<{
  apply: [rows: CascadeChannelProjection[]];
  unshare: [ids: number[]];
  locate: [id: number];
  loaded: [rows: ChannelVO[]];
}>();

const keyword = ref("");
const query = ref("");
const status = ref<"" | "online" | "offline">("");
const deviceId = ref("");
const onlyUnshared = ref(false);
const deviceNames = ref<Record<string, string>>({});
const rows = shallowRef<ChannelVO[]>([]);
const localTotal = ref(0);
const total = ref(0);
const page = ref(1);
const loading = ref(false);
const loadError = ref("");
let sequence = 0;
let disposed = false;
let searchTimer: ReturnType<typeof setTimeout>;

const projections = computed(() => new Map(props.channels.map(row => [row.sourceChannelId, row])));
const assignments = computed(() => new Map(props.bindings.map(row => [row.sourceChannelId, row.nodeCode])));
const folders = computed(() => new Map(props.nodes.map(node => [node.code, node.name])));
const locked = computed(() => props.disabled || (props.directory && !props.targetCode) || loading.value);
function isShared(id: number) {
  const projection = projections.value.get(id);
  return !!projection && projection.active !== false;
}

const deviceLabels = computed(() => {
  const options = { ...deviceNames.value };
  for (const row of rows.value) {
    if (row.deviceId)
      options[row.deviceId] = row.deviceAlias?.trim() || row.deviceName?.trim() || options[row.deviceId] || row.deviceId;
  }
  if (deviceId.value) options[deviceId.value] ||= deviceId.value;
  return options;
});
const deviceOptions = computed(() => Object.entries(deviceLabels.value).map(([value, label]) => ({ value, label })));
const items = computed(() => {
  const list = onlyUnshared.value ? rows.value.filter(row => !isShared(row.id)) : rows.value;
  return list.map(channel => {
    const shared = isShared(channel.id);
    const locate = props.directory && shared;
    const code = locate ? assignments.value.get(channel.id) || "" : "";
    const folder = code ? folders.value.get(code) || code : shared ? "待归类" : "未共享";
    return {
      channel,
      shared,
      locate,
      folder,
      here: props.directory ? locate && code === props.targetCode : shared,
      path: code ? formatBusinessNodePath(props.nodes, code) || code : folder,
      name: channel.alias?.trim() || channel.name?.trim() || channel.channelId || `通道 ${channel.id}`,
      device: deviceLabels.value[channel.deviceId],
      reason:
        !projections.value.has(channel.id) && !/^\d{20}$/.test(channel.channelId)
          ? "来源通道编号不是 20 位数字，不能新增共享"
          : ""
    };
  });
});
const available = computed(() => items.value.filter(item => !item.shared && !item.reason));
const selected = computed(() => items.value.filter(item => item.shared));
const pageChecked = computed(() => !props.directory && selected.value.length > 0 && !available.value.length);

function toProjection(channel: ChannelVO): CascadeChannelProjection {
  const existing = projections.value.get(channel.id);
  if (existing) return { ...existing, active: true };
  return {
    // 新草稿没有设备主键，父组件按设备国标编号回查状态。
    sourceDeviceId: 0,
    sourceDeviceCode: channel.deviceId,
    sourceChannelId: channel.id,
    publishedChannelId: channel.channelId,
    name: channel.alias?.trim() || channel.name?.trim() || channel.channelId,
    parentOverride: "",
    ptzAllowed: false,
    active: true
  };
}

// 勾选态只读父级草稿，取消共享确认被驳回时保持原值。
function toggleChannel(channel: ChannelVO) {
  if (locked.value) return;
  if (!isShared(channel.id)) emit("apply", [toProjection(channel)]);
  else if (!props.directory) emit("unshare", [channel.id]);
}

function togglePage() {
  if (locked.value) return;
  if (pageChecked.value)
    emit(
      "unshare",
      selected.value.map(item => item.channel.id)
    );
  else if (available.value.length)
    emit(
      "apply",
      available.value.map(item => toProjection(item.channel))
    );
}

async function loadDevices() {
  try {
    const { code, data } = await listDevices({ page: 1, pageSize: 200 }, { showErrorMessage: false });
    if (disposed || code !== 0) return;
    for (const device of data?.list || []) {
      deviceNames.value[device.deviceId] = device.alias?.trim() || device.name?.trim() || device.deviceId;
    }
  } catch {
    // 设备列表权限独立，仍可使用通道行自带的设备名和编号。
  }
}

async function loadChannels() {
  const request = ++sequence;
  loading.value = true;
  loadError.value = "";
  const params = { q: query.value || undefined, status: status.value || undefined, deviceId: deviceId.value || undefined };
  try {
    const response = await listChannels({ ...params, page: page.value, pageSize: PAGE_SIZE });
    if (request !== sequence) return;
    if (response.code !== 0) throw new Error(response.message || "接口返回失败");
    rows.value = response.data?.list || [];
    total.value = response.data?.total ?? rows.value.length;
    if (!params.q && !params.deviceId && !params.status) localTotal.value = total.value;
    emit("loaded", rows.value);
  } catch (cause) {
    if (request !== sequence) return;
    loadError.value = cause instanceof Error ? cause.message : "未知错误";
    rows.value = [];
  } finally {
    if (request === sequence) loading.value = false;
  }
}

function changePage(next: number) {
  page.value = next;
  loadChannels();
}
function commitSearch() {
  clearTimeout(searchTimer);
  query.value = keyword.value.trim();
}
function resetFilters() {
  keyword.value = query.value = deviceId.value = status.value = "";
  onlyUnshared.value = false;
}
watch(keyword, () => {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(commitSearch, 250);
});
watch([query, deviceId, status], () => changePage(1));
onMounted(() => {
  loadChannels();
  loadDevices();
});
onUnmounted(() => {
  clearTimeout(searchTimer);
  disposed = true;
  sequence++;
});
</script>

<style scoped>
.business-channel-picker {
  --inset: 18px;

  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  overflow: auto;
  font-size: 12px;
  line-height: 1.5;
  color: var(--uvp-text-secondary);
  container-type: inline-size;
}
.picker-row:focus-visible {
  outline: 2px solid var(--uvp-brand);
  outline-offset: -2px;
}
.picker-header,
h2,
.picker-target,
.picker-channel,
.picker-footer {
  display: flex;
  gap: 8px;
  align-items: center;
  min-width: 0;
}
.picker-header {
  justify-content: space-between;
  padding: 17px var(--inset) 15px;
}
h2 {
  margin: 0;
  font-size: 15px;
  font-weight: 600;
  line-height: 24px;
  color: var(--uvp-text-primary);
}
h2 svg,
.is-selected :is(.picker-camera, .picker-locate),
.arco-link.is-selected .picker-device {
  color: var(--uvp-brand);
}
.picker-fields {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 26% 22%;
  gap: 8px;
  padding: 0 var(--inset) 14px;
}
.picker-fields > * {
  min-width: 0;
}
.picker-target {
  flex: none;
  padding: 10px 14px;
  margin: 0 var(--inset) 14px;
  font-size: 13px;
  color: var(--uvp-brand);
  overflow-wrap: anywhere;
  background: var(--uvp-brand-soft);
  border-radius: 6px;
}
.picker-target svg {
  flex: none;
}
.picker-list {
  flex: 1 1 auto;
  min-height: 54px;
  overflow: auto;
}
.picker-row {
  box-sizing: border-box;
  display: grid;
  grid-template-columns: 17px minmax(0, 1.6fr) minmax(0, 1fr) 52px;
  gap: 11px;
  align-items: center;
  width: 100%;
  min-height: 61px;
  padding: 7px var(--inset);
  font: inherit;
  color: inherit;
  text-align: left;
  border-bottom: 1px solid var(--uvp-border);
}
.picker-row :deep(.arco-checkbox-label) {
  display: contents;
  color: inherit;
}
.picker-head .arco-checkbox {
  padding-left: 0;
}
.picker-target ~ .picker-list .picker-row {
  min-height: 54px;
}
.picker-head {
  flex: none;
  min-height: 36px;
  background: var(--uvp-table-header-bg);
}
.picker-list .picker-row:hover {
  background: var(--uvp-table-row-hover-bg);
}
.picker-list .is-selected {
  background: var(--uvp-table-row-checked-bg);
}
.picker-camera {
  display: grid;
  flex: none;
  place-items: center;
  width: 32px;
  height: 32px;
  background: var(--uvp-table-header-bg);
  border: 1px solid var(--uvp-border);
  border-radius: 8px;
}
.is-selected .picker-camera {
  background: var(--uvp-bg);
}
.picker-info {
  min-width: 0;
}
.picker-info strong,
.picker-info code,
.picker-info small,
.picker-device {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.picker-info strong {
  font-size: 13.5px;
  font-weight: 550;
  color: var(--uvp-text-primary);
}
.picker-info code,
.picker-info small {
  font-size: 11.5px;
  color: var(--uvp-text-tertiary);
}
.picker-info code {
  font-family: ui-monospace, Menlo, Consolas, monospace;
}
.picker-info small {
  display: none;
}
.picker-state {
  display: grid;
  flex: 1;
  gap: 8px;
  place-content: center;
  min-height: 120px;
  padding: 12px;
  overflow-wrap: anywhere;
}
.picker-state[role="alert"] {
  color: var(--uvp-danger);
}
.picker-footer {
  flex: none;
  justify-content: space-between;
  padding: 12px var(--inset);
  color: var(--uvp-text-tertiary);
}

@container (width < 490px) {
  .business-channel-picker > * {
    --inset: 12px;
  }
  .picker-row {
    grid-template-columns: 17px minmax(0, 1fr) 48px;
    gap: 8px;
  }
  .picker-device,
  .picker-info code {
    display: none;
  }
  .picker-info small {
    display: block;
  }
  .picker-fields {
    grid-template-columns: minmax(0, 1fr) 28% 25%;
    gap: 6px;
  }
}

@container (width < 390px) {
  .picker-fields {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .picker-search {
    grid-column: 1 / -1;
  }
  .picker-header {
    padding-block: 12px;
  }
}
</style>
