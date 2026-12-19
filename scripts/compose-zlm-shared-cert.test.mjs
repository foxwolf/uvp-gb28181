import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

async function source(relativePath) {
  return readFile(new URL(`../${relativePath}`, import.meta.url), "utf8");
}

// 2026-12-19 客户群晖实测：容器版 ZLM 启动没传 -s，落回镜像自带的
// default.pem（CN=default.zlmediakit.com，2024-09 过期）。51000 页面能开，
// 但 51007 HTTPS-FLV / 51006 WSS 握手被浏览器拒 ⇒ 视频永远不出画，
// 而容器状态全 healthy、日志无报错。修复契约：
//   ① ZLM 容器挂载与前端共享的 config/tls（只读）；
//   ② entrypoint 合成「私钥在前、证书在后」的单文件 PEM，并以 -s 传给 MediaServer；
//   ③ 管理页换证书后（后端改写 uvp.crt/uvp.key）ZLM 能自动发现并重启加载；
//   ④ docker stop 的 SIGTERM 必须转发给 MediaServer（不能 exec 掉监督进程）。
test("容器版 ZLM 与前端共用同一套 TLS 证书", async () => {
  const compose = await source("deploy/compose/compose.yml");
  const entry = await source("deploy/compose/docker/zlm-entrypoint.sh");

  // ① 共享卷 + 环境变量（只读挂载）
  assert.match(compose, /UVP_TLS_DIR:\s*\/opt\/uvp\/tls/);
  assert.match(compose, /config\/tls:\/opt\/uvp\/tls:ro/);

  // ② PEM 顺序：私钥在前、证书在后（ZLM 的硬要求）
  assert.match(entry, /cat "\$TLS_KEY" "\$TLS_CERT"/);
  assert.ok(
    entry.indexOf('cat "$TLS_KEY" "$TLS_CERT"') > 0 &&
      entry.indexOf('cat "$TLS_CERT" "$TLS_KEY"') === -1,
    "PEM 必须是私钥在前、证书在后",
  );
  assert.match(entry, /MediaServer -c "\$RUN_DIR\/config\.ini" -s "\$ZLM_SSL_PEM"/);
  // 不能再退回「没有 -s 直接起」
  assert.doesNotMatch(entry, /exec \/opt\/zlm\/MediaServer/);

  // ③ 证书指纹变化 → 重建 PEM + 重启子进程
  assert.match(entry, /tls_fingerprint\(\)/);
  assert.match(entry, /sha256sum/);
  assert.match(entry, /检测到平台证书变更/);

  // ④ 信号转发：trapping TERM 并转发给 ZLM_PID
  assert.match(entry, /trap 'stop_zlm; exit 0' TERM INT/);
  assert.match(entry, /kill -TERM "\$ZLM_PID"/);
});

test("容器版页面更换证书后不再声称 ZLM 不能同步", async () => {
  const container = await source("server/internal/httpsconfig/container.go");
  assert.match(container, /共用同一个证书目录/);
  assert.doesNotMatch(container, /不支持在此同步证书/);
});
