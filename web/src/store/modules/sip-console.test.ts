import { beforeEach, describe, expect, it } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import { useSipConsoleStore } from "./sip-console";

describe("SIP console singleton", () => {
  beforeEach(() => setActivePinia(createPinia()));
  it("restores the same device without resetting its identity and switches devices explicitly", () => {
    const store = useSipConsoleStore();
    store.open({ deviceId: "a", name: "北门" });
    const original = store.device;
    store.minimized = true;
    store.open({ deviceId: "a", name: "北门" });
    expect(store.device).toBe(original);
    expect(store.minimized).toBe(false);
    store.open({ deviceId: "b", name: "南门" });
    expect(store.device?.deviceId).toBe("b");
    store.close();
    expect(store.device).toBeNull();
  });
});
