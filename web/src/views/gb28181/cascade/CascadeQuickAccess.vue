<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from "vue";
import { Link2 } from "lucide-vue-next";
import { resolveCascadeQuickAccess, type CascadeQuickAccessInfo } from "@/api/gb28181";

const props = defineProps<{ disabled: boolean }>();
const emit = defineEmits<{
  resolved: [info: CascadeQuickAccessInfo];
  invalidated: [];
  busy: [value: boolean];
}>();
const link = ref("");
const loading = ref(false);
const resolved = ref(false);
const error = ref("");
let revision = 0;
let mounted = true;

watch(
  link,
  () => {
    revision++;
    resolved.value = false;
    error.value = "";
    emit("invalidated");
  },
  { flush: "sync" }
);

onBeforeUnmount(() => {
  mounted = false;
  revision++;
});

async function identify() {
  if (loading.value || resolved.value || props.disabled) return;
  const value = link.value.trim().replace(/^[\s"'`<>“”‘’]+|[\s"'`<>“”‘’]+$/g, "");
  try {
    const url = new URL(value);
    if (
      !["http:", "https:"].includes(url.protocol) ||
      url.username ||
      url.password ||
      url.pathname !== "/gb28181/qr" ||
      !/^[A-Za-z0-9_-]{22}$/.test(new URLSearchParams(url.hash.slice(1)).get("t") || "")
    )
      throw new Error();
  } catch {
    error.value = "请粘贴上级平台生成的完整接入链接（含接入码）";
    return;
  }

  const current = revision;
  loading.value = true;
  error.value = "";
  emit("busy", true);
  try {
    const response = await resolveCascadeQuickAccess(value);
    if (!mounted || current !== revision) return;
    if (response.code !== 0 || !response.data) {
      error.value = response.message || "识别失败，请重新复制上级平台接入链接";
      return;
    }
    resolved.value = true;
    emit("resolved", response.data);
  } catch (cause: unknown) {
    if (!mounted || current !== revision) return;
    const failure = cause as { response?: { data?: { message?: string } } };
    error.value = failure?.response?.data?.message || "无法识别上级平台，请检查网络后重试";
  } finally {
    if (mounted) {
      loading.value = false;
      emit("busy", false);
    }
  }
}
</script>

<template>
  <section class="cascade-quick-access">
    <p class="cascade-quick-access__hint">从上级平台的“SIP 接入信息”页复制接入链接，识别后自动填入上级参数。</p>
    <a-form-item label="上级平台接入链接" required :validate-status="error ? 'error' : ''" :help="error">
      <div class="cascade-quick-access__input">
        <a-input
          v-model="link"
          data-test="quick-access-link"
          allow-clear
          :disabled="disabled"
          placeholder="粘贴完整接入链接"
          autocomplete="off"
          @press-enter="identify"
        />
        <a-button :loading="loading" :disabled="disabled || resolved" @click="identify">
          <template #icon><Link2 :size="15" /></template>
          {{ resolved ? "已识别" : "识别" }}
        </a-button>
      </div>
    </a-form-item>
    <a-alert v-if="resolved" type="success">已识别上级平台，请填写平台名称并核对信息后确认接入。</a-alert>
  </section>
</template>

<style scoped lang="scss">
.cascade-quick-access {
  margin-bottom: 20px;
  &__hint {
    margin: 0 0 16px;
    line-height: 1.6;
    color: var(--color-text-3);
  }
  &__input {
    display: flex;
    gap: 12px;
    width: 100%;
    > .arco-input-wrapper {
      flex: 1;
      min-width: 0;
    }
    > button {
      flex-shrink: 0;
    }
  }
}
</style>
