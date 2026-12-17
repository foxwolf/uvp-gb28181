// 并行出包编排：模板渲染、依赖展开与真实并行执行（用 /bin/sh 假构建机）。
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

import { expandSelection, parseArgs, renderTemplate } from "./release-build-green.mjs";

const SCRIPT = path.join(path.dirname(fileURLToPath(import.meta.url)), "release-build-green.mjs");

test("renderTemplate：替换 {{VERSION}} 与 {{BUILD_ID}}", () => {
  assert.equal(
    renderTemplate("build {{VERSION}} id={{BUILD_ID}}", { version: "1.2.10", buildId: "1.2.10-abc12345" }),
    "build 1.2.10 id=1.2.10-abc12345"
  );
  assert.equal(renderTemplate("", { version: "1", buildId: "2" }), "");
});

test("expandSelection：只选依赖方时自动补齐被依赖的构建机；循环依赖报错", () => {
  const builders = [
    { name: "a", greenBuild: { command: "x" } },
    { name: "b", greenBuild: { command: "x", dependsOn: ["a"] } }
  ];
  assert.deepEqual(expandSelection(builders, ["b"]).map((b) => b.name), ["a", "b"]);
  assert.deepEqual(expandSelection(builders, []).map((b) => b.name), ["a", "b"]);
  assert.throws(
    () => expandSelection([
      { name: "a", greenBuild: { command: "x", dependsOn: ["b"] } },
      { name: "b", greenBuild: { command: "x", dependsOn: ["a"] } }
    ], ["a"]),
    /循环依赖/
  );
});

test("parseArgs：--version / --build-id / --only / --dry-run", () => {
  const args = parseArgs(["--version", "1.2.10", "--build-id", "1.2.10-deadbeef", "--only", "dev-220,hub-66", "--dry-run"]);
  assert.equal(args.version, "1.2.10");
  assert.equal(args.buildId, "1.2.10-deadbeef");
  assert.deepEqual(args.only, ["dev-220", "hub-66"]);
  assert.equal(args.dryRun, true);
  assert.throws(() => parseArgs(["--nope"]), /未知参数/);
});

test("并行执行：依赖顺序、日志落盘与校验命令都生效", () => {
  const dir = mkdtempSync(path.join(os.tmpdir(), "uvp-build-green-"));
  const markerA = path.join(dir, "a.marker");
  const markerB = path.join(dir, "b.marker");
  const logDir = path.join(path.dirname(SCRIPT), "..", "release-output", "0.0.0-test");
  const logsPath = path.join(logDir, "logs");
  const config = {
    builders: [
      {
        name: "fake-a",
        exec: ["/bin/sh", "-c"],
        greenBuild: { command: `echo a-{{VERSION}}-{{BUILD_ID}} > ${JSON.stringify(markerA)}; sleep 0.2` }
      },
      {
        name: "fake-b",
        exec: ["/bin/sh", "-c"],
        greenBuild: {
          dependsOn: ["fake-a"],
          command: `test -f ${JSON.stringify(markerA)} && echo b > ${JSON.stringify(markerB)}`,
          verify: `test -s ${JSON.stringify(markerB)} && echo verified`
        }
      }
    ]
  };
  const configPath = path.join(dir, "builders.json");
  writeFileSync(configPath, JSON.stringify(config));
  try {
    const result = spawnSync(
      process.execPath,
      [SCRIPT, "--version", "0.0.0-test", "--build-id", "0.0.0-test-fake", "--config", configPath, "--skip-env-check"],
      { encoding: "utf8", timeout: 30000 }
    );
    assert.equal(result.status, 0, `${result.stdout}\n${result.stderr}`);
    assert.equal(readFileSync(markerA, "utf8").trim(), "a-0.0.0-test-0.0.0-test-fake");
    assert.equal(readFileSync(markerB, "utf8").trim(), "b");
    assert.equal(existsSync(path.join(logsPath, "fake-b.log")), true);
    assert.match(result.stdout, /fake-a\s+\d+s/);
    assert.match(result.stdout, /三平台绿色包全部构建成功/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
    rmSync(logDir, { recursive: true, force: true });
  }
});

test("任一构建失败时退出码为 1，并标出失败机器", () => {
  const dir = mkdtempSync(path.join(os.tmpdir(), "uvp-build-green-fail-"));
  const configPath = path.join(dir, "builders.json");
  writeFileSync(configPath, JSON.stringify({
    builders: [{ name: "bad", exec: ["/bin/sh", "-c"], greenBuild: { command: "echo boom >&2; exit 7" } }]
  }));
  const logDir = path.join(path.dirname(SCRIPT), "..", "release-output", "0.0.1-test");
  try {
    const result = spawnSync(
      process.execPath,
      [SCRIPT, "--version", "0.0.1-test", "--build-id", "0.0.1-test-bad", "--config", configPath, "--skip-env-check"],
      { encoding: "utf8", timeout: 30000 }
    );
    assert.equal(result.status, 1);
    assert.match(result.stdout, /⛔ bad\s+失败/);
    assert.match(result.stdout, /结论：1 台失败/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
    rmSync(logDir, { recursive: true, force: true });
  }
});
