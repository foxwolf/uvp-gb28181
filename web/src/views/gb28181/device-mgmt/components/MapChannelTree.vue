<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { ChevronRight, Circle, MapPin, MapPinned, RefreshCcw, Search } from "@lucide/vue";
import { Message } from "@arco-design/web-vue";
import { getMapChannelTree, type MapTreeChannel, type MapTreeDevice } from "../api";

/**
 * 地图视角左栏的「可定位通道树」。
 *
 * 为什么地图视角要换掉设备目录树：地图是**点位目录** —— 它只认"有经纬度的通道"，
 * 而目录树里大部分节点（枪机、球机、没采过点的执法仪）在图上根本没有点位，
 * 列出来只会让人一路点下去发现"点了没反应"。所以这里只列真正能飞过去的通道。
 *
 * ⛔ 数据必须走后端 `map/channel-tree`，**不能拿地图上已有的 marker 反推**：
 *    markers 是按当前视野查的，用户一拖地图左侧就会凭空出现/消失一批设备。
 * ⛔ 搜索/状态两个条件的口径必须与 markers 完全一致（后端共用同一套过滤），
 *    否则会出现"地图上有点、左侧树里没有"的两套口径。
 * ⛔ 搜索走后端（`q`），不做页内过滤：这棵树有 1000 条上限，页内过滤会让
 *    "被上限挤掉的通道"与"不存在"表现完全一样。
 * ⛔ 这里**没有「范围」下拉**（2026-12-11 移除）：地图是"全部可定位通道"的点位目录，
 *    不再跟列表页的部门/业务分组范围走。保留一个界面上改不掉的条件收窄，
 *    只会让人以为"点位丢了"。想按目录看走列表页。
 */

const props = defineProps<{
  /** 地图上当前选中的通道 id，用于高亮。 */
  selectedChannelId?: number | null;
  /** 与页面顶部一致的在线状态筛选。 */
  status?: "online" | "offline" | "";
  /**
   * 与顶部搜索框**共用同一份关键词**（v-model:keyword）。
   * ⛔ 不要各存一份：顶部搜"西门"而左栏还列着全部，就是两套口径。
   */
  keyword?: string;
}>();

const emit = defineEmits<{
  locate: [channel: MapTreeChannel];
  focus: [device: MapTreeDevice];
  "update:keyword": [value: string];
}>();

const devices = ref<MapTreeDevice[]>([]);
const total = ref(0);
const truncated = ref(false);
const loading = ref(false);
const keyword = ref(props.keyword ?? "");
const collapsed = ref<Set<string>>(new Set());

/**
 * 设备分页（照多屏播放设备树底部那条「共 N 台 + 分页器」的做法）。
 *
 * 分页在**前端**做：后端 `map/channel-tree` 一次就把全量（上限 1000 通道）连同
 * 设备分组一起给了，再按页去请求反而要多一轮往返。这里只切「当前渲染哪几台设备」，
 * 展开状态、选中高亮都按 deviceId 记，翻页来回不会丢。
 */
const devicePageSize = 10;
const devicePage = ref(1);
const totalDevices = computed(() => devices.value.length);
const maxDevicePage = computed(() => Math.max(1, Math.ceil(totalDevices.value / devicePageSize)));
const pagedDevices = computed(() => {
  const start = (devicePage.value - 1) * devicePageSize;
  return devices.value.slice(start, start + devicePageSize);
});

function changeDevicePage(page: number) {
  devicePage.value = Math.min(Math.max(1, page), maxDevicePage.value);
}

let requestSeq = 0;
let keywordTimer: ReturnType<typeof setTimeout> | undefined;
let disposed = false;

function channelName(channel: MapTreeChannel) {
  return channel.alias?.trim() || channel.name?.trim() || channel.channelId;
}

function deviceName(device: MapTreeDevice) {
  return device.alias?.trim() || device.name?.trim() || device.deviceId;
}

function isExpanded(deviceId: string) {
  // 搜索时强制展开：命中项被折叠藏起来等于搜不到
  if (keyword.value.trim()) return true;
  return !collapsed.value.has(deviceId);
}

function toggle(deviceId: string) {
  const next = new Set(collapsed.value);
  if (next.has(deviceId)) next.delete(deviceId);
  else next.add(deviceId);
  collapsed.value = next;
}

async function load() {
  const seq = ++requestSeq;
  loading.value = true;
  try {
    const response = await getMapChannelTree({
      q: keyword.value.trim() || undefined,
      status: props.status || undefined
    });
    if (disposed || seq !== requestSeq) return;
    if (response.code !== 0) throw new Error(response.message || "点位加载失败");
    devices.value = response.data?.devices || [];
    total.value = response.data?.total || 0;
    truncated.value = !!response.data?.truncated;
    // 换了搜索/状态后设备可能变少：当前页越界就收敛到最后一页，别停在一张空页上
    if (devicePage.value > maxDevicePage.value) devicePage.value = maxDevicePage.value;
  } catch (error: any) {
    if (disposed || seq !== requestSeq) return;
    Message.error(error?.message || "点位加载失败");
  } finally {
    if (seq === requestSeq) loading.value = false;
  }
}

async function refresh() {
  await load();
}

defineExpose({ refresh });

watch(
  () => props.status,
  () => {
    devicePage.value = 1;
    void load();
  }
);

// 顶部搜索框改了关键词，左栏要跟着走（双向同步，见 props.keyword 注释）
watch(
  () => props.keyword,
  value => {
    const next = value ?? "";
    if (next !== keyword.value) keyword.value = next;
  }
);

watch(keyword, value => {
  emit("update:keyword", value);
  // 搜新词要回到第一页：否则命中项在第 1 页、视图还停在第 5 页 ⇒ 看起来"没搜到"
  devicePage.value = 1;
  clearTimeout(keywordTimer);
  keywordTimer = setTimeout(() => void load(), 300);
});

onMounted(async () => {
  await load();
});

onBeforeUnmount(() => {
  disposed = true;
  clearTimeout(keywordTimer);
});
</script>

<template>
  <aside class="directory-panel map-channel-tree" aria-label="可定位通道">
    <div class="directory-head">
      <div class="directory-title"><MapPinned :size="14" /><span>可定位通道</span></div>
      <div class="directory-actions">
        <a-tooltip content="刷新点位">
          <button class="icon-button uvp-refresh-btn" type="button" aria-label="刷新点位" @click="refresh()">
            <RefreshCcw :size="13" :class="{ spin: loading }" />
          </button>
        </a-tooltip>
      </div>
    </div>

    <label class="directory-search">
      <Search :size="13" />
      <input
        v-model="keyword"
        data-testid="map-channel-search"
        type="search"
        aria-label="搜索可定位通道"
        placeholder="搜索通道 / 编码"
      />
    </label>

    <a-spin :loading="loading" class="directory-tree-wrap">
      <div class="directory-tree" role="tree">
        <template v-for="device in pagedDevices" :key="device.deviceId">
          <div class="directory-row directory-row-device">
            <button
              class="twist-button"
              :class="{ expanded: isExpanded(device.deviceId) }"
              type="button"
              :aria-label="isExpanded(device.deviceId) ? '收起该设备' : '展开该设备'"
              @click.stop="toggle(device.deviceId)"
            >
              <ChevronRight :size="12" />
            </button>
            <button class="directory-node directory-device-node" type="button" @click="emit('focus', device)">
              <span class="device-node-icon" :class="{ online: device.online }"><Circle :size="8" fill="currentColor" /></span>
              <span class="device-node-copy">
                <span class="node-name">{{ deviceName(device) }}</span>
                <span class="device-node-code">{{ device.deviceId }}</span>
              </span>
              <span class="node-count">{{ device.channels.length }} 点</span>
            </button>
          </div>
          <div
            v-for="channel in isExpanded(device.deviceId) ? device.channels : []"
            :key="channel.id"
            class="directory-row mct-channel-row"
            :class="{ active: selectedChannelId === channel.id }"
            role="treeitem"
            :aria-selected="selectedChannelId === channel.id"
          >
            <button class="directory-node" type="button" @click="emit('locate', channel)">
              <MapPin :size="13" />
              <span class="node-name">{{ channelName(channel) }}</span>
              <span class="channel-status" :class="{ online: channel.status === 1 }"
                ><Circle :size="8" fill="currentColor" />{{ channel.status === 1 ? "在线" : "离线" }}</span
              >
            </button>
          </div>
        </template>
        <div v-if="!loading && !devices.length" class="directory-empty">
          <template v-if="keyword.trim()">没有匹配的可定位通道</template>
          <template v-else>还没有设置位置信息的通道<br />可在通道详情里手动标一个位置</template>
        </div>
      </div>
    </a-spin>

    <div v-if="truncated" class="mct-foot">
      <a-tooltip content="命中点位过多，只列出前 1000 个；用搜索收窄" position="top">
        <span class="mct-hint mct-hint-warn">点位过多，仅显示前 {{ total }} 个</span>
      </a-tooltip>
    </div>

    <!-- 与多屏播放设备树同款：左边「共 N 台」、右边简易分页器。
         分页按**设备**切（一台设备带多路通道，按通道切会把一台设备劈成两页）。 -->
    <div class="tree-pagination" :aria-label="`共 ${totalDevices} 台设备`">
      <span class="device-total">共 {{ totalDevices }} 台</span>
      <a-pagination
        simple
        size="mini"
        :current="devicePage"
        :page-size="devicePageSize"
        :total="Math.max(1, totalDevices)"
        :disabled="totalDevices <= devicePageSize"
        @change="changeDevicePage"
      />
    </div>
  </aside>
</template>

<style scoped>
.map-channel-tree {
  width: 240px;
  min-width: 240px;
}

/* 通道是设备的子级，必须比设备名再缩进一级。
 * ⛔ 原来写 22px —— 那正好等于设备行展开箭头的宽度，通道图标会**和设备图标对齐**，
 *    看上去像同一层（老板反馈"通道节点没有缩进"）。这里按 DirectoryPanel 的层级步长
 *    （每级 14px）往后让一格：设备图标 x≈24 ⇒ 通道 x≈38。 */
.mct-channel-row {
  height: 30px;
  padding-left: 36px;
}

.mct-foot {
  display: flex;
  flex: 0 0 auto;
  flex-direction: column;
  gap: 4px;
  padding: 8px 12px 10px;
  border-top: 1px solid var(--uvp-panel-border);
}

.mct-hint {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 11px;
  line-height: 1.4;
  color: var(--uvp-text-tertiary);
  white-space: nowrap;
}

.mct-hint-warn {
  color: var(--uvp-warning);
}

/* 底部分页条：与多屏播放设备树（ChannelSourceTree 的 .tree-pagination）同款观感 ——
 * 左边「共 N 台」、右边简易分页器，顶上一条分隔线。 */
.tree-pagination {
  box-sizing: border-box;
  display: flex;
  flex: 0 0 auto;
  flex-wrap: wrap;
  gap: 2px 8px;
  align-items: center;
  justify-content: space-between;
  min-height: 25px;
  padding: 0 12px;
  border-top: 1px solid var(--uvp-panel-border);
}

.device-total {
  font-size: 10px;
  font-weight: 500;
  color: var(--uvp-text-tertiary);
}

/* 截断提示条和分页条上下相邻，各画一条顶边会变成双线 */
.mct-foot + .tree-pagination {
  border-top: 0;
}

/* 与设备目录树共用一套观感（类名、间距、颜色变量都沿用 DirectoryPanel） */
.directory-panel {
  display: flex;
  flex-direction: column;
  min-height: 0;
  overflow: hidden;
  color: var(--uvp-text-secondary);
  background: var(--uvp-panel-bg);
  border-right: 1px solid var(--uvp-panel-border);
}

.directory-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  height: 42px;
  min-height: 42px;
  padding: 0 10px 0 14px;
  border-bottom: 1px solid var(--uvp-panel-border);
}

.directory-title,
.directory-actions,
.directory-node {
  display: flex;
  align-items: center;
}

.directory-title {
  gap: 7px;
  font-size: 13px;
  font-weight: 620;
  color: var(--uvp-text-primary);
}

.directory-actions {
  gap: 2px;
}

.icon-button,
.twist-button {
  display: inline-grid;
  place-items: center;
  width: 26px;
  height: 26px;
  padding: 0;
  color: var(--uvp-text-tertiary);
  cursor: pointer;
  background: transparent;
  border: 0;
  border-radius: 5px;
}

.icon-button:hover,
.twist-button:hover {
  color: var(--uvp-brand);
  background: var(--uvp-sidebar-active-bg);
}

.directory-search {
  display: flex;
  gap: 7px;
  align-items: center;
  height: 32px;
  min-height: 32px;
  padding: 0 9px;
  margin: 8px 12px;
  color: var(--uvp-text-tertiary);
  background: var(--uvp-page-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 6px;
}

.directory-search:focus-within {
  border-color: var(--uvp-brand);
}

.directory-search input {
  width: 100%;
  min-width: 0;
  font-size: 12px;
  color: var(--uvp-text-primary);
  outline: none;
  background: transparent;
  border: 0;
}

.directory-tree-wrap {
  flex: 1;
  min-height: 0;
}

.directory-tree {
  box-sizing: border-box;
  height: 100%;
  padding: 2px 6px 10px;
  overflow: auto;
  scrollbar-gutter: stable;
}

.directory-row {
  display: flex;
  align-items: center;
  min-width: 0;
  height: 32px;
  border-radius: 5px;
}

.directory-row-device {
  height: 42px;
}

.directory-row:hover,
.directory-row.active {
  color: var(--uvp-text-primary);
  background: var(--uvp-sidebar-active-bg);
}

.directory-row.active {
  box-shadow: inset 2px 0 0 var(--uvp-brand);
}

.twist-button {
  flex: 0 0 22px;
  width: 22px;
  height: 22px;
  transition: transform 0.15s ease;
}

.twist-button.expanded {
  transform: rotate(90deg);
}

.directory-node {
  flex: 1;
  gap: 7px;
  min-width: 0;
  height: 100%;
  padding: 0 4px 0 2px;
  color: inherit;
  text-align: left;
  cursor: pointer;
  background: transparent;
  border: 0;
}

.directory-node > svg {
  flex: 0 0 auto;
  color: var(--uvp-brand);
}

.device-node-icon {
  display: inline-grid;
  flex: 0 0 16px;
  place-items: center;
  color: var(--uvp-danger);
}

.device-node-icon.online {
  color: #158052;
}

:global(body[arco-theme="dark"] .map-channel-tree .device-node-icon.online) {
  color: #86efac;
}

.device-node-copy {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
  line-height: 1.15;
}

.device-node-code {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 10px;
  color: var(--uvp-text-tertiary);
  white-space: nowrap;
}

.node-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.node-count {
  flex: 0 0 auto;
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  color: var(--uvp-text-tertiary);
  white-space: nowrap;
}

.channel-status {
  display: inline-flex;
  flex: 0 0 auto;
  gap: 4px;
  align-items: center;
  font-size: 11px;
  color: #f53f3f;
  white-space: nowrap;
}

.channel-status.online {
  color: #00b42a;
}

.directory-empty {
  display: grid;
  place-items: center;
  min-height: 120px;
  padding: 0 14px;
  font-size: 12px;
  line-height: 1.6;
  color: var(--uvp-text-tertiary);
  text-align: center;
}

.spin {
  animation: map-channel-tree-spin 0.9s linear infinite;
}

@keyframes map-channel-tree-spin {
  to {
    transform: rotate(360deg);
  }
}

@media (width <= 900px) {
  .map-channel-tree {
    width: 100%;
    min-width: 0;
    max-height: 320px;
    border-right: 0;
    border-bottom: 1px solid var(--uvp-panel-border);
  }

  .directory-tree-wrap {
    min-height: 160px;
  }
}
</style>
