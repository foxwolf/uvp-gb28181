import assert from "node:assert/strict";
import test from "node:test";

import { allSettledNamed, mapLimit } from "./concurrency.mjs";

function deferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

test("mapLimit：按并发上限跑完，结果顺序与输入一致", async () => {
  let active = 0;
  let peak = 0;
  const started = [];
  const results = await mapLimit([1, 2, 3, 4, 5, 6], 2, async (value) => {
    started.push(value);
    active += 1;
    peak = Math.max(peak, active);
    await new Promise((resolve) => setTimeout(resolve, 5));
    active -= 1;
    return value * 10;
  });
  assert.deepEqual(results, [10, 20, 30, 40, 50, 60]);
  assert.equal(peak, 2, "并发数不能超过上限");
  assert.equal(started.length, 6);
});

test("mapLimit：空列表直接返回且不调用 worker", async () => {
  let called = 0;
  const results = await mapLimit([], 3, async () => {
    called += 1;
  });
  assert.deepEqual(results, []);
  assert.equal(called, 0);
});

test("mapLimit：某项失败后不再派发新任务，等在跑的收尾后抛首个错误", async () => {
  const gates = [deferred(), deferred(), deferred()];
  let started = 0;
  const run = mapLimit([0, 1, 2, 3, 4], 2, async (index) => {
    started += 1;
    await gates[index].promise;
    if (index === 0) throw new Error("第 0 个失败");
    return index;
  });

  // 初始只派发 0、1 两项
  await new Promise((resolve) => setTimeout(resolve, 0));
  assert.equal(started, 2);
  gates[0].reject(new Error("第 0 个失败"));
  // 0 失败后 1 还在跑：必须等它收尾且不能派发 2
  await new Promise((resolve) => setTimeout(resolve, 0));
  assert.equal(started, 2);
  gates[1].resolve(1);

  await assert.rejects(run, /第 0 个失败/);
  assert.equal(started, 2, "失败后不应再启动新任务");
});

test("allSettledNamed：多条链同时启动，等全部结束再返回结果", async () => {
  const a = deferred();
  const b = deferred();
  const started = [];
  const run = allSettledNamed([
    { name: "链A", run: () => { started.push("A"); return a.promise; } },
    { name: "链B", run: () => { started.push("B"); return b.promise; } },
  ]);
  await new Promise((resolve) => setTimeout(resolve, 0));
  assert.deepEqual(started, ["A", "B"], "两条链必须同时开跑，而不是串行等第一条");
  a.resolve({ value: 1 });
  b.resolve({ value: 2 });
  assert.deepEqual(await run, { 链A: { value: 1 }, 链B: { value: 2 } });
});

test("allSettledNamed：一条失败也等其余链跑完，再汇总所有失败", async () => {
  const slow = deferred();
  let slowDone = false;
  const run = allSettledNamed([
    { name: "官网自托管", run: async () => { throw new Error("scp 失败"); } },
    { name: "Gitee Release", run: async () => { throw new Error("HTTP 400"); } },
    { name: "GitHub Release", run: async () => { await slow.promise; slowDone = true; return { ok: true }; } },
  ]);
  await new Promise((resolve) => setTimeout(resolve, 0));
  assert.equal(slowDone, false);
  slow.resolve();
  await assert.rejects(run, (error) => {
    assert.equal(error.failures.length, 2);
    assert.match(error.message, /官网自托管：scp 失败/);
    assert.match(error.message, /Gitee Release：HTTP 400/);
    assert.deepEqual(error.values, { "GitHub Release": { ok: true } });
    return true;
  });
  assert.equal(slowDone, true, "失败链不能把仍在跑的链打断");
});

test("allSettledNamed：空列表返回空对象", async () => {
  assert.deepEqual(await allSettledNamed([]), {});
});
