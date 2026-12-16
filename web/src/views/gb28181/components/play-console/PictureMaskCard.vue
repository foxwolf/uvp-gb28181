<script setup lang="ts">
import { CircleSlash, Inbox, Plus, Scan, X } from "lucide-vue-next";

type Region = { seq: number; used: boolean; coords: number[] };
const props = defineProps<{
  usedCount: number;
  retainedMode: boolean;
  maskOn: boolean;
  maskPending: boolean;
  editable: boolean;
  switchTitle: string;
  switchText: string;
  canAddRegion: boolean;
  maxRegions: number;
  error: string;
  notice: string;
  unavailable: string;
  retainedRegionCount: number;
  regions: Region[];
  canvasSize: { width: number; height: number } | null;
  canvasFromDevice: boolean;
  coordinateText: string;
  coordsText: (coords: number[]) => string;
}>();
const emit = defineEmits<{
  (e: "toggle", value: boolean): void;
  (e: "add"): void;
  (e: "edit", seq: number): void;
  (e: "remove", seq: number): void;
}>();
</script>

<template>
  <section class="linked-section linked-card" data-testid="picture-mask-card">
    <header class="linked-card-hd">
      <span class="section-title">
        <Scan :size="13" />画面遮挡
        <em v-if="!unavailable && !retainedMode" class="preset-count">{{ usedCount }}/{{ maxRegions }}</em>
      </span>
      <span v-if="!unavailable" class="linked-card-actions">
        <button
          type="button"
          role="switch"
          aria-label="画面遮挡"
          :aria-checked="maskOn"
          class="picture-mask-toggle"
          :class="{ pending: maskPending }"
          :disabled="!editable"
          data-testid="picture-mask-switch"
          :title="switchTitle"
          @click="emit('toggle', !maskOn)"
        >
          <span v-if="maskPending || !maskOn">{{ switchText }}</span
          ><i />
        </button>
      </span>
    </header>
    <p v-if="unavailable" class="picture-missing" data-testid="picture-mask-unread">{{ unavailable }}</p>
    <template v-else>
      <p v-if="error" class="picture-card-error" data-testid="picture-card-error">{{ error }}</p>
      <p v-else-if="notice" class="picture-card-notice" data-testid="picture-mask-notice">{{ notice }}</p>
      <div v-if="retainedMode" class="preset-empty" data-testid="picture-mask-retained">
        <CircleSlash :size="24" class="preset-empty-glyph" />
        <p class="preset-empty-line">遮挡已停用</p>
        <p class="preset-empty-hint">设备保留了 {{ retainedRegionCount }} 个区域，重新启用并下发后生效。</p>
      </div>
      <div v-else-if="usedCount === 0" class="preset-empty" data-testid="picture-mask-blank">
        <Inbox :size="24" class="preset-empty-glyph" />
        <p class="preset-empty-line">未设置遮挡区</p>
        <p class="preset-empty-hint">在画面上拖出要遮挡的范围</p>
      </div>
      <div v-else class="mask-slot-grid">
        <div
          v-for="region in regions.filter(item => item.used)"
          :key="region.seq"
          class="mask-slot used"
          :data-testid="`picture-mask-slot-${region.seq}`"
        >
          <span class="mask-slot-idx">区域 {{ region.seq }}</span>
          <span class="mask-slot-coords">{{ props.coordsText(region.coords) }}</span>
          <a-link
            :disabled="!editable"
            :data-testid="`picture-mask-edit-${region.seq}`"
            :title="`调整区域 ${region.seq} 的位置和大小`"
            @click="emit('edit', region.seq)"
            >调整</a-link
          >
          <a-button
            type="text"
            size="small"
            shape="square"
            html-type="button"
            class="mask-slot-del"
            :title="`删除遮挡区 ${region.seq}`"
            :data-testid="`picture-mask-del-${region.seq}`"
            :disabled="!editable"
            @click="emit('remove', region.seq)"
          >
            <X :size="11" />
          </a-button>
        </div>
      </div>
      <footer class="picture-mask-footer">
        <a-button
          size="small"
          html-type="button"
          class="preset-save-btn"
          type="text"
          data-testid="picture-mask-add-btn"
          :disabled="!editable || !canAddRegion"
          :title="
            !editable ? '需要先读到设备配置才能编辑' : canAddRegion ? '在播放画面上框选新的遮挡区' : `遮挡区最多 ${maxRegions} 个`
          "
          @click="emit('add')"
        >
          <Plus :size="12" /><span>新建遮挡区</span>
        </a-button>
        <span
          v-if="canvasSize"
          class="mask-canvas-note"
          :class="{ 'is-unverified': !canvasFromDevice }"
          :title="coordinateText"
          data-testid="picture-mask-base"
        >
          {{ canvasFromDevice ? `设备声明 ${canvasSize.width}×${canvasSize.height}` : "坐标未确认，落点可能偏移" }}
        </span>
      </footer>
    </template>
  </section>
</template>
