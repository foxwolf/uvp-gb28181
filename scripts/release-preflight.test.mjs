// 发版预检的三条硬规则（老板 2026-12-01 定）：
//   ① 出 docker 包必须同时出 arm64；② 每次出包都要出升级包；
//   ③ 出包前确认 ZLM 源码没改动，有改动先重编。
// 这些检查的价值全在"缺了就拦"，所以这里逐条造缺失场景，确认真的会 BLOCK。
import assert from 'node:assert/strict';
import test from 'node:test';
import { deflateRawSync, gzipSync } from 'node:zlib';

import {
  GITEE_ATTACHMENT_LIMIT_BYTES,
  checkArtifacts,
  checkNginxVersion,
  checkReleaseBranchBaseline,
  checkSchemaBaseline,
  checkZlmFreshness,
  collectFiles,
  expectedNginxVersion,
  nginxVersionFromTarGz,
  nginxVersionFromZip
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

// 规则⑤：三平台包内嵌 nginx 版本一致（2026-12-17 加，Windows vendor 停在 1.26.2 没人发现）
function makeTarGz(entries) {
  const parts = [];
  for (const { name, data } of entries) {
    const header = Buffer.alloc(512, 0);
    header.write(name, 0, 'utf8');
    header.write(`${data.length.toString(8).padStart(11, '0')}\0`, 124, 'ascii');
    header.write('0', 156, 'ascii');
    parts.push(header, data, Buffer.alloc((512 - (data.length % 512)) % 512, 0));
  }
  parts.push(Buffer.alloc(1024, 0));
  return gzipSync(Buffer.concat(parts));
}

function makeZip(entries) {
  const locals = [];
  const centrals = [];
  let offset = 0;
  for (const { name, data } of entries) {
    const compressed = deflateRawSync(data);
    const nameBuf = Buffer.from(name, 'utf8');
    const local = Buffer.alloc(30);
    local.writeUInt32LE(0x04034b50, 0);
    local.writeUInt16LE(8, 8);
    local.writeUInt32LE(compressed.length, 18);
    local.writeUInt32LE(data.length, 22);
    local.writeUInt16LE(nameBuf.length, 26);
    const central = Buffer.alloc(46);
    central.writeUInt32LE(0x02014b50, 0);
    central.writeUInt16LE(8, 10);
    central.writeUInt32LE(compressed.length, 20);
    central.writeUInt32LE(data.length, 24);
    central.writeUInt16LE(nameBuf.length, 28);
    central.writeUInt32LE(offset, 42);
    locals.push(local, nameBuf, compressed);
    centrals.push(central, nameBuf);
    offset += local.length + nameBuf.length + compressed.length;
  }
  const localPart = Buffer.concat(locals);
  const centralPart = Buffer.concat(centrals);
  const eocd = Buffer.alloc(22);
  eocd.writeUInt32LE(0x06054b50, 0);
  eocd.writeUInt16LE(entries.length, 8);
  eocd.writeUInt16LE(entries.length, 10);
  eocd.writeUInt32LE(centralPart.length, 12);
  eocd.writeUInt32LE(localPart.length, 16);
  return Buffer.concat([localPart, centralPart, eocd]);
}

const fakeNginxBinary = (version) => Buffer.from(`\0\0prefix=/etc/nginx nginx/${version} built by gcc\0`);

test('规则⑤：默认版本取自 build-nginx.sh（唯一真源，不在测试里写死）', () => {
  assert.match(expectedNginxVersion(), /^\d+\.\d+\.\d+$/);
});

test('规则⑤：能从 tar.gz 与 zip 的包内 nginx 二进制读出真实版本串', async () => {
  const version = expectedNginxVersion();
  const tar = makeTarGz([
    { name: './', data: Buffer.alloc(0) },
    { name: 'uvp-gb28181/vendor/nginx/sbin/nginx', data: fakeNginxBinary(version) }
  ]);
  const zip = makeZip([
    { name: 'uvp-gb28181/', data: Buffer.alloc(0) },
    { name: 'uvp-gb28181/vendor/nginx/nginx.exe', data: fakeNginxBinary(version) }
  ]);
  assert.equal(nginxVersionFromTarGz(tar), version);
  assert.equal(nginxVersionFromZip(zip), version);
});

test('规则⑤：三平台都是同一版就全 OK；Windows 那份落后必须 BLOCK', async () => {
  const { mkdtempSync, writeFileSync, rmSync } = await import('node:fs');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const root = mkdtempSync(join(tmpdir(), 'uvp-nginx-ver-'));
  try {
    const expected = expectedNginxVersion();
    const stale = expected === '1.26.2' ? '1.26.3' : '1.26.2';
    const linux = complete.filter((name) => name.includes('linux-')).map((name) => name.replace('.sha256', ''));
    const names = [
      `uvp-gb28181-linux-amd64-${VERSION}.tar.gz`,
      `uvp-gb28181-linux-arm64-${VERSION}.tar.gz`,
      `uvp-gb28181-windows-amd64-${VERSION}.zip`
    ];
    assert.ok(linux.length >= 2);
    for (const name of names) {
      writeFileSync(join(root, name), name.endsWith('.zip')
        ? makeZip([{ name: 'uvp-gb28181/vendor/nginx/nginx.exe', data: fakeNginxBinary(expected) }])
        : makeTarGz([{ name: 'uvp-gb28181/vendor/nginx/sbin/nginx', data: fakeNginxBinary(expected) }]));
    }
    const files = names.map((name) => ({ name, rel: name, path: join(root, name) }));

    const ok = checkNginxVersion({ files, version: VERSION });
    assert.equal(ok.length, 3);
    assert.ok(ok.every((check) => check.level === 'OK'));

    // Windows 包换成旧版：只有它 BLOCK，且信息里同时写出实际值与期望值
    writeFileSync(files[2].path, makeZip([{ name: 'uvp-gb28181/vendor/nginx/nginx.exe', data: fakeNginxBinary(stale) }]));
    const bad = checkNginxVersion({ files, version: VERSION });
    const blocked = bad.filter((check) => check.level === 'BLOCK');
    assert.equal(blocked.length, 1);
    assert.match(blocked[0].detail, /windows-amd64/);
    assert.match(blocked[0].detail, new RegExp(`nginx/${stale.replace(/\./g, '\\.')}`));
    assert.match(blocked[0].detail, new RegExp(expected.replace(/\./g, '\\.')));
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('规则⑤：包里没有对应文件或读不出时只 WARN，不当作通过', () => {
  const checks = checkNginxVersion({
    files: [{ name: `uvp-gb28181-windows-amd64-${VERSION}.zip`, rel: 'x', path: '/nonexistent/x.zip' }],
    version: VERSION,
    expected: '1.30.9'
  });
  assert.equal(checks.length, 1);
  assert.equal(checks[0].level, 'WARN');
});

// 规则⑥：Gitee 单附件 100MiB 硬限（2026-12-17 1.2.9 的 amd64 包只超 10.9KB 被拒）
test('规则⑥：绿色包超过 Gitee 100MiB 上限必须 BLOCK，恰好等于上限不拦', () => {
  const over = complete.map((name) =>
    name === `uvp-gb28181-linux-amd64-${VERSION}.tar.gz`
      ? { name, rel: name, path: `/tmp/${name}`, bytes: GITEE_ATTACHMENT_LIMIT_BYTES + 1 }
      : { name, rel: name, path: `/tmp/${name}`, bytes: 1024 });
  const blocked = checkArtifacts(over, VERSION).checks.filter((check) => check.level === 'BLOCK');
  assert.equal(blocked.length, 1);
  assert.equal(blocked[0].title, 'Gitee 附件 100MiB 上限');
  assert.match(blocked[0].detail, /linux-amd64/);
  assert.match(blocked[0].detail, /gzip -9 -n/);

  const exact = over.map((file) =>
    file.name === `uvp-gb28181-linux-amd64-${VERSION}.tar.gz`
      ? { ...file, bytes: GITEE_ATTACHMENT_LIMIT_BYTES }
      : file);
  assert.deepEqual(checkArtifacts(exact, VERSION).checks.filter((check) => check.level === 'BLOCK'), []);
});

// 规则⑦：release/* 分支必须包含 develop 基线（2026-12-17 1.2.9 基于旧分支切出后整包重编）
test('规则⑦：release 分支没合 develop 必须 BLOCK；已包含就 OK', () => {
  const notMerged = checkReleaseBranchBaseline({
    currentBranch: () => 'release/1.2.9\n',
    hasRef: () => true,
    isAncestor: () => false
  });
  assert.equal(notMerged[0].level, 'BLOCK');
  assert.match(notMerged[0].detail, /git merge develop/);

  const merged = checkReleaseBranchBaseline({
    currentBranch: () => 'release/1.2.9',
    hasRef: () => true,
    isAncestor: () => true
  });
  assert.equal(merged[0].level, 'OK');
});

test('规则⑦：非 release 分支跳过、detached HEAD / 缺 develop 只 WARN', () => {
  assert.equal(checkReleaseBranchBaseline({ currentBranch: () => 'develop' })[0].level, 'OK');
  assert.equal(checkReleaseBranchBaseline({ currentBranch: () => '' })[0].level, 'WARN');
  assert.equal(checkReleaseBranchBaseline({
    currentBranch: () => 'release/1.2.9',
    hasRef: () => false
  })[0].level, 'WARN');
});
