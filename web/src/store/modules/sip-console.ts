import { defineStore } from "pinia";
import { ref, shallowRef } from "vue";

export interface SipConsoleDevice {
  deviceId: string;
  name: string;
}

export const useSipConsoleStore = defineStore("sip-console", () => {
  const device = shallowRef<SipConsoleDevice | null>(null);
  const minimized = ref(false);
  function open(next: SipConsoleDevice) {
    if (device.value?.deviceId !== next.deviceId) device.value = { ...next };
    minimized.value = false;
  }
  function close() {
    device.value = null;
    minimized.value = false;
  }
  return { device, minimized, open, close };
});
