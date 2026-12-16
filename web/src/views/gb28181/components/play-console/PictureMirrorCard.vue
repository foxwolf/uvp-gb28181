<script setup lang="ts">
import { FlipHorizontal } from "lucide-vue-next";

const names: Record<string, string> = { "0": "原始画面", "1": "左右翻转", "2": "上下翻转", "3": "旋转 180°" };
defineProps<{
  editable: boolean;
  unavailable: string;
  mirror: string;
  options: readonly { value: string; label: string; shortLabel?: string }[];
  icon: (value: string) => unknown;
}>();
const emit = defineEmits<{ (e: "select", value: string): void }>();
</script>
<template>
  <section class="linked-section linked-card" data-testid="picture-mirror-card">
    <header class="linked-card-hd">
      <span class="section-title"><FlipHorizontal :size="13" />画面镜像</span>
    </header>
    <p v-if="unavailable" class="picture-missing">{{ unavailable }}</p>
    <div v-else class="mirror-choice-grid">
      <a-button
        v-for="option in options"
        :key="option.value"
        type="text"
        size="small"
        html-type="button"
        class="mirror-choice"
        :class="{ active: mirror === option.value }"
        :aria-pressed="mirror === option.value"
        :disabled="!editable"
        :data-testid="`picture-mirror-${option.value}`"
        :title="option.label"
        @click="emit('select', option.value)"
      >
        <component :is="icon(option.value)" :size="16" /><span>{{ names[option.value] || option.label }}</span>
      </a-button>
    </div>
  </section>
</template>
