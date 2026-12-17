import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import os from "node:os";
import path from "node:path";
import test from "node:test";

import { curlRequest, parseArgs } from "./publish-release.mjs";

async function startServer() {
  const server = createServer((req, res) => {
    let raw = "";
    req.on("data", (chunk) => { raw += chunk; });
    req.on("end", () => {
      if (req.url === "/bad") {
        res.writeHead(400, { "content-type": "application/json" });
        res.end(JSON.stringify({ message: "bad request" }));
        return;
      }
      res.writeHead(200, { "content-type": "application/json" });
      res.end(JSON.stringify({ echo: raw }));
    });
  });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  const { port } = server.address();
  return {
    baseUrl: `http://127.0.0.1:${port}`,
    close: () => new Promise((resolve) => {
      server.closeAllConnections?.();
      server.close(resolve);
    }),
  };
}

test("parseArgs：--concurrency 接受正整数，0 或非数字直接报错", () => {
  assert.equal(parseArgs(["--version", "9.9.9", "--concurrency", "2"]).concurrency, 2);
  assert.throws(() => parseArgs(["--version", "9.9.9", "--concurrency", "0"]), /--concurrency/);
  assert.throws(() => parseArgs(["--version", "9.9.9", "--concurrency", "abc"]), /--concurrency/);
});

test("parseArgs：GitHub 渠道默认关闭，只有显式 --with-github 才打开", () => {
  assert.equal(parseArgs(["--version", "9.9.9"]).withGithub, false);
  assert.equal(parseArgs(["--version", "9.9.9", "--only", "gitee"]).withGithub, false);
  assert.equal(parseArgs(["--version", "9.9.9", "--with-github"]).withGithub, true);
});

test("curlRequest：成功解析响应 JSON，HTTP 非 2xx 报出状态码与响应体", async () => {
  const server = await startServer();
  const dir = mkdtempSync(path.join(os.tmpdir(), "uvp-curl-test-"));
  const bodyFile = path.join(dir, "body.txt");
  writeFileSync(bodyFile, "hello-upload");
  try {
    const ok = await curlRequest({
      label: "测试上传",
      retries: 1,
      args: ["-X", "POST", "-H", "Content-Type: text/plain", "--data-binary", `@${bodyFile}`, `${server.baseUrl}/ok`],
    });
    assert.deepEqual(ok, { echo: "hello-upload" });

    await assert.rejects(
      curlRequest({
        label: "测试上传",
        retries: 1,
        args: ["-X", "POST", "--data-binary", `@${bodyFile}`, `${server.baseUrl}/bad`],
      }),
      (error) => {
        assert.match(error.message, /测试上传 失败（HTTP 400）/);
        assert.match(error.message, /bad request/);
        return true;
      }
    );
  } finally {
    rmSync(dir, { recursive: true, force: true });
    await server.close();
  }
});

test("curlRequest：同一毫秒并发上传时临时文件互不覆盖", async () => {
  const server = await startServer();
  const dir = mkdtempSync(path.join(os.tmpdir(), "uvp-curl-test-"));
  const fileA = path.join(dir, "a.txt");
  const fileB = path.join(dir, "b.txt");
  writeFileSync(fileA, "payload-A");
  writeFileSync(fileB, "payload-B");
  const realNow = Date.now;
  Date.now = () => 1765937000000; // 冻结毫秒，模拟并发上传恰好同一毫秒
  try {
    const [resultA, resultB] = await Promise.all([
      curlRequest({
        label: "上传A",
        retries: 1,
        args: ["-X", "POST", "--data-binary", `@${fileA}`, `${server.baseUrl}/echo-a`],
      }),
      curlRequest({
        label: "上传B",
        retries: 1,
        args: ["-X", "POST", "--data-binary", `@${fileB}`, `${server.baseUrl}/echo-b`],
      }),
    ]);
    assert.deepEqual(resultA, { echo: "payload-A" });
    assert.deepEqual(resultB, { echo: "payload-B" });
  } finally {
    Date.now = realNow;
    rmSync(dir, { recursive: true, force: true });
    await server.close();
  }
});
