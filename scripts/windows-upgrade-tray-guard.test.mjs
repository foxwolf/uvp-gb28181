import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

// ---------------------------------------------------------------------------
// 契约：Windows 单机版升级必须先把托盘启动器（UVP-GB28181.exe）退掉。
//
// 2026-12-17 客户现场（D:\app\uvp-gb28181，1.2.0 升级）：托盘在跑 → 激活替换
// `UVP-GB28181.exe` 被 Windows 拒绝（unlinkat ... Access is denied）→ 自动回滚
// 恢复程序快照又要先删同一文件，再失败 → 门禁卡在 recovery，整套服务起不来。
//
// 修复分三层，缺一层都会在某种升级路径上复发：
//   ① ctl.ps1 stop-for-upgrade 退出托盘并落标记，收尾的 start 以 --quiet 拉回；
//   ② 托盘支持 --quiet：自动复活只恢复图标，不弹窗、不自动开浏览器；
//   ③ 候选版后端 -migrate-up 先退出旧托盘 + 落同一标记 —— 旧版安装的 ctl.ps1 /
//      升级助手不认识托盘，第一次升级到含修复版本时只有新包的后端二进制先跑。
// ---------------------------------------------------------------------------

const url = (p) => new URL(p, import.meta.url);
const ctlBuf = readFileSync(url('../deploy/standalone-windows/uvp-gb28181-ctl.ps1'));
const ctl = ctlBuf.toString('utf8').replace(/^\uFEFF/, '');
const tray = readFileSync(url('../server/cmd/uvp-tray/main.go'), 'utf8');
const mainGo = readFileSync(url('../server/main.go'), 'utf8');
const launcherWindows = readFileSync(url('../server/internal/upgrade/standalone_launcher_windows.go'), 'utf8');
const launcherOther = readFileSync(url('../server/internal/upgrade/standalone_launcher_other.go'), 'utf8');
const launcherShared = readFileSync(url('../server/internal/upgrade/standalone_launcher.go'), 'utf8');

/** 从 ctl.ps1 里原样抽出一个 PowerShell 函数体（结束的 `}` 顶格）。 */
function psFunction(name) {
  const hit = ctl.match(new RegExp(`^function ${name}\\s*\\{[\\s\\S]*?^\\}`, 'm'));
  assert.ok(hit, `ctl.ps1 里找不到 function ${name}`);
  return hit[0];
}

const stopTray = psFunction('Stop-TrayForUpgrade');
const restoreTray = psFunction('Restore-TrayIfNeeded');
const invokeStart = psFunction('Invoke-Start');
const invokeStop = psFunction('Invoke-Stop');

test('ctl.ps1 托盘/标记路径与 Go 侧 flag 文件名一致', () => {
  assert.match(ctl, /\$TrayExe\s*=\s*Join-Path \$Root 'UVP-GB28181\.exe'/);
  assert.match(ctl, /\$TrayRespawnFlag\s*=\s*Join-Path \$RunDir 'tray-respawn\.flag'/);
  assert.match(launcherShared, /upgradeLauncherRespawnFlag\s*=\s*"tray-respawn\.flag"/);
  assert.match(launcherShared, /upgradeLauncherImage\s*=\s*"UVP-GB28181\.exe"/);
});

test('升级/回滚停机（ForUpgrade）先退出托盘，普通 stop 不动托盘', () => {
  assert.match(
    invokeStop,
    /if \(\$ForUpgrade\) \{[\s\S]*?Stop-TrayForUpgrade[\s\S]*?\} else \{/,
    'stop-for-upgrade 必须在 ForUpgrade 分支里先调 Stop-TrayForUpgrade',
  );
  // 普通 stop 分支（else）不调 Stop-TrayForUpgrade：托盘菜单「停止服务（托盘保留）」是设计行为。
  const elseBranch = invokeStop.slice(invokeStop.indexOf('} else {'));
  assert.ok(!elseBranch.includes('Stop-TrayForUpgrade'));
});

test('停托盘失败必须计入 StopFailures 并明确报错（不能假报成功）', () => {
  assert.match(stopTray, /Get-PidByExe -ExePath \$TrayExe/);
  assert.match(stopTray, /Stop-ProcessTree -ProcessId \$pidValue -ExePath \$TrayExe/);
  assert.match(stopTray, /\$script:StopFailures\+\+/);
  assert.match(stopTray, /Write-UvpErr/);
  assert.match(stopTray, /Set-Content -LiteralPath \$TrayRespawnFlag/);
  // 失败分支必须先 return，不能继续写标记
  const failBlock = stopTray.slice(stopTray.indexOf('if ($failed.Count -gt 0) {'));
  const failEnd = failBlock.indexOf('return');
  assert.ok(failEnd > 0 && failBlock.indexOf('Set-Content') > failEnd);
});

test('启动收尾按标记把托盘以 --quiet 拉回来', () => {
  assert.match(invokeStart, /Write-StartSummary[\s\S]*?Restore-TrayIfNeeded/);
  assert.match(restoreTray, /Remove-Item -LiteralPath \$TrayRespawnFlag/);
  assert.match(restoreTray, /ArgumentList '--quiet'/);
  assert.match(restoreTray, /Get-PidByExe -ExePath \$TrayExe/);
});

test('托盘 --quiet：只恢复图标，不弹确认框、不自动开浏览器、不临时开启动窗口', () => {
  assert.match(tray, /func wantQuiet\(args \[\]string\) bool/);
  assert.match(tray, /quietMode = wantQuiet\(os\.Args\[1:\]\)/);
  // 已有实例：quiet 时直接退出，不弹 confirmBox
  assert.match(tray, /if quietMode \{\s*\n\s*logf\("已有实例在运行，--quiet 直接退出"\)\s*\n\s*return\s*\n\s*\}/);
  // 服务就绪分支：quiet 时不 openURL
  const ready = tray.slice(tray.indexOf('if ok && portOpen(hostPort(rawURL))'));
  assert.match(ready, /if quietMode \{[\s\S]*?return[\s\S]*?\n\t\t\}/);
  const beforeOpen = ready.slice(0, ready.indexOf('openURL(rawURL)'));
  assert.ok(beforeOpen.includes('if quietMode'), 'openURL 前必须被 quietMode 拦住');
  // 服务未就绪：quiet 时不 open start.cmd 窗口
  const notReady = tray.slice(tray.indexOf('// --quiet 是升级收尾的自动恢复'));
  assert.match(notReady, /if quietMode \{[\s\S]*?return[\s\S]*?\}/);
});

test('候选版 -migrate-up 先释放旧托盘锁并落同一标记', () => {
  const migrateUp = mainGo.slice(mainGo.indexOf('func runMigrateUp() error {'));
  const callAt = migrateUp.indexOf('upgrade.ReleaseUpgradeLauncherLock()');
  const migrateAt = migrateUp.indexOf('migration.Up(');
  assert.ok(callAt > 0, 'runMigrateUp 必须调用 upgrade.ReleaseUpgradeLauncherLock');
  assert.ok(migrateAt > callAt, '释放托盘必须在迁移之前');
  assert.ok(launcherWindows.startsWith('//go:build windows'));
  assert.ok(launcherOther.startsWith('//go:build !windows'));
  assert.match(launcherOther, /func ReleaseUpgradeLauncherLock\(\) error \{ return nil \}/);
  // 只杀「映像路径 == 安装根 UVP-GB28181.exe」的进程，不误杀别的同名程序
  assert.match(launcherWindows, /isStandaloneLauncherImage\(image, filepath\.Dir\(target\)\)/);
  assert.match(launcherWindows, /CreateToolhelp32Snapshot/);
  assert.match(launcherWindows, /QueryFullProcessImageName/);
  assert.match(launcherWindows, /TerminateProcess/);
  assert.match(launcherWindows, /pathUnlockedForDelete/);
  // 只在绿色包安装根动作（ctl 脚本 + updater-state 都在）
  assert.match(launcherWindows, /upgradeLauncherControl/);
  assert.match(launcherWindows, /"updater-state"/);
  // 退出成功后写回拉标记，且与 ctl.ps1 同一文件名
  assert.match(launcherWindows, /upgradeLauncherRespawnFlag/);
});
