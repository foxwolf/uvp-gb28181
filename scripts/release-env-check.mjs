#!/usr/bin/env node
/**
 * 发版前构建环境自检（2026-12-17 1.2.9 复盘后加）。
 *
 * 目的：把「三台构建机的环境欠账」在开跑前一次查清，而不是编到一半才炸：
 *   · 1.2.9 在 hub-66 上发现缺源码包 / 缺基础镜像 / 无 GNU tar / nginx 还是 1.30.6；
 *   · 52 上缺 web/dist 又没装 node_modules，带默认参数跑会先失败一次；
 *   · 220 上每次都要显式给 go/node 的 PATH（非交互 SSH 不加载 .bashrc）。
 *
 * 做法：机器探测命令（probe）和判定规则（expect）放在仓库外的
 * `~/.workbuddy/uvp-release-builders.json`（含连接方式，不进 git）；
 * 本脚本并行在三台机器上执行 probe，解析 `key=value` 行并按规则判定。
 *
 * 用法：
 *   node scripts/release-env-check.mjs                 # 本地基线 + 全部构建机
 *   node scripts/release-env-check.mjs --only dev-220  # 只查一台（逗号分隔可多台）
 *   node scripts/release-env-check.mjs --local-only    # 只查本地（分支基线）
 *   node scripts/release-env-check.mjs --config <path> # 指定配置文件
 *
 * 配置文件格式（JSON）：
 *   {
 *     "builders": [
 *       {
 *         "name": "dev-220",
 *         "role": "linux-amd64",
 *         "exec": ["/path/to/ssh-wrapper", "exec", "dev-220"],
 *         "probe": "shell command printing key=value lines",
 *         "expect": [
 *           { "key": "go", "op": "equals", "value": "ok", "label": "Go 工具链", "hint": "..." },
 *           { "key": "disk_gb", "op": "min", "value": 20, "label": "磁盘剩余", "level": "WARN" },
 *           { "key": "nginx", "op": "equals", "value": "{{NGINX_VERSION}}", "label": "包内 nginx 版本" }
 *         ]
 *       }
 *     ]
 *   }
 *   op 支持 equals / min / matches；level 默认 BLOCK，可设 WARN；value 里的
 *   {{NGINX_VERSION}} 会替换为 deploy/standalone/build-nginx.sh 的默认版本。
 *
 * 退出码：0 全部就绪；1 有 BLOCK；2 用法 / 配置错误。
 */
import { execFile, execFileSync } from 'node:child_process';
import { existsSync, readFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import { checkReleaseBranchBaseline, expectedNginxVersion } from './release-preflight.mjs';

const REPO_ROOT = path.resolve(import.meta.dirname, '..');
const DEFAULT_CONFIG = process.env.UVP_RELEASE_BUILDERS
  || path.join(os.homedir(), '.workbuddy', 'uvp-release-builders.json');
const PROBE_TIMEOUT_MS = Number.parseInt(process.env.UVP_ENV_CHECK_TIMEOUT_MS || '60000', 10) || 60000;

export function parseArgs(argv) {
  const args = { config: DEFAULT_CONFIG, only: [], localOnly: false, skipLocal: false, help: false };
  for (let i = 0; i < argv.length; i += 1) {
    switch (argv[i]) {
      case '--config': args.config = argv[++i] || ''; break;
      case '--only': args.only = String(argv[++i] || '').split(',').map((item) => item.trim()).filter(Boolean); break;
      case '--local-only': args.localOnly = true; break;
      case '--skip-local': args.skipLocal = true; break;
      case '-h':
      case '--help': args.help = true; break;
      default: throw new Error(`未知参数：${argv[i]}`);
    }
  }
  return args;
}

export function parseProbeOutput(stdout) {
  const facts = {};
  for (const line of String(stdout || '').split(/\r?\n/)) {
    const match = /^([A-Za-z0-9_.-]+)=(.*)$/.exec(line.trim());
    if (match) facts[match[1]] = match[2].trim();
  }
  return facts;
}

export function resolveRuleValue(value, { nginxVersion, gitSha } = {}) {
  if (typeof value !== 'string') return value;
  return value
    .replaceAll('{{NGINX_VERSION}}', nginxVersion || expectedNginxVersion())
    .replaceAll('{{GIT_SHA}}', gitSha ?? currentGitSha());
}

export function currentGitSha({ cwd = REPO_ROOT } = {}) {
  try {
    return execFileSync('git', ['rev-parse', '--short=8', 'HEAD'], { cwd, encoding: 'utf8' }).trim();
  } catch {
    return '';
  }
}

/**
 * 按规则判定探针结果。纯函数，方便单测。
 * 返回 [{ level, title, detail }]，level ∈ OK/WARN/BLOCK。
 */
export function evaluateRules(facts, rules = [], { labelPrefix = '', nginxVersion, gitSha } = {}) {
  const checks = [];
  for (const rule of rules) {
    const title = `${labelPrefix}${rule.label || rule.key}`;
    const raw = facts[rule.key];
    const severity = rule.level === 'WARN' ? 'WARN' : 'BLOCK';
    if (raw === undefined || raw === '') {
      checks.push({
        level: severity,
        title,
        detail: `探针没有返回 ${rule.key}${rule.hint ? ` —— ${rule.hint}` : ''}`
      });
      continue;
    }
    const expected = resolveRuleValue(rule.value, { nginxVersion, gitSha });
    let ok = true;
    if (rule.op === 'min') ok = Number(raw) >= Number(expected);
    else if (rule.op === 'matches') ok = new RegExp(String(expected)).test(raw);
    else ok = raw === String(expected);

    if (ok) {
      checks.push({ level: 'OK', title, detail: `${rule.key}=${raw}` });
    } else {
      const want = rule.op === 'min'
        ? `至少 ${expected}`
        : rule.op === 'matches'
          ? `匹配 /${expected}/`
          : `期望 ${expected}`;
      checks.push({
        level: severity,
        title,
        detail: `${rule.key}=${raw}（${want}）${rule.hint ? ` —— ${rule.hint}` : ''}`
      });
    }
  }
  return checks;
}

function runProbe(builder) {
  return new Promise((resolve) => {
    const [cmd, ...prefix] = builder.exec;
    const args = [...prefix, builder.probe];
    execFile(cmd, args, {
      encoding: 'utf8',
      timeout: PROBE_TIMEOUT_MS,
      maxBuffer: 4 * 1024 * 1024,
      env: { ...process.env, ...(builder.env || {}) }
    }, (error, stdout, stderr) => {
      resolve({
        error: error ? error.message : '',
        code: error && typeof error.code === 'number' ? error.code : error ? 1 : 0,
        stdout: stdout || '',
        stderr: stderr || ''
      });
    });
  });
}

async function checkBuilder(builder, { nginxVersion, gitSha }) {
  const labelPrefix = `${builder.name} · `;
  if (!Array.isArray(builder.exec) || !builder.exec.length || typeof builder.probe !== 'string') {
    return [{
      level: 'BLOCK',
      title: `${builder.name} · 配置`,
      detail: '配置缺 exec（数组）或 probe（字符串），无法探测'
    }];
  }
  const result = await runProbe(builder);
  const facts = parseProbeOutput(result.stdout);
  const checks = evaluateRules(facts, builder.expect || [], { labelPrefix, nginxVersion, gitSha });
  if (result.error) {
    // 探针可能已被远端执行但没有输出（超时/连接失败）：直接标 BLOCK，别让空 facts 掩盖为"缺项"
    checks.unshift({
      level: 'BLOCK',
      title: `${builder.name} · 连接`,
      detail: `探针执行失败：${result.error.split('\n')[0].slice(0, 200)}`
    });
  } else if (result.code !== 0 && Object.keys(facts).length === 0) {
    checks.unshift({
      level: 'BLOCK',
      title: `${builder.name} · 连接`,
      detail: `探针退出码 ${result.code}，无 key=value 输出：${(result.stderr || result.stdout).trim().slice(0, 200) || '(空)'}`
    });
  }
  return checks;
}

export function loadBuilders(configPath) {
  if (!existsSync(configPath)) {
    throw new Error(`找不到构建机配置：${configPath}\n`
      + '请创建该文件（格式见 release-env-check.mjs 头部注释），或用 --config 指定路径。');
  }
  const parsed = JSON.parse(readFileSync(configPath, 'utf8'));
  if (!Array.isArray(parsed.builders) || !parsed.builders.length) {
    throw new Error(`构建机配置里没有 builders 数组：${configPath}`);
  }
  for (const builder of parsed.builders) {
    if (!builder || typeof builder.name !== 'string' || !builder.name.trim()) {
      throw new Error(`构建机配置存在没有 name 的条目：${configPath}`);
    }
  }
  return parsed.builders;
}

const ICON = { OK: '✅', WARN: '⚠️ ', BLOCK: '⛔' };

function printChecks(checks) {
  for (const check of checks) {
    console.log(`${ICON[check.level]} ${check.title}：${check.detail}`);
  }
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
    console.log('用法: node scripts/release-env-check.mjs [--config 路径] [--only 机器名] [--local-only] [--skip-local]');
    console.log('配置默认读取 ~/.workbuddy/uvp-release-builders.json（不进仓库，含各构建机连接方式与探测命令）');
    return 0;
  }

  const nginxVersion = expectedNginxVersion();
  const gitSha = currentGitSha();
  const checks = [];

  if (!args.localOnly && !args.skipLocal) {
    for (const check of checkReleaseBranchBaseline()) {
      checks.push({ ...check, title: `本地 · ${check.title}` });
    }
  }

  if (!args.localOnly) {
    let builders;
    try {
      builders = loadBuilders(args.config);
    } catch (error) {
      console.error(error.message);
      return 2;
    }
    const selected = args.only.length
      ? builders.filter((builder) => args.only.includes(builder.name))
      : builders;
    if (!selected.length) {
      console.error(`没有匹配的构建机：${args.only.join(', ')}（配置里有：${builders.map((b) => b.name).join(', ')}）`);
      return 2;
    }
    console.log(`构建环境自检 · nginx 期望 ${nginxVersion} · 仓库提交 ${gitSha || '未知'} · 构建机 ${selected.map((b) => b.name).join(' / ')}`);
    console.log('');
    const results = await Promise.all(selected.map((builder) => checkBuilder(builder, { nginxVersion, gitSha })));
    for (const group of results) checks.push(...group);
  } else {
    console.log('构建环境自检 · 仅本地基线');
    console.log('');
  }

  printChecks(checks);
  const blocked = checks.filter((check) => check.level === 'BLOCK');
  const warned = checks.filter((check) => check.level === 'WARN');
  console.log('');
  console.log(`合计 ${checks.length - blocked.length - warned.length} 项就绪 · ${warned.length} 项待确认 · ${blocked.length} 项阻断`);
  if (blocked.length) {
    console.log('结论：环境还有阻断项，先补齐上面 ⛔ 再开始出包（补齐后重跑本脚本）。');
    return 1;
  }
  console.log('结论：构建环境就绪，可以并行触发三平台出包。');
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
