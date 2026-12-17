// 发版环境自检的解析与判定：探针输出是自由文本，规则判定必须稳，避免"假绿"。
import assert from "node:assert/strict";
import test from "node:test";

import { evaluateRules, parseArgs, parseProbeOutput, resolveRuleValue } from "./release-env-check.mjs";

test("parseProbeOutput：只认 key=value 行，忽略噪音与 CRLF", () => {
  const facts = parseProbeOutput("banner line\r\nrepo=abc123\r\ndisk_gb=42\r\nwarning: x=1 broken\r\n");
  assert.equal(facts.repo, "abc123");
  assert.equal(facts.disk_gb, "42");
  assert.equal(facts.warning, undefined);
});

test("evaluateRules：equals 不匹配 BLOCK，匹配 OK；level=WARN 时只告警", () => {
  const checks = evaluateRules(
    { go: "ok", dirty: "2", nginx: "1.30.6" },
    [
      { key: "go", op: "equals", value: "ok", label: "Go 工具链" },
      { key: "dirty", op: "equals", value: "0", label: "工作区干净", level: "WARN" },
      { key: "nginx", op: "equals", value: "1.30.9", label: "nginx 版本", hint: "重编 nginx" }
    ],
    { labelPrefix: "dev-220 · " }
  );
  assert.deepEqual(checks.map((c) => `${c.level}:${c.title}`), [
    "OK:dev-220 · Go 工具链",
    "WARN:dev-220 · 工作区干净",
    "BLOCK:dev-220 · nginx 版本"
  ]);
  assert.match(checks[2].detail, /nginx=1\.30\.6/);
  assert.match(checks[2].detail, /重编 nginx/);
});

test("evaluateRules：min / matches 与缺失字段", () => {
  const checks = evaluateRules(
    { disk_gb: "11", tar: "bsdtar" },
    [
      { key: "disk_gb", op: "min", value: 8, label: "磁盘" },
      { key: "disk_gb", op: "min", value: 20, label: "磁盘阈值" },
      { key: "tar", op: "matches", value: "bsdtar|GNU_tar", label: "打包器" },
      { key: "go", op: "equals", value: "ok", label: "Go 工具链", hint: "装 Go" }
    ]
  );
  assert.equal(checks[0].level, "OK");
  assert.equal(checks[1].level, "BLOCK");
  assert.equal(checks[2].level, "OK");
  assert.equal(checks[3].level, "BLOCK");
  assert.match(checks[3].detail, /探针没有返回 go/);
  assert.match(checks[3].detail, /装 Go/);
});

test("resolveRuleValue：{{NGINX_VERSION}} 与 {{GIT_SHA}} 占位符会被替换", () => {
  assert.equal(
    resolveRuleValue("{{NGINX_VERSION}}/{{GIT_SHA}}", { nginxVersion: "1.30.9", gitSha: "abc1234" }),
    "1.30.9/abc1234"
  );
  assert.equal(resolveRuleValue(8, { nginxVersion: "1.30.9" }), 8);
});

test("parseArgs：--only 逗号分隔、--local-only 不要求配置", () => {
  const args = parseArgs(["--only", "dev-220, hub-66", "--config", "/tmp/x.json"]);
  assert.deepEqual(args.only, ["dev-220", "hub-66"]);
  assert.equal(args.config, "/tmp/x.json");
  assert.equal(parseArgs(["--local-only"]).localOnly, true);
  assert.throws(() => parseArgs(["--bogus"]), /未知参数/);
});
