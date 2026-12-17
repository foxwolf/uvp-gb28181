#!/usr/bin/env node
/**
 * 三平台离线升级包一键生成 + 预检 + 发布演练（2026-12-17 1.2.9 复盘后加）。
 *
 * 1.2.9 手工拼 payload、跑三次 sign-upgrade-manifest、重压绿色包后漏重签 amd64 离线包，
 * 返工了一次。这里把这段固定成一条命令：
 *   1) 从三平台绿色包读取 build_id（并校验版本 / 一致性，可用 --build-id 覆盖）；
 *   2) 生成 stable 通道的签名清单（sequence 默认取官网通道指针 + 1）与离线升级包
 *      uvp-<版本>-<平台>.upgrade.tar + .sha256；
 *   3) 紧接着跑 scripts/release-preflight.mjs（缺件 / 体积 / nginx / 基线一次查完）；
 *   4) 再跑 scripts/publish-release.mjs --dry-run（默认只演练 Gitee + 官网自托管）。
 *
 * 用法：
 *   node scripts/build-offline-upgrades.mjs --version 1.2.10
 *   node scripts/build-offline-upgrades.mjs --version 1.2.10 --sequence 28
 *   node scripts/build-offline-upgrades.mjs --version 1.2.10 --dry-run
 *
 * 退出码：0 成功；1 生成/预检/演练失败；2 用法或输入错误。
 */
import { createHash } from 'node:crypto';
import { execFileSync, spawnSync } from 'node:child_process';
import { createReadStream } from 'node:fs';
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const REPO_ROOT = path.resolve(import.meta.dirname, '..');
const SIGN_SCRIPT = path.join(REPO_ROOT, 'scripts', 'sign-upgrade-manifest.mjs');
const PREFLIGHT_SCRIPT = path.join(REPO_ROOT, 'scripts', 'release-preflight.mjs');
const PUBLISH_SCRIPT = path.join(REPO_ROOT, 'scripts', 'publish-release.mjs');
const DEFAULT_SITE_DIR = path.join(os.homedir(), 'code', 'uvp', 'uvplatform-website', 'docs', 'public', 'upgrades');
const DEFAULT_PRIVATE_KEY = path.join(os.homedir(), '.uvp-release-keys', 'uvp-release-v1.pem');
const DEFAULT_GITEE_REPO = 'Frank-Coding/uvp-gb28181';

export const PLATFORMS = [
  { key: 'linux-amd64', os: 'linux', arch: 'amd64', ext: 'tar.gz' },
  { key: 'linux-arm64', os: 'linux', arch: 'arm64', ext: 'tar.gz' },
  { key: 'windows-amd64', os: 'windows', arch: 'amd64', ext: 'zip' }
];

export function parseArgs(argv) {
  const args = {
    version: '',
    sequence: '',
    buildId: '',
    keyId: 'uvp-release-v1',
    privateKey: DEFAULT_PRIVATE_KEY,
    siteDir: DEFAULT_SITE_DIR,
    giteeRepo: DEFAULT_GITEE_REPO,
    outDir: '',
    notes: '',
    dryRun: false,
    skipPreflight: false,
    skipPublishDryRun: false,
    keepManifests: false,
    help: false
  };
  for (let i = 0; i < argv.length; i += 1) {
    switch (argv[i]) {
      case '--version': args.version = argv[++i] || ''; break;
      case '--sequence': args.sequence = argv[++i] || ''; break;
      case '--build-id': args.buildId = argv[++i] || ''; break;
      case '--key-id': args.keyId = argv[++i] || ''; break;
      case '--private-key': args.privateKey = argv[++i] || ''; break;
      case '--site-dir': args.siteDir = argv[++i] || ''; break;
      case '--gitee-repo': args.giteeRepo = argv[++i] || ''; break;
      case '--out-dir': args.outDir = argv[++i] || ''; break;
      case '--notes': args.notes = argv[++i] || ''; break;
      case '--dry-run': args.dryRun = true; break;
      case '--skip-preflight': args.skipPreflight = true; break;
      case '--skip-publish-dry-run': args.skipPublishDryRun = true; break;
      case '--keep-manifests': args.keepManifests = true; break;
      case '-h':
      case '--help': args.help = true; break;
      default: throw new Error(`未知参数：${argv[i]}`);
    }
  }
  return args;
}

/** 升版说明去掉一级标题与「发布日期」行，得到给客户端展示的正文。 */
export function stripReleaseNotes(text) {
  return String(text || '')
    .split(/\r?\n/)
    .filter((line) => !/^#\s/.test(line) && !/^发布日期\s*[:：]/.test(line.trim()))
    .join('\n')
    .replace(/^\n+/, '')
    .trim();
}

export function buildReleasePayload({ version, buildId, sequence, notes, publishedAt }) {
  const payload = {
    schema_version: 1,
    channel: 'stable',
    sequence,
    release_id: version,
    version,
    build_id: buildId,
    published_at: publishedAt,
    min_updater_protocol: 1
  };
  if (notes) payload.release_notes = notes;
  return payload;
}

/** 读取官网通道指针当前的 sequence；读不到返回 null。 */
export function readCurrentSequence(siteDir) {
  const file = path.join(siteDir, 'channels', 'stable', 'manifest.json');
  if (!existsSync(file)) return null;
  try {
    const envelope = JSON.parse(readFileSync(file, 'utf8'));
    if (typeof envelope.payload !== 'string') return null;
    const payload = JSON.parse(Buffer.from(envelope.payload, 'base64').toString('utf8'));
    return Number.isSafeInteger(payload.sequence) && payload.sequence > 0 ? payload.sequence : null;
  } catch {
    return null;
  }
}

export function readPackageVersionJson(filePath) {
  const listing = execFileSync('tar', ['-tzf', filePath], { encoding: 'utf8', maxBuffer: 64 << 20 });
  const entry = listing.split('\n').find((name) => name.endsWith('/version.json'));
  if (!entry) throw new Error(`安装包内缺少 version.json：${path.basename(filePath)}`);
  const raw = execFileSync('tar', ['-xzOf', filePath, entry], { encoding: 'utf8', maxBuffer: 1 << 20 });
  const parsed = JSON.parse(raw);
  if (typeof parsed.version !== 'string' || typeof parsed.build_id !== 'string') {
    throw new Error(`安装包 version.json 格式不符：${path.basename(filePath)}`);
  }
  return parsed;
}

async function hashFile(filePath) {
  const hash = createHash('sha256');
  for await (const chunk of createReadStream(filePath)) hash.update(chunk);
  return hash.digest('hex');
}

function resolveBuildId({ version, outDir, buildIdOverride }) {
  const found = new Set();
  for (const platform of PLATFORMS) {
    if (platform.ext !== 'tar.gz') continue;
    const pkgPath = path.join(outDir, `uvp-gb28181-${platform.key}-${version}.tar.gz`);
    if (!existsSync(pkgPath)) throw new Error(`缺少绿色包：${pkgPath}`);
    const info = readPackageVersionJson(pkgPath);
    if (info.version !== version) {
      throw new Error(`${path.basename(pkgPath)} 内版本为 ${info.version}，与目标版本 ${version} 不一致`);
    }
    found.add(info.build_id);
  }
  if (found.size !== 1) throw new Error(`Linux 两个绿色包 build_id 不一致：${[...found].join('、')}`);
  const [buildId] = [...found];
  if (buildIdOverride && buildIdOverride !== buildId) {
    throw new Error(`--build-id ${buildIdOverride} 与绿色包内的 ${buildId} 不一致`);
  }
  return buildId;
}

async function main() {
  let args;
  try {
    args = parseArgs(process.argv.slice(2));
  } catch (error) {
    console.error(error.message);
    return 2;
  }
  if (args.help) {
    console.log('用法: node scripts/build-offline-upgrades.mjs --version <版本> [--sequence N] [--build-id ID] [--dry-run]');
    console.log('      [--out-dir 目录] [--notes 升版说明路径] [--site-dir 官网 upgrades 目录] [--private-key 私钥] [--key-id keyid]');
    console.log('      [--skip-preflight] [--skip-publish-dry-run] [--keep-manifests]');
    return 0;
  }

  const version = args.version || (existsSync(path.join(REPO_ROOT, 'VERSION'))
    ? readFileSync(path.join(REPO_ROOT, 'VERSION'), 'utf8').trim()
    : '');
  if (!version) {
    console.error('缺少 --version（且仓库里没有 VERSION 文件）');
    return 2;
  }
  const outDir = args.outDir ? path.resolve(args.outDir) : path.join(REPO_ROOT, 'release-output', version);
  const notesFile = args.notes ? path.resolve(args.notes) : path.join(REPO_ROOT, 'docs', 'releases', `v${version}.md`);
  if (!existsSync(notesFile)) {
    console.error(`找不到升版说明：${notesFile}\n请先按 docs/releases/README.md 的约定写好，或用 --notes 指定。`);
    return 2;
  }

  let buildId;
  try {
    buildId = resolveBuildId({ version, outDir, buildIdOverride: args.buildId });
  } catch (error) {
    console.error(error.message);
    return 2;
  }

  let sequence;
  if (args.sequence) {
    sequence = Number.parseInt(args.sequence, 10);
    if (!Number.isSafeInteger(sequence) || sequence < 1) {
      console.error(`--sequence 必须是正整数（收到 ${args.sequence}）`);
      return 2;
    }
  } else {
    const current = readCurrentSequence(args.siteDir);
    if (!current) {
      console.error(`读不到官网通道指针 sequence（${args.siteDir}），请显式传 --sequence`);
      return 2;
    }
    sequence = current + 1;
  }

  const notes = stripReleaseNotes(readFileSync(notesFile, 'utf8'));
  const publishedAt = new Date().toISOString().replace(/\.\d{3}Z$/, 'Z');

  console.log(`离线升级包生成 · 版本 ${version} · build_id ${buildId} · sequence ${sequence}`);
  console.log(`产物目录：${outDir}`);
  console.log(`升版说明：${path.relative(REPO_ROOT, notesFile) || notesFile}（正文 ${notes.length} 字）`);

  const plan = PLATFORMS.map((platform) => {
    const pkgName = `uvp-gb28181-${platform.key}-${version}.${platform.ext}`;
    const pkgPath = path.join(outDir, pkgName);
    const offlineName = `uvp-${version}-${platform.key}.upgrade.tar`;
    const offlinePath = path.join(outDir, offlineName);
    const url = `https://gitee.com/${args.giteeRepo}/releases/download/v${version}/${pkgName}`;
    return {
      ...platform,
      pkgName,
      pkgPath,
      offlineName,
      offlinePath,
      url,
      artifact: `*/${platform.os}/${platform.arch}|${pkgPath}|${url}`
    };
  });

  for (const item of plan) {
    if (!existsSync(item.pkgPath)) {
      console.error(`缺少绿色包：${item.pkgPath}`);
      return 2;
    }
  }

  if (args.dryRun) {
    console.log('\n演练：只打印计划，不生成文件。');
    console.log(JSON.stringify(buildReleasePayload({ version, buildId, sequence, notes, publishedAt }), null, 2).slice(0, 400) + '…');
    for (const item of plan) console.log(`  ${item.offlineName} ← ${item.artifact}`);
    return 0;
  }

  const tempDir = mkdtempSync(path.join(os.tmpdir(), 'uvp-offline-upgrades-'));
  const generated = [];
  try {
    for (const item of plan) {
      const payloadPath = path.join(tempDir, `payload-${item.key}.json`);
      const manifestPath = path.join(tempDir, `manifest-${item.key}.json`);
      writeFileSync(payloadPath, `${JSON.stringify(buildReleasePayload({ version, buildId, sequence, notes, publishedAt }), null, 2)}\n`);
      console.log(`\n[${item.key}] 签名并打包 ${item.offlineName}`);
      execFileSync(process.execPath, [
        SIGN_SCRIPT,
        '--payload', payloadPath,
        '--key-id', args.keyId,
        '--private-key', args.privateKey,
        '--artifact', item.artifact,
        '--out', manifestPath,
        '--offline-out', item.offlinePath
      ], { cwd: REPO_ROOT, stdio: 'inherit' });
      const sha256 = await hashFile(item.offlinePath);
      writeFileSync(`${item.offlinePath}.sha256`, `${sha256}  ${item.offlineName}\n`);
      generated.push({ ...item, sha256 });
    }
  } catch (error) {
    console.error(`\n生成失败：${error.message}`);
    return 1;
  } finally {
    if (args.keepManifests) {
      console.log(`\n签名清单保留在：${tempDir}`);
    } else {
      rmSync(tempDir, { recursive: true, force: true });
    }
  }

  console.log('\n生成完成：');
  for (const item of generated) {
    console.log(`  ${item.offlineName}  ${item.sha256.slice(0, 12)}…  ${item.url}`);
  }

  if (!args.skipPreflight) {
    console.log('\n--- 发版预检 ---');
    const preflight = spawnSync(process.execPath, [PREFLIGHT_SCRIPT, '--version', version, '--dir', outDir], { stdio: 'inherit' });
    if (preflight.status !== 0) {
      console.error('\n预检未通过，先按上面 ⛔ 项修正后重跑。');
      return 1;
    }
  }

  if (!args.skipPublishDryRun) {
    console.log('\n--- 发布演练（默认只演练 Gitee + 官网自托管） ---');
    const publish = spawnSync(process.execPath, [PUBLISH_SCRIPT, '--version', version, '--dry-run'], { stdio: 'inherit' });
    if (publish.status !== 0) {
      console.error('\n发布演练未通过，先按上面提示修正后重跑。');
      return 1;
    }
  }

  console.log('\n结论：三平台离线升级包已生成，预检与发布演练通过。');
  return 0;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main().then((code) => {
    process.exitCode = code;
  }).catch((error) => {
    console.error(error.stack || error.message);
    process.exitCode = 1;
  });
}
