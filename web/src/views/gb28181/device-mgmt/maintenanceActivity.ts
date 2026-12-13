import { reactive } from "vue";
import {
  listFirmwareUpgrades,
  listMaintenanceOperations,
  type DeviceOperationResult,
  type MaintenanceOperation,
  type UpgradeOperation
} from "./api";

type Action = "reboot" | "upgrade";
type Reboot = DeviceOperationResult | MaintenanceOperation;
interface Activity {
  reboot?: Reboot;
  upgrade?: UpgradeOperation;
  uncertain?: Action;
  /**
   * 用户已明确核对过「结果未知」的那次升级（operationId）。
   * 记在这里是为了让刷新回来的同一条记录不再把升级锁死 ——
   * 结果未知不等于设备没升级，也不等于永远不能再升级，
   * 但"要不要接着升"必须由人点一下确认，不能让刷新自动放行。
   */
  acknowledgedUpgradeId?: string;
  loading: boolean;
  error: boolean;
  revision: number;
}

export function isRebootPending(operation?: Reboot) {
  return (
    !!operation &&
    (["queued", "pending", "accepted"].includes(operation.status || "") ||
      (operation.status === "sent" && operation.responseRequired === true))
  );
}
export function isUpgradeUnresolved(operation?: UpgradeOperation) {
  return !!operation && ["queued", "sent", "accepted", "unknown"].includes(operation.status);
}
/** 这条"结果未知"的升级是否已被人确认过（确认后不再阻塞新的升级）。 */
function isAcknowledged(state: Activity) {
  return !!state.acknowledgedUpgradeId && state.upgrade?.operationId === state.acknowledgedUpgradeId;
}

// Page-owned state: closing a dialog does not change an operation's lifetime.
export function createMaintenanceActivity(api = { listFirmwareUpgrades, listMaintenanceOperations }) {
  const devices = reactive<Record<number, Activity>>({});
  const get = (id: number) => devices[id] ?? (devices[id] = { loading: false, error: false, revision: 0 });
  const rememberUpgrade = (id: number, operation: UpgradeOperation) => {
    const state = get(id);
    state.revision += 1;
    state.upgrade = operation;
    if (state.uncertain === "upgrade") state.uncertain = undefined;
  };
  const rememberReboot = (id: number, operation: Reboot) => {
    const state = get(id);
    state.revision += 1;
    state.reboot = operation;
    if (state.uncertain === "reboot") state.uncertain = undefined;
  };
  const markUncertain = (id: number, action: Action) => {
    const state = get(id);
    state.revision += 1;
    state.uncertain = action;
  };
  /** 人已去记录里核对过结果未知的那次升级，允许重新发起升级。 */
  const acknowledgeUpgrade = (id: number) => {
    const state = get(id);
    state.revision += 1;
    state.acknowledgedUpgradeId = state.upgrade?.operationId || "";
    if (state.uncertain === "upgrade") state.uncertain = undefined;
  };
  async function refresh(id: number) {
    const state = get(id);
    if (state.loading) return false;
    state.loading = true;
    const revision = state.revision;
    try {
      const [reboots, upgrades] = await Promise.all([
        api.listMaintenanceOperations(id, { page: 1, pageSize: 100 }),
        api.listFirmwareUpgrades(id, { page: 1, pageSize: 100 })
      ]);
      if (reboots.code !== 0 || upgrades.code !== 0 || !reboots.data || !upgrades.data)
        throw new Error("Maintenance query failed");
      if (revision !== state.revision) return false;
      const rebootRows = reboots.data.list || [];
      const upgradeRows = upgrades.data.list || [];
      state.reboot = rebootRows.find(row => row.operationId === state.reboot?.operationId) ?? state.reboot;
      state.upgrade = upgradeRows.find(row => row.operationId === state.upgrade?.operationId) ?? state.upgrade;
      state.reboot = rebootRows.find(isRebootPending) ?? state.reboot;
      state.upgrade =
        upgradeRows.find(row => isUpgradeUnresolved(row) && row.operationId !== state.acknowledgedUpgradeId) ?? state.upgrade;
      state.error = false;
      return true;
    } catch {
      if (revision === state.revision) state.error = true;
      return false;
    } finally {
      state.loading = false;
    }
  }
  function reason(id: number, action: Action) {
    const state = devices[id];
    if (!state) return "";
    if (state.loading) return "正在核查设备维护状态，请稍候。";
    if (state.error) return "未能核查维护状态，请关闭后重新打开重试。";
    if (state.uncertain) return "上一次请求结果未知，请先核对维护记录，暂不要重复操作。";
    if (action === "reboot" && isUpgradeUnresolved(state.upgrade) && !isAcknowledged(state))
      return "升级任务尚未确认完成，暂不能重启设备。";
    if (isRebootPending(state.reboot)) return "设备重启请求处理中，暂不能发起新的维护操作。";
    if (action === "upgrade" && isUpgradeUnresolved(state.upgrade) && !isAcknowledged(state))
      return "已有升级任务尚未确认完成，请查看当前任务或维护记录。";
    return "";
  }
  function label(id: number) {
    const state = devices[id];
    if (!state) return "";
    // 「结果未知」不再在设备卡片上挂提示条：这类状态的入口收敛到「固件升级」弹窗里
    // （弹窗里能看记录、也能确认后重新发起），卡片上只提示真正在跑的任务。
    if (isUpgradeUnresolved(state.upgrade) && state.upgrade?.status !== "unknown") return "升级处理中";
    if (isRebootPending(state.reboot)) return "重启请求处理中";
    return "";
  }
  /** 这台设备身上还有需要静默跟进的维护任务（含结果未知 —— 它仍可能被设备后续回报改写）。 */
  function isTracked(id: number) {
    const state = devices[id];
    return !!state && Boolean(state.upgrade || state.reboot);
  }
  function acknowledgedUpgradeId(id: number) {
    return devices[id]?.acknowledgedUpgradeId || "";
  }
  return {
    devices,
    get,
    refresh,
    rememberUpgrade,
    rememberReboot,
    markUncertain,
    acknowledgeUpgrade,
    reason,
    label,
    isTracked,
    acknowledgedUpgradeId
  };
}
