import type { DirectoryNode } from "./api";

export type DirectoryView = "administrative" | "department" | "business";

export interface DirectoryState {
  view: DirectoryView;
  selectedKey: Record<DirectoryView, string | null>;
  expandedKeys: Record<DirectoryView, string[]>;
  treeKeyword: string;
  listReset: { page: 1; clearSelection: true };
}

const directoryViewStorageKey = "uvp.gb28181.device-mgmt.directory-view";
/**
 * 「目录树里是否显示设备节点」的偏好（开关默认打开 = 与历史行为一致）。
 *
 * 刻意只存浏览器本地：这是「个人看屏幕」的偏好（大屏想全看、笔记本想收起来），
 * 不同机器本来就该不一样，走账号级反而会互相打架；与目录类型偏好同一套做法。
 */
const directoryDeviceNodesStorageKey = "uvp.gb28181.device-mgmt.directory-device-nodes";
type DirectoryViewStorage = Pick<Storage, "getItem" | "setItem">;

function browserStorage(): DirectoryViewStorage | undefined {
  if (typeof window === "undefined") return undefined;
  try {
    return window.localStorage;
  } catch {
    return undefined;
  }
}

export function normalizeDirectoryView(value: string | null | undefined): DirectoryView {
  return value === "department" || value === "business" ? value : "administrative";
}

export function readDirectoryViewPreference(storage = browserStorage()): DirectoryView {
  try {
    return normalizeDirectoryView(storage?.getItem(directoryViewStorageKey));
  } catch {
    return "administrative";
  }
}

export function persistDirectoryViewPreference(view: DirectoryView, storage = browserStorage()): void {
  try {
    storage?.setItem(directoryViewStorageKey, view);
  } catch {
    // Storage may be unavailable in restricted browser contexts; the current view still works.
  }
}

// ⛔ 只有显式存了 "0" 才算关闭：没这个键（老用户/首次访问）或值被写坏都按「显示」处理，
// 否则升级后会有人莫名其妙看不到设备，还以为设备丢了。
export function readDirectoryDeviceNodesPreference(storage = browserStorage()): boolean {
  try {
    return storage?.getItem(directoryDeviceNodesStorageKey) !== "0";
  } catch {
    return true;
  }
}

export function persistDirectoryDeviceNodesPreference(visible: boolean, storage = browserStorage()): void {
  try {
    storage?.setItem(directoryDeviceNodesStorageKey, visible ? "1" : "0");
  } catch {
    // 同 view 偏好：受限浏览器里存不下也不影响当前会话，只是下次进来回到默认。
  }
}

export function createDirectoryState(view: DirectoryView = readDirectoryViewPreference()): DirectoryState {
  return {
    view,
    selectedKey: { administrative: null, department: null, business: null },
    expandedKeys: { administrative: [], department: [], business: [] },
    treeKeyword: "",
    listReset: { page: 1, clearSelection: true }
  };
}

export function switchDirectoryView(state: DirectoryState, view: DirectoryView): DirectoryState {
  return { ...state, view, listReset: { page: 1, clearSelection: true } };
}

export function selectDirectory(state: DirectoryState, key: string | null): DirectoryState {
  return {
    ...state,
    selectedKey: { ...state.selectedKey, [state.view]: key },
    listReset: { page: 1, clearSelection: true }
  };
}

// 标准省市县仍是 area，是否包含下级通道由后端标记，不能从树的叶子推断。
export function isReportedArea(node: DirectoryNode | null): boolean {
  return node?.type === "reported_area" || node?.meta?.reported === "true";
}

export function directoryQuery(state: DirectoryState): { directoryView?: DirectoryView; directoryKey?: string } {
  const key = state.selectedKey[state.view];
  if (key) return { directoryView: state.view, directoryKey: key };
  // 业务目录为空时仍要把视图带给后端：空 key 表示没有匹配分组，不能退化成全量通道查询。
  return state.view === "business" ? { directoryView: "business" } : {};
}

export function findDirectoryNode(nodes: DirectoryNode[], key: string | null): DirectoryNode | null {
  if (!key) return null;
  for (const node of nodes) {
    if (node.key === key) return node;
    const child = findDirectoryNode(node.children || [], key);
    if (child) return child;
  }
  return null;
}
