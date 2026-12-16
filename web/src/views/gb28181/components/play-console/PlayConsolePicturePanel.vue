<script setup lang="ts">
import { computed } from "vue";
import { RefreshCcw } from "lucide-vue-next";
const props = defineProps<{
  visible: boolean;
  active: boolean;
  online: boolean;
  readonly: boolean;
  sync?: { busy: boolean; phase: string; observedAt: string; missing: string[]; error: string };
}>();
const emit = defineEmits<{ (e: "read"): void }>();
const status = computed(() => {
  const sync = props.sync;
  if (!props.online) return "设备离线 · 仅查看历史配置";
  if (!sync || sync.phase === "reading") return "正在读取设备配置…";
  if (sync.phase === "applying") return "正在下发…";
  if (sync.phase === "verifying") return "已提交，等待设备回读…";
  if (sync.phase === "failed") return sync.error || "读取失败，请重试";
  if (sync.phase === "mismatch") return "回读与下发不一致，请核对修改";
  if (sync.missing.length === 3) return "未读取到画面配置";
  if (sync.missing.length) return "部分配置未返回";
  if (sync.phase === "verified") return "回读一致，请核对实际画面";
  return sync.phase === "synced" ? "已同步设备" : "历史配置";
});
const observed = computed(() => {
  const date = new Date(props.sync?.observedAt || "");
  return Number.isNaN(date.valueOf()) ? "" : date.toLocaleString("zh-CN", { hour12: false });
});
</script>

<template>
  <div v-if="visible" v-show="active" class="linked-detail linked-detail-actions" data-testid="linked-detail-picture">
    <header class="picture-toolbar">
      <strong>画面配置</strong>
      <span
        role="status"
        data-testid="picture-sync-status"
        :class="{
          warn: !online || sync?.missing.length || sync?.phase === 'mismatch',
          failed: sync?.phase === 'failed',
          busy: sync?.busy
        }"
        :title="sync?.error || status"
        >{{ status }}</span
      >
      <time v-if="observed && !sync?.busy">{{ observed }}</time>
      <small v-if="readonly && online">只读</small>
      <a-button
        size="small"
        class="uvp-refresh-btn"
        html-type="button"
        data-testid="picture-read-btn"
        :disabled="!online || !sync || sync.busy"
        @click="emit('read')"
        ><RefreshCcw :size="13" />读取画面配置</a-button
      >
    </header>
    <div class="linked-picture-layout"><slot /></div>
  </div>
</template>

<style lang="scss">
.picture-toolbar,
.picture-mask-footer,
.picture-mask-toggle {
  display: flex;
  gap: 8px;
  align-items: center;
}
.picture-toolbar {
  flex: none;
  font-size: 12px;
  color: var(--uvp-text-secondary);
  strong {
    flex: none;
    font-size: 13px;
    color: var(--uvp-text-primary);
  }
  span {
    display: flex;
    gap: 5px;
    align-items: center;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  span::before {
    flex: none;
    width: 6px;
    height: 6px;
    content: "";
    background: var(--uvp-success, #059669);
    border-radius: 50%;
  }
  .warn::before {
    background: var(--uvp-warning, #d97706);
  }
  .failed::before {
    background: var(--uvp-danger, #dc2626);
  }
  .busy::before {
    background: var(--uvp-brand);
  }
  time {
    font-size: 11px;
    color: var(--uvp-text-tertiary);
  }
  button {
    flex: none;
    margin-left: auto;
  }
}
.picture-osd-missing {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
  height: 100%;
}
.picture-missing {
  padding-bottom: 14px;
  margin: auto;
  font-size: 12px;
  color: var(--uvp-text-secondary);
}
.picture-mask-footer {
  flex: none;
  justify-content: space-between;
  margin-top: auto;
}
.picture-mask-toggle {
  padding: 0;
  font-size: 11px;
  color: var(--uvp-text-secondary);
  cursor: pointer;
  background: none;
  border: 0;
  &.pending {
    color: var(--uvp-warning, #b66b12);
  }
  &:disabled {
    cursor: not-allowed;
    opacity: 0.55;
  }
  i {
    box-sizing: border-box;
    display: flex;
    align-items: center;
    width: 28px;
    height: 16px;
    padding: 2px;
    background: var(--uvp-panel-border);
    border-radius: 8px;
  }
  i::before {
    width: 12px;
    height: 12px;
    content: "";
    background: white;
    border-radius: 50%;
  }
  &[aria-checked="true"] i {
    justify-content: flex-end;
    background: var(--uvp-brand);
  }
}
.linked-detail-actions {
  box-sizing: border-box;
  display: flex;
  flex-direction: column;
  height: var(--play-console-detail-height, 180px);
  min-height: 0;
  overflow: auto;
}
.linked-picture-layout {
  box-sizing: border-box;
  display: grid;
  flex: 1;
  grid-template-rows: minmax(0, 1fr);
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 10px;
  align-items: stretch;
  min-height: 0;
}

.linked-picture-layout > .picture-osd-cell {
  grid-column: span 2;
}

@media (width <= 1080px) {
  .picture-toolbar time {
    display: none;
  }
  .linked-picture-layout {
    flex: none;
    grid-template-rows: none;
    grid-template-columns: 1fr;
    grid-auto-rows: minmax(145px, auto);
    height: auto;
  }

  .linked-picture-layout > .picture-osd-cell {
    grid-column: span 1;
  }
}
</style>
