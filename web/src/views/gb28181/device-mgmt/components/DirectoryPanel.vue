<script setup lang="ts">
import { computed, nextTick, onMounted, onBeforeUnmount, ref, watch } from "vue";
import { Camera, ChevronRight, Circle, Folder, FolderTree, MapPin, RefreshCcw, Search } from "@lucide/vue";
import { Message } from "@arco-design/web-vue";
import { listDirectoryTree, type DirectoryNode, type DirectoryResourceFilter } from "../api";
import {
  isReportedArea,
  persistDirectoryDeviceNodesPreference,
  persistDirectoryViewPreference,
  readDirectoryDeviceNodesPreference,
  selectDirectory,
  switchDirectoryView,
  type DirectoryState,
  type DirectoryView
} from "../directoryState";

import { mergeDirectorySync, type DirectorySyncResult } from "../directorySync";

const props = defineProps<{
  modelValue: DirectoryState;
  selectedDeviceId: number | null;
  resourceFilter?: DirectoryResourceFilter;
}>();

const emit = defineEmits<{
  "update:modelValue": [value: DirectoryState];
  select: [node: DirectoryNode];
  deviceSelect: [device: NonNullable<DirectoryNode["device"]>];
  viewChange: [view: DirectoryView];
  treeLoaded: [view: DirectoryView, tree: DirectoryNode[]];
}>();

const loading = ref(false);
/**
 * 后台增量同步（父页面 10s 轮询调的 `sync()`）在飞。
 * 只驱动刷新图标的转圈，**不许**进来驱动遮罩 —— 每 10 秒把目录树盖一层灰
 * 等于打断了用户正在的点击（与列表的 `rowsLoading` / `rowsRefreshing` 同一套分法）。
 */
const refreshing = ref(false);
let backgroundLoads = 0;
/**
 * ⛔ 转圈必须有**最短可见时长**：目录接口在内网常常几十毫秒就返回，
 * `loading` 只在那一瞬为 true —— 用户看到的结论就是「点了没反应，图标一动不动」。
 * 只给「用户主动点刷新」撑住（见 refresh()）；切目录类型/搜索重载本身有内容变化，
 * 不额外拖时间。
 */
const REFRESH_MIN_SPIN_MS = 600;
let loadingClearTimer: ReturnType<typeof setTimeout> | undefined;
let loadingVisibleUntil = 0;
const trees = ref<Record<DirectoryView, DirectoryNode[]>>({ administrative: [], department: [], business: [] });
const loaded = ref<Record<DirectoryView, boolean>>({ administrative: false, department: false, business: false });
const requestTokens: Record<DirectoryView, number> = { administrative: 0, department: 0, business: 0 };
let loadingToken = 0;
let activeView = props.modelValue.view;
const treesInitialized = new Set<DirectoryView>();
const revisions: Partial<Record<DirectoryView, string>> = {};
const pending = new Set<DirectoryView>();
let filterTimer: ReturnType<typeof setTimeout> | undefined;
let disposed = false;
/**
 * ⛔ 只有「关键词 / 状态」会真正改变树的内容 —— 资源类型（assetKind）只在这两者非空时
 * 才参与后端过滤（`filterDirectoryResources` 在 q、status 都为空时直接原样返回整棵树）。
 *
 * 之前直接拿 `JSON.stringify(resourceFilter)` 当 key，于是从设备列表点某台设备的「通道」
 * 进去（assetKind 由 device 变 channel、关键词和状态本来就是空的）也会重载整棵树：
 * 用户看到的就是「我只是点进设备的通道列表，左边目录树莫名其妙刷新了一下」。
 * 空过滤时把 assetKind 归一掉，等价条件不重载。
 */
const effectiveResourceFilter = computed(() => {
  const filter = props.resourceFilter || {};
  const q = (filter.q || "").trim();
  const status = filter.status || "";
  if (!q && !status) return "";
  return JSON.stringify({ assetKind: filter.assetKind || "", q, status });
});
watch(
  effectiveResourceFilter,
  () => {
    for (const view of Object.keys(requestTokens) as DirectoryView[]) {
      ++requestTokens[view];
      loaded.value[view] = false;
      delete revisions[view];
    }
    pending.clear();
    clearTimeout(filterTimer);
    filterTimer = setTimeout(() => {
      filterTimer = undefined;
      void load(props.modelValue.view, true);
    }, 300);
  },
  { flush: "sync" }
);
onBeforeUnmount(() => {
  disposed = true;
  clearTimeout(filterTimer);
  clearTimeout(loadingClearTimer);
  loadingClearTimer = undefined;
  backgroundLoads = 0;
});

watch(
  () => props.modelValue.view,
  view => {
    activeView = view;
  }
);

// ⛔ 这里**不再做任何本地排序**：同目录下的设备「在线优先」由接口返回
// （后端 directory.SortOnlineDevicesFirst）。前端再排一遍会和增量同步（按后端 children 顺序
// 重建子树）打架，出现"刷新后位置跳回去"。要调排序规则，改后端。
const currentTree = computed(() => trees.value[props.modelValue.view]);
const selectedKey = computed(() => props.modelValue.selectedKey[props.modelValue.view]);
const expandedKeys = computed(() => props.modelValue.expandedKeys[props.modelValue.view]);
const normalizedKeyword = computed(() => props.modelValue.treeKeyword.trim().toLocaleLowerCase());

/**
 * 目录树上方的「设备」开关：关掉只留目录层级。
 *
 * 状态只影响本组件的渲染，不进 DirectoryState —— 它不需要参与目录查询
 * （选中目录照样按 key 过滤右侧列表），存 localStorage 是为了下次进来还保持选择。
 */
const showDeviceNodes = ref(readDirectoryDeviceNodesPreference());

function setShowDeviceNodes(value: boolean) {
  if (value === showDeviceNodes.value) return;
  showDeviceNodes.value = value;
  persistDirectoryDeviceNodesPreference(value);
}

/**
 * ⛔ 剔除设备节点时**必须连父子结构一起重建**，不能只在渲染时跳过：
 * 折叠箭头是按 `node.children?.length` 判断的，若沿用原节点，那些「只有设备、
 * 没有子目录」的目录会留下一个点了没反应的箭头，看着像加载失败。
 */
function withoutDeviceNodes(nodes: DirectoryNode[]): DirectoryNode[] {
  return nodes.filter(node => !node.device).map(node => ({ ...node, children: withoutDeviceNodes(node.children || []) }));
}

const displayTree = computed(() => (showDeviceNodes.value ? currentTree.value : withoutDeviceNodes(currentTree.value)));

// ⛔ 业务分组视图只展示设备**实际上报**的业务分组（国标附录 J），没上报的设备不属于本视图，
// 所以「空」是正常状态而非故障 —— 文案必须说清楚，否则会被当成加载失败。
const emptyHint = computed(() => {
  if (normalizedKeyword.value || props.resourceFilter?.q || props.resourceFilter?.status) return "暂无匹配目录或设备";
  // 只有「本来有内容、被开关关掉后变空」才这么提示；树本身就是空的时候不许把锅推给开关。
  if (!showDeviceNodes.value && currentTree.value.length > 0) return "已隐藏设备节点";
  if (props.modelValue.view === "business") return "当前设备未上报业务分组";
  return "暂无目录数据";
});

function nodeMatches(node: DirectoryNode, keyword: string) {
  return (
    node.name.toLocaleLowerCase().includes(keyword) ||
    node.code?.toLocaleLowerCase().includes(keyword) ||
    (isReportedArea(node) && node.meta?.sourceName?.toLocaleLowerCase().includes(keyword))
  );
}

function filterTree(nodes: DirectoryNode[], keyword: string): DirectoryNode[] {
  if (!keyword) return nodes;
  return nodes.flatMap(node => {
    const children = filterTree(node.children || [], keyword);
    if (!nodeMatches(node, keyword) && children.length === 0) return [];
    return [{ ...node, children }];
  });
}

const visibleRows = computed(() => {
  const rows: Array<{ node: DirectoryNode; level: number }> = [];
  const keyword = normalizedKeyword.value;
  const walk = (nodes: DirectoryNode[], level: number) => {
    nodes.forEach(node => {
      rows.push({ node, level });
      if (keyword || expandedKeys.value.includes(node.key)) walk(node.children || [], level + 1);
    });
  };
  walk(filterTree(displayTree.value, keyword), 0);
  return rows;
});

function collectExpandableKeys(nodes: DirectoryNode[]): string[] {
  return nodes.flatMap(node => (node.children?.length ? [node.key, ...collectExpandableKeys(node.children)] : []));
}

function updateState(state: DirectoryState) {
  emit("update:modelValue", state);
}

function setKeyword(value: string) {
  updateState({ ...props.modelValue, treeKeyword: value });
}

function setExpanded(keys: string[]) {
  updateState({
    ...props.modelValue,
    expandedKeys: { ...props.modelValue.expandedKeys, [props.modelValue.view]: keys }
  });
}

/**
 * 收掉这一轮的可见加载态。
 *
 * ⛔ 不能直接 `loading.value = false`：手动刷新那条路径要求「图标至少转够
 * REFRESH_MIN_SPIN_MS」，否则请求一快就等于没给反馈（见文件头的 REFRESH_MIN_SPIN_MS 注释）。
 * 延时回调里必须再校一次 token —— 期间可能已经有更新的一轮接手，
 * 拿老轮次去清会把新一轮的转圈/遮罩提前掐掉。
 */
function settleLoading(token: number) {
  if (token !== loadingToken) return;
  if (loadingVisibleUntil > Date.now()) {
    loadingClearTimer = setTimeout(() => {
      loadingClearTimer = undefined;
      if (token === loadingToken) loading.value = false;
    }, loadingVisibleUntil - Date.now());
    return;
  }
  loading.value = false;
}

async function load(view: DirectoryView, force = false, background = false, minVisibleMs = 0) {
  if (disposed || (background && (pending.has(view) || filterTimer))) return;
  if (loaded.value[view] && !force) return;
  const requestToken = ++requestTokens[view];
  const currentLoadingToken = ++loadingToken;
  const firstLoad = !loaded.value[view];
  const visible = !background || firstLoad;
  const silentSync = background && !firstLoad;
  if (visible) {
    // 新一轮可见加载：把上一轮遗留的收尾定时器作废（token 已变，它自己也会空转，
    // 这里显式清掉只是别让它白挂一个 timer）。
    clearTimeout(loadingClearTimer);
    loadingClearTimer = undefined;
    loadingVisibleUntil = minVisibleMs > 0 ? Date.now() + minVisibleMs : 0;
    loading.value = true;
  }
  if (silentSync) {
    backgroundLoads += 1;
    refreshing.value = true;
  }
  pending.add(view);
  try {
    const response = await listDirectoryTree(view, { ...props.resourceFilter, sync: 1, since: revisions[view] });
    if (disposed || requestToken !== requestTokens[view]) return;
    if (response.code !== 0) throw new Error(response.message || "目录加载失败");
    const data = response.data;
    const list = data?.revision ? mergeDirectorySync(trees.value[view], data as DirectorySyncResult) : data?.list || [];
    revisions[view] = data?.revision;
    trees.value = { ...trees.value, [view]: list };
    loaded.value = { ...loaded.value, [view]: true };
    emit("treeLoaded", view, list);
    if (firstLoad && !treesInitialized.has(view) && props.modelValue.expandedKeys[view].length === 0) {
      updateState({
        ...props.modelValue,
        view: activeView,
        expandedKeys: { ...props.modelValue.expandedKeys, [view]: collectExpandableKeys(list) }
      });
    }
    await nextTick();
    if (activeView === view && view === "business" && !props.modelValue.selectedKey.business) {
      const firstResourceGroup = list.find(node => node.count > 0 || node.children?.some(child => child.count > 0));
      if (firstResourceGroup) {
        const nextState = selectDirectory(
          {
            ...props.modelValue,
            view: "business",
            expandedKeys: {
              ...props.modelValue.expandedKeys,
              business: props.modelValue.expandedKeys.business.length
                ? props.modelValue.expandedKeys.business
                : collectExpandableKeys(list)
            }
          },
          firstResourceGroup.key
        );
        updateState(nextState);
        emit("select", firstResourceGroup);
      }
    }
    treesInitialized.add(view);
  } catch (error: any) {
    if (!disposed && requestToken === requestTokens[view]) {
      delete revisions[view];
      if (!background) Message.error(error?.message || "目录加载失败");
    }
  } finally {
    if (requestToken === requestTokens[view]) pending.delete(view);
    if (silentSync) {
      backgroundLoads = Math.max(0, backgroundLoads - 1);
      refreshing.value = backgroundLoads > 0;
    }
    if (visible) settleLoading(currentLoadingToken);
  }
}

async function changeView(view: DirectoryView) {
  if (view === props.modelValue.view) return;
  activeView = view;
  persistDirectoryViewPreference(view);
  updateState(switchDirectoryView(props.modelValue, view));
  emit("viewChange", view);
  await load(view, true);
}

function toggle(node: DirectoryNode) {
  if (!node.children?.length) return;
  if (expandedKeys.value.includes(node.key)) setExpanded(expandedKeys.value.filter(key => key !== node.key));
  else setExpanded([...expandedKeys.value, node.key]);
}

function choose(node: DirectoryNode) {
  if (node.device) {
    emit("deviceSelect", node.device);
    return;
  }
  updateState(selectDirectory(props.modelValue, node.key));
  emit("select", node);
}

function nodeTitle(node: DirectoryNode) {
  // 悬浮提示只给「名称 (编码)」，设备节点再补上「在线状态 + 通道在线数/总数」——
  // 行内已经把「在线/离线」字样让位给通道计数，这里必须能查到设备自身状态。
  // ⛔ 不要再按 depth 追加「目录层级较深」之类的建议：
  // 设备叶子挂在行政区划叶子下，depth = 区域层级 + 1，20 位国标编码天然四五层，
  // 每台设备都会命中，提示既不指向问题也不告诉用户做什么，纯噪音。
  const title = node.code ? `${node.name} (${node.code})` : node.name;
  const source = node.meta?.sourceName;
  if (isReportedArea(node) && source && !node.name.endsWith(`（${source}）`)) return `${title} · 来源：${source}`;
  if (!node.device) return title;
  return `${title} · 设备${node.device.online ? "在线" : "离线"} · 通道在线 ${node.onlineCount}/${node.count}`;
}

async function refresh(view: DirectoryView = props.modelValue.view) {
  // 手动刷新：请求再快也把转圈撑到 REFRESH_MIN_SPIN_MS，否则图标只闪一下就停，
  // 看起来和「点了没反应」没区别。
  await load(view, true, false, REFRESH_MIN_SPIN_MS);
}

async function sync() {
  await load(props.modelValue.view, true, true);
}

defineExpose({ refresh, sync });
onMounted(() => load(props.modelValue.view));
</script>

<template>
  <aside class="directory-panel" aria-label="设备目录">
    <div class="directory-head">
      <div class="directory-title"><FolderTree :size="14" /><span>设备目录</span></div>
      <div class="directory-actions">
        <!-- 设备多了以后整棵树会被设备叶子淹掉，开关放标题行最省地方（左栏只有 240px，
             单独占一行会挤掉目录树的可视高度）。⛔ 不要用 <label> 包 a-switch：
             label 会把点击转发给内部控件，和开关自身的事件叠加成「点了没反应」。 -->
        <a-tooltip :content="showDeviceNodes ? '隐藏设备节点，只看目录层级' : '显示设备节点，可直接点选设备'">
          <span class="directory-device-switch" @click="setShowDeviceNodes(!showDeviceNodes)">
            <span class="directory-device-switch-label">设备</span>
            <!-- ⛔ @click.stop：点开关本体别再冒泡上去重复切换一次（两次 = 看起来「点了没反应」） -->
            <a-switch
              data-testid="directory-device-toggle"
              size="small"
              aria-label="显示设备节点"
              :model-value="showDeviceNodes"
              @click.stop
              @change="(value: boolean) => setShowDeviceNodes(value)"
            />
          </span>
        </a-tooltip>
        <a-tooltip content="刷新目录">
          <!-- 转圈由两个状态驱动：`loading`（可见加载：首进/切类型/手动刷新/搜索重载）
               与 `refreshing`（后台 10s 增量同步，无遮罩）。只绑 loading 的话，
               每分钟那 6 次同步、以及几十毫秒就返回的手动刷新都看不到任何反馈。 -->
          <button
            class="icon-button uvp-refresh-btn"
            type="button"
            aria-label="刷新目录"
            :aria-busy="loading || refreshing"
            @click="refresh()"
          >
            <RefreshCcw :size="13" :class="{ spin: loading || refreshing }" />
          </button>
        </a-tooltip>
      </div>
    </div>

    <div class="directory-switch" role="tablist" aria-label="目录类型">
      <button
        data-view="administrative"
        type="button"
        role="tab"
        :aria-selected="modelValue.view === 'administrative'"
        :class="{ active: modelValue.view === 'administrative' }"
        @click="changeView('administrative')"
      >
        <MapPin :size="13" aria-hidden="true" />
        <span>行政区划</span>
      </button>
      <button
        data-view="department"
        type="button"
        role="tab"
        :aria-selected="modelValue.view === 'department'"
        :class="{ active: modelValue.view === 'department' }"
        @click="changeView('department')"
      >
        <Folder :size="13" aria-hidden="true" />
        <span>部门目录</span>
      </button>
      <button
        data-view="business"
        type="button"
        role="tab"
        :aria-selected="modelValue.view === 'business'"
        :class="{ active: modelValue.view === 'business' }"
        @click="changeView('business')"
      >
        <FolderTree :size="13" aria-hidden="true" />
        <span>业务分组</span>
      </button>
    </div>

    <label class="directory-search">
      <Search :size="13" />
      <input
        data-testid="directory-search"
        :value="modelValue.treeKeyword"
        type="search"
        aria-label="搜索目录"
        placeholder="搜索目录"
        @input="setKeyword(($event.target as HTMLInputElement).value)"
      />
    </label>

    <a-spin :loading="loading" class="directory-tree-wrap">
      <div class="directory-tree" role="tree">
        <!-- ⛔ 提示必须走 a-tooltip：原生 title 的颜色/延迟/字体全由浏览器决定，
             暗色页面下会弹出刺眼的浅灰块，且任何 CSS 都改不动（见 style/model/uvp-tooltip.scss）。 -->
        <a-tooltip v-for="{ node, level } in visibleRows" :key="node.key" :content="nodeTitle(node)" position="right">
          <div
            :data-node-key="node.key"
            class="directory-row"
            :class="{
              active: selectedKey === node.key || selectedDeviceId === node.device?.id,
              'directory-row-device': Boolean(node.device)
            }"
            :style="{ paddingLeft: `${8 + level * 14}px` }"
            role="treeitem"
            :aria-selected="selectedKey === node.key || selectedDeviceId === node.device?.id"
          >
            <button
              class="twist-button"
              :class="{ hidden: !node.children?.length, expanded: expandedKeys.includes(node.key) || normalizedKeyword }"
              type="button"
              :disabled="!node.children?.length"
              aria-label="展开或收起"
              @click.stop="toggle(node)"
            >
              <ChevronRight :size="12" />
            </button>
            <button class="directory-node" :class="{ 'directory-device-node': node.device }" type="button" @click="choose(node)">
              <template v-if="node.device">
                <span class="device-node-icon" :class="{ online: node.device.online }"
                  ><Circle :size="8" fill="currentColor"
                /></span>
                <span class="device-node-copy">
                  <span class="node-name">{{ node.name }}</span>
                  <span class="device-node-code">{{ node.device.deviceId }}</span>
                </span>
                <!-- 右侧不再重复「在线/离线」字样：行首圆点已经用它自己的颜色表达这件事，
                     腾出来的位置显示「通道在线数/通道总数」（后端 fillDirectoryDeviceChannelCounts 回填）。
                     设备是否在线仍留在悬浮提示与 aria-label 里，别把这个语义弄丢。 -->
                <span
                  class="node-count device-node-count"
                  :aria-label="`设备${node.device.online ? '在线' : '离线'}，在线通道 ${node.onlineCount} 个，共 ${node.count} 个`"
                >
                  <span class="node-online-count">{{ node.onlineCount }}</span
                  ><span aria-hidden="true">/</span><span>{{ node.count }}</span>
                </span>
              </template>
              <template v-else>
                <MapPin v-if="node.type === 'area' || node.type === 'unknown'" :size="13" />
                <Camera v-else-if="node.type === 'channel'" :size="13" class="channel-node-icon" />
                <FolderTree v-else-if="node.type === 'biz_group'" :size="13" />
                <Folder v-else :size="13" />
                <span class="node-name">{{ node.name }}</span>
                <span
                  v-if="modelValue.view !== 'administrative' && node.meta?.sourceName && node.type !== 'channel'"
                  class="node-source"
                  >{{ node.meta.sourceName }}</span
                >
                <span v-if="node.type === 'channel'" class="channel-status" :class="{ online: node.onlineCount > 0 }"
                  ><Circle :size="8" fill="currentColor" />{{ node.onlineCount > 0 ? "在线" : "离线" }}</span
                >
                <span
                  v-else
                  class="node-count"
                  :aria-label="
                    modelValue.view === 'business' || isReportedArea(node)
                      ? `在线通道 ${node.onlineCount} 个，共 ${node.count} 个`
                      : `在线设备 ${node.onlineCount} 台，共 ${node.count} 台`
                  "
                >
                  <span class="node-online-count">{{ node.onlineCount }}</span
                  ><span aria-hidden="true">/</span><span>{{ node.count }}</span>
                </span>
              </template>
            </button>
          </div>
        </a-tooltip>
        <div v-if="!loading && visibleRows.length === 0" class="directory-empty">{{ emptyHint }}</div>
      </div>
    </a-spin>
  </aside>
</template>

<style scoped>
.node-source {
  max-width: 90px;
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 11px;
  color: var(--color-text-3);
  white-space: nowrap;
}
.channel-status {
  display: inline-flex;
  gap: 4px;
  align-items: center;
  margin-left: auto;
  font-size: 11px;
  color: #f53f3f;
  white-space: nowrap;
}
.channel-status.online {
  color: #00b42a;
}

.directory-panel {
  display: flex;
  flex-direction: column;
  width: 240px;
  min-width: 240px;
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
.directory-device-switch {
  display: inline-flex;
  gap: 5px;
  align-items: center;
  padding: 0 2px;
  font-size: 11px;
  color: var(--uvp-text-tertiary);
  cursor: pointer;
  user-select: none;
}
.directory-device-switch:hover {
  color: var(--uvp-text-primary);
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
.directory-switch {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 2px;
  padding: 2px;
  margin: 10px 12px 8px;
  background: var(--uvp-list-toolbar-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 6px;
}
.directory-switch button {
  position: relative;
  display: inline-flex;
  gap: 3px;
  align-items: center;
  justify-content: center;
  min-width: 0;
  height: 28px;
  padding: 0 3px;
  font-size: 11px;
  color: var(--uvp-text-tertiary);
  cursor: pointer;
  background: transparent;
  border: 1px solid transparent;
  border-radius: 4px;
  transition:
    color 0.15s ease,
    background 0.15s ease,
    border-color 0.15s ease,
    box-shadow 0.15s ease;
}
.directory-switch button > svg {
  flex: 0 0 auto;
}
.directory-switch button:hover:not(.active) {
  color: var(--uvp-text-primary);
  background: var(--uvp-sidebar-active-bg);
}
.directory-switch button:focus-visible {
  outline: 2px solid var(--uvp-brand);
  outline-offset: 1px;
}
.directory-switch button.active {
  font-weight: 650;
  color: var(--uvp-brand-strong, var(--uvp-brand));
}
.directory-search {
  display: flex;
  gap: 7px;
  align-items: center;
  height: 32px;
  min-height: 32px;
  padding: 0 9px;
  margin: 0 12px 8px;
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
:global(body[arco-theme="dark"] .directory-tree-wrap.arco-spin .arco-spin-mask) {
  background-color: rgb(16 25 35 / 78%) !important;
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
.twist-button {
  flex: 0 0 22px;
  width: 22px;
  height: 22px;
  transition: transform 0.15s ease;
}
.twist-button.expanded {
  transform: rotate(90deg);
}
.twist-button.hidden {
  visibility: hidden;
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
.directory-device-node {
  gap: 7px;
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
:global(body[arco-theme="dark"] .directory-panel .device-node-icon.online) {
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
  display: inline-flex;
  justify-content: flex-end;
  min-width: 32px;
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  color: var(--uvp-text-tertiary);
  text-align: right;
}
.node-online-count {
  font-weight: 600;
  color: #158052;
}
:global(body[arco-theme="dark"] .directory-panel .node-online-count) {
  color: #86efac;
}

/* 设备行比目录行矮一档（10px 字号），必须写在 .node-count 之后才能覆盖它的
   min-width / font-size —— 单类名同权重时后者胜出，写前面等于没写。 */
.device-node-count {
  flex: 0 0 auto;
  min-width: 26px;
  font-size: 10px;
}
.directory-empty {
  display: grid;
  place-items: center;
  min-height: 120px;
  font-size: 12px;
  color: var(--uvp-text-tertiary);
}
.spin {
  transform-origin: center;

  /* 0.7s 一圈：配合刷新时最短 600ms 的可见时长，至少能看出「转了将近一整圈」。
     0.9s 那种慢转会让人以为动画卡住了。 */
  animation: directory-spin 0.7s linear infinite;
}

@keyframes directory-spin {
  to {
    transform: rotate(360deg);
  }
}

@media (width <= 900px) {
  .directory-panel {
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
