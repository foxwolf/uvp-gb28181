<template>
  <section class="business-channel-picker" :aria-label="`${platformName} 本地通道`">
    <header class="picker-header">
      <h2>
        <Video :size="18" />本地通道 <span>{{ localTotal }}</span>
      </h2>
      <label>
        <input v-model="onlyUnshared" type="checkbox" data-action="only-unshared" />
        <span>{{ directory ? "仅看本页未共享" : "仅看本页未选" }}</span>
      </label>
    </header>
    <div class="picker-fields">
      <label class="picker-search">
        <Search :size="16" />
        <input
          v-model="keyword"
          type="search"
          data-action="search-input"
          aria-label="搜索通道"
          placeholder="通道名称 / 编号"
          @keydown.enter.prevent="commitSearch"
        />
      </label>
      <select v-model="deviceId" data-action="device-select" aria-label="所属设备">
        <option value="">全部设备</option>
        <option v-for="(name, code) in deviceOptions" :key="code" :value="code">{{ name }}</option>
      </select>
      <select v-model="status" data-action="status-select" aria-label="在线状态">
        <option value="">全部状态</option>
        <option value="online">在线</option>
        <option value="offline">离线</option>
      </select>
    </div>
    <div v-if="directory" class="picker-target" data-testid="picker-target" :title="targetCode">
      <Folder :size="16" />
      <span v-if="targetCode"
        >勾选即加入　<strong>{{ targetPath || targetCode }}</strong></span
      >
      <span v-else>请在共享目录中选择添加位置</span>
    </div>
    <div class="picker-row picker-head">
      <input
        type="checkbox"
        data-action="pick-page"
        :aria-label="directory ? '添加本页未共享通道' : '全选本页'"
        :checked="pageChecked"
        :indeterminate="!directory && !pageChecked && selected.length > 0"
        :disabled="locked || (!available.length && !pageChecked)"
        @change="togglePage"
      />
      <span>通道名称</span>
      <span class="picker-device">{{ directory ? "当前归属" : "所属设备" }}</span>
      <span>状态</span>
    </div>
    <div v-if="loading" class="picker-state" role="status">正在加载通道…</div>
    <div v-else-if="loadError" class="picker-state" role="alert">
      通道加载失败：{{ loadError }}<button type="button" data-action="retry" @click="loadChannels">重试</button>
    </div>
    <div v-else-if="!items.length" class="picker-state">
      <template v-if="onlyUnshared && rows.length">{{ directory ? "本页没有未共享通道" : "本页没有未选通道" }}</template>
      <template v-else-if="query || deviceId || status">
        <span>没有符合条件的通道</span>
        <button type="button" data-action="reset" @click="resetFilters">清除筛选</button>
      </template>
      <template v-else>当前账号没有可访问的本地通道</template>
    </div>
    <div v-else :key="`rows-${page}`" class="picker-list">
      <component
        v-for="{ channel, name, device, shared, locate, here, folder, path, reason } in items"
        :key="channel.id"
        :is="locate ? 'button' : 'label'"
        :type="locate ? 'button' : undefined"
        class="picker-row"
        :class="{ 'is-selected': here, 'is-disabled': !locate && (locked || reason) }"
        :data-action="locate ? 'locate' : undefined"
        :data-id="locate ? channel.id : undefined"
        :aria-label="locate ? `定位到${folder}：${name}` : undefined"
        :title="locate ? `${path}，点击定位` : reason"
        @click="locate && emit('locate', channel.id)"
      >
        <CircleCheck v-if="locate" :size="16" class="picker-locate" />
        <input
          v-else
          type="checkbox"
          data-action="pick-channel"
          :data-id="channel.id"
          :aria-label="name"
          :checked="shared"
          :title="reason"
          :disabled="locked || !!reason"
          @change="toggleChannel(channel, $event)"
        />
        <span class="picker-channel">
          <span class="picker-camera"><Cctv :size="18" /></span>
          <span class="picker-info">
            <strong :title="name">{{ name }}</strong>
            <code :title="channel.channelId">{{ channel.channelId }}</code>
            <small>{{ device }}{{ directory ? ` · ${folder}` : "" }}</small>
          </span>
        </span>
        <span class="picker-device" :title="directory ? path : channel.deviceId">{{ directory ? folder : device }}</span>
        <span class="picker-online" :class="{ online: channel.status === 1 }">
          {{ channel.status === 1 ? "在线" : channel.status === 0 ? "离线" : "未知" }}
        </span>
      </component>
    </div>
    <footer class="picker-footer">
      <span>共 {{ total }} 路通道</span>
      <button type="button" aria-label="上一页" :disabled="loading || page <= 1" @click="changePage(page - 1)">
        <ChevronLeft :size="16" />
      </button>
      <span>{{ page }} / {{ pageCount }}</span>
      <button type="button" aria-label="下一页" :disabled="loading || page >= pageCount" @click="changePage(page + 1)">
        <ChevronRight :size="16" />
      </button>
    </footer>
  </section>
</template>

<script setup lang="ts">
import { Cctv, ChevronLeft, ChevronRight, CircleCheck, Folder, Search, Video } from "@lucide/vue";
import { computed, onMounted, onUnmounted, ref, shallowRef, watch } from "vue";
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

const deviceOptions = computed(() => {
  const options = { ...deviceNames.value };
  for (const row of rows.value) {
    if (row.deviceId)
      options[row.deviceId] = row.deviceAlias?.trim() || row.deviceName?.trim() || options[row.deviceId] || row.deviceId;
  }
  if (deviceId.value) options[deviceId.value] ||= deviceId.value;
  return options;
});
const pageCount = computed(() => Math.max(1, Math.ceil(total.value / PAGE_SIZE)));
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
      device: deviceOptions.value[channel.deviceId],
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

function toggleChannel(channel: ChannelVO, event: Event) {
  const input = event.target as HTMLInputElement;
  const checked = input.checked;
  // 受控勾选：父级接受变更后才更新选中态，目录模式随后会换成定位按钮。
  input.checked = isShared(channel.id);
  if (locked.value || input.disabled || checked === input.checked) return;
  if (checked) emit("apply", [toProjection(channel)]);
  else if (!props.directory) emit("unshare", [channel.id]);
}

function togglePage(event: Event) {
  const input = event.target as HTMLInputElement;
  input.checked = pageChecked.value;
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
watch(pageCount, count => {
  if (page.value > count) changePage(count);
});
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
.business-channel-picker * {
  box-sizing: border-box;
}
button,
input,
select {
  min-width: 0;
  padding: 0;
  margin: 0;
  font: inherit;
  color: inherit;
  background: none;
  border: none;
}
button,
label,
select,
input[type="checkbox"] {
  cursor: pointer;
}
:disabled,
.is-disabled {
  cursor: not-allowed;
}
button:disabled {
  opacity: 0.45;
}
:focus-visible {
  outline: 2px solid var(--uvp-brand);
  outline-offset: -2px;
}
input[type="checkbox"] {
  width: 15px;
  height: 15px;
  accent-color: var(--uvp-solid-bg);
}
.picker-header,
h2,
.picker-header label,
.picker-target,
.picker-channel,
.picker-online,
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
.picker-state button,
.is-selected :is(.picker-camera, .picker-locate),
button.is-selected .picker-device {
  color: var(--uvp-brand);
}
h2 span,
.picker-target {
  color: var(--uvp-brand);
  background: var(--uvp-brand-soft);
  border-radius: 6px;
}
h2 span {
  padding: 0 7px;
  font-size: 12px;
  line-height: 20px;
}
.picker-fields {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 26% 22%;
  gap: 8px;
  padding: 0 var(--inset) 14px;
}
.picker-search {
  position: relative;
}
.picker-search svg {
  position: absolute;
  top: 10px;
  left: 10px;
  color: var(--uvp-text-tertiary);
  pointer-events: none;
}
.picker-fields :is(input, select) {
  width: 100%;
  height: 36px;
  padding: 0 6px;
  text-overflow: ellipsis;
  font-size: 13px;
  background: var(--uvp-search-control-bg);
  border: 1px solid var(--uvp-search-secondary-btn-border);
  border-radius: 7px;
}
.picker-search input[type="search"] {
  padding-left: 32px;
}
.picker-target {
  flex: none;
  padding: 10px 14px;
  margin: 0 var(--inset) 14px;
  font-size: 13px;
  overflow-wrap: anywhere;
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
  display: grid;
  grid-template-columns: 17px minmax(0, 1.6fr) minmax(0, 1fr) 52px;
  gap: 11px;
  align-items: center;
  width: 100%;
  min-height: 61px;
  padding: 7px var(--inset);
  text-align: left;
  border-bottom: 1px solid var(--uvp-border);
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
.picker-camera,
.picker-footer button {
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
.picker-online {
  gap: 6px;
}
.picker-online::before {
  width: 6px;
  height: 6px;
  content: "";
  background: var(--uvp-text-tertiary);
  border-radius: 50%;
}
.picker-online.online::before {
  background: var(--uvp-success);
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
  padding: 12px var(--inset);
  color: var(--uvp-text-primary);
}
.picker-footer span:first-child {
  margin-right: auto;
  color: var(--uvp-text-tertiary);
}
.picker-footer button {
  width: 28px;
  height: 28px;
  background: none;
  border-radius: 6px;
}
.picker-footer button:enabled:hover {
  color: var(--uvp-brand);
  background: var(--uvp-brand-soft);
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
  .picker-fields :is(input, select) {
    font-size: 12px;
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
