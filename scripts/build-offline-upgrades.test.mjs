// 离线升级包一键脚本：只测不写盘的纯逻辑与参数解析（真实生成走 release/1.2.x 分支实测）。
import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";

import { buildReleasePayload, parseArgs, readCurrentSequence, stripReleaseNotes } from "./build-offline-upgrades.mjs";

test("stripReleaseNotes：去掉一级标题与发布日期行，保留正文", () => {
  const notes = stripReleaseNotes("# 1.2.9\n\n发布日期：2026-12-17\n\n这一版修复升级问题。\n\n## 修复\n\n- 修了一个问题\n");
  assert.equal(notes, "这一版修复升级问题。\n\n## 修复\n\n- 修了一个问题");
});

test("buildReleasePayload：字段与 schema 固定，notes 为空时不带 release_notes", () => {
  const payload = buildReleasePayload({
    version: "1.2.10",
    buildId: "1.2.10-abc12345",
    sequence: 28,
    notes: "- 修复",
    publishedAt: "2026-12-17T08:00:00Z"
  });
  assert.deepEqual(payload, {
    schema_version: 1,
    channel: "stable",
    sequence: 28,
    release_id: "1.2.10",
    version: "1.2.10",
    build_id: "1.2.10-abc12345",
    published_at: "2026-12-17T08:00:00Z",
    min_updater_protocol: 1,
    release_notes: "- 修复"
  });
  const noNotes = buildReleasePayload({ version: "1.2.10", buildId: "x", sequence: 1, notes: "", publishedAt: "t" });
  assert.equal("release_notes" in noNotes, false);
});

test("readCurrentSequence：读取官网通道指针的 sequence，损坏/缺失返回 null", () => {
  const dir = mkdtempSync(path.join(os.tmpdir(), "uvp-offline-seq-"));
  try {
    assert.equal(readCurrentSequence(dir), null);
    const channelDir = path.join(dir, "channels", "stable");
    mkdirSync(channelDir, { recursive: true });
    const payload = Buffer.from(JSON.stringify({ sequence: 27 })).toString("base64");
    writeFileSync(path.join(channelDir, "manifest.json"), JSON.stringify({ payload, signature: "x" }));
    assert.equal(readCurrentSequence(dir), 27);
    writeFileSync(path.join(channelDir, "manifest.json"), "{bad json");
    assert.equal(readCurrentSequence(dir), null);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("parseArgs：默认值、--sequence / --build-id / --dry-run", () => {
  const defaults = parseArgs(["--version", "1.2.10"]);
  assert.equal(defaults.keyId, "uvp-release-v1");
  assert.equal(defaults.giteeRepo, "Frank-Coding/uvp-gb28181");
  assert.equal(defaults.dryRun, false);
  const custom = parseArgs(["--version", "1.2.10", "--sequence", "28", "--build-id", "1.2.10-deadbeef", "--dry-run", "--skip-preflight"]);
  assert.equal(custom.sequence, "28");
  assert.equal(custom.buildId, "1.2.10-deadbeef");
  assert.equal(custom.dryRun, true);
  assert.equal(custom.skipPreflight, true);
  assert.throws(() => parseArgs(["--nope"]), /未知参数/);
});
