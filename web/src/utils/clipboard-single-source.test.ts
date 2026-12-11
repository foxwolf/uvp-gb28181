import { readFileSync, readdirSync, statSync } from "node:fs";
import { join, relative, sep } from "node:path";
import { describe, expect, it } from "vitest";

/**
 * 剪贴板唯一真源门禁。
 *
 * ⛔ 背景：`navigator.clipboard` 只在**安全上下文**（https / localhost）存在；
 * 局域网 http 访问时它是 `undefined`。各页面自己直接调，要么抛错、要么
 * `if (!navigator.clipboard) return;` 静默什么都不做 ⇒ 用户看到的就是「复制按钮点了没反应」。
 * 2026-12-11 一次性修了 10 处（含 OpenAPI 密钥弹窗被老板报障的那处）。
 *
 * ⇒ 以后所有复制都必须走 `src/utils/app.ts` 的 `writeTextToClipboard()`
 *   （内部 Clipboard API + textarea/execCommand 兜底）。要新增第二个实现，
 *   先在这里显式登记并写清理由，别悄悄再加一份。
 */
const SRC_DIR = join(process.cwd(), "src");
const ALLOWED = new Set(["utils/app.ts"]);

function collectSources(dir: string, out: string[] = []): string[] {
  for (const name of readdirSync(dir)) {
    const full = join(dir, name);
    if (statSync(full).isDirectory()) {
      if (name !== "assets" && name !== "__snapshots__") collectSources(full, out);
      continue;
    }
    if (!/\.(vue|ts|tsx)$/.test(name)) continue;
    if (/\.test\.ts$|\.spec\.ts$|\.d\.ts$/.test(name)) continue;
    out.push(full);
  }
  return out;
}

/** 去掉注释，避免把「解释为什么不能这么写」的说明文字判成违规代码。 */
function stripComments(source: string): string {
  return source.replace(/\/\*[\s\S]*?\*\//g, "").replace(/(^|[^:])\/\/.*$/gm, "$1");
}

const DIRECT_CLIPBOARD = /navigator\s*\.\s*clipboard|execCommand\(\s*["']copy["']/;

describe("剪贴板复制唯一真源", () => {
  it("除 utils/app.ts 外，不允许任何页面/组件直接调用 navigator.clipboard 或 execCommand('copy')", () => {
    const offenders = collectSources(SRC_DIR)
      .map(file => ({
        file: relative(SRC_DIR, file).split(sep).join("/"),
        code: stripComments(readFileSync(file, "utf8"))
      }))
      .filter(({ file, code }) => !ALLOWED.has(file) && DIRECT_CLIPBOARD.test(code))
      .map(({ file }) => file);

    expect(offenders).toEqual([]);
  });

  it("公共实现本身必须保留 execCommand 兜底（否则非安全上下文下等于不可用）", () => {
    const code = readFileSync(join(SRC_DIR, "utils/app.ts"), "utf8");
    expect(code).toMatch(/export async function writeTextToClipboard/);
    expect(code).toContain('document.execCommand("copy")');
  });
});
