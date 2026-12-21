import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import test from "node:test";

const source = path => readFileSync(new URL(`../deploy/compose/${path}`, import.meta.url), "utf8");

test("Docker 构建使用目标架构的 FFmpeg，构建镜像时实际解码 H.264 并抓取 JPEG", () => {
  const build = source("build-images.sh");
  const image = source("docker/zlm.Dockerfile");
  assert.match(build, /\[ -x "\$VENDOR_DIR\/ffmpeg" \]/);
  assert.match(build, /cp "\$VENDOR_DIR\/ffmpeg"\s+"\$CTX\/zlm\/zlm\/bin\/ffmpeg"/);
  assert.match(source("publish-hub.sh"), /\[ -x "\$vendor\/ffmpeg" \]/);
  assert.match(image, /COPY zlm\/ \/opt\/zlm\//);
  assert.match(image, /\/opt\/zlm\/bin\/ffmpeg .*?-f h264 .*?-f mjpeg -frames:v 1/);
  assert.match(image, /test -s \/tmp\/uvp-snap\.jpg/);
});

test("ZLM 新装和升级时修正抓图执行路径，保留其他分区、日志路径和自定义抓图参数", () => {
  const entry = source("docker/zlm-entrypoint.sh");
  const program = entry.match(/awk -v base="\$ZLM_BASE" '([\s\S]*?)' "\$RUN_DIR\/config\.ini"/)[1];
  const rewrite = ini => execFileSync("awk", ["-v", "base=51004", program], { input: ini, encoding: "utf8" });
  const input = "[other]\nbin=other\n[ffmpeg]\nbin=/usr/bin/ffmpeg\nlog=./ffmpeg/ffmpeg.log\nsnap=custom\n";
  const expected = input.replace("/usr/bin/ffmpeg", "/opt/zlm/bin/ffmpeg");
  assert.equal(rewrite(input), expected);
  assert.equal(rewrite(expected), expected);
  const custom = input.replace("/usr/bin/ffmpeg", "/custom/bin/ffmpeg");
  assert.equal(rewrite(custom), custom);
  assert.equal(rewrite(input.replace("bin=/usr", "  bin = /usr")), expected);
});
