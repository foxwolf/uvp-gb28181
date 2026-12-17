import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

// ---------------------------------------------------------------------------
// 契约：Windows 升级必须更新 resource/public 下的前端产物，同时保留 uploads 用户数据。
//
// 2026-12-17 客户现场：1.2.0 → 1.2.4 / 1.2.5 升级后「后端是新版、浏览器前端仍是 1.2.0」，
// 页面一直提示前端与服务端不一致且点刷新无效。两层原因缺一不可：
//   ① 旧助手把整个 resource 当持久目录跳过（resource/public 里正是网页文件）；
//   ② 执行升级的是客户机当时安装的旧助手，新助手要下次启动才换上 ⇒ 光修助手不够，
//      新 ctl.ps1 的启动流程必须调 `uvp-setup sync-resource` 从升级候选包兜底同步。
// ---------------------------------------------------------------------------

const url = (p) => new URL(p, import.meta.url);
const ctlBuf = readFileSync(url('../deploy/standalone-windows/uvp-gb28181-ctl.ps1'));
const ctl = ctlBuf.toString('utf8').replace(/^\uFEFF/, '');
const setupMain = readFileSync(url('../server/cmd/uvp-setup/main.go'), 'utf8');
const setupSync = readFileSync(url('../server/cmd/uvp-setup/syncresource.go'), 'utf8');
const bundle = readFileSync(url('../server/internal/upgrade/resourcebundle/resource.go'), 'utf8');
const adapter = readFileSync(url('../server/internal/upgrade/adapters_windows_standalone.go'), 'utf8');
const resourceWrapper = readFileSync(url('../server/internal/upgrade/windows_resource.go'), 'utf8');

function psFunction(source, name) {
  const hit = source.match(new RegExp(`^function ${name}\\s*\\{[\\s\\S]*?^\\}`, 'm'));
  assert.ok(hit, `ctl.ps1 里找不到 function ${name}`);
  return hit[0];
}

test('Windows 助手不再把 resource 当持久目录：按条目快照/激活/回滚', () => {
  const persistentBlock = adapter.match(/var persistentEntries = map\[string\]struct\{\}\{[\s\S]*?\n\}/);
  assert.ok(persistentBlock, '找不到 persistentEntries');
  assert.ok(!/"resource"\s*:/.test(persistentBlock[0]), 'resource 不能再列为整体持久目录');
  assert.match(adapter, /if name == windowsResourceDir \{[\s\S]*?activateWindowsResource/, 'programEntries 必须跳过 resource 整目录');
  assert.match(adapter, /if name == windowsResourceDir \{[\s\S]*?snapshotWindowsResource/, 'snapshotEntries 必须跳过 resource 整目录');
  assert.match(adapter, /snapshotWindowsResource\(a\.Layout\.Root, snapshot\)/);
  assert.match(adapter, /activateWindowsResource\(packageRoot, a\.Layout\.Root\)/);
  assert.match(adapter, /restoreWindowsResource\(a\.Layout\.Root, snapshot\)/);
  assert.match(resourceWrapper, /resourcebundle\.ResourceDirName/);
});

test('resource 合并规则：uploads 下仅 seed 随包更新，其余用户数据保留', () => {
  assert.match(bundle, /if upload\.Name\(\) == "seed"/);
  // 枚举 resource/public 子项时必须跳过 uploads 整目录，改成只挑 seed
  assert.match(bundle, /if childName != "uploads" \|\| !child\.IsDir\(\)/);
  assert.match(bundle, /func SyncFromCandidate\(root, state string\)/);
  assert.match(bundle, /filepath\.Join\(state, "candidate"\)/);
  assert.match(bundle, /identity\.Version != current\.Version \|\| identity\.BuildID != current\.BuildID/);
  // Activate 会把候选包顶层的 version.json 搬走 ⇒ 必须按 tasks.json 任务记录匹配候选包
  assert.match(bundle, /func taskCandidateRoots\(state string, current releaseIdentity\)/);
  assert.match(bundle, /filepath\.Join\(state, "tasks\.json"\)/);
  assert.match(bundle, /syncMarkerName = "resource-sync\.json"/);
  assert.match(bundle, /staged := target \+ "\.uvp-sync"/, '自愈同步必须复制而不是搬空候选包');
});

test('uvp-setup 有 sync-resource 子命令且 ctl.ps1 启动流程调用它（失败不阻断启动）', () => {
  assert.match(setupMain, /case "sync-resource":\s*\n\s*err = runSyncResource\(os\.Args\[2:\]\)/);
  assert.match(setupSync, /resourcebundle\.SyncFromCandidate\(absRoot, absState\)/);
  const invokeStart = psFunction(ctl, 'Invoke-Start');
  assert.match(
    invokeStart,
    /&\s*\$SetupExe\s+'sync-resource'\s+'--root'\s+\$Root\s+'--state'\s+\$UpdaterState/,
    'Invoke-Start 必须调 sync-resource 兜底同步升级候选包里的前端资源',
  );
  assert.match(invokeStart, /sync-resource[\s\S]*?\$LASTEXITCODE -ne 0[\s\S]*?Write-UvpWarn/, '同步失败只能告警，不能阻断启动');
  assert.match(ctl, /\$UpdaterState\s*=\s*Join-Path \$Root 'updater-state'/);
  // 必须发生在启动服务之前（至少早于 Start-Nginx / Start-Backend）
  assert.ok(invokeStart.indexOf('sync-resource') < invokeStart.indexOf('Start-Nginx'));
});
