import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

async function source(relativePath) {
  return readFile(new URL(`../${relativePath}`, import.meta.url), "utf8");
}

// 2026-12-20 客户群晖实测：docker compose 部署的通道快照展示不出来。
// 根因是容器版漏了两件事：
//   ① 后端把快照写到 /app/resource/public/gb-channel-snapshot，但该目录没挂载
//      （只有 uploads 挂了卷）⇒ 文件只存在后端容器可写层，且前端 nginx 读不到；
//   ② 前端 nginx 模板只有 /public/uploads/ 与 /public/（alias 到 web 根），
//      没有 /public/gb-channel-snapshot/ ⇒ 请求落到 /public/ 后 404 或回落 index.html。
// 契约：容器版必须把「后端写 → 持久卷 → 前端 nginx 出图」三段接通。
test("容器版通道快照：后端写入持久卷、前端 nginx 能从同一卷出图", async () => {
  const compose = await source("deploy/compose/compose.yml");
  const nginx = await source("deploy/compose/nginx/nginx.conf.template");
  const entry = await source("deploy/compose/docker/entrypoint.sh");
  const install = await source("deploy/compose/install.sh");

  // ① 后端落盘目录（config.yml 的 serverroot=./resource/public + gb-channel-snapshot）
  //    必须挂到宿主机持久目录，否则容器一重建快照全丢、前端也看不到文件。
  assert.match(
    compose,
    /\$\{UVP_ROOT:\?[^}]*\}\/data\/channel-snapshots:\/app\/resource\/public\/gb-channel-snapshot/,
  );

  // ② 前端 nginx 挂载同一宿主机目录（不能只读：entrypoint 要校正属主）
  assert.match(
    compose,
    /\$\{UVP_ROOT:\?[^}]*\}\/data\/channel-snapshots:\/opt\/uvp\/channel-snapshots(?!:ro)/,
  );
  assert.match(compose, /UVP_CHANNEL_SNAPSHOT_ROOT:\s*\/opt\/uvp\/channel-snapshots/);
  assert.match(entry, /CHANNEL_SNAPSHOT_ROOT=.*\/opt\/uvp\/channel-snapshots/);
  assert.match(entry, /s\|@CHANNEL_SNAPSHOT_ROOT@\|\$\{CHANNEL_SNAPSHOT_ROOT\}|g/);
  // 升级/重建时 docker 自动建的挂载源是 root:root ⇒ entrypoint 必须校正属主
  assert.match(entry, /chown "\$TLS_OWNER_UID:\$TLS_OWNER_GID" "\$CHANNEL_SNAPSHOT_ROOT"/);

  // ③ nginx 两个 server（HTTPS + 明文）都要有快照路由，且排在 location /public/ 之前
  const snapshotLocations = nginx.match(/location \/public\/gb-channel-snapshot\/\s*\{/g) ?? [];
  assert.equal(snapshotLocations.length, 2, "HTTPS 与明文入口都要有快照路由");
  const aliasCount = (nginx.match(/alias @CHANNEL_SNAPSHOT_ROOT@\/;/g) ?? []).length;
  assert.equal(aliasCount, 2, "快照路由必须指向挂载的快照目录");
  assert.ok(
    nginx.indexOf("location /public/gb-channel-snapshot/") < nginx.indexOf("location /public/ {"),
    "快照前缀必须写在 /public/ 兜底之前，否则被吞",
  );

  // ④ 全新安装要建出目录（升级路径靠前端 entrypoint 幂等校正属主）
  assert.match(install, /data\/\{[^}]*channel-snapshots[^}]*\}/);
  assert.match(install, /chmod 0755 "\$ROOT\/data\/channel-snapshots"/);
});
