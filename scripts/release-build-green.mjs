#!/usr/bin/env node
/**
 * 并行触发三平台绿色包构建（2026-12-17 1.2.9 复盘后加）。
 *
 * 1.2.9 的三平台绿色包是一台台串行手工触发的，66 / 52 的构建返工把时间全吃掉。
 * 这里把三台构建机（220 / 66 / 52）的出包命令放进仓库外的配置
 * `~/.workbuddy/uvp-release-builders.json` 的 `greenBuild` 字段，脚本：
 *   1) 先跑 scripts/release-env-check.mjs 确认三台环境就绪（--skip-env-check 可跳过）；
 *   2) 三台同时开跑，各自日志写到 release-output/<版本>/logs/<机器名>.log；
 *   3) 有依赖的机器（52 的 Windows dist 来自 66）等依赖完成后再跑；
 *   4) 每台跑完执行 verify（检查产物存在并打印 sha256），全部成功才算过。
 *
 * 用法：
 *   node scripts/release-build-green.mjs --version 1.2.10
 *   node scripts/release-build-green.mjs --version 1.2.10 --build-id 1.2.10-abc12345
 *   node scripts/release-build-green.mjs --version 1.2.10 --dry-run
 *   node scripts/release-build-green.mjs --version 1.2.10 --only dev-220
 *
 * 配置里每个 builder 的 greenBuild 字段：
 *   { "command": "...", "afterCommand": "...", "verify": "...", "dependsOn": ["hub-66"] }
 * 模板占位符：{{VERSION}}、{{BUILD_ID}}。
 *
 * 退出码：0 全部成功；1 环境检查失败或任一构建失败；2 用法 / 配置错误。
 */
import { execFile } from 'node:child_process';
import { spawn, spawnSync } from 'node:child_process';
import { createWriteStream, existsSync, mkdirSync, readFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { promisify } from 'node:util';
import { fileURLToPath } from 'node:url';

import { currentGitSha, loadBuilders } from './release-env-check.mjs';

const execFileAsync = promisify(execFile);
const REPO_ROOT = path.resolve(import.meta.dirname, '..');
const DEFAULT_CONFIG = process.env.UVP_RELEASE_BUILDERS
  || path.join(os.homedir(), '.workbuddy', 'uvp-release-builders.json');
const BUILD_TIMEOUT_MS = Number.parseInt(process.env.UVP_BUILD_TIMEOUT_MS || String(45 * 60 * 1000), 10) || 45 * 60 * 1000;
const BUILD_ID_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/;

export function parseArgs(argv) {
  const args = {
    version: '',
    buildId: '',
    config: DEFAULT_CONFIG,
    only: [],
    dryRun: false,
    skipEnvCheck: false,
    help: false
  };
  for (let i = 0; i < argv.length; i += 1) {
    switch (argv[i]) {
      case '--version': args.version = argv[++i] || ''; break;
      case '--build-id': args.buildId = argv[++i] || ''; break;
      case '--config': args.config = argv[++i] || ''; break;
      case '--only': args.only = String(argv[++i] || '').split(',').map((item) => item.trim()).filter(Boolean); break;
      case '--dry-run': args.dryRun = true; break;
      case '--skip-env-check': args.skipEnvCheck = true; break;
      case '-h':
      case '--help': args.help = true; break;
      default: throw new Error(`未知参数：${argv[i]}`);
    }
  }
  return args;
}

export function renderTemplate(text, { version, buildId }) {
  return String(text || '')
    .replaceAll('{{VERSION}}', version)
    .replaceAll('{{BUILD_ID}}', buildId);
}

/** 把 --only 选中的机器补齐 dependsOn 依赖（A 依赖 B 时即使只点了 A 也把 B 带上）。 */
export function expandSelection(builders, only) {
  if (!only.length) return builders;
  const byName = new Map(builders.map((builder) => [builder.name, builder]));
  const picked = new Set();
  const add = (builder, trail = []) => {
    if (trail.includes(builder.name)) throw new Error(`greenBuild.dependsOn 存在循环依赖：${[...trail, builder.name].join(' → ')}`);
    if (picked.has(builder.name)) return;
    picked.add(builder.name);
    for (const depName of builder.greenBuild?.dependsOn || []) {
      const dep = byName.get(depName);
      if (!dep) throw new Error(`${builder.name} 依赖的构建机 ${depName} 不在配置里`);
      add(dep, [...trail, builder.name]);
    }
  };
  for (const name of only) {
    const builder = byName.get(name);
    if (!builder) throw new Error(`没有名为 ${name} 的构建机（配置里有：${builders.map((b) => b.name).join(', ')}）`);
    add(builder);
  }
  return builders.filter((builder) => picked.has(builder.name));
}

function streamCommand(builder, command, logStream) {
  return new Promise((resolve) => {
    const [cmd, ...prefix] = builder.exec;
    const child = spawn(cmd, [...prefix, command], {
      env: { ...process.env, ...(builder.env || {}) },
      stdio: ['ignore', 'pipe', 'pipe']
    });
    let timedOut = false;
    const timer = setTimeout(() => {
      timedOut = true;
      child.kill('SIGTERM');
      setTimeout(() => child.kill('SIGKILL'), 5000).unref();
    }, BUILD_TIMEOUT_MS);
    const forward = (chunk) => {
      const text = chunk.toString('utf8');
      logStream.write(text);
      for (const line of text.split(/\r?\n/)) {
        if (line.trim()) console.log(`[${builder.name}] ${line}`);
      }
    };
    child.stdout.on('data', forward);
    child.stderr.on('data', forward);
    child.on('error', (error) => {
      clearTimeout(timer);
      resolve({ code: 1, error: error.message });
    });
    child.on('close', (code) => {
      clearTimeout(timer);
      resolve({
        code: code ?? 1,
        error: timedOut ? `命令超时（${Math.round(BUILD_TIMEOUT_MS / 60000)} 分钟）` : ''
      });
    });
  });
}

async function runVerify(builder, command) {
  const [cmd, ...prefix] = builder.exec;
  const { stdout, stderr } = await execFileAsync(cmd, [...prefix, command], {
    encoding: 'utf8',
    timeout: 120_000,
    maxBuffer: 4 * 1024 * 1024,
    env: { ...process.env, ...(builder.env || {}) }
  });
  return `${stdout || ''}${stderr || ''}`.trim();
}

async function executeBuild(builder, { version, buildId, logDir }) {
  const spec = builder.greenBuild || {};
  if (typeof spec.command !== 'string' || !spec.command.trim()) {
    return { name: builder.name, ok: false, seconds: 0, detail: 'greenBuild.command 未配置', logPath: '' };
  }
  const logPath = path.join(logDir, `${builder.name}.log`);
  const logStream = createWriteStream(logPath, { flags: 'a' });
  const started = Date.now();
  const render = (text) => renderTemplate(text, { version, buildId });

  try {
    console.log(`[${builder.name}] 开始构建（${version} / ${buildId}）→ ${logPath}`);
    const command = render(spec.command);
    logStream.write(`# ${new Date().toISOString()} build ${version} ${buildId}\n# $ ${command}\n`);
    const main = await streamCommand(builder, command, logStream);
    if (main.code !== 0 || main.error) {
      const detail = main.error || `命令退出码 ${main.code}`;
      logStream.write(`\n# 失败：${detail}\n`);
      return { name: builder.name, ok: false, seconds: Math.round((Date.now() - started) / 1000), detail, logPath };
    }
    if (spec.afterCommand) {
      const after = render(spec.afterCommand);
      logStream.write(`\n# 后置步骤 $ ${after}\n`);
      const afterResult = await streamCommand(builder, after, logStream);
      if (afterResult.code !== 0 || afterResult.error) {
        const detail = `后置步骤失败：${afterResult.error || `退出码 ${afterResult.code}`}`;
        logStream.write(`\n# 失败：${detail}\n`);
        return { name: builder.name, ok: false, seconds: Math.round((Date.now() - started) / 1000), detail, logPath };
      }
    }
    if (spec.verify) {
      const verifyCommand = render(spec.verify);
      logStream.write(`\n# 校验 $ ${verifyCommand}\n`);
      try {
        const output = await runVerify(builder, verifyCommand);
        if (output) logStream.write(`${output}\n`);
        logStream.write('# 校验通过\n');
      } catch (error) {
        const detail = `产物校验失败：${String(error.message || error).split('\n')[0].slice(0, 200)}`;
        logStream.write(`\n# 失败：${detail}\n`);
        return { name: builder.name, ok: false, seconds: Math.round((Date.now() - started) / 1000), detail, logPath };
      }
    }
    return { name: builder.name, ok: true, seconds: Math.round((Date.now() - started) / 1000), detail: '完成', logPath };
  } finally {
    logStream.end();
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
    console.log('用法: node scripts/release-build-green.mjs --version <版本> [--build-id <构建号>] [--config 路径] [--only 机器名] [--dry-run] [--skip-env-check]');
    return 0;
  }

  const version = args.version || (existsSync(path.join(REPO_ROOT, 'VERSION'))
    ? readFileSync(path.join(REPO_ROOT, 'VERSION'), 'utf8').trim()
    : '');
  if (!version) {
    console.error('缺少 --version（且仓库里没有 VERSION 文件）');
    return 2;
  }
  const buildId = args.buildId || `${version}-${currentGitSha()}`;
  if (!BUILD_ID_PATTERN.test(buildId)) {
    console.error(`--build-id 格式无效：${buildId}`);
    return 2;
  }

  let builders;
  try {
    builders = loadBuilders(args.config);
  } catch (error) {
    console.error(error.message);
    return 2;
  }
  const allBuildable = builders.filter((builder) => builder.greenBuild);
  if (!allBuildable.length) {
    console.error('配置里没有任何 builder 配了 greenBuild');
    return 2;
  }
  let selected;
  try {
    selected = expandSelection(allBuildable, args.only);
  } catch (error) {
    console.error(error.message);
    return 2;
  }

  console.log(`并行出包 · 版本 ${version} · build_id ${buildId}`);
  console.log(`构建机：${selected.map((b) => b.name).join(' / ')}`);
  for (const builder of selected) {
    const deps = builder.greenBuild?.dependsOn || [];
    if (deps.length) console.log(`  依赖：${builder.name} ← ${deps.join(', ')}`);
  }

  if (args.dryRun) {
    console.log('\n演练：只打印将执行的命令，不实际构建。');
    for (const builder of selected) {
      const render = (text) => renderTemplate(text, { version, buildId });
      console.log(`\n[${builder.name}]`);
      console.log(`  command: ${render(builder.greenBuild.command)}`);
      if (builder.greenBuild.afterCommand) console.log(`  after:   ${render(builder.greenBuild.afterCommand)}`);
      if (builder.greenBuild.verify) console.log(`  verify:  ${render(builder.greenBuild.verify)}`);
    }
    return 0;
  }

  if (!args.skipEnvCheck) {
    console.log('\n先跑构建环境自检…');
    const result = spawnSync(process.execPath, [path.join(REPO_ROOT, 'scripts', 'release-env-check.mjs'), '--config', args.config], {
      stdio: 'inherit'
    });
    if (result.status !== 0) {
      console.error('\n环境自检未通过，先补齐阻断项再出包（临时跳过：--skip-env-check）。');
      return 1;
    }
  }

  const logDir = path.join(REPO_ROOT, 'release-output', version, 'logs');
  mkdirSync(logDir, { recursive: true });
  console.log(`\n日志目录：${logDir}`);

  const results = new Map();
  const runBuilder = (builder) => {
    if (results.has(builder.name)) return results.get(builder.name);
    const promise = (async () => {
      for (const depName of builder.greenBuild?.dependsOn || []) {
        const dep = selected.find((item) => item.name === depName);
        if (!dep) return { name: builder.name, ok: false, seconds: 0, detail: `依赖 ${depName} 未被选中`, logPath: '' };
        const depResult = await runBuilder(dep);
        if (!depResult.ok) {
          return { name: builder.name, ok: false, seconds: 0, detail: `依赖 ${depName} 失败，跳过构建`, logPath: '' };
        }
      }
      return executeBuild(builder, { version, buildId, logDir });
    })();
    results.set(builder.name, promise);
    return promise;
  };

  const settled = await Promise.all(selected.map((builder) => runBuilder(builder)));
  console.log('\n====== 构建结果 ======');
  for (const result of settled) {
    const icon = result.ok ? '✅' : '⛔';
    console.log(`${icon} ${result.name}  ${result.ok ? `${result.seconds}s` : `失败：${result.detail}`}${result.logPath ? `  log=${result.logPath}` : ''}`);
  }
  const failed = settled.filter((result) => !result.ok);
  if (failed.length) {
    console.log(`\n结论：${failed.length} 台失败（${failed.map((item) => item.name).join('、')}），看对应 log 排查；其余已成功的产物可保留。`);
    return 1;
  }
  console.log('\n结论：三平台绿色包全部构建成功。');
  if (selected.some((builder) => builder.name === 'hub-66')) {
    console.log('（Windows dist 已打包到 hub-66 的 release-output/win-dist-<版本>.tgz，52 的构建命令会直接拉取）');
  }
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
