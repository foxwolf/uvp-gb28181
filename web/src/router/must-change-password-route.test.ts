/**
 * 强制改密守卫的行为回归：改密状态下刷新页面，必须能进 /home 弹出改密框，而不是落进 404。
 *
 * ⛔ 这里用**真实** `@/router/index.ts` + 真实静态路由 + 真实 vue-router，只把 store 换成桩，
 *    因为要挡的错是「路由匹配」层面的：
 *    在 beforeEach 里 addRoute 之后用裸 next() 放行，渲染的仍是**导航开始时**解析出的
 *    404 兜底匹配（vue-router 4 实测），源码字符串断言根本拦不住。
 */
import { beforeEach, describe, expect, it, vi } from "vitest";
import { defineStore } from "pinia";
import { ref } from "vue";

const initSetRouterCalls = vi.fn();

vi.mock("@/config/nprogress", () => ({ default: { start: vi.fn(), done: vi.fn() } }));
vi.mock("@/router/route-output", () => ({ currentlyRoute: vi.fn() }));
vi.mock("@/utils/auth", () => ({ hasRefreshToken: () => true }));
vi.mock("@/hooks/useRoutingMethod", () => ({
  useRoutingMethod: () => ({ isDynamicRoute: () => false, openExternalLinks: vi.fn() })
}));

// 处于「初始密码未改」状态，且已经加载过资料（不再触发 getUserInfo）
vi.mock("@/store/modules/user", () => {
  const state = {
    mustChangePassword: true,
    initialPasswordStatusLoaded: true,
    getUserInfo: vi.fn(async () => ({})),
    logOut: vi.fn(async () => undefined)
  };
  return { useUserStoreHook: () => state };
});

vi.mock("@/store/modules/system", () => ({
  useSystemStore: () => ({ setDictData: () => Promise.resolve() })
}));

// 只模拟「后端下发 /home」这一件事；真实 initSetRouter 会打接口，测试里不关心
vi.mock("@/store/modules/route-config", () => {
  const useRouteConfigStore = defineStore("test-route-config", () => {
    const routeTree = ref<any[]>([]);
    async function initSetRouter() {
      initSetRouterCalls();
      const { default: router } = await import("@/router/index");
      router.addRoute({ path: "/home", name: "home", component: { render: () => null } });
      routeTree.value = [{ path: "/home" }];
    }
    return { routeTree, initSetRouter };
  });
  return { useRouteConfigStore };
});

describe("must-change-password guard", () => {
  beforeEach(() => {
    initSetRouterCalls.mockClear();
  });

  it("刷新后在 /home 能落到 home（而不是 404 兜底），且不会无限重定向", async () => {
    const { default: router } = await import("@/router/index");

    await router.push("/home");
    expect(initSetRouterCalls).toHaveBeenCalled();
    expect(router.currentRoute.value.path).toBe("/home");
    expect(router.currentRoute.value.name).toBe("home");

    // 路由已注册后再导航一次：必须直接放行，不能再次重定向到自己
    await router.replace("/home");
    expect(router.currentRoute.value.name).toBe("home");
  });
});
