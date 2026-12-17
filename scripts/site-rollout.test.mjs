import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";

import { checkSiteLive, parseArgs, runCli } from "./site-rollout.mjs";

const VERSION = "9.9.9";

function stateUrls(state) {
  const downloads = state.downloads || state.version;
  const changelog = state.changelog || state.version;
  const channelRaw = state.channelRaw !== undefined
    ? state.channelRaw
    : JSON.stringify({
        payload: Buffer.from(JSON.stringify({
          channel: "stable",
          sequence: 30,
          release_id: state.channel || state.version,
        })).toString("base64"),
        signatures: [],
      });
  return { downloads, changelog, channelRaw };
}

function makeFetch(state) {
  const { downloads, changelog, channelRaw } = stateUrls(state);
  return async (url) => {
    const href = String(url);
    if (href.includes("/downloads/uvp-gb28181")) {
      return {
        ok: true,
        status: 200,
        text: async () => `<option value="${downloads}" selected> v${downloads}（最新版本）</option><option value="1.0.0"> v1.0.0（历史版本）</option>`,
      };
    }
    if (href.includes("/changelog/uvp-gb28181")) {
      const html = state.changelogHtml !== undefined
        ? state.changelogHtml
        : `<h2 class="text">升级日志</h2><h2 id="_x">${changelog}（2026-12-17） <a class="header-anchor" href="#">#</a></h2><h2 id="_old">1.0.0（2025-01-01）</h2>`;
      return { ok: true, status: 200, text: async () => html };
    }
    if (href.includes("/upgrades/channels/stable/manifest.json")) {
      return { ok: true, status: 200, text: async () => channelRaw };
    }
    return { ok: false, status: 404, text: async () => "not found" };
  };
}

const OLD_STATE = {
  version: VERSION,
  downloads: "9.8.0",
  changelog: "9.8.0",
  channel: "9.8.0",
};

function makeSiteRepo() {
  const repo = mkdtempSync(path.join(os.tmpdir(), "uvp-site-rollout-test-"));
  const dist = path.join(repo, "docs", ".vitepress", "dist");
  mkdirSync(dist, { recursive: true });
  writeFileSync(path.join(dist, "index.html"), "<html></html>");
  return repo;
}

test("checkSiteLive：三项判据全部命中才算上线", async () => {
  const result = await checkSiteLive({
    baseUrl: "https://site.test",
    version: VERSION,
    fetchImpl: makeFetch({ version: VERSION }),
  });
  assert.equal(result.live, true);
  assert.deepEqual(result.details.map((item) => [item.key, item.ok]), [
    ["downloads", true],
    ["changelog", true],
    ["channel", true],
  ]);
});

test("checkSiteLive：旧页面 + 通道回退成 HTML（流水线未跑完）都不算上线", async () => {
  const result = await checkSiteLive({
    baseUrl: "https://site.test",
    version: VERSION,
    fetchImpl: makeFetch({ ...OLD_STATE, channelRaw: "<!DOCTYPE html><html>404 | UVP</html>" }),
  });
  assert.equal(result.live, false);
  const byKey = Object.fromEntries(result.details.map((item) => [item.key, item]));
  assert.match(byKey.downloads.reason, /9\.9\.9/);
  assert.match(byKey.changelog.reason, /9\.9\.9/);
  assert.match(byKey.channel.reason, /不是升级通道 JSON/);
});

test("checkSiteLive：升级日志只认第一个版本标题，不被页头 h2 或历史章节骗过", async () => {
  const result = await checkSiteLive({
    baseUrl: "https://site.test",
    version: VERSION,
    fetchImpl: makeFetch({
      version: VERSION,
      changelogHtml: `<h2 class="text">升级日志</h2><h2 id="_latest">9.8.0（2026-12-16）</h2><h2 id="_history">${VERSION}（2026-12-01）</h2>`,
    }),
  });
  assert.equal(result.live, false);
  const changelog = result.details.find((item) => item.key === "changelog");
  assert.equal(changelog.ok, false);
  assert.match(changelog.reason, /最新一节是 9\.8\.0/);
});

test("checkSiteLive：通道仍是旧 release_id 时点出线上版本号", async () => {
  const result = await checkSiteLive({
    baseUrl: "https://site.test",
    version: VERSION,
    fetchImpl: makeFetch({ version: VERSION, channel: "9.8.0" }),
  });
  assert.equal(result.live, false);
  const channel = result.details.find((item) => item.key === "channel");
  assert.equal(channel.ok, false);
  assert.match(channel.reason, /9\.8\.0/);
});

test("runCli：首轮三项就通过时不执行任何兜底命令", async () => {
  const commands = [];
  const logs = [];
  const code = await runCli(["--version", VERSION, "--wait", "0", "--interval", "1", "--base-url", "https://site.test"], {
    fetchImpl: makeFetch({ version: VERSION }),
    runCommand: async (command, args) => { commands.push([command, args]); return { stdout: "", stderr: "" }; },
    sleep: async () => {},
    log: (line) => logs.push(line),
  });
  assert.equal(code, 0);
  assert.equal(commands.length, 0);
  assert.ok(logs.some((line) => line.includes("自动流程正常")));
  assert.ok(!logs.some((line) => line.includes("触发兜底部署：")));
});

test("runCli：超时且 --no-fallback 时返回 1 且不构建", async () => {
  const commands = [];
  const logs = [];
  const code = await runCli(["--version", VERSION, "--wait", "0", "--interval", "1", "--no-fallback", "--base-url", "https://site.test"], {
    fetchImpl: makeFetch(OLD_STATE),
    runCommand: async (command, args) => { commands.push([command, args]); return { stdout: "", stderr: "" }; },
    sleep: async () => {},
    log: (line) => logs.push(line),
  });
  assert.equal(code, 1);
  assert.equal(commands.length, 0);
  assert.ok(logs.some((line) => line.includes("--no-fallback")));
});

test("runCli：超时自动本机构建、scp 上传、deploy-uvp-site 兜底，复核通过返回 0", async () => {
  const siteRepo = makeSiteRepo();
  try {
    let deployed = false;
    const commands = [];
    const logs = [];
    const fetchImpl = async (url) => {
      if (deployed) return makeFetch({ version: VERSION })(url);
      return makeFetch(OLD_STATE)(url);
    };
    const code = await runCli([
      "--version", VERSION,
      "--wait", "0",
      "--verify-wait", "0",
      "--interval", "1",
      "--site-repo", siteRepo,
      "--base-url", "https://site.test",
    ], {
      fetchImpl,
      runCommand: async (command, args, options = {}) => {
        commands.push({ command, args, cwd: options.cwd });
        if (command === "git") {
          if (args.includes("--porcelain")) return { stdout: "", stderr: "" };
          return { stdout: "abc1234def\n", stderr: "" };
        }
        if (command === "ssh") {
          deployed = true;
          return { stdout: "已部署：20261217-101500（当前指向 releases/20261217-101500）\n", stderr: "" };
        }
        return { stdout: "", stderr: "" };
      },
      sleep: async () => {},
      log: (line) => logs.push(line),
    });

    assert.equal(code, 0);
    assert.equal(deployed, true);

    const names = commands.map((item) => item.command);
    assert.deepEqual(names, ["git", "git", "git", "pnpm", "tar", "scp", "ssh"]);
    const pnpm = commands.find((item) => item.command === "pnpm");
    assert.deepEqual(pnpm.args, ["build"]);
    assert.equal(pnpm.cwd, siteRepo);

    const tar = commands.find((item) => item.command === "tar");
    assert.match(tar.args.join(" "), /uvp-site-fallback-.*\.tar\.gz/);
    assert.ok(tar.args.includes(path.join(siteRepo, "docs", ".vitepress", "dist")));

    const scp = commands.find((item) => item.command === "scp");
    assert.match(scp.args.at(-1), /^ubuntu@62\.234\.152\.39:\/tmp\/uvp-site-fallback-.*\.tar\.gz$/);

    const ssh = commands.find((item) => item.command === "ssh");
    assert.match(ssh.args.at(-1), /^deploy-uvp-site '\/tmp\/uvp-site-fallback-.*\.tar\.gz'$/);

    assert.ok(logs.some((line) => line.includes("兜底部署生效")));
  } finally {
    rmSync(siteRepo, { recursive: true, force: true });
  }
});

test("runCli：官网仓库有未提交改动时拒绝兜底部署", async () => {
  const commands = [];
  const logs = [];
  const code = await runCli(["--version", VERSION, "--wait", "0", "--interval", "1", "--site-repo", "/tmp/fake-site", "--base-url", "https://site.test"], {
    fetchImpl: makeFetch(OLD_STATE),
    runCommand: async (command, args) => {
      commands.push([command, args]);
      if (command === "git") return { stdout: " M docs/changelog/uvp-gb28181.md\n", stderr: "" };
      return { stdout: "", stderr: "" };
    },
    sleep: async () => {},
    log: (line) => logs.push(line),
  });
  assert.equal(code, 1);
  assert.equal(commands.length, 1);
  assert.equal(commands[0][0], "git");
  assert.ok(logs.some((line) => line.includes("未提交改动")));
});

test("runCli：HEAD 与 origin/master 不一致（未推送）时拒绝兜底部署", async () => {
  const commands = [];
  const logs = [];
  const code = await runCli(["--version", VERSION, "--wait", "0", "--interval", "1", "--site-repo", "/tmp/fake-site", "--base-url", "https://site.test"], {
    fetchImpl: makeFetch(OLD_STATE),
    runCommand: async (command, args) => {
      commands.push([command, args]);
      if (command === "git") {
        if (args.includes("--porcelain")) return { stdout: "", stderr: "" };
        if (args.includes("HEAD")) return { stdout: "aaaa1111\n", stderr: "" };
        return { stdout: "bbbb2222\n", stderr: "" };
      }
      return { stdout: "", stderr: "" };
    },
    sleep: async () => {},
    log: (line) => logs.push(line),
  });
  assert.equal(code, 1);
  assert.ok(logs.some((line) => line.includes("还没推送")));
  assert.ok(!commands.some(([command]) => command === "pnpm"));
});

test("parseArgs：非法参数直接报错，不静默降级", () => {
  assert.throws(() => parseArgs(["--wat"]), /未知参数/);
  assert.throws(() => parseArgs(["--version", VERSION, "--interval", "0"]), /interval/);
  assert.throws(() => parseArgs(["--version", VERSION, "--wait", "abc"]), /非负整数/);
  const parsed = parseArgs(["--version", "v9.9.9", "--wait", "60"]);
  assert.equal(parsed.version, VERSION);
  assert.equal(parsed.wait, 60);
});
