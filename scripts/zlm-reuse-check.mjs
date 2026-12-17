#!/usr/bin/env node
// 判断工作区里现有的 ZLM 产物能不能直接复用（跳过重编）。
//
// 判据只有一条：产物与 `deploy/zlm-artifacts.lock.json` 对应平台的条目**逐文件 sha256 一致**，
// 且 `zlm-buildinfo.txt` 的 `ZLM_PATCH_COMMIT` 等于锁里的 `patch_commit`
// —— 也就是"这已经是本版要交付的那份二进制"。
//
// ⛔ 不靠"上游有没有新提交"或文件时间戳去猜：那既需要联网，也会在时钟/缓存异常时误判。
//    代码有没有更新由 `release-preflight.mjs` 的规则③把关（远端领先就 BLOCK）；
//    这里只回答"现有产物是不是锁对应的那份"，离线可判、结论确定。
//
// ⚠️ MediaServer 二进制里嵌了编译时间，**同一份源码重编一次哈希就会变**（2026-12-17 实测）：
//    所以每次真的重编了 ZLM，都要把产物锁里对应平台的 MediaServer sha 同步成新值；
//    不复用 = 重编 ⇒ 锁对不上 ⇒ 下次还会重编，别让这里变成"永远重编"。
//
// 用法：node scripts/zlm-reuse-check.mjs <target> <vendor-dir>
//   target      linux-arm64 / linux-amd64 / windows-amd64
//   vendor-dir  含 MediaServer、zlm-buildinfo.txt 与 lib/ 的目录
// 退出码：0 = 可复用（stdout: reuse ...）
//         1 = 不可复用，需要重编（stderr: rebuild ... 原因）
//         2 = 参数错误
import { fileURLToPath } from 'node:url';
import { resolve } from 'node:path';
import { verifyZlmVendor } from './verify-zlm-vendor.mjs';

export async function checkZlmReuse({ target, vendorDir, lockPath }) {
  try {
    const result = await verifyZlmVendor({ target, vendorDir, lockPath });
    return { reusable: true, patchCommit: result.patchCommit, files: result.files };
  } catch (error) {
    return { reusable: false, reason: error.message };
  }
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const [target, vendorDir] = process.argv.slice(2);
  if (!target || !vendorDir) {
    console.error('usage: node scripts/zlm-reuse-check.mjs <target> <vendor-dir>');
    process.exit(2);
  }
  const result = await checkZlmReuse({ target, vendorDir });
  if (result.reusable) {
    console.log(`reuse ${target} patch=${result.patchCommit} files=${result.files}`);
  } else {
    console.error(`rebuild ${target}: ${result.reason}`);
    process.exitCode = 1;
  }
}
