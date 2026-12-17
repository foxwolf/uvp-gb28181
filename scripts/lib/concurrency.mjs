// 发布上传用的并发工具：
//   mapLimit            单条上传链内部按并发上限跑附件（默认 3），保持结果顺序、汇总首个错误；
//   allSettledNamed     多条上传链（官网自托管 / GitHub / Gitee）同时启动、全部跑完，失败统一汇总。
//
// ⛔ 不要用 Promise.all 直接跑多条链：第一条失败会提前 reject，其余链上的 curl/scp 被
//    process.exit 打断成半成品，且报错只看到第一条。这里必须等全部落定再汇总。

export async function mapLimit(items, limit, worker) {
  const list = Array.from(items);
  const results = new Array(list.length);
  if (!list.length) return results;

  const width = Number.isInteger(limit) && limit > 0 ? Math.min(limit, list.length) : list.length;
  let next = 0;
  let firstError;

  async function runner() {
    while (true) {
      if (firstError) return; // 已有失败：不再派发新任务，等在跑的收尾
      const index = next;
      next += 1;
      if (index >= list.length) return;
      try {
        results[index] = await worker(list[index], index);
      } catch (error) {
        if (!firstError) firstError = error;
      }
    }
  }

  await Promise.all(Array.from({ length: width }, () => runner()));
  if (firstError) throw firstError;
  return results;
}

export async function allSettledNamed(entries) {
  const list = Array.from(entries || []);
  const settled = await Promise.allSettled(list.map((entry) => Promise.resolve().then(() => entry.run())));
  const values = {};
  const failures = [];
  settled.forEach((outcome, index) => {
    const name = list[index].name;
    if (outcome.status === 'fulfilled') {
      values[name] = outcome.value;
      return;
    }
    const message = outcome.reason instanceof Error ? outcome.reason.message : String(outcome.reason);
    failures.push(`${name}：${message}`);
  });
  if (failures.length) {
    const error = new Error(`以下上传链失败（其余链已完成，本次不回写官网数据）：\n- ${failures.join('\n- ')}`);
    error.failures = failures;
    error.values = values;
    throw error;
  }
  return values;
}
