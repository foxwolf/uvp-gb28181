#!/usr/bin/env node
// 官网发布生效等待 + 超时兜底部署。
//
// 背景：每次发版都要把官网仓库推到 master，等 Gitee Go 流水线自动构建并 deploy-uvp-site
// 上线（正常约 1 分钟）。1.2.1 那次推完等了 10 分钟还没切版本，最后靠手工把本地
// vitepress build 产物传上去执行 deploy-uvp-site 才结束。
//
// 本脚本把这段固化：
//   1. 轮询线上三项标记（下载页最新版本 / 升级日志首节 / 在线升级通道 release_id）；
//   2. 默认最多等 90 秒；还没切就自动本机构建官网（pnpm build）→ scp → deploy-uvp-site；
//   3. 部署后复核线上，仍未生效则报错并给出排查方向。
//
// 用法：
//   node scripts/site-rollout.mjs --version 1.2.2
//   node scripts/site-rollout.mjs --version 1.2.2 --wait 60
//   node scripts/site-rollout.mjs --version 1.2.2 --no-fallback   # 只等不兜底
//
// ⛔ 兜底部署只认官网仓库已提交、且与 origin/master 一致的工作区（脏工作区/未推提交拒绝），
//    避免把别的会话在途改动或未发布内容顺手带到线上。

import { existsSync, readFileSync, rmSync, statSync } from 'node:fs';
import { spawn } from 'node:child_process';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const REPO_ROOT = path.resolve(import.meta.dirname, '..');
const DEFAULT_SITE_REPO = '/Users/menglulu/code/uvp/uvplatform-website';
const DEFAULT_BASE_URL = 'https://uvplatform.com';
const DEFAULT_SITE_SERVER = 'ubuntu@62.234.152.39';
const DEFAULT_SSH_KEY = path.join(os.homedir(), '.ssh', 'id_ed25519_home_relay');

const DOWNLOAD_PAGE_PATH = '/downloads/uvp-gb28181';
const CHANGELOG_PAGE_PATH = '/changelog/uvp-gb28181';
const UPGRADE_CHANNEL_PATH = '/upgrades/channels/stable/manifest.json';

const HELP = `用法：node scripts/site-rollout.mjs --version <版本号> [选项]

推完官网 master 后运行：轮询线上是否已切到新版本；超时自动本机构建并 deploy-uvp-site 兜底。

选项：
  --version <版本号>    期望上线的 UVP-GB28181 版本（默认读仓库 VERSION）
  --site-repo <路径>    官网仓库路径（默认 ${DEFAULT_SITE_REPO}）
  --base-url <地址>     官网地址（默认 ${DEFAULT_BASE_URL}）
  --wait <秒>           等自动流水线生效的时长，默认 90
  --interval <秒>       轮询间隔，默认 5
  --verify-wait <秒>    兜底部署后复核的等待时长，默认 45
  --no-fallback         超时只报错，不做本地构建与兜底部署
  --help                显示本帮助

判据（三项同时满足才算上线）：
  1. 下载页把该版本选为最新版本（<option value="<版本>" selected>）
  2. 升级日志首节标题是该版本（<h2>...<版本>（...）
  3. 在线升级通道 stable 指针 release_id 指向该版本
`;

function seconds(ms) {
  return `${(Math.max(0, ms) / 1000).toFixed(1)}s`;
}

function escapeRegExp(text) {
  return text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function readDefaultVersion() {
  const file = path.join(REPO_ROOT, 'VERSION');
  if (!existsSync(file)) throw new Error('找不到 VERSION 文件，请用 --version 指定版本号');
  return readFileSync(file, 'utf8').trim();
}

export function parseArgs(argv) {
  const args = {
    version: '',
    siteRepo: DEFAULT_SITE_REPO,
    baseUrl: DEFAULT_BASE_URL,
    wait: 90,
    interval: 5,
    verifyWait: 45,
    noFallback: false,
    help: false,
  };
  const takeValue = (name, index) => {
    const value = argv[index + 1];
    if (value === undefined || value.startsWith('--')) throw new Error(`${name} 缺少取值`);
    return value;
  };
  const parseSeconds = (name, raw) => {
    if (!/^\d+$/.test(String(raw))) throw new Error(`${name} 必须是非负整数秒（收到 ${raw}）`);
    return Number.parseInt(raw, 10);
  };
  for (let i = 0; i < argv.length; i += 1) {
    switch (argv[i]) {
      case '--version': args.version = takeValue('--version', i); i += 1; break;
      case '--site-repo': args.siteRepo = takeValue('--site-repo', i); i += 1; break;
      case '--base-url': args.baseUrl = takeValue('--base-url', i); i += 1; break;
      case '--wait': args.wait = parseSeconds('--wait', takeValue('--wait', i)); i += 1; break;
      case '--interval': args.interval = parseSeconds('--interval', takeValue('--interval', i)); i += 1; break;
      case '--verify-wait': args.verifyWait = parseSeconds('--verify-wait', takeValue('--verify-wait', i)); i += 1; break;
      case '--no-fallback': args.noFallback = true; break;
      case '--help':
      case '-h': args.help = true; break;
      default: throw new Error(`未知参数：${argv[i]}（--help 查看用法）`);
    }
  }
  if (!args.help) {
    if (args.interval < 1) throw new Error('--interval 必须 ≥ 1 秒');
    if (!args.version) args.version = readDefaultVersion();
    args.version = args.version.replace(/^v/, '');
    if (!args.version) throw new Error('版本号不能为空');
    args.baseUrl = args.baseUrl.replace(/\/$/, '');
  }
  return args;
}

function summarize(details) {
  return details
    .map((item) => `${item.label} ${item.ok ? '✓' : `✗（${item.reason || '未通过'}）`}`)
    .join(' · ');
}

function formatFailure(details) {
  return details
    .filter((item) => !item.ok)
    .map((item) => `  - ${item.label}：${item.reason || '未通过'}`)
    .join('\n');
}

// 升级日志页第一个 h2 是页头「升级日志」，版本节标题排在后面；必须取**第一个版本标题**，
// 不能拿整页去搜版本号 —— 否则页面已切到新版时，校验旧版会命中历史章节而误报通过
// （2026-12-17 实测：线上已是 1.2.2，校验 1.2.1 的「升级日志」项被历史节骗成 ✓）。
function latestChangelogVersion(html) {
  const headingPattern = /<h2[^>]*>([\s\S]*?)<\/h2>/g;
  let heading;
  while ((heading = headingPattern.exec(html)) !== null) {
    const text = heading[1].replace(/<[^>]+>/g, '').replace(/\u200b/g, '').trim();
    const versionMatch = text.match(/^v?(\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?)（/);
    if (versionMatch) return versionMatch[1];
  }
  return '';
}

// 线上三项判据。只看状态码会被单页应用兜底页骗过（任意 upgrades 路径都返回 200 HTML），
// 所以下载页认「被 selected 的最新版本」、升级日志认「首个版本标题」、通道认解析出的
// release_id —— 与技能里手工验收的判据一致，并补全了旧文档里已失效的「当前版本 <strong>」。
export async function checkSiteLive({ baseUrl, version, fetchImpl = fetch, now = () => Date.now() }) {
  const stamp = now();
  const esc = escapeRegExp(version);
  const request = async (suffix) => {
    const response = await fetchImpl(`${baseUrl}${suffix}?t=${stamp}`, {
      headers: { 'cache-control': 'no-cache' },
      signal: AbortSignal.timeout(15000),
    });
    if (!response.ok) throw new Error(`HTTP ${response.status}`);
    return response.text();
  };
  const details = [];

  // 1) 下载页：最新版本的下拉项必须被 selected 选中（历史版本只会在未选中的选项里）
  try {
    const html = await request(DOWNLOAD_PAGE_PATH);
    const ok = new RegExp(`<option value="${esc}" selected>`).test(html);
    details.push(ok ? { key: 'downloads', label: '下载页', ok: true }
      : { key: 'downloads', label: '下载页', ok: false, reason: `没有把 ${version} 标为最新版本` });
  } catch (error) {
    details.push({ key: 'downloads', label: '下载页', ok: false, reason: error.message });
  }

  // 2) 升级日志：第一个版本标题必须是该版本
  try {
    const html = await request(CHANGELOG_PAGE_PATH);
    const latest = latestChangelogVersion(html);
    if (latest === version) {
      details.push({ key: 'changelog', label: '升级日志', ok: true });
    } else {
      details.push({
        key: 'changelog',
        label: '升级日志',
        ok: false,
        reason: latest ? `最新一节是 ${latest}，不是 ${version}` : `页面还没出现版本标题`,
      });
    }
  } catch (error) {
    details.push({ key: 'changelog', label: '升级日志', ok: false, reason: error.message });
  }

  // 3) 在线升级通道：stable 指针载荷里的 release_id
  try {
    const body = await request(UPGRADE_CHANNEL_PATH);
    let payload;
    try {
      const envelope = JSON.parse(body);
      if (!envelope || typeof envelope.payload !== 'string') throw new Error('缺少 payload 字段');
      payload = JSON.parse(Buffer.from(envelope.payload, 'base64').toString('utf8'));
    } catch (error) {
      throw new Error(`返回的不是升级通道 JSON，流水线可能还没跑完：${error.message}`);
    }
    if (payload.release_id === version) {
      details.push({ key: 'channel', label: '升级通道', ok: true });
    } else {
      details.push({
        key: 'channel',
        label: '升级通道',
        ok: false,
        reason: `线上仍是 ${payload.release_id || '未知'}（sequence ${payload.sequence ?? '?'}）`,
      });
    }
  } catch (error) {
    details.push({ key: 'channel', label: '升级通道', ok: false, reason: error.message });
  }

  return { live: details.every((item) => item.ok), details };
}

async function waitUntilLive({ fetchImpl, baseUrl, version, waitSec, intervalSec, sleep, now, log }) {
  const maxAttempts = Math.max(1, Math.floor((waitSec * 1000) / (intervalSec * 1000)) + 1);
  const started = now();
  let last;
  for (let attempt = 1; attempt <= maxAttempts; attempt += 1) {
    last = await checkSiteLive({ baseUrl, version, fetchImpl, now });
    log(`  [${seconds(now() - started)}] ${summarize(last.details)}`);
    if (last.live) return { live: true, last, elapsedMs: now() - started };
    if (attempt < maxAttempts) await sleep(intervalSec * 1000);
  }
  return { live: false, last, elapsedMs: now() - started };
}

function defaultRunCommand(command, args, options = {}) {
  return new Promise((resolve, reject) => {
    const child = spawn(command, args, {
      cwd: options.cwd,
      stdio: options.inherit ? 'inherit' : ['ignore', 'pipe', 'pipe'],
      env: process.env,
    });
    let stdout = '';
    let stderr = '';
    if (!options.inherit) {
      child.stdout.on('data', (chunk) => { stdout += chunk; });
      child.stderr.on('data', (chunk) => { stderr += chunk; });
    }
    child.on('error', reject);
    child.on('close', (code) => {
      if (code === 0) {
        resolve({ stdout, stderr });
        return;
      }
      const detail = (stderr || stdout).trim().slice(0, 500);
      reject(new Error(`${command} ${args.slice(0, 2).join(' ')}… 退出码 ${code}${detail ? `：${detail}` : ''}`));
    });
  });
}

async function deployFallback({ siteRepo, server, sshKey, runCommand, log, now }) {
  const git = async (args) => (await runCommand('git', ['-C', siteRepo, ...args], {})).stdout.trim();

  const dirty = await git(['status', '--porcelain']);
  if (dirty) {
    throw new Error(`官网仓库有未提交改动，拒绝用工作区内容兜底部署：\n${dirty}\n请先提交并推送（或清理）后再重试。`);
  }
  const head = await git(['rev-parse', 'HEAD']);
  let upstream = '';
  try {
    upstream = await git(['rev-parse', '--verify', 'refs/remotes/origin/master']);
  } catch {
    upstream = '';
  }
  if (!upstream) {
    throw new Error('官网仓库读不到 origin/master，无法确认本地提交已推送；请先确认远端与分支后再重试。');
  }
  if (head !== upstream) {
    throw new Error(`官网仓库 HEAD（${head.slice(0, 8)}）与 origin/master（${upstream.slice(0, 8)}）不一致，本地提交还没推送；先 git push origin master 再重试兜底部署。`);
  }

  log('  1/4 本机构建官网（pnpm build）…');
  const buildStarted = now();
  await runCommand('pnpm', ['build'], { cwd: siteRepo, inherit: true });
  const distDir = path.join(siteRepo, 'docs', '.vitepress', 'dist');
  if (!existsSync(path.join(distDir, 'index.html'))) {
    throw new Error(`pnpm build 后找不到 ${path.join(distDir, 'index.html')}，构建产物不完整`);
  }
  log(`  构建完成（${seconds(now() - buildStarted)}）`);

  const stamp = new Date(now()).toISOString().replace(/[-:T]/g, '').slice(0, 14);
  const localArchive = path.join(os.tmpdir(), `uvp-site-fallback-${stamp}.tar.gz`);
  const remoteArchive = `/tmp/uvp-site-fallback-${stamp}.tar.gz`;
  try {
    log('  2/4 打包站点产物…');
    await runCommand('tar', ['-czf', localArchive, '-C', distDir, '.'], {});
    const sizeBytes = existsSync(localArchive) ? statSync(localArchive).size : 0;
    log(`  3/4 上传到官网服务器 ${server}（${(sizeBytes / 1048576).toFixed(1)} MB）…`);
    const uploadStarted = now();
    await runCommand('scp', [
      '-q',
      '-o', 'StrictHostKeyChecking=no',
      '-o', 'ConnectTimeout=20',
      '-o', 'BatchMode=yes',
      '-i', sshKey,
      localArchive,
      `${server}:${remoteArchive}`,
    ], {});
    log(`  上传完成（${seconds(now() - uploadStarted)}），切换线上版本…`);
    const { stdout } = await runCommand('ssh', [
      '-o', 'StrictHostKeyChecking=no',
      '-o', 'ConnectTimeout=20',
      '-o', 'BatchMode=yes',
      '-i', sshKey,
      server,
      `deploy-uvp-site '${remoteArchive}'`,
    ], {});
    log(`  4/4 ${(stdout || '').trim() || 'deploy-uvp-site 已执行'}`);
  } finally {
    rmSync(localArchive, { force: true });
  }
}

export async function runCli(argv, deps = {}) {
  const {
    fetchImpl = globalThis.fetch,
    runCommand = defaultRunCommand,
    sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
    now = () => Date.now(),
    log = console.log,
  } = deps;

  const args = parseArgs(argv);
  if (args.help) {
    log(HELP);
    return 0;
  }
  const version = args.version;
  const server = process.env.UVP_SITE_SERVER || DEFAULT_SITE_SERVER;
  const sshKey = process.env.UVP_SITE_SSH_KEY || DEFAULT_SSH_KEY;

  log(`检查官网是否已上线 UVP-GB28181 ${version}（${args.baseUrl}）`);
  log(`等待自动流水线生效：最多 ${args.wait}s，每 ${args.interval}s 检查一次`);
  const pollStarted = now();
  const waited = await waitUntilLive({
    fetchImpl, baseUrl: args.baseUrl, version,
    waitSec: args.wait, intervalSec: args.interval, sleep, now, log,
  });
  if (waited.live) {
    log(`\n✅ 官网已上线 ${version}（用时 ${seconds(waited.elapsedMs)}，自动流程正常，未触发兜底部署）`);
    return 0;
  }
  log(`\n⏱ 等待 ${args.wait}s 官网仍未切到 ${version}：\n${formatFailure(waited.last.details)}`);
  if (args.noFallback) {
    log('已指定 --no-fallback，不执行兜底部署。');
    return 1;
  }

  log('\n触发兜底部署：用官网仓库当前提交本地构建，经 deploy-uvp-site 切换线上版本');
  try {
    await deployFallback({ siteRepo: args.siteRepo, server, sshKey, runCommand, log, now });
  } catch (error) {
    log(`\n❌ 兜底部署失败：${error.message}`);
    return 1;
  }

  log(`\n兜底部署完成，复核线上（最多 ${args.verifyWait}s）…`);
  const verified = await waitUntilLive({
    fetchImpl, baseUrl: args.baseUrl, version,
    waitSec: args.verifyWait, intervalSec: args.interval, sleep, now, log,
  });
  const total = seconds(now() - pollStarted);
  if (verified.live) {
    log(`\n✅ 官网已上线 ${version}（兜底部署生效，总用时 ${total}）`);
    return 0;
  }
  log(`\n❌ 兜底部署后 ${args.verifyWait}s 内线上仍未切到 ${version}：\n${formatFailure(verified.last.details)}`);
  log('   若「升级通道」仍指向旧版本：多半是仓库里漏跑 publish-upgrade-channel.mjs，重新生成清单并提交推送后再跑本脚本。');
  return 1;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  runCli(process.argv.slice(2))
    .then((code) => { process.exitCode = code; })
    .catch((error) => {
      console.error(`错误：${error.message}`);
      process.exitCode = 1;
    });
}
