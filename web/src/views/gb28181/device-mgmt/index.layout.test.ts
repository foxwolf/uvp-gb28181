import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";

import { hasMarkup, hasRuleBlock, ruleBlocks, squash } from "@/test/source-assert";

const source = readFileSync(resolve(process.cwd(), "src/views/gb28181/device-mgmt/index.vue"), "utf8");

/**
 * 数「操作」列一排最多能有几个动作。
 * ⚠️ 通道表里有一个动作不在本页 markup 里 —— 分享入口由 ChannelVideoShareControl 渲染
 * （mode="action" 时输出一个 `uvp-table-action--share` 链接），只数类名会少数一个，
 * 于是列宽守卫会误判「够宽」。
 */
function rowActionCount(column: string) {
  const rendered = (column.match(/uvp-table-action--/g) || []).length;
  return rendered + (column.includes('mode="action"') ? 1 : 0);
}

describe("device management toolbar layout", () => {
  it("omits the talk audio codec from device forms and save requests", () => {
    expect(source).not.toContain('field="talkAudioCodec"');
    expect(source).not.toMatch(/\btalkAudioCodec\s*:/);
  });

  it("opens the shared playback console instead of mounting a route-local player", () => {
    expect(source).toContain('import { usePlaybackConsoleStore } from "@/store/modules/playback-console"');
    expect(source).toContain("playbackConsole.open(record);");
    expect(source).not.toContain("<PlayConsoleLinked");
  });

  it("uses one workspace-wide toolbar before the catalog and content panes", () => {
    const toolbarIndex = source.indexOf('class="workspace-toolbar"');
    const catalogIndex = source.indexOf('class="catalog-pane"');
    const contentIndex = source.indexOf('class="content-pane"');

    expect(toolbarIndex).toBeGreaterThan(-1);
    expect(toolbarIndex).toBeLessThan(catalogIndex);
    expect(toolbarIndex).toBeLessThan(contentIndex);
    expect(source).not.toContain('class="device-stats-zone"');
    expect(source).not.toContain('class="snow-fill-inner device-mgmt-page"');
    expect(source).not.toContain('class="content-topbar"');
    expect(source).not.toContain('class="main-head"');
  });

  it("removes unused controls and names the view buttons", () => {
    expect(source).not.toContain("<SlidersHorizontal");
    expect(source).not.toContain("<Settings2");
    expect(source).not.toContain("<Download");
    expect(source).toContain(':aria-label="`${item.label}视图`"');
    expect(source).toContain(':aria-pressed="viewMode === item.value"');
  });

  it("keeps status beside the right-aligned action group", () => {
    const statusIndex = source.indexOf('class="device-stats"');
    const actionsIndex = source.indexOf('class="toolbar-actions"');

    expect(statusIndex).toBeGreaterThan(-1);
    expect(actionsIndex).toBeGreaterThan(-1);
    expect(statusIndex).toBeLessThan(actionsIndex);
    for (const control of ['class="cmdk"', 'class="view-switch"', "create-device-btn", "refresh-control", "status-select"]) {
      expect(source.indexOf(control)).toBeGreaterThan(actionsIndex);
    }
    expect(source).toContain(".workspace-toolbar :deep(.uvp-search-panel__fields)");
    expect(source).toContain("flex: 1 1 100%;");
  });

  it("orders toolbar controls by usage frequency", () => {
    const controls = ['class="view-switch"', 'class="cmdk"', "status-select", "refresh-control", "create-device-btn"];
    const positions = controls.map(control => source.indexOf(control));

    expect(positions.every(position => position > -1)).toBe(true);
    expect(positions).toEqual([...positions].sort((left, right) => left - right));
    expect(source).not.toContain("order: 10;");
  });

  it("uses the outer page shell as the only workspace surface", () => {
    const workspaceRule = source.match(/\.workspace\s*\{([^}]*)\}/)?.[1] || "";
    const toolbarSurfaceRule = source.match(/\.workspace-toolbar :deep\(\.uvp-search-panel__surface\)\s*\{([^}]*)\}/)?.[1] || "";
    const paneRule = source.match(/\.catalog-pane,\s*\.content-pane\s*\{([^}]*)\}/)?.[1] || "";
    const catalogRule = source.match(/\.catalog-pane\s*\{([^}]*)\}/)?.[1] || "";

    expect(workspaceRule).toContain("gap: 0;");
    expect(toolbarSurfaceRule).toContain("background: transparent;");
    expect(toolbarSurfaceRule).toContain("border-radius: 0;");
    expect(toolbarSurfaceRule).toContain("box-shadow: none;");
    expect(paneRule).not.toContain("background:");
    expect(paneRule).not.toContain("border-radius:");
    expect(paneRule).not.toContain("box-shadow:");
    expect(catalogRule).toContain("border-right: 1px solid var(--uvp-panel-border);");
  });

  it("keeps device and channel lists available while exposing device context actions", () => {
    expect(source).toContain("<DirectoryPanel");
    expect(source).toContain('@device-select="onDirectoryDeviceSelect"');
    expect(source).not.toContain("<DeviceTreePanel");
    expect(source).not.toContain('class="navigation-tabs"');
    expect(source).not.toContain("DeviceBatchManager");
    expect(source).toContain('class="segmented asset-kind-switch"');
    expect(source).toContain('data-asset-kind="device"');
    expect(source).toContain('data-asset-kind="channel"');
    expect(source).toContain(':data="devices"');
    expect(source).toContain(':data="channels"');
    expect(source).toContain('title="所属设备"');
    for (const action of [
      "openDevice",
      "handleRefreshDeviceCatalog",
      "openStatusEvents",
      "openSubscriptionManager",
      "openEditDeviceModal",
      // ⛔ 2026-11-04：设备头「更多」下拉里的删除项仍然只能弹窗 —— doption 一点下拉就收起，
      //   挂在它身上的 a-popconfirm 会随之卸载。所以这里钉的是弹窗入口
      //   requestDeleteDeviceFromMenu，而不是执行函数 handleDeleteDevice（后者的气泡入口
      //   在表格行内与卡片按钮上，由各页面自己的用例覆盖）。
      "requestDeleteDeviceFromMenu"
    ]) {
      expect(source).toContain(`${action}(selectedDevice)`);
    }
  });

  // 2026-12-11：「所属设备」只显示 20 位编码老板认不出是哪台设备 ⇒ 上面加设备名，编码留下面。
  // 名称可能为空（设备行被删/共享未同步），这时必须回退显示编码，不能留空白格。
  it("shows the owning device name above its code in the channel table", () => {
    const flat = squash(source);
    const columnStart = flat.indexOf('title="所属设备"');
    expect(columnStart).toBeGreaterThan(-1);
    const column = flat.slice(columnStart, flat.indexOf("</a-table-column>", columnStart));
    expect(column).toContain("code-cell");
    expect(column).toContain("channelDeviceNameText(record)");
    expect(column).toContain("record.deviceId");

    // 卡片与详情抽屉同一口径：都走 channelDeviceNameText，别再各写一套回退链。
    const cardStart = flat.indexOf("所属设备</span", columnStart);
    expect(cardStart).toBeGreaterThan(-1);
    expect(flat.slice(cardStart, cardStart + 400)).toContain("channelDeviceNameText(item)");
    expect(source).toContain("channelDeviceNameText(channelDetail)");
  });

  it("sizes both action columns for every action they can render at once", () => {
    const flat = squash(source);

    // 2026-12-11 起行内只留高频动作（通道「直播中」会多出一个「停止」），其余都在「更多」菜单里；
    // 列宽不够时那一行的按钮会溢出单元格、被表格右缘裁掉，并让该行看起来与表头「错位」。
    for (const dataSource of [':data="channels"', ':data="devices"']) {
      const tableStart = flat.indexOf(dataSource);
      const tableEnd = flat.indexOf("</a-table>", tableStart);
      expect(tableStart).toBeGreaterThan(-1);
      expect(tableEnd).toBeGreaterThan(tableStart);

      const table = flat.slice(tableStart, tableEnd);
      const columnStart = table.indexOf('title="操作"');
      expect(columnStart).toBeGreaterThan(-1);
      const column = table.slice(columnStart, table.indexOf("</a-table-column>", columnStart));

      const actionCount = rowActionCount(column);
      const width = Number(column.match(/:width="(\d+)"/)?.[1]);
      // 单个动作 50px(内边距 4+4、图标 13、图标与文字间隙 3、两个汉字 26)+ 动作间 1px gap
      // + 单元格左右各 16px 内边距
      const required = actionCount * 50 + (actionCount - 1) + 32;

      expect(actionCount).toBeGreaterThan(0);
      expect(width).toBeGreaterThanOrEqual(required);
    }
  });

  it("centers both action columns so the gaps on either side stay symmetric", () => {
    // ⛔ 契约：操作列必须 align="center"（全仓列表页主流写法）。
    //   `.uvp-table-actions` 是 inline-flex，只在自己盒子内居中；单元格默认左对齐 ⇒
    //   列宽 400/420 而按钮组只有 ~350，整组贴左、右侧空出一大截
    //   （2026-11-04 老板截图指出"全部居左了"）。
    const flat = squash(source);

    for (const dataSource of [':data="channels"', ':data="devices"']) {
      const tableStart = flat.indexOf(dataSource);
      const tableEnd = flat.indexOf("</a-table>", tableStart);
      expect(tableStart).toBeGreaterThan(-1);
      expect(tableEnd).toBeGreaterThan(tableStart);

      const table = flat.slice(tableStart, tableEnd);
      const columnStart = table.indexOf('title="操作"');
      expect(columnStart).toBeGreaterThan(-1);
      const column = table.slice(columnStart, table.indexOf("</a-table-column>", columnStart));

      expect(column, `${dataSource} 的操作列要居中`).toContain('align="center"');
    }
  });

  it("only pins the action column when the table viewport is wide enough", () => {
    // ⛔ 固定列会「永久吃掉」一块可视宽度：操作列要 400/420px，容器一窄，
    //   中间的「流传输模式 / 播放码流」等列就被压在固定列底下，横滚也像"没这列"
    //   （2026-11-04 老板反馈"表格模式怎么没有流传输模式的选择，卡片上就有"）。
    //   所以固定与否必须跟着容器宽度走，不许写死 fixed="right"。
    expect(source).not.toMatch(/title="操作"[^>]*fixed="right"/);
    expect(source.match(/:fixed="stickTableActions \? 'right' : ''"/g)).toHaveLength(2);
    expect(source).toContain("const stickTableActions = computed(() => tableViewWidth.value >= 900)");
    expect(source).toContain('ref="tableViewRef"');
  });

  it("keeps the double-click drilldown free of any floating hint", () => {
    // 2026-10-05 老板要求去掉设备列表上跟随光标的「双击进入通道」浮层。
    // 双击下钻本身保留(onDeviceDblclick 仍在),这里钉住"不要再挂回来"。
    expect(source).not.toContain("DrilldownHint");
    expect(source).not.toContain("drilldown-hint");
    expect(source).not.toContain("双击进入通道");
    expect(source).not.toContain("@mousemove=");
    expect(source).not.toContain("@mouseleave=");
  });

  it("keeps offline channel snapshots at normal color and opacity", () => {
    expect(source).not.toContain(".channel-snapshot.offline { color: var(--uvp-text-tertiary); opacity: 0.72; }");
    expect(source).not.toContain("filter: grayscale(1);");
    expect(source).not.toContain(".channel-snapshot.offline .channel-snapshot-image");
  });

  it("refreshes overwritten snapshot files when snapshotAt changes", () => {
    expect(source).toContain("function snapshotImageUrl");
    expect(source).toContain("snapshotAt");
    expect(source).toContain(':src="snapshotImageUrl(record)"');
    expect(source).toContain(':src="snapshotImageUrl(item)"');
    expect(source).not.toContain(':src="record.snapshotUrl"');
    expect(source).not.toContain(':src="item.snapshotUrl"');
  });

  it("opens the shared SIP viewer without starting a capture task", () => {
    expect(source).toContain("useSipConsoleStore");
    expect(source).toContain("openDeviceSipLog(record)");
    expect(source).toContain("openDeviceSipLog(item)");
    expect(source).toContain("openDeviceSipLog(selectedDevice)");
    expect(source).not.toContain("启动 SIP 诊断窗口");
    expect(source).not.toContain("startDeviceTraceCapture");
    expect(source).not.toContain("traceCaptureStarting");
    expect(source).not.toContain("trace-capture-action");
    expect(source).not.toContain("icon-btn.trace-capture");
  });

  it("uses a control icon for the channel operation entry instead of the generic more icon", () => {
    const flat = squash(source);

    // 通道表格：2026-12-11 起「操作」收进了行内「更多」菜单，但它仍是「通道配置」这个具体动作，
    // ⛔ 图标必须还是摇杆(Joystick)、文案点明「通道配置」，不能退化成通用「更多」那种三点图标 ——
    //    否则菜单里会出现一条含义不明的项。
    const tableAnchor = flat.indexOf("openChannelOperations(record)");
    expect(tableAnchor).toBeGreaterThan(-1);
    const tableStart = flat.lastIndexOf("<a-doption", tableAnchor);
    const tableAction = flat.slice(tableStart, flat.indexOf("</a-doption>", tableStart));
    expect(tableAction).toContain("<Joystick");
    expect(tableAction).not.toContain("MoreHorizontal");
    expect(tableAction).toContain("通道配置");

    // 通道卡片：「通道操作」那颗图标按钮
    const cardAnchor = flat.indexOf('aria-label="通道操作"');
    expect(cardAnchor).toBeGreaterThan(-1);
    const cardStart = flat.lastIndexOf("<button", cardAnchor);
    const cardButton = flat.slice(cardStart, flat.indexOf("</button>", cardStart));
    expect(cardButton).toContain("<Joystick");
    expect(cardButton).not.toContain("MoreHorizontal");
  });

  it("edits the device alias, media node and protocol without overriding reported hardware metadata", () => {
    const modalStart = source.indexOf("<!-- 编辑设备 Modal -->");
    const modalEnd = source.indexOf("<!-- 编辑通道 Modal -->", modalStart);
    const modal = source.slice(modalStart, modalEnd);

    expect(modal).toContain('field="zlmNodeId" label="ZLM 节点"');
    expect(modal).toContain(':loading="zlmNodesLoading"');
    expect(source).toContain('value: 0, label: "自动调度"');
    expect(modal).not.toContain('field="manufacturer"');
    expect(modal).not.toContain('field="model"');
    expect(modal).not.toContain('field="firmware"');
    expect(source).toContain("listZLMNodes");
    expect(source).toContain("zlmNodesError");
  });

  it("lays out the device editor in two columns with a full-width password field", () => {
    const modal = source.split("<!-- 编辑设备 Modal -->")[1]?.split("<!-- 编辑通道 Modal -->")[0] || "";

    expect(modal).toContain('class="edit-device-form"');
    expect(modal).toContain('class="edit-device-password"');
    expect(hasRuleBlock(source, ".edit-device-form", "grid-template-columns: repeat(2, minmax(0, 1fr));")).toBe(true);
  });

  it("exposes separate device maintenance actions in the selected device context", () => {
    for (const component of ["DeviceRebootDialog", "DeviceFirmwareUpgradeDialog", "DeviceMaintenanceRecordsDialog"]) {
      expect(source).toContain(component);
    }
    expect(source).not.toContain("DeviceMaintenanceDialog");
    expect(source).not.toContain("DeviceFirmwareUpgradeDrawer");
    expect(source).toContain("DeviceMaintenanceRecordsDialog");
    expect(source).not.toContain("DeviceMaintenanceRecordsDrawer");
    for (const target of ["selectedDevice"]) {
      expect(source).toContain(`openDeviceUpgrade(${target})`);
      expect(source).toContain(`openDeviceReboot(${target})`);
      expect(source).toContain(`openMaintenanceRecords(${target})`);
    }
    const detailStart = source.indexOf("drawerTarget?.type === 'device' && deviceDetail");
    const detailEnd = source.indexOf("</a-drawer>", detailStart);
    const detail = source.slice(detailStart, detailEnd);
    expect(detail).not.toContain("openDeviceUpgrade");
    expect(detail).not.toContain("openDeviceReboot");
    expect(detail).not.toContain("openMaintenanceRecords");
    expect(source).toContain('v-model:visible="upgradeVisible"');
    expect(source).toContain("<DeviceFirmwareUpgradeDialog");
    expect(source).toContain('v-model:visible="rebootVisible"');
    expect(source).toContain('v-model:visible="recordsVisible"');
    expect(source).toContain("<DeviceMaintenanceRecordsDialog");
    expect(source).toContain("<a-modal");

    const playback = readFileSync(resolve(process.cwd(), "src/views/gb28181/components/PlayConsoleLinked.vue"), "utf8");
    expect(playback).not.toContain("远程重启父设备");
    expect(playback).not.toContain("runAdvancedAction('teleboot')");
  });
});

describe("map channel card actions", () => {
  const ACTION_VARIANTS = ["play", "trajectory", "location", "detail"] as const;
  const TINTED = ["trajectory", "location", "detail"] as const;

  it("gives every card action its own color instead of four identical white buttons", () => {
    const colors = new Set<string>();
    for (const variant of ACTION_VARIANTS) {
      expect(hasRuleBlock(source, `:deep(.map-channel-card__action--${variant})`, "color:", "background:")).toBe(true);
      const block = ruleBlocks(source, `:deep(.map-channel-card__action--${variant})`).join(" ");
      colors.add(/color:\s*([^;]+);/.exec(block)?.[1] ?? "");
    }
    expect(colors.size).toBe(ACTION_VARIANTS.length);

    // 只有主行动「播放视频」允许用实心底色，另外三颗必须是同色低透明底（四块饱和色并排像调色板）
    expect(hasRuleBlock(source, ":deep(.map-channel-card__action--play)", "background: var(--uvp-solid-bg")).toBe(true);
    for (const variant of TINTED) {
      expect(ruleBlocks(source, `:deep(.map-channel-card__action--${variant})`).join(" ")).toContain("rgb(");
    }
  });

  it("greys out every no-permission action again, because the variant color beats the generic :disabled rule", () => {
    // ⛔ 踩过：`.map-channel-card__action:disabled` 只改了文字色，而被 `--trajectory/--location/--detail`
    //    这类按类写的配色覆盖 ⇒ 没权限的按钮还是彩色的，看着像能点。必须逐个显式补。
    for (const variant of TINTED) {
      expect(hasRuleBlock(source, `:deep(.map-channel-card__action--${variant}:disabled)`, "color: #c9cdd4")).toBe(true);
      expect(hasRuleBlock(source, `:deep(.map-dark .map-channel-card__action--${variant}:disabled)`, "color: #5c6675")).toBe(
        true
      );
    }
  });

  it("pulls the popup close button off the card corner so it stops covering the channel name", () => {
    const closeButton = ruleBlocks(source, ":deep(.maplibregl-popup-close-button)").join(" ");
    expect(closeButton).toContain("top:");
    expect(closeButton).toContain("right:");
    expect(closeButton).toContain("width:");
    // 标题一侧留出让位空间，否则长通道名会钻到 × 底下
    expect(hasRuleBlock(source, ":deep(.map-channel-card__head)", "padding-right:")).toBe(true);
  });

  it("replaces the UA focus ring with the project focus ring on the raw card buttons", () => {
    // 这四颗是原生 <button>，不处理就是浏览器的 1px 默认焦点环（深色卡片上像没擦干净的描边）
    expect(hasRuleBlock(source, ":deep(.map-channel-card__action:focus)", "outline: none")).toBe(true);
    expect(hasRuleBlock(source, ":deep(.map-channel-card__action:focus-visible)", "outline: 2px solid var(--uvp-brand")).toBe(
      true
    );
  });
});

describe("map live video card", () => {
  it("keeps live video on the map instead of a half-screen modal", () => {
    // ⛔ 别再退回 `a-modal` + 960px：那一屏正是"点了播放就看不见地图"，而看视频的人往往
    //    还要在地图上找下一个点位。小窗形态（贴点位、随地图平移）才是这一屏该有的。
    expect(source).not.toContain("map-video-modal");
    expect(source).not.toContain('class="map-video-body"');
    expect(source).toContain('class="map-video-card"');
  });

  it("teleports the card into the popup instead of stuffing DOM into MapLibre by hand", () => {
    // MapLibre 只认 DOM 节点：直接把 PlayWindow 塞进 setDOMContent 会变成无主节点
    // （props 不更新、也不会走 unmount ⇒ 播放器实例泄漏）。
    expect(hasMarkup(source, '<Teleport v-if="videoPopupHost" :to="videoPopupHost">')).toBe(true);
  });

  it("keeps the disabled look on the two solid actions in dark mode too", () => {
    // ⛔ `:deep(.map-dark .x--play)` 与 `:deep(.x--play:disabled)` 同优先级（都是 3 个类级
    //    选择器），深色块写在后面 ⇒ 深色实心蓝会把浅色禁用灰盖掉，
    //    表现是"离线/无权限时按钮还是亮蓝色、看着能点"。
    for (const variant of ["play", "console"]) {
      expect(hasRuleBlock(source, `:deep(.map-dark .map-channel-card__action--${variant}:disabled)`, "color: #5c6675")).toBe(
        true
      );
    }
    for (const variant of ["console", "stop"]) {
      expect(hasRuleBlock(source, `:deep(.map-channel-card__action--${variant})`, "color:", "background:")).toBe(true);
    }
  });
});

describe("名称/编号合并 + 操作列收进「更多」", () => {
  // 老板 2026-12-11：「操作列按钮太多，占用的宽度太宽了，想把它们收进去。
  //   『维护』也别叫维护了，改成『更多』吧，把一些不常用的按钮收进『更多』里边」
  // +「把设备名称和设备编号放到一列里边吧，通道和设备都需要处理一下」。
  const flat = squash(source);
  const tableOf = (dataSource: string) => {
    const start = flat.indexOf(dataSource);
    expect(start).toBeGreaterThan(-1);
    return flat.slice(start, flat.indexOf("</a-table>", start));
  };

  it("merges name and code into one two-line cell for both tables", () => {
    const deviceTable = tableOf(':data="devices"');
    const channelTable = tableOf(':data="channels"');

    expect(deviceTable).toContain('title="设备名称/编号"');
    expect(deviceTable).not.toContain('title="设备编号"');
    expect(deviceTable).not.toContain('title="设备名称"');
    expect(channelTable).toContain('title="通道名称/编号"');
    expect(channelTable).not.toContain('title="通道编号"');
    expect(channelTable).not.toContain('title="通道名称"');

    // 两行堆叠（上面名称、下面编号），别退化成「名称（编号）」拼一行 —— 拼一行长名字会把编号挤没。
    for (const table of [deviceTable, channelTable]) {
      expect(table).toContain('class="code-cell"');
      expect(table).toContain("cell-primary");
      expect(table).toContain("code-sub");
    }
  });

  it("keeps both action columns narrow", () => {
    // 收窄前是 420 / 390：一列占掉小半屏，右边内容全被压在固定列底下。
    // 上限按这一排**最多能同时出现几个动作**给（都是实测值 + 一点余量）：
    //   4 个动作 280；加「分享」（第 5 个，按需出现）300；
    //   再按老板要求把「录像查询」从菜单提回行内（第 6 个）340。
    // ⛔ 别再随手往上加：加宽之前先问「能不能收进更多菜单」。
    const caps: Record<number, number> = { 4: 280, 5: 300, 6: 340 };
    for (const dataSource of [':data="devices"', ':data="channels"']) {
      const table = tableOf(dataSource);
      const width = Number(table.match(/title="操作"[^>]*:width="(\d+)"/)?.[1]);
      expect(width, `${dataSource} 操作列宽度没解析到`).toBeGreaterThan(0);

      const columnStart = table.indexOf('title="操作"');
      const column = table.slice(columnStart, table.indexOf("</a-table-column>", columnStart));
      const actionCount = rowActionCount(column);
      const cap = caps[actionCount];
      expect(cap, `${dataSource} 操作列动作数变成 ${actionCount} 个，先补 cap 再谈宽度`).toBeTruthy();
      expect(width, `${dataSource} 操作列 ${actionCount} 个动作还是太宽（≤${cap}）`).toBeLessThanOrEqual(cap);
    }
  });

  it("renames 维护 to 更多 and moves the low-frequency actions inside", () => {
    const deviceTable = tableOf(':data="devices"');
    const channelTable = tableOf(':data="channels"');

    expect(deviceTable).toContain("<span>更多</span>");
    expect(deviceTable).not.toContain("<span>维护</span>");
    // 设备：订阅 / 编辑 / 删除 + 维护三项都进菜单
    for (const label of ["订阅管理", "编辑设备", "删除设备"]) {
      expect(deviceTable, `设备「更多」菜单缺 ${label}`).toContain(label);
    }
    expect(deviceTable).toContain("<DeviceMaintenanceMenu");

    // 通道：通道配置（原「操作」）/ 编辑 / 删除 进菜单。
    // ⚠️ 录像查询 2026-12-11 已按老板要求提回行内，别又把它塞回菜单（见下面独立用例）。
    for (const label of ["通道配置", "编辑通道", "删除通道"]) {
      expect(channelTable, `通道「更多」菜单缺 ${label}`).toContain(label);
    }
  });

  it("keeps 录像查询 inline instead of inside the 更多 menu", () => {
    // 老板 2026-12-11：「通道操作列帮我把录像查询放出来不要收进更多」——
    // 查历史录像是排查时的第一跳，藏在两层菜单里要多点一次。
    const channelTable = tableOf(':data="channels"');
    const menuStart = channelTable.indexOf("#content");
    const dropdown = channelTable.slice(menuStart);

    expect(channelTable).toContain("uvp-table-action--record");
    expect(hasMarkup(channelTable.slice(0, menuStart), "<span>录像查询</span>")).toBe(true);
    // 菜单里不许再有第二份（两份会让人以为菜单里的才是「正式入口」）
    expect(menuStart).toBeGreaterThan(-1);
    expect(dropdown).not.toContain("录像查询");
    // 权限不够时置灰，不藏起来；不再按通道类型限制（平台已解除类型限制）。
    expect(channelTable).toContain(':disabled="!canQueryDeviceRecords"');
  });

  it("confirms menu-driven deletes through a modal instead of a row popconfirm", () => {
    // ⛔ 删除从行内链接改成菜单项后，行内 popconfirm 没了兜底；菜单项必须走带二次确认的入口，
    //    直接调 handleDeleteXxx 会一点就删。
    const deviceTable = tableOf(':data="devices"');
    const channelTable = tableOf(':data="channels"');
    expect(deviceTable).toContain("requestDeleteDeviceFromMenu(record)");
    expect(channelTable).toContain("requestDeleteChannelFromMenu(record)");
    expect(source).toContain("function requestDeleteChannelFromMenu");
    expect(source).not.toMatch(/device-action-menu-item[^>]*handleDeleteDevice/);
  });
});

describe("row action palette", () => {
  // ⛔ 老板 2026-11-04：「这些按钮都需要用不同的颜色，我不想让它用统一的颜色」。
  //    曾经把整排统一成一支紫被当场否掉；也曾漏配 `--delete`（按钮退回默认蓝，
  //    跟「播放/通道」同色，看着就像没配）。这两条是那次踩坑留下的防回归。
  const markup = source.slice(0, source.indexOf("<style"));
  const used = [...new Set([...markup.matchAll(/uvp-table-action--([a-z]+)/g)].map(m => m[1]))];

  it("gives every row action its own colour, no shared hue", () => {
    expect(used.length).toBeGreaterThan(4);
    const colours = new Map<string, string>();
    for (const variant of used) {
      const rule = source.match(new RegExp(`\\.uvp-table-action--${variant}\\)\\s*\\{[^}]*color:\\s*([^;]+);`));
      expect(rule, `行内操作 --${variant} 没有配色规则（会退回默认色，跟别的动作撞色）`).toBeTruthy();
      colours.set(variant, rule![1].trim());
    }
    const summary = [...colours].map(([k, v]) => `${k}=${v}`).join(", ");
    expect(new Set(colours.values()).size, `有两个动作用了同一个颜色：${summary}`).toBe(colours.size);
  });

  it("keeps a dark-mode variant for every row action", () => {
    for (const variant of used) {
      const rule = source.match(new RegExp(`:global\\(body\\[arco-theme="dark"\\][^)]*--${variant}\\)\\s*\\{`));
      expect(rule, `行内操作 --${variant} 缺暗色分支（暗底上会发闷，和相邻按钮分不清）`).toBeTruthy();
    }
  });
});

describe("workspace action bar palette", () => {
  // ⛔ 老板 2026-12-11：「我想给这几个按钮也用上不同的颜色」。
  // ⛔⛔ 同一天踩过的坑：tone 类加齐了页面却**一点没变** —— 因为整排颜色只认 `--action-color`，
  //    而默认值那条 `.device-action.arco-btn` 跟 tone 规则**同为 (0,4,0)**，它排在后面就把
  //    每个按钮的色又碾回 `var(--uvp-brand)`。所以下面第三条专门盯「声明先后」。
  const markup = source.slice(0, source.indexOf("<style"));
  const used = [...new Set([...markup.matchAll(/tone-([a-z]+)/g)].map(m => m[1]))];
  const baseIndex = source.indexOf(".device-context-actions :deep(.device-action.arco-btn) {");

  it("gives every workspace action its own colour", () => {
    expect(used.length).toBeGreaterThan(3);
    const colours = new Map<string, string>();
    for (const tone of used) {
      const rule = source.match(
        new RegExp(
          `\\.device-context-actions :deep\\(\\.device-action\\.arco-btn\\.tone-${tone}\\)\\s*\\{[^}]*--action-color:\\s*([^;]+);`
        )
      );
      expect(rule, `操作条 tone-${tone} 没有 --action-color 规则（会退回品牌色，跟别的动作撞色）`).toBeTruthy();
      colours.set(tone, rule![1].trim());
    }
    const summary = [...colours].map(([k, v]) => `${k}=${v}`).join(", ");
    expect(new Set(colours.values()).size, `有两个动作用了同一个颜色：${summary}`).toBe(colours.size);
  });

  it("keeps a dark-mode variant for every coloured workspace action", () => {
    // tone-back 是中性灰、走 --uvp-text-secondary，暗色由 token 自己翻，不需要单独分支。
    for (const tone of used.filter(tone => tone !== "back")) {
      const rule = source.match(
        new RegExp(`:global\\(body\\[arco-theme="dark"\\] \\.device-context-actions \\.device-action\\.tone-${tone}\\)\\s*\\{`)
      );
      expect(rule, `操作条 tone-${tone} 缺暗色分支（暗底上会发闷）`).toBeTruthy();
    }
  });

  it("declares the tones after the base rule so they actually win the cascade", () => {
    // ⛔ 两条选择器权重相同（0,4,0），谁在后面谁赢 —— tone 规则必须排在默认值之后。
    expect(baseIndex).toBeGreaterThan(-1);
    for (const tone of used) {
      const toneIndex = source.indexOf(`.device-action.arco-btn.tone-${tone}) {`);
      expect(toneIndex, `tone-${tone} 没有规则块`).toBeGreaterThan(-1);
      expect(toneIndex, `tone-${tone} 排在默认 --action-color 之前，会被品牌色覆盖（页面上等于没改色）`).toBeGreaterThan(
        baseIndex
      );
    }
  });
});

describe("offline status pill", () => {
  // 老板 2026-11-08：设备管理页「当前设备」头部的「离线」胶囊要红色，不能是灰色。
  // `.status-pill` 的默认态就是非 online（离线），同页「运行监控」弹窗的离线态
  // 早就是红色（.status-event-current-status），这里把基础态对齐过去。
  const pill = ruleBlocks(source, ".status-pill").find(block => block.includes("min-width: 60px"));

  it("renders the workspace header pill from the online flag", () => {
    expect(hasMarkup(source, '<span class="status-pill" :class="{ online: selectedDeviceContext.online }"')).toBe(true);
  });

  it("paints the default (offline) pill in danger red", () => {
    expect(pill, ".status-pill 基础规则块不存在").toBeTruthy();
    for (const declaration of ["color: var(--uvp-danger)", "background: var(--uvp-danger-soft)", "var(--uvp-danger-border)"]) {
      expect(pill, `离线胶囊缺 ${declaration}（会退回灰色）`).toContain(declaration);
    }
  });

  it("keeps the online pill on the same green as the status dot", () => {
    // 契约变更（老板 2026-12-11）：原来这里钉的是「在线胶囊必须是品牌青 --uvp-brand-cyan」。
    // 老板截图指出：设备表这枚胶囊是青的，而它旁边的在线标识点、通道数进度条都是绿的，
    // 一排里两种绿看着像两套语义 ⇒ 改钉「胶囊与标识点引用同一个 SCSS 变量」。
    // ⛔ 别再钉具体色值：只要两边都走 $status-online，改一处就全变。
    expect(source).toContain("$status-online: #10b981;");
    for (const selector of [".status-pill.online", ".status-trigger.online", ".status-inline.online .status-dot"]) {
      expect(hasRuleBlock(source, selector, "$status-online"), `${selector} 没跟上在线绿`).toBe(true);
    }
    expect(hasRuleBlock(source, ".status-pill .status-dot", "currentColor 14%")).toBe(true);
  });
});

describe("collapsed catalog rail", () => {
  // 老板 2026-11-21：收起目录栏后 12px 里露出一根灰白竖杠（目录树的滚动条被挤进来）。
  // 树不卸载（要保展开/选中/滚动位置），但收起时必须整块藏掉。
  it("hides the whole directory panel while collapsed", () => {
    expect(hasRuleBlock(source, ".workspace.catalog-collapsed .catalog-pane :deep(.directory-panel)", "visibility: hidden")).toBe(
      true
    );
  });

  it("keeps the rail narrow enough for just the divider and the toggle button", () => {
    expect(hasRuleBlock(source, ".workspace.catalog-collapsed", "grid-template-columns: 12px")).toBe(true);
    expect(hasRuleBlock(source, ".workspace.catalog-collapsed .catalog-collapse-btn", "left: 12px")).toBe(true);
  });
});

describe("双击操作提示（替换原 8 步新手引导）", () => {
  // 老板 2026-12-04：那套 driver.js 遮罩引导太重 —— 拦着什么都干不了，看完也记不住。
  // 改成列表上方一条提示，只讲「双击能少点好几下」。
  it("不再保留引导的步骤表与锚点", () => {
    expect(source).not.toContain("useGuide");
    expect(source).not.toContain("deviceGuide");
    expect(source).not.toContain("data-guide");
  });

  it("一条提示讲清两个双击动作（列表和卡片都算，点在空白处）", () => {
    expect(hasMarkup(source, 'class="dblclick-hint"')).toBe(true);
    expect(source).toContain("双击<b>设备列表</b>或<b>卡片</b>的空白处进入通道");
    expect(source).toContain("双击<b>通道</b>的空白处直接播放");
  });

  it("关掉后不再自动出现，也不留「召回」开关（老板要求去掉工具栏问号）", () => {
    expect(source).toContain("dismissHint");
    expect(source).toContain("DBLCLICK_HINT_STORAGE_KEY");
    expect(hasRuleBlock(source, ".dblclick-hint__close:hover")).toBe(true);
    // ⛔ 问号叫回来的入口已删除：关掉 = 以后都不出现，想再看只能清 localStorage
    expect(source).not.toContain("toggleHint");
    expect(source).not.toContain("device-hint-trigger");
    expect(source).not.toContain("guide-trigger");
  });

  it("地图视角不显示（那里没有卡片可双击）", () => {
    expect(source).toContain(".content-pane.content-pane-map > .dblclick-hint");
  });
});

describe("从通道回到设备列表", () => {
  // 老板 2026-12-04：双击进了通道以后不好回去 —— 原来只有筛选行里那个「所属设备」chip，
  // 长得像筛选项，没人认得是返回。改成标题旁一个显式按钮 + Esc。
  it("下钻后给一个显式返回按钮，并且只在有快照时出现", () => {
    expect(source).toContain('data-testid="device-back-btn"');
    expect(source).toContain("返回设备列表");
    // ⛔ 判据必须是快照：只有双击下钻才存得下可恢复的现场
    expect(source).toMatch(/canReturnToDeviceList = computed\(\(\) =>[^)]*deviceListReturnSnapshot\.value/);
  });

  it("Esc 也能退回，但要让路给输入框、弹窗和地图选点", () => {
    expect(source).toContain("handleBackKeydown");
    expect(source).toContain('window.addEventListener("keydown", handleBackKeydown)');
    expect(source).toContain('window.removeEventListener("keydown", handleBackKeydown)');
    for (const guard of ["input, textarea, [contenteditable='true']", ".arco-modal, .arco-drawer", "mapCenterPicking.value"]) {
      expect(source, `Esc 缺守卫：${guard}`).toContain(guard);
    }
  });
});

describe("通道页双击空白返回设备列表", () => {
  // 老板 2026-12-04：进来的手势是「双击空白」，出去也照这个来，别逼人回标题栏找按钮。
  it("页内空白双击绑到返回处理，且只在有快照时认", () => {
    expect(source).toContain('@dblclick="onContentDblclick"');
    expect(source).toContain("function onContentDblclick");
    expect(source).toContain("if (!canReturnToDeviceList.value || isInteractiveDblclick(event)) return;");
  });

  it("排除行/卡片/标题/筛选/分页/地图，剩下才是空白", () => {
    for (const selector of [
      "tr",
      ".device-summary-card",
      ".channel-summary-card",
      ".channel-workspace-header",
      ".filter-chips",
      ".dblclick-hint",
      ".batch-bar",
      ".arco-pagination",
      ".map-view"
    ]) {
      expect(source, `双击空白缺排除项：${selector}`).toContain(`"${selector}"`);
    }
    // ⛔ 表格内部不能整体排除：行末之后的留白是最顺手的「桌面」
    expect(source).not.toContain('".arco-table"');
  });

  it("第二下 mousedown 要吃掉默认行为，否则返回后留下整卡选中", () => {
    expect(source).toContain('@mousedown="onContentMousedown"');
    expect(source).toContain("function onContentMousedown");
    // ⛔ 只挡第二下：第一下还要负责搜索框失焦、拖滚动条
    expect(source).toContain("if (event.detail < 2 || !canReturnToDeviceList.value");
    expect(source).toContain("event.preventDefault();");
  });

  it("提示条在通道页改口，告诉用户双击空白能回去", () => {
    expect(source).toContain("再双击空白处回到设备列表");
  });
});

describe("云端录像列只留开关", () => {
  // 老板 2026-12-11：「云端录像不要文字只要滑纽就可以」——「已关闭」这类文案把窄列占满，
  // 开关被挤到边上。文案收进开关自己的 tooltip / aria-label；后来列宽收到 90px，
  // 曾经那颗着色区分非中性态的小圆点也压到开关边缘，同日一并删掉。
  const flat = squash(source);
  const columnStart = flat.indexOf('title="云端录像"');
  const column = flat.slice(columnStart, flat.indexOf("</a-table-column>", columnStart));

  it("renders no visible state label inside the cell", () => {
    expect(columnStart).toBeGreaterThan(-1);
    expect(column).not.toContain("cloud-recording-state");
    expect(column).not.toContain("recordingMeta(record).label}}");
  });

  it("keeps the state readable for screen readers and on hover", () => {
    expect(column).toContain(':aria-label="`云端录像:${recordingMeta(record).label}`"');
    expect(column).toContain(squash("recordingMeta(record).tooltip || recordingMeta(record).label"));
  });

  it("keeps the dot out of the cell and the dead style out of the sheet", () => {
    // 圆点不承担信息（状态在 tooltip / aria-label 里），删就得连样式一起删，
    // 否则留下一条永远不会命中的规则，下次有人照着它再加回来。
    expect(column).not.toContain("cloud-recording-tone");
    expect(column).not.toContain("recordingMeta(record).tone");
    expect(source).not.toContain("cloud-recording-tone");
  });

  it("still disables the switch for viewers without update permission", () => {
    expect(column).toContain(squash("!canUpdateRecording || recordingMeta(record).loading"));
  });
});

describe("状态列的两个徽标不许被压成竖排", () => {
  // 老板 2026-12-11 截图：「在线」下面是「直播中」，但「直 / 播 / 中」被挤成三行竖条。
  // 根因是状态列 84px、左右各 16px 内边距 ⇒ 内容区只有 52px，
  // 而原来那个带内边距的浅红胶囊占 66px，flex 子项被压到逐字换行。
  it("never lets a chip wrap per character", () => {
    expect(hasRuleBlock(source, ".status-inline", "white-space: nowrap;")).toBe(true);
    expect(hasRuleBlock(source, ".status-inline", "flex: 0 0 auto;")).toBe(true);
    expect(hasRuleBlock(source, ".status-inline .status-dot", "flex: 0 0 auto;")).toBe(true);
  });

  it("drops the padded pill that cannot fit the 52px content box", () => {
    expect(source).not.toContain("rgb(209 67 67 / 8%)");
    expect(hasRuleBlock(source, ".status-inline.playing", "border-radius: 10px;")).toBe(false);
  });

  it("stacks the two chips so both fit one at a time", () => {
    expect(hasRuleBlock(source, ".status-cell", "flex-direction: column;")).toBe(true);
  });
});

describe("广播/对讲徽标与直播中同款", () => {
  // 老板 2026-12-16：通道正在广播对讲时，在「直播中」旁边加个同款标识。
  it("renders the talk badge in the status cell and stacks it with the card badge", () => {
    expect(source).toContain("function channelTalkText(record: ChannelVO)");
    expect(source).toContain("channelTalkText(record)");
    expect(source).toContain('class="status-inline talking"');
    expect(source).toContain('class="channel-snapshot-badges"');
    expect(source).toContain("channel-snapshot-talk-badge");
  });

  it("uses the warning tone and never wraps the chip per character", () => {
    expect(hasRuleBlock(source, ".status-inline.talking", "color: var(--uvp-warning);")).toBe(true);
    expect(hasRuleBlock(source, ".channel-snapshot-badges", "flex-direction: column;")).toBe(true);
    expect(hasRuleBlock(source, ".channel-snapshot-badges", "position: absolute;")).toBe(true);
  });
});

describe("列表模式的表格高度", () => {
  // 老板 2026-12-11：只有一条通道时，表体里冒出纵向滚动条、那一行被裁掉一半，
  // 而卡片底部还空着一大片。
  // 根因：`.arco-table-body` 被 `height: calc(100% - 15px)` 钉死，父容器只有一行高（105px），
  // 减去表头和横向滚动条后表体只剩 44px，行高 59px ⇒ 必然裁切并溢出。
  it("never pins the table body to a percentage height", () => {
    const blocks = ruleBlocks(source, ".uvp-data-table :deep(.arco-table-body.arco-scrollbar-container)");
    expect(blocks.some(block => /(^|[;\s])height:\s*calc/.test(block))).toBe(false);
  });

  it("lets the card fill the table root and leave room for the pagination", () => {
    expect(hasRuleBlock(source, ".uvp-data-table :deep(.arco-table-container)", "flex: 1 1 auto;", "min-height: 0;")).toBe(true);
  });

  it("不在页面里补偿横向滚动条的 15px —— 改由全局规则按「确实横向溢出」让位", () => {
    // 2026-12-13：原来这里是 `margin-bottom: 15px`，但外挤的 15px 会被容器 overflow:hidden
    // 裁掉；而且只有本页有补偿、其它台账仍被滚动条压住。现统一到全局样式：
    // 只给 `arco-table-scroll-position-{left,middle,right}` 的表体加 padding-bottom。
    const blocks = ruleBlocks(source, ".uvp-data-table :deep(.arco-table-body.arco-scrollbar-container)");
    expect(blocks.some(block => block.includes("margin-bottom"))).toBe(false);

    const globalSource = readFileSync(resolve(process.cwd(), "src/style/model/uvp-ui-language.scss"), "utf8");
    for (const position of ["left", "middle", "right"]) {
      expect(
        hasRuleBlock(
          globalSource,
          `.arco-table-container.arco-table-scroll-position-${position} .arco-table-body`,
          "padding-bottom: 15px;"
        ),
        position
      ).toBe(true);
    }
  });
});

describe("通道卡片：详情入口 + 分享按钮与图标方块同一套", () => {
  // 老板 2026-12-11 截图两件事：
  // ① 卡片上压根没有「查看详情」—— 单击卡片什么都不做、双击是播放，进详情只能切回表格视图；
  // ② 「分享」是「图标 + 文字」的另类，落在一排 24px 描边方块里不像一套。
  const cardStart = source.indexOf('class="device-card channel-summary-card"');
  const card = source.slice(cardStart, source.indexOf("</article>", cardStart));

  it("offers a detail entry on the channel card", () => {
    expect(cardStart).toBeGreaterThan(-1);
    expect(card).toContain('aria-label="查看通道详情"');
    expect(card).toContain('class="icon-btn small framed detail"');
    expect(card).toContain('@click.stop="openChannel(item)"');
  });

  it("renders the share trigger as the same icon square as its neighbours", () => {
    expect(card).toContain('appearance="icon"');
    expect(card).toContain('class="icon-btn small framed share"');
    // ⛔ 卡片里不许再出现「图标 + 文字」那种写法。
    expect(card).not.toContain("uvp-table-action--share");
    expect(hasRuleBlock(source, ".icon-btn.framed.share", "color: #15803d;")).toBe(true);
    expect(hasRuleBlock(source, ':global(body[arco-theme="dark"] .icon-btn.framed.share)', "color: #4ade80;")).toBe(true);
  });

  it("keeps the share action green, the same value as the table row action", () => {
    // 同一个动作全页一个颜色：表格行内 uvp-table-action--share 也是 #15803d。
    expect(hasRuleBlock(source, ".device-mgmt-page :deep(.uvp-data-table .uvp-table-action--share)", "color: #15803d;")).toBe(
      true
    );
  });
});

describe("通道卡片的「通道操作」按钮有颜色身份", () => {
  // 老板 2026-12-11：「通道操作的按钮换个颜色」—— 它原来是一条裸的 `.icon-btn.framed`
  // （中性灰），一排方块里只有它没有身份，看着像次要/禁用。
  // 色相分工：红 0 / 橙 38 / 分享绿 142 / 播放蓝 213 / 录像紫 262 / 详情洋红 291，
  // 能用的最大空档在橙→绿之间 ⇒ 青柠。⛔ 别再换回灰，也别塞进红/绿族的邻居位。
  const cardStart = source.indexOf('class="device-card channel-summary-card"');
  const card = source.slice(cardStart, source.indexOf("</article>", cardStart));

  it("gives the joystick button its own tone class", () => {
    expect(card).toContain('class="icon-btn small framed operations"');
    expect(hasRuleBlock(source, ".icon-btn.framed.operations", "color: #65a30d;")).toBe(true);
    expect(hasRuleBlock(source, ':global(body[arco-theme="dark"] .icon-btn.framed.operations)', "color: #a3e635;")).toBe(true);
  });

  it("keeps the tone readable: colour, tint and border all come from the same hue", () => {
    const block = ruleBlocks(source, ".icon-btn.framed.operations").join(" ");
    expect(block).toContain("rgb(101 163 13 / 8%)");
    expect(block).toContain("rgb(101 163 13 / 22%)");
  });
});
