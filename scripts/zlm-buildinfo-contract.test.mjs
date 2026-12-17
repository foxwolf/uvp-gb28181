import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import test from 'node:test';

// ============================================================================
// 契约：ZLM 构建脚本写出的 zlm-buildinfo.txt 必须能与产物锁对上号。
//
// 真实事故（2026-12-17，在 66 上重编 arm64 ZLM 后）：
//   build-zlm.sh 只写了 `ZLM_COMMIT=<40位全串>`；而 verify-zlm-vendor.mjs 与产物锁
//   认的是 `ZLM_PATCH_COMMIT=<8位短 sha>` ⇒ 复用判定/出包门禁报
//   「ZLM buildinfo does not record required patch 397a8700」。
//   两份东西一个在构建脚本、一个在校验脚本，漂了没人知道 —— 靠这条静态断言钉住。
// ============================================================================

const ROOT = fileURLToPath(new URL('..', import.meta.url));
const script = readFileSync(`${ROOT}deploy/standalone/arm64/zlm/build-zlm.sh`, 'utf8');
const verifier = readFileSync(`${ROOT}scripts/verify-zlm-vendor.mjs`, 'utf8');
const lock = JSON.parse(readFileSync(`${ROOT}deploy/zlm-artifacts.lock.json`, 'utf8'));

test('build-zlm.sh 写出 ZLM_PATCH_COMMIT（8 位短 sha）与 BINARY_SHA256', () => {
  assert.match(script, /printf 'ZLM_PATCH_COMMIT=%s\\n'/);
  assert.match(script, /rev-parse --short=8 HEAD/);
  assert.match(script, /printf 'BINARY_SHA256=%s\\n'/);
});

test('产物锁的 patch_commit 是 8 位短 sha（与脚本写出的格式一致）', () => {
  assert.match(lock.patch_commit, /^[0-9a-f]{8}$/);
});

test('校验脚本与构建脚本认同一个字段名（两边都出现 ZLM_PATCH_COMMIT）', () => {
  assert.ok(verifier.includes('ZLM_PATCH_COMMIT=${lock.patch_commit}'));
  assert.ok(script.includes("ZLM_PATCH_COMMIT="));
});
