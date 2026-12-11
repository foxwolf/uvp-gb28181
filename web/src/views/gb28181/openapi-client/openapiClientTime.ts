/**
 * OpenAPI 客户端模块统一的时间展示口径（列表台账与详情页共用）。
 *
 * 不用 `@/globals` 的 formatTime：那个会把空值格式化成「当前时间」，而且会
 * 顺着 `@/api/dictionary` 把整套 http 客户端拉进组件依赖里（单测里直接炸
 * `throttle is not a function`）。这里只做一件事：本地时区的 `YYYY-MM-DD HH:mm:ss`。
 */
export function formatClientTime(value?: string | null): string {
  if (!value) return "-";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  const pad = (part: number) => String(part).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(
    date.getMinutes()
  )}:${pad(date.getSeconds())}`;
}
