import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import test from 'node:test';

// ============================================================================
// 契约：`UVP_SRCDIR`（离线/预置源码目录）必须真正挂进容器，不能只传环境变量。
//
// 真实事故（2026-12-17，在 66 上第一次跑原生 arm64 构建）：
//   build-redis.sh / build-nginx.sh 的 docker run 只写了
//     `-e UVP_SRCDIR=/src/.uvp-src`
//   却**没有** `-v "$SRC_PROVIDED":/src/.uvp-src:ro` ⇒ 容器里那个目录根本不存在，
//   脚本下一秒报 `UVP_SRCDIR=/src/.uvp-src 不是目录`。
//   两个脚本的头部/报错文案都在教人「离线构建时用 UVP_SRCDIR」，
//   所以这从第一天起就是坏的 —— 只是之前都在能联网的 220 上跑，没人用过。
//
// 守卫方式：静态断言 docker run 那一行环境里有 bind mount，且**在** `-e UVP_SRCDIR` 之前；
// 并反向确认没有把挂载写成别的目标路径（路径错了照样报"不是目录"）。
// ============================================================================

const ROOT = fileURLToPath(new URL('..', import.meta.url));

const MOUNT = '${SRC_PROVIDED:+-v "$SRC_PROVIDED":/src/.uvp-src:ro}';

for (const script of ['build-redis.sh', 'build-nginx.sh']) {
  test(`${script}：UVP_SRCDIR 的预置源码目录会挂进容器的 /src/.uvp-src`, () => {
    const text = readFileSync(join(ROOT, 'deploy/standalone', script), 'utf8');
    const lines = text.split(/\r?\n/);
    const mountLine = lines.findIndex((line) => line.trim().replace(/\s*\\$/, '') === MOUNT);
    const envLine = lines.findIndex((line) => line.includes('${SRC_PROVIDED:+-e UVP_SRCDIR=/src/.uvp-src}'));
    assert.ok(mountLine >= 0, `缺少挂载行：${MOUNT}`);
    assert.ok(envLine >= 0, '缺少 -e UVP_SRCDIR=/src/.uvp-src 环境变量');
    assert.ok(mountLine < envLine, '挂载行必须在 UVP_SRCDIR 环境变量之前');
    // 容器内校验读的就是 $SRC_PROVIDED；挂载目标必须与之一致
    assert.ok(text.includes('[ -d "$SRC_PROVIDED" ] || fail "UVP_SRCDIR=$SRC_PROVIDED 不是目录"'));
  });
}
