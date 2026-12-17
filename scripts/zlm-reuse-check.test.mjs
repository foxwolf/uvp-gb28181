import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { checkZlmReuse } from './zlm-reuse-check.mjs';

const sha256 = (text) => createHash('sha256').update(text).digest('hex');

// 造一份与真实目录同构的最小夹具：vendor（MediaServer + lib/ + buildinfo）+ lock
function makeFixture({ patchCommit = '397a8700', buildinfoPatch = patchCommit, hashOverride = null } = {}) {
  const root = mkdtempSync(join(tmpdir(), 'uvp-zlm-reuse-'));
  const vendorDir = join(root, 'vendor');
  mkdirSync(join(vendorDir, 'lib'), { recursive: true });
  const media = 'media-server-bytes';
  const avcodec = 'libavcodec-bytes';
  writeFileSync(join(vendorDir, 'MediaServer'), media);
  writeFileSync(join(vendorDir, 'lib', 'libavcodec.so.60'), avcodec);
  writeFileSync(join(vendorDir, 'zlm-buildinfo.txt'), [
    'ZLM_BASE_COMMIT=349679dd',
    `ZLM_PATCH_COMMIT=${buildinfoPatch}`,
    'BUILDER_IMAGE=uvp/linux-builder:openeuler2003-arm64',
    '',
  ].join('\n'));
  const lockPath = join(root, 'zlm-artifacts.lock.json');
  writeFileSync(lockPath, JSON.stringify({
    schema_version: 1,
    base_commit: '349679ddf021ed0b086b27d29df6b8d8b03171f2',
    patch_commit: patchCommit,
    targets: {
      'linux-arm64': {
        files: {
          MediaServer: hashOverride?.MediaServer ?? sha256(media),
          'lib/libavcodec.so.60': hashOverride?.lib ?? sha256(avcodec),
        },
      },
    },
  }, null, 2));
  return { root, vendorDir, lockPath };
}

test('产物与产物锁逐文件一致且 buildinfo 补丁号对得上 → 可复用', async () => {
  const { root, vendorDir, lockPath } = makeFixture();
  try {
    const result = await checkZlmReuse({ target: 'linux-arm64', vendorDir, lockPath });
    assert.equal(result.reusable, true);
    assert.equal(result.patchCommit, '397a8700');
    assert.equal(result.files, 2);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('MediaServer 与锁里的 sha 不一致 → 不可复用（必须重编）', async () => {
  const { root, vendorDir, lockPath } = makeFixture({ hashOverride: { MediaServer: sha256('old-binary') } });
  try {
    const result = await checkZlmReuse({ target: 'linux-arm64', vendorDir, lockPath });
    assert.equal(result.reusable, false);
    assert.match(result.reason, /differs from approved build/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('lib 依赖与锁不一致也要判不可复用（不能只看 MediaServer）', async () => {
  const { root, vendorDir, lockPath } = makeFixture({ hashOverride: { lib: sha256('old-lib') } });
  try {
    const result = await checkZlmReuse({ target: 'linux-arm64', vendorDir, lockPath });
    assert.equal(result.reusable, false);
    assert.match(result.reason, /libavcodec\.so\.60/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('buildinfo 记的补丁号与锁不一致 → 不可复用', async () => {
  const { root, vendorDir, lockPath } = makeFixture({ buildinfoPatch: '427aca36' });
  try {
    const result = await checkZlmReuse({ target: 'linux-arm64', vendorDir, lockPath });
    assert.equal(result.reusable, false);
    assert.match(result.reason, /buildinfo does not record required patch/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('产物文件缺失 → 不可复用（走重编而不是报错退出）', async () => {
  const { root, vendorDir, lockPath } = makeFixture();
  try {
    rmSync(join(vendorDir, 'MediaServer'));
    const result = await checkZlmReuse({ target: 'linux-arm64', vendorDir, lockPath });
    assert.equal(result.reusable, false);
    assert.ok(result.reason.length > 0);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('锁里没有该平台条目 → 不可复用', async () => {
  const { root, vendorDir, lockPath } = makeFixture();
  try {
    const result = await checkZlmReuse({ target: 'linux-amd64', vendorDir, lockPath });
    assert.equal(result.reusable, false);
    assert.match(result.reason, /not approved/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});
