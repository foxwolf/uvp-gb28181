<script setup lang="ts">
withDefaults(defineProps<{ size?: number | string }>(), { size: 15 });
</script>

<template>
  <!-- 「国标相关」页签专用图标：圆角框里一个 GB 字样，避免和 lucide 的通用图标撞语义。 -->
  <svg :width="size" :height="size" viewBox="0 0 24 24" fill="none" xmlns="http://www.w3.org/2000/svg" aria-hidden="true">
    <rect x="2.5" y="4" width="19" height="16" rx="3.5" stroke="currentColor" stroke-width="2" />
    <text
      x="12"
      y="15.4"
      text-anchor="middle"
      font-size="8.5"
      font-weight="700"
      font-family="ui-sans-serif, system-ui, -apple-system, 'Segoe UI', sans-serif"
      letter-spacing="0.2"
      fill="currentColor"
    >
      GB
    </text>
  </svg>
</template>
