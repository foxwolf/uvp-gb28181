#!/usr/bin/env node
/**
 * 发版前预检（老板 2026-12-01 定的三条硬规则，一次跑完）：
 *
 *   ① 每次出包都要**同时出 ARM64 的 docker 离线包**（不能只出 amd64）；
 *   ② 每次出包都要出**升级包**（增量包，按平台各一份）；
 *   ③ 每次出包前**必须确认 uvp-zlm（ZLMediaKit-UVP）源码有没有改动** ——
 *      有改动就必须重编 ZLM，保证安装包里是最新的 ZLM。
 *   ④ schema 基线全方言一致：schema.ir.json 生成的四份全量脚本、SQLite 基线
 *      （sqlitebaseline/baseline.sql）都不能过期，且空 SQLite 库要能建起来
 *      （2026-12-17 加：1.2.1 加了列却漏重生成 SQLite 基线，新装直接 500，
 *      发完又补 1.2.2 整轮重出包）。
 *   ⑤ 三平台包内嵌的 nginx 版本必须都等于 `deploy/standalone/build-nginx.sh`
 *      的默认版本（2026-12-17 加：Linux 两份 11 月已升 1.30.6，Windows 那份
 *      vendor 还停在 1.26.2 —— vendor 在 52 机器上不在仓库里，没人发现）。
 *   ⑥ 绿色包体积不得超过 Gitee 单附件上限 100MiB（104,857,600 字节）
 *      （2026-12-17 加：1.2.9 的 linux-amd64 包用默认 gzip -6 打成 104,868,527，
 *      只超 10.9KB 被 Gitee 400 拒，被迫重压 + 重签离线升级包）。
 *   ⑦ release/* 分支必须包含 develop 基线（2026-12-17 加：1.2.9 基于旧分支切出，
 *      合入 develop 后才暴露 nginx 1.30.6、UVP_SRCDIR 挂载、arm64 buildinfo 缺失，整包重编多轮）。
 *
 * 第三条是这套检查里唯一"看外部世界"的一项：比对 `deploy/zlm-artifacts.lock.json`
 * 记录的被验收补丁提交，与 ZLMediaKit-UVP 远端 HEAD。落后 ⇒ 直接 BLOCK，别不吭声出包。
 * 第四、五条只读本仓库 + 本机 python3，不联网。
 *
 * 用法：
 *   node scripts/release-preflight.mjs                    # 查 server/version.json 那一版
 *   node scripts/release-preflight.mjs --version 1.1.31
 *   node scripts/release-preflight.mjs --dir /path/to/产物目录
 *   node scripts/release-preflight.mjs --offline          # 不联网，ZLM 一项降级为 WARN
 *   node scripts/release-preflight.mjs --zlm-head <sha>   # 指定远端 HEAD（自测/离线复现用）
 *
 * 退出码：0 全部就绪；1 有 BLOCK（缺产物 / ZLM 需要重编）；2 用法错误。
 * ⛔ 只有 WARN 不算失败 —— 网络不通不该拦住已经打好的包。
 */
import { execFileSync, spawnSync } from 'node:child_process';
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs';
import { dirname, join, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
import { gunzipSync, inflateRawSync } from 'node:zlib';

const REPO_ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const LOCK_PATH = join(REPO_ROOT, 'deploy', 'zlm-artifacts.lock.json');
const NGINX_BUILD_SCRIPT = join(REPO_ROOT, 'deploy', 'standalone', 'build-nginx.sh');
const ZLM_REMOTE = process.env.UVP_ZLM_REPO || 'https://github.com/Frank-Coding97/ZLMediaKit-UVP.git';
const ZLM_SLUG = process.env.UVP_ZLM_SLUG || 'Frank-Coding97/ZLMediaKit-UVP';

/** 三平台绿色包：老板说的"安装包"，缺一个就不算齐。 */
export const GREEN_PACKAGES = [
  'uvp-gb28181-linux-amd64-{v}.tar.gz',
  'uvp-gb28181-linux-arm64-{v}.tar.gz',
  'uvp-gb28181-windows-amd64-{v}.zip'
];

/** Gitee Release 单附件硬上限：100MiB（2026-12-17 1.2.9 实测 104,868,527 被 400 拒）。 */
export const GITEE_ATTACHMENT_LIMIT_BYTES = 104_857_600;

/** docker 离线包：amd64 与 arm64 都必须有（规则①）。 */
export const DOCKER_PACKAGES = [
  'uvp-gb28181-docker-linux-amd64-{v}.tar.gz',
  'uvp-gb28181-docker-linux-arm64-{v}.tar.gz'
];

/** 升级包：两种命名都认（在线升级 .upgrade.tar / 增量 .incremental.tar.gz），按平台各一份。 */
export const UPGRADE_TARGETS = [
  { name: 'linux-amd64', patterns: ['.upgrade.tar', '.incremental.tar.gz'], hints: ['linux-amd64', 'linux_amd64'] },
  { name: 'linux-arm64', patterns: ['.upgrade.tar', '.incremental.tar.gz'], hints: ['linux-arm64', 'linux_arm64'] },
  { name: 'windows-amd64', patterns: ['.upgrade.tar', '.incremental.tar.gz', '.incremental.zip'], hints: ['windows-amd64', 'windows_amd64'] }
];

function walk(dir, depth = 0) {
  if (depth > 3) return [];
  const out = [];
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = join(dir, entry.name);
    if (entry.isDirectory()) out.push(...walk(full, depth + 1));
    else if (entry.isFile()) out.push(full);
  }
  return out;
}

export function collectFiles(dir) {
  if (!existsSync(dir) || !statSync(dir).isDirectory()) return [];
  return walk(dir).map((path) => ({
    path,
    // 统一成 / 分隔的相对路径，便于在 Windows 出包机上也能匹配
    rel: path.slice(dir.length + 1).split(sep).join('/'),
    name: path.split(/[\\/]/).pop(),
    bytes: statSync(path).size
  }));
}

export function readVersion(version, dir) {
  if (version) return version;
  const json = JSON.parse(readFileSync(join(REPO_ROOT, 'server', 'version.json'), 'utf8'));
  if (!json.version) throw new Error('server/version.json 里没有 version 字段');
  return String(json.version);
}

/**
 * 检查产物是否齐。返回 { checks: [{ level, title, detail }] }，level ∈ OK/WARN/BLOCK。
 * 纯函数式（只看传进来的文件列表），不碰网络，方便单测。
 */
export function checkArtifacts(files, version) {
  const checks = [];
  const names = new Set(files.map((file) => file.name));

  for (const template of GREEN_PACKAGES) {
    const name = template.replace('{v}', version);
    const file = files.find((item) => item.name === name);
    if (file) {
      checks.push({ level: 'OK', title: '绿色包', detail: name });
      if (typeof file.bytes === 'number' && file.bytes > GITEE_ATTACHMENT_LIMIT_BYTES) {
        checks.push({
          level: 'BLOCK',
          title: 'Gitee 附件 100MiB 上限',
          detail: `${name} 实测 ${file.bytes} 字节（${(file.bytes / 1048576).toFixed(2)} MiB）> `
            + `${GITEE_ATTACHMENT_LIMIT_BYTES}（100 MiB），Gitee 上传会被 400 拒绝 —— `
            + '用 `build-standalone.sh`（已改 gzip -9 -n）重打；已打好的包可重压：'
            + '`gzip -dc 包 > /tmp/u.tar && gzip -9 -n -c /tmp/u.tar > 新包`，再重算 .sha256 并重签对应离线升级包'
        });
      }
      if (!names.has(`${name}.sha256`)) {
        checks.push({ level: 'WARN', title: '绿色包校验值', detail: `缺 ${name}.sha256（发布时会重算，但现场核对就没得比了）` });
      }
    } else {
      checks.push({ level: 'BLOCK', title: '绿色包', detail: `缺 ${name}` });
    }
  }

  for (const template of DOCKER_PACKAGES) {
    const name = template.replace('{v}', version);
    if (names.has(name)) {
      checks.push({ level: 'OK', title: 'docker 离线包', detail: name });
    } else {
      checks.push({ level: 'BLOCK', title: 'docker 离线包', detail: `缺 ${name}（规则①：出 docker 包必须两个架构一起出）` });
    }
  }

  for (const target of UPGRADE_TARGETS) {
    const hit = files.find(
      (file) =>
        target.patterns.some((suffix) => file.name.endsWith(suffix)) &&
        target.hints.some((hint) => file.name.toLowerCase().includes(hint))
    );
    if (hit) {
      checks.push({ level: 'OK', title: '升级包', detail: hit.rel });
    } else {
      checks.push({ level: 'BLOCK', title: '升级包', detail: `缺 ${target.name} 的升级包（规则②）` });
    }
  }

  return { checks };
}

/** 出包应该带的 nginx 版本 = build-nginx.sh 的默认 UVP_NGINX_VERSION（唯一真源）。 */
export function expectedNginxVersion(scriptPath = NGINX_BUILD_SCRIPT) {
  const text = readFileSync(scriptPath, 'utf8');
  const match = text.match(/^NGINX_VERSION="\$\{UVP_NGINX_VERSION:-(\d+\.\d+\.\d+)\}"/m);
  if (!match) throw new Error('build-nginx.sh 里读不到 UVP_NGINX_VERSION 默认值');
  return match[1];
}

/** nginx 二进制里一定编进了 `nginx/x.y.z`（`nginx -v` 就是打印它）。 */
export function nginxVersionFromBinary(buffer) {
  const match = buffer.toString('latin1').match(/nginx\/(\d+\.\d+\.\d+)/);
  return match ? match[1] : '';
}

/** tar.gz 包：按 512 字节块找 `vendor/nginx/sbin/nginx` 并读版本串。 */
export function nginxVersionFromTarGz(buffer) {
  const tar = gunzipSync(buffer);
  for (let offset = 0; offset + 512 <= tar.length; ) {
    const header = tar.subarray(offset, offset + 512);
    if (header.every((byte) => byte === 0)) break; // 归档结束块
    const name = header.subarray(0, 100).toString('utf8').replace(/\0.*$/, '');
    const sizeField = header.subarray(124, 136).toString('ascii').replace(/\0.*$/, '').trim();
    const size = sizeField ? Number.parseInt(sizeField, 8) || 0 : 0;
    const dataStart = offset + 512;
    if (/(^|\/)vendor\/nginx\/sbin\/nginx$/.test(name)) {
      return nginxVersionFromBinary(tar.subarray(dataStart, dataStart + size));
    }
    offset = dataStart + Math.ceil(size / 512) * 512;
  }
  return '';
}

/** zip 包（Windows 绿色包）：走中央目录找 `vendor/nginx/nginx.exe` 并读版本串。 */
export function nginxVersionFromZip(buffer) {
  let eocd = -1;
  for (let i = buffer.length - 22; i >= Math.max(0, buffer.length - 22 - 65535); i -= 1) {
    if (buffer.readUInt32LE(i) === 0x06054b50) { eocd = i; break; }
  }
  if (eocd < 0) return '';
  const count = buffer.readUInt16LE(eocd + 10);
  let offset = buffer.readUInt32LE(eocd + 16);
  for (let i = 0; i < count && offset + 46 <= buffer.length; i += 1) {
    if (buffer.readUInt32LE(offset) !== 0x02014b50) break;
    const method = buffer.readUInt16LE(offset + 10);
    const compressedSize = buffer.readUInt32LE(offset + 20);
    const nameLength = buffer.readUInt16LE(offset + 28);
    const extraLength = buffer.readUInt16LE(offset + 30);
    const commentLength = buffer.readUInt16LE(offset + 32);
    const localOffset = buffer.readUInt32LE(offset + 42);
    const name = buffer.subarray(offset + 46, offset + 46 + nameLength).toString('utf8');
    if (/(^|\/)vendor\/nginx\/nginx\.exe$/i.test(name)) {
      // 本地头的 name/extra 长度可能与中央目录不同，必须以本地头为准
      const localNameLength = buffer.readUInt16LE(localOffset + 26);
      const localExtraLength = buffer.readUInt16LE(localOffset + 28);
      const dataStart = localOffset + 30 + localNameLength + localExtraLength;
      const raw = buffer.subarray(dataStart, dataStart + compressedSize);
      const content = method === 8 ? inflateRawSync(raw) : raw;
      return nginxVersionFromBinary(content);
    }
    offset += 46 + nameLength + extraLength + commentLength;
  }
  return '';
}

export function readPackageNginxVersion(filePath, name) {
  const buffer = readFileSync(filePath);
  if (name.endsWith('.tar.gz')) return nginxVersionFromTarGz(buffer);
  if (name.endsWith('.zip')) return nginxVersionFromZip(buffer);
  return '';
}

/**
 * 规则⑤：三平台绿色包内嵌的 nginx 必须是同一版，且等于 build-nginx.sh 默认值。
 * 缺包不在这里报（checkArtifacts 已经 BLOCK，不重复）。读不出来只 WARN。
 */
export function checkNginxVersion({
  files = [],
  version,
  expected = expectedNginxVersion(),
  readVersionOf = readPackageNginxVersion
} = {}) {
  const checks = [];
  for (const template of GREEN_PACKAGES) {
    const name = template.replace('{v}', version);
    const file = files.find((item) => item.name === name);
    if (!file || !file.path) continue;
    let actual = '';
    try {
      actual = readVersionOf(file.path, name);
    } catch (error) {
      checks.push({ level: 'WARN', title: 'nginx 版本', detail: `${name} 读不出内嵌 nginx 版本（${error.message}）` });
      continue;
    }
    if (!actual) {
      checks.push({ level: 'WARN', title: 'nginx 版本', detail: `${name} 里没找到 nginx 版本串（格式变了？请人工确认）` });
    } else if (actual === expected) {
      checks.push({ level: 'OK', title: 'nginx 版本', detail: `${name} → nginx/${actual}` });
    } else {
      checks.push({
        level: 'BLOCK',
        title: 'nginx 版本',
        detail: `${name} 内嵌 nginx/${actual} ≠ build-nginx.sh 默认 ${expected} —— `
          + '重编该平台 nginx（Linux 跑 deploy/standalone/build-nginx.sh；'
          + 'Windows 换 52 上 vendor-src\\nginx，用 nginx.org 的官方 zip）'
      });
    }
  }
  return checks;
}

function run(cmd, args) {
  return execFileSync(cmd, args, { cwd: REPO_ROOT, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });
}

function gitCurrentBranch() {
  return run('git', ['branch', '--show-current']).trim();
}

function gitHasRef(ref) {
  try {
    run('git', ['rev-parse', '--verify', '--quiet', ref]);
    return true;
  } catch {
    return false;
  }
}

function gitIsAncestor(ancestor, descendant) {
  try {
    execFileSync('git', ['merge-base', '--is-ancestor', ancestor, descendant], { cwd: REPO_ROOT, stdio: 'ignore' });
    return true;
  } catch {
    return false;
  }
}

/**
 * 规则⑦：release/* 分支必须包含 develop 基线。
 * 1.2.9 从旧 release 分支切出，合进 develop 才发现 nginx/UVP_SRCDIR/buildinfo/ZLM 锁全是旧的 ⇒ 整包重编。
 */
export function checkReleaseBranchBaseline({
  currentBranch = gitCurrentBranch,
  hasRef = gitHasRef,
  isAncestor = gitIsAncestor,
  baseRef = 'develop'
} = {}) {
  let branch = '';
  try {
    branch = String(currentBranch() || '').trim();
  } catch (error) {
    return [{ level: 'WARN', title: '分支基线', detail: `读不到当前分支（${error.message}），无法确认是否包含 ${baseRef} 基线` }];
  }
  if (!branch) {
    return [{ level: 'WARN', title: '分支基线', detail: `当前是 detached HEAD，无法确认 release 分支是否包含 ${baseRef} 基线` }];
  }
  if (!branch.startsWith('release/')) {
    return [{ level: 'OK', title: '分支基线', detail: `当前分支 ${branch} 不是 release/*，跳过 ${baseRef} 基线检查` }];
  }
  let baseExists = false;
  try {
    baseExists = Boolean(hasRef(baseRef));
  } catch {
    baseExists = false;
  }
  if (!baseExists) {
    return [{ level: 'WARN', title: '分支基线', detail: `找不到 ${baseRef} 分支，无法确认 ${branch} 的基线` }];
  }
  let ancestor = false;
  try {
    ancestor = Boolean(isAncestor(baseRef, 'HEAD'));
  } catch (error) {
    return [{ level: 'WARN', title: '分支基线', detail: `无法比较 ${branch} 与 ${baseRef}（${error.message}）` }];
  }
  if (ancestor) {
    return [{ level: 'OK', title: '分支基线', detail: `${branch} 已包含 ${baseRef} 基线` }];
  }
  return [{
    level: 'BLOCK',
    title: '分支基线',
    detail: `${branch} 未包含 ${baseRef}（会缺最新构建修复/nginx 版本；1.2.9 因此重编多轮）—— `
      + `先在 release 分支执行 git merge ${baseRef} 再出包`
  }];
}

/** 通过 GitHub API 判断"远端是否领先"；注入点，单测里换成假实现。 */
export function compareViaGh(patch, remoteHead) {
  const data = JSON.parse(run('gh', ['api', `repos/${ZLM_SLUG}/compare/${patch}...${remoteHead}`]));
  return data;
}

/**
 * ZLM 新鲜度：lock 里记的补丁提交 vs 远端 HEAD。
 * 只在"远端确实领先"时 BLOCK；拿不到信息一律 WARN（不假装知道）。
 */
export function checkZlmFreshness({ offline = false, head = '', compare = compareViaGh } = {}) {
  let lock;
  try {
    lock = JSON.parse(readFileSync(LOCK_PATH, 'utf8'));
  } catch (error) {
    return [{ level: 'WARN', title: 'ZLM 源码', detail: `读不到 deploy/zlm-artifacts.lock.json：${error.message}` }];
  }
  const patch = String(lock.patch_commit || '');
  if (!/^[0-9a-f]{6,40}$/.test(patch)) {
    return [{ level: 'BLOCK', title: 'ZLM 源码', detail: 'lock 里的 patch_commit 无效，无法判断包内 ZLM 是否最新' }];
  }

  let remoteHead = head;
  if (!remoteHead) {
    if (offline) {
      return [{ level: 'WARN', title: 'ZLM 源码', detail: `已跳过联网检查（lock 记录 ${patch}）—— 出包前请单独确认 ZLM 无改动` }];
    }
    try {
      remoteHead = run('git', ['ls-remote', ZLM_REMOTE, 'HEAD']).trim().split(/\s+/)[0] || '';
    } catch {
      return [{ level: 'WARN', title: 'ZLM 源码', detail: '取不到 ZLMediaKit-UVP 远端 HEAD（网络/凭据），请人工确认' }];
    }
  }
  if (!remoteHead) {
    return [{ level: 'WARN', title: 'ZLM 源码', detail: '远端 HEAD 为空，请人工确认' }];
  }
  if (remoteHead.startsWith(patch) || patch.startsWith(remoteHead)) {
    return [{ level: 'OK', title: 'ZLM 源码', detail: `与已验收构建一致（${patch}）` }];
  }

  // 不同 ⇒ 再问一句"是远端领先，还是两边分叉/落后"
  try {
    const data = compare(patch, remoteHead);
    if (data.ahead_by > 0) {
      const subjects = (data.commits || []).map((item) => `${item.sha.slice(0, 8)} ${String(item.commit.message).split('\n')[0]}`);
      const files = (data.files || []).map((item) => item.filename);
      return [{
        level: 'BLOCK',
        title: 'ZLM 源码',
        detail: [
          `远端比包内构建领先 ${data.ahead_by} 个提交 ⇒ 必须先重编 ZLM（规则③）`,
          ...subjects.slice(0, 5).map((line) => `  · ${line}`),
          files.length ? `  改动文件：${files.slice(0, 6).join('、')}${files.length > 6 ? ` 等 ${files.length} 个` : ''}` : ''
        ].filter(Boolean).join('\n')
      }];
    }
    return [{ level: 'WARN', title: 'ZLM 源码', detail: `远端 HEAD ${remoteHead.slice(0, 8)} 不包含已验收补丁 ${patch}（分叉或回退），请人工确认` }];
  } catch {
    return [{ level: 'WARN', title: 'ZLM 源码', detail: `远端 HEAD ${remoteHead.slice(0, 8)} 与 lock 的 ${patch} 不同，且无法比对先后，请人工确认` }];
  }
}

/** schema 基线一致性门禁：三项都只读本仓库，秒级完成。 */
export const SCHEMA_GATES = [
  {
    title: '全方言全量脚本',
    script: 'server/resource/database/baseline/generate_sql.py',
    args: ['--check'],
    okDetail: 'MySQL / PostgreSQL / SQL Server / 达梦 全量脚本与 schema.ir.json 一致',
    failHint: '改了 schema.ir / seeds 后要跑 python3 server/resource/database/baseline/generate_sql.py 重新生成四方言脚本'
  },
  {
    title: 'SQLite 基线',
    script: 'server/resource/database/sqlitebaseline/generate.py',
    args: ['--check'],
    okDetail: 'sqlitebaseline/baseline.sql 与 uvp-gb28181.sql 的重新生成结果一致',
    failHint: 'baseline.sql 过期（新装 SQLite 库会缺列/索引）——先重跑 generate_sql.py，再跑 python3 server/resource/database/sqlitebaseline/generate.py'
  },
  {
    title: 'SQLite 空库冒烟',
    script: 'server/resource/database/sqlitebaseline/verify_baseline.py',
    args: [],
    okDetail: 'baseline.sql 在空 SQLite 库上建表 / 索引 / 种子 / casbin / admin 全部通过',
    failHint: '空 SQLite 库建库校验失败（新装会起不来或接口 500）'
  }
];

function tailLines(text, count = 4) {
  return String(text || '')
    .split(/\r?\n/)
    .map((line) => line.trimEnd())
    .filter((line) => line.trim())
    .slice(-count)
    .map((line) => `  ${line}`)
    .join('\n');
}

function runPythonScript(script, args, python) {
  const result = spawnSync(python, [join(REPO_ROOT, script), ...args], {
    cwd: REPO_ROOT,
    encoding: 'utf8',
    timeout: 120_000
  });
  if (result.error) throw result.error;
  return { status: result.status ?? 1, output: `${result.stdout || ''}${result.stderr || ''}` };
}

/**
 * schema 基线一致性（规则④）。每项返回一条检查结果；
 * 找不到 python3（或执行失败）只 WARN —— 环境缺工具不该冒充"基线错了"。
 */
export function checkSchemaBaseline({
  python = process.env.UVP_PYTHON || 'python3',
  runScript = (script, args) => runPythonScript(script, args, python)
} = {}) {
  const checks = [];
  for (const gate of SCHEMA_GATES) {
    let result;
    try {
      result = runScript(gate.script, gate.args);
    } catch (error) {
      const missing = error && error.code === 'ENOENT';
      checks.push({
        level: 'WARN',
        title: gate.title,
        detail: missing
          ? `找不到 ${python}，无法校验 ${gate.script}（装好 python3 或设 UVP_PYTHON 后重跑）`
          : `执行 ${gate.script} 失败：${error.message}，请人工确认`
      });
      continue;
    }
    if (result.status === 0) {
      checks.push({ level: 'OK', title: gate.title, detail: gate.okDetail });
    } else {
      checks.push({
        level: 'BLOCK',
        title: gate.title,
        detail: `${gate.failHint}\n${tailLines(result.output)}`
      });
    }
  }
  return checks;
}

function parseArgs(argv) {
  const options = { version: '', dir: '', offline: false, head: '' };
  for (let i = 0; i < argv.length; i += 1) {
    switch (argv[i]) {
      case '--version': options.version = argv[++i] || ''; break;
      case '--dir': options.dir = argv[++i] || ''; break;
      case '--offline': options.offline = true; break;
      case '--zlm-head': options.head = argv[++i] || ''; break;
      case '-h':
      case '--help': options.help = true; break;
      default: throw new Error(`未知参数：${argv[i]}`);
    }
  }
  return options;
}

const ICON = { OK: '✅', WARN: '⚠️ ', BLOCK: '⛔' };

function main() {
  let options;
  try {
    options = parseArgs(process.argv.slice(2));
  } catch (error) {
    console.error(error.message);
    return 2;
  }
  if (options.help) {
    console.log('用法: node scripts/release-preflight.mjs [--version X] [--dir DIR] [--offline] [--zlm-head SHA]');
    return 0;
  }

  const version = readVersion(options.version);
  const dir = options.dir ? resolve(options.dir) : join(REPO_ROOT, 'release-output', version);
  const files = collectFiles(dir);
  const checks = [
    ...checkZlmFreshness({ offline: options.offline, head: options.head }),
    ...checkSchemaBaseline(),
    ...checkReleaseBranchBaseline(),
    ...checkArtifacts(files, version).checks,
    ...checkNginxVersion({ files, version })
  ];

  console.log(`发版预检 · 版本 ${version} · 产物目录 ${dir}`);
  console.log('');
  for (const check of checks) {
    console.log(`${ICON[check.level]} ${check.title}：${check.detail}`);
  }

  const blocked = checks.filter((check) => check.level === 'BLOCK');
  const warned = checks.filter((check) => check.level === 'WARN');
  console.log('');
  console.log(`合计 ${checks.length - blocked.length - warned.length} 项就绪 · ${warned.length} 项待确认 · ${blocked.length} 项阻断`);
  if (blocked.length) {
    console.log('结论：还不具备发版条件，上面 ⛔ 的补齐后再跑一次。');
    return 1;
  }
  console.log('结论：三平台包 / 双架构 docker 包 / 升级包 / ZLM 新鲜度 / schema 基线 / 分支基线 / nginx 版本 / 附件体积 全部就位。');
  return 0;
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  process.exitCode = main();
}
