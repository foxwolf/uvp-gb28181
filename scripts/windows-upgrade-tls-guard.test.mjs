import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

// ---------------------------------------------------------------------------
// 契约：Windows 升级不能让客户上传的 HTTPS 真证书丢失（回落成包内自签证书）。
//
// 2026-12-17 发现的隐患：Windows 升级整目录替换 vendor/ ⇒ 客户在页面「更换证书」
// 写入的 vendor\nginx\conf\uvp.crt / uvp.key 与 ZLM 的 vendor\zlm\uvp-ssl.pem
// 被一起删掉；控制脚本随后发现缺失就补包内自签证书。
//   ① 新助手：替换 vendor 前保存 TLS 文件、换完写回（replaceWindowsVendor）；
//   ② 旧助手（客户机上执行升级的那份）仍会删：新版启动流程在 Invoke-TlsMaterial
//      之前调 uvp-setup restore-tls，从该次升级的备份快照找回客户证书并重配 ZLM PEM。
// ---------------------------------------------------------------------------

const url = (p) => new URL(p, import.meta.url);
const ctlBuf = readFileSync(url('../deploy/standalone-windows/uvp-gb28181-ctl.ps1'));
const ctl = ctlBuf.toString('utf8').replace(/^\uFEFF/, '');
const setupMain = readFileSync(url('../server/cmd/uvp-setup/main.go'), 'utf8');
const restoreTLS = readFileSync(url('../server/cmd/uvp-setup/restoretls.go'), 'utf8');
const tlsRecovery = readFileSync(url('../server/internal/upgrade/tlsrecovery/tlsrecovery.go'), 'utf8');
const vendorHelper = readFileSync(url('../server/internal/upgrade/windows_vendor.go'), 'utf8');
const adapter = readFileSync(url('../server/internal/upgrade/adapters_windows_standalone.go'), 'utf8');

function psFunction(source, name) {
  const hit = source.match(new RegExp(`^function ${name}\\s*\\{[\\s\\S]*?^\\}`, 'm'));
  assert.ok(hit, `ctl.ps1 里找不到 function ${name}`);
  return hit[0];
}

test('Windows 助手替换 vendor 时保留客户 HTTPS 证书与 ZLM PEM', () => {
  assert.match(adapter, /if name == windowsVendorDir \{[\s\S]*?replaceWindowsVendor\(source, target, a\.Layout\.Root\)/, 'Activate 替换 vendor 必须走 replaceWindowsVendor');
  assert.match(vendorHelper, /tlsrecovery\.NginxCertPath/, '必须保留 nginx 证书 uvp.crt');
  assert.match(vendorHelper, /tlsrecovery\.NginxKeyPath/, '必须保留 nginx 私钥 uvp.key');
  assert.match(vendorHelper, /tlsrecovery\.ZLMPEMPath/, '必须保留 ZLM 合并 PEM uvp-ssl.pem');
  assert.match(vendorHelper, /resourcebundle\.ReplacePath\(packageVendor, liveVendor\)/, '替换前先读取现场 TLS 文件');
  assert.match(vendorHelper, /writeFileAtomically\(target, item\.data, item\.perm\)/, '替换后写回现场 TLS 文件');
});

test('启动兜底：从升级备份恢复被旧助手删掉的客户证书', () => {
  assert.match(tlsRecovery, /BundledCertPath\s*=\s*"resource\/cert\/uvp\.crt"/);
  assert.match(tlsRecovery, /BundledKeyPath\s*=\s*"resource\/cert\/uvp\.key"/);
  assert.match(tlsRecovery, /filepath\.Join\(state, "backups"\)/, '必须从 updater-state/backups 找快照');
  assert.match(tlsRecovery, /"vendor", "nginx", "conf", "uvp\.crt"/);
  assert.match(tlsRecovery, /"vendor", "nginx", "conf", "uvp\.key"/);
  assert.match(tlsRecovery, /bytes\.Equal\(liveCrt, bundledCrt\) && bytes\.Equal\(liveKey, bundledKey\)/, '只有现场是包内自签（或缺失）时才恢复，已有客户证书不覆盖');
  assert.match(tlsRecovery, /tls\.X509KeyPair\(crt, key\)/, '备份证书必须与私钥配对才采用');
  assert.match(tlsRecovery, /RestoreFromBackup\(root, state string\) \(bool, error\)/);
  assert.match(restoreTLS, /tlsrecovery\.RestoreFromBackup\(absRoot, absState\)/);
});

test('uvp-setup restore-tls 已注册且 ctl.ps1 启动流程在补默认证书前调用（失败不阻断）', () => {
  assert.match(setupMain, /case "restore-tls":\s*\n\s*err = runRestoreTLS\(os\.Args\[2:\]\)/);
  const invokeStart = psFunction(ctl, 'Invoke-Start');
  assert.match(
    invokeStart,
    /&\s*\$SetupExe\s+'restore-tls'\s+'--root'\s+\$Root\s+'--state'\s+\$UpdaterState/,
    'Invoke-Start 必须调用 restore-tls 兜底恢复 HTTPS 证书',
  );
  assert.match(invokeStart, /restore-tls[\s\S]*?\$LASTEXITCODE -ne 0[\s\S]*?Write-UvpWarn/, '恢复失败只能告警，不能阻断启动');
  const restoreAt = invokeStart.indexOf('restore-tls');
  const tlsMaterialAt = invokeStart.indexOf('Invoke-TlsMaterial');
  const nginxAt = invokeStart.search(/^\s*Start-Nginx\b/m);
  const zlmAt = invokeStart.search(/^\s*Start-Zlm\b/m);
  assert.ok(tlsMaterialAt > 0 && restoreAt > 0, '找不到 restore-tls 或 Invoke-TlsMaterial');
  assert.ok(restoreAt < tlsMaterialAt, 'restore-tls 必须在 Invoke-TlsMaterial（补自签证书）之前');
  assert.ok(restoreAt < nginxAt && restoreAt < zlmAt, 'restore-tls 必须在启动 nginx / ZLM 之前');
});
