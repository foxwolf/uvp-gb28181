// 发版预检的三条硬规则（老板 2026-12-01 定）：
//   ① 出 docker 包必须同时出 arm64；② 每次出包都要出升级包；
//   ③ 出包前确认 ZLM 源码没改动，有改动先重编。
// 这些检查的价值全在"缺了就拦"，所以这里逐条造缺失场景，确认真的会 BLOCK。
import assert from 'node:assert/strict';
import test from 'node:test';

import {
  checkArtifacts,
  checkSchemaBaseline,
  checkZlmFreshness,
  collectFiles
} from './release-preflight.mjs';

const VERSION = '9.9.9';

const complete = [
  `uvp-gb28181-linux-amd64-${VERSION}.tar.gz`,
  `uvp-gb28181-linux-amd64-${VERSION}.tar.gz.sha256`,
  `uvp-gb28181-linux-arm64-${VERSION}.tar.gz`,
  `uvp-gb28181-linux-arm64-${VERSION}.tar.gz.sha256`,
  `uvp-gb28181-windows-amd64-${VERSION}.zip`,
  `uvp-gb28181-windows-amd64-${VERSION}.zip.sha256`,
  `uvp-gb28181-docker-linux-amd64-${VERSION}.tar.gz`,
  `uvp-gb28181-docker-linux-arm64-${VERSION}.tar.gz`,
  `uvp-${VERSION}-linux-amd64.upgrade.tar`,
  `uvp-${VERSION}-linux-arm64.upgrade.tar`,
  `uvp-${VERSION}-windows-amd64.upgrade.tar`
];

const asFiles = (names) => names.map((name) => ({ name, rel: name, path: `/tmp/${name}` }));
const levels = (checks) => checks.map((check) => `${check.level}:${check.title}`);

test('产物齐全时一条都不报错', () => {
  const { checks } = checkArtifacts(asFiles(complete), VERSION);
  assert.deepEqual(checks.filter((check) => check.level !== 'OK'), []);
});

test('规则①：docker 只出了 amd64、漏了 arm64 必须 BLOCK', () => {
  const files = complete.filter((name) => !name.includes('docker-linux-arm64'));
  const { checks } = checkArtifacts(asFiles(files), VERSION);
  const blocked = checks.filter((check) => check.level === 'BLOCK');
  assert.equal(blocked.length, 1);
  assert.match(blocked[0].detail, /docker-linux-arm64/);
});

test('规则②：缺任一平台的升级包都要 BLOCK', () => {
  const files = complete.filter((name) => !name.includes('windows-amd64.upgrade'));
  const { checks } = checkArtifacts(asFiles(files), VERSION);
  const blocked = checks.filter((check) => check.level === 'BLOCK');
  assert.equal(blocked.length, 1);
  assert.match(blocked[0].detail, /windows-amd64/);
});

test('增量包命名（.incremental.tar.gz）也认，不必强求 .upgrade.tar', () => {
  const files = complete
    .filter((name) => !name.endsWith('.upgrade.tar'))
    .concat([
      `uvp-1.1.30-to-${VERSION}-linux-amd64.incremental.tar.gz`,
      `uvp-1.1.30-to-${VERSION}-linux-arm64.incremental.tar.gz`,
      `uvp-1.1.30-to-${VERSION}-windows-amd64.incremental.zip`
    ]);
  const { checks } = checkArtifacts(asFiles(files), VERSION);
  assert.equal(checks.filter((check) => check.level === 'BLOCK').length, 0);
});

test('三平台绿色包缺一个也不放过', () => {
  const files = complete.filter((name) => !name.includes('linux-arm64-9.9.9.tar.gz'));
  const { checks } = checkArtifacts(asFiles(files), VERSION);
  assert.ok(checks.some((check) => check.level === 'BLOCK' && /linux-arm64/.test(check.detail)));
});

test('规则③：远端 HEAD 与已验收补丁一致才 OK', async () => {
  // 不再写死 sha：ZLM 每次升版都会推进 lock 的 patch_commit，写死就会让这条用例
  // 在每次升级 ZLM 后变红（2026-12-17 之前停在 11 月的 69795fdd）。
  const { readFileSync } = await import('node:fs');
  const lock = JSON.parse(readFileSync(new URL('../deploy/zlm-artifacts.lock.json', import.meta.url), 'utf8'));
  const head = lock.patch_commit.padEnd(40, '0');
  const checks = checkZlmFreshness({ head });
  assert.equal(checks[0].level, 'OK');
});

test('规则③：远端领先就必须 BLOCK，并把领先的提交列出来', () => {
  const checks = checkZlmFreshness({
    head: 'cfe7c7333e494576df27af81fcfd73ed5afb3366',
    compare: () => ({
      ahead_by: 2,
      commits: [
        { sha: 'ed003205aaaa', commit: { message: 'fix(api): pauseStream 新增 pause 参数\n\n正文' } },
        { sha: 'edb4e002bbbb', commit: { message: 'fix(rtmp): 禁止聚合消息嵌套递归，防止 OOM' } }
      ],
      files: [{ filename: 'server/WebApi.cpp' }, { filename: 'src/Rtmp/RtmpProtocol.cpp' }]
    })
  });
  assert.equal(checks[0].level, 'BLOCK');
  assert.match(checks[0].detail, /领先 2 个提交/);
  assert.match(checks[0].detail, /pauseStream/);
  assert.match(checks[0].detail, /RtmpProtocol\.cpp/);
});

test('规则③：拿不到远端信息只 WARN，不假装知道', () => {
  const offline = checkZlmFreshness({ offline: true });
  assert.equal(offline[0].level, 'WARN');
  const broke = checkZlmFreshness({
    head: 'cfe7c7333e494576df27af81fcfd73ed5afb3366',
    compare: () => {
      throw new Error('gh: not authenticated');
    }
  });
  assert.equal(broke[0].level, 'WARN');
});

test('collectFiles 递归收集并给出相对路径（docker 包放在子目录也能找到）', async () => {
  const { mkdtempSync, mkdirSync, writeFileSync, rmSync } = await import('node:fs');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const root = mkdtempSync(join(tmpdir(), 'uvp-preflight-'));
  try {
    mkdirSync(join(root, 'docker-arm64-candidate'), { recursive: true });
    writeFileSync(join(root, 'docker-arm64-candidate', `uvp-gb28181-docker-linux-arm64-${VERSION}.tar.gz`), 'x');
    const files = collectFiles(root);
    assert.equal(files.length, 1);
    assert.equal(files[0].rel, `docker-arm64-candidate/uvp-gb28181-docker-linux-arm64-${VERSION}.tar.gz`);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

// 规则④：schema 基线一致性门（2026-12-17 加，1.2.1 漏重生成 SQLite 基线后补）
test('规则④：三项 schema 检查都过就是 OK，不误报', () => {
  const checks = checkSchemaBaseline({
    runScript: () => ({ status: 0, output: 'ok\n' })
  });
  assert.equal(checks.length, 3);
  assert.deepEqual(levels(checks), [
    'OK:全方言全量脚本',
    'OK:SQLite 基线',
    'OK:SQLite 空库冒烟'
  ]);
});

test('规则④：全量脚本与 schema.ir 不一致必须 BLOCK，并带出脚本输出', () => {
  const checks = checkSchemaBaseline({
    runScript: (script) =>
      script.endsWith('baseline/generate_sql.py')
        ? { status: 1, output: '⛔ 生成物与 IR 不一致:\n  server/resource/database/uvp-gb28181.sql 与 IR 不一致\n' }
        : { status: 0, output: '' }
  });
  const blocked = checks.filter((check) => check.level === 'BLOCK');
  assert.equal(blocked.length, 1);
  assert.equal(blocked[0].title, '全方言全量脚本');
  assert.match(blocked[0].detail, /generate_sql\.py/);
  assert.match(blocked[0].detail, /uvp-gb28181\.sql 与 IR 不一致/);
});

test('规则④：SQLite 基线过期（1.2.1 那个坑）必须 BLOCK，不许带病出包', () => {
  const checks = checkSchemaBaseline({
    runScript: (script) =>
      script.endsWith('sqlitebaseline/generate.py')
        ? { status: 1, output: '❌ SQLite 基线已过期：baseline.sql、manifest.json 与 uvp-gb28181.sql 的重新生成结果不一致\n' }
        : { status: 0, output: '' }
  });
  const blocked = checks.filter((check) => check.level === 'BLOCK');
  assert.equal(blocked.length, 1);
  assert.equal(blocked[0].title, 'SQLite 基线');
  assert.match(blocked[0].detail, /baseline\.sql 过期/);
  assert.match(blocked[0].detail, /SQLite 基线已过期/);
});

test('规则④：空 SQLite 库冒烟失败必须 BLOCK', () => {
  const checks = checkSchemaBaseline({
    runScript: (script) =>
      script.endsWith('verify_baseline.py')
        ? { status: 1, output: '❌ 第 12 条建库失败: OperationalError: no such column: retention_days\n' }
        : { status: 0, output: '' }
  });
  const blocked = checks.filter((check) => check.level === 'BLOCK');
  assert.equal(blocked.length, 1);
  assert.equal(blocked[0].title, 'SQLite 空库冒烟');
  assert.match(blocked[0].detail, /no such column: retention_days/);
});

test('规则④：找不到 python3 只 WARN，不冒充基线错误', () => {
  const enoent = Object.assign(new Error('spawnSync python3 ENOENT'), { code: 'ENOENT' });
  const checks = checkSchemaBaseline({
    runScript: () => {
      throw enoent;
    }
  });
  assert.equal(checks.length, 3);
  assert.ok(checks.every((check) => check.level === 'WARN'));
  assert.match(checks[0].detail, /找不到 python3/);
});

test('levels 辅助函数可读（避免将来断言写错位置）', () => {
  assert.deepEqual(levels([{ level: 'OK', title: 'x' }]), ['OK:x']);
});
