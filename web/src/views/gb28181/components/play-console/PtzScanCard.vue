<script setup lang="ts">
import { computed, ref } from "vue";
import { ChevronDown, MoveHorizontal, Play, Square } from "lucide-vue-next";
import type { PtzScanAction } from "@/api/gb28181";

const props = defineProps<{
  canSend: boolean;
  sendCommand: (action: PtzScanAction, id: number, value?: number) => Promise<void>;
}>();

type View = "home" | "group" | "speed" | "left" | "right";
const view = ref<View>("home");
const group = ref(1);
const draft = ref("");
const busy = ref(false);
const disabled = computed(() => !props.canSend || busy.value);
const error = ref("");
// 设备不回读扫描状态与边界。只记录本次播放会话内各组的下发结果。
const state = ref<"idle" | "start-sent">("idle");
const notice = ref("");
const speeds = ref<Record<number, number>>({});
const lastSpeed = computed(() => speeds.value[group.value]);
const editingGroup = computed(() => view.value === "group");
const boundary = computed(() => (view.value === "left" ? "左边界" : "右边界"));

function open(next: View) {
  error.value = "";
  view.value = next;
  if (next === "left") notice.value = "";
  if (next === "group") draft.value = String(group.value);
  if (next === "speed") draft.value = String(lastSpeed.value ?? "");
}

function apply() {
  if (disabled.value) return;
  const [min, max] = editingGroup.value ? [0, 255] : [1, 4095];
  const value = Number(draft.value);
  if (!/^\d+$/.test(draft.value) || value < min || value > max) {
    error.value = `请输入 ${min}–${max} 之间的整数`;
    return;
  }
  if (editingGroup.value) {
    if (group.value !== value) notice.value = "";
    group.value = value;
    open("home");
  } else {
    void send("scan_set_speed", value);
  }
}

async function send(action: PtzScanAction, value?: number) {
  if (disabled.value) return;
  busy.value = true;
  error.value = "";
  try {
    await props.sendCommand(action, group.value, value);
    if (action === "scan_start" || action === "scan_stop") {
      state.value = action === "scan_start" ? "start-sent" : "idle";
      notice.value = `${action === "scan_start" ? "启动" : "停止"}指令已发送，请观察画面`;
    } else if (action === "scan_set_speed" && value !== undefined) {
      speeds.value[group.value] = value;
      notice.value = "调速指令已发送，请观察画面";
    } else {
      notice.value = action === "scan_set_left" ? "左边界指令已发送" : "右边界指令已发送，可开始扫描核对范围";
    }
    open(action === "scan_set_left" ? "right" : "home");
  } catch (err) {
    error.value = err instanceof Error ? err.message : "扫描指令失败，请重试";
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <section class="linked-section linked-card scan-card" data-testid="scan-card" :aria-busy="busy">
    <header class="linked-card-hd">
      <span class="section-title">
        <MoveHorizontal :size="13" />
        <template v-if="view === 'home'">自动扫描</template>
        <template v-else-if="editingGroup">切换扫描组</template>
        <template v-else>{{ view === "speed" ? "调整速度" : "设置范围" }} · 组 {{ group }}</template>
      </span>
      <a-button
        v-if="view !== 'home'"
        type="text"
        size="small"
        html-type="button"
        data-testid="scan-back"
        :disabled="busy"
        @click="open('home')"
        >返回</a-button
      >
      <span v-else-if="state === 'start-sent'" class="section-meta">扫描组 {{ group }}</span>
      <a-button
        v-else
        type="text"
        size="small"
        html-type="button"
        data-testid="scan-group"
        :disabled="disabled"
        @click="open('group')"
        >扫描组 {{ group }}<ChevronDown :size="12"
      /></a-button>
    </header>
    <div class="scan-panel" data-testid="scan-panel">
      <template v-if="view === 'left' || view === 'right'">
        <div>
          <strong class="scan-target">用云台对准{{ boundary }}</strong>
          <p v-if="error" class="scan-error" role="alert" data-testid="scan-error">{{ error }}</p>
          <p v-else class="scan-hint" aria-live="polite">{{ notice ? `${notice}，` : "" }}点击即覆盖{{ boundary }}</p>
        </div>
        <a-button
          :key="view"
          type="primary"
          size="small"
          html-type="button"
          class="btn-primary sm"
          :data-testid="`scan-set-${view}`"
          :disabled="disabled"
          @click="send(view === 'left' ? 'scan_set_left' : 'scan_set_right')"
          >将当前朝向设为{{ boundary }}</a-button
        >
        <div class="scan-row">
          <a-button
            type="text"
            size="small"
            html-type="button"
            data-testid="scan-other"
            :disabled="disabled"
            @click="open(view === 'left' ? 'right' : 'left')"
            >{{ view === "left" ? "只调右边界" : "改左边界" }}</a-button
          >
          <a-button
            type="text"
            size="small"
            html-type="button"
            data-testid="scan-stop"
            :disabled="disabled"
            @click="send('scan_stop')"
            >停止云台</a-button
          >
        </div>
      </template>
      <template v-else>
        <div v-if="view !== 'home'" class="scan-row">
          <span class="scan-label">{{ editingGroup ? "扫描组号" : "扫描速度" }}</span>
          <a-input
            v-model="draft"
            allow-clear
            class="scan-number"
            size="small"
            type="text"
            inputmode="numeric"
            :aria-label="editingGroup ? '扫描组号' : '扫描速度'"
            :placeholder="editingGroup ? '0–255' : '1–4095'"
            :data-testid="`scan-${view}-input`"
            :disabled="disabled"
            @input="error = ''"
            @press-enter="apply"
          />
        </div>
        <p v-if="error" class="scan-error" role="alert" data-testid="scan-error">{{ error }}</p>
        <p v-else class="scan-hint" aria-live="polite">
          <template v-if="view === 'home'">{{ notice || "按设备已设的左右边界往返扫描" }}</template>
          <template v-else>{{ editingGroup ? "切换后不会自动启动" : "下发后将覆盖本组原有速度" }}</template>
        </p>
        <div class="scan-row scan-actions">
          <a-button
            v-if="view === 'home'"
            type="primary"
            size="small"
            html-type="button"
            class="btn-primary sm"
            data-testid="scan-start"
            :disabled="disabled || state === 'start-sent'"
            @click="send('scan_start')"
            ><Play :size="12" />开始扫描</a-button
          >
          <a-button
            v-else
            type="primary"
            size="small"
            html-type="button"
            class="btn-primary sm"
            :data-testid="editingGroup ? 'scan-switch' : 'scan-set-speed'"
            :disabled="disabled"
            @click="apply"
            >{{ editingGroup ? "切换扫描组" : "下发速度" }}</a-button
          >
          <a-button
            size="small"
            html-type="button"
            class="btn-ghost sm"
            :class="{ 'is-stop': state === 'start-sent' }"
            data-testid="scan-stop"
            :disabled="disabled"
            @click="send('scan_stop')"
            ><Square :size="11" />停止云台</a-button
          >
        </div>
        <div v-if="view === 'home'" class="scan-row scan-footer">
          <span class="scan-label">{{ lastSpeed ? `速度上次下发 ${lastSpeed}` : "速度沿用设备设置" }}</span>
          <a-button
            type="text"
            size="small"
            html-type="button"
            data-testid="scan-speed"
            :disabled="disabled"
            @click="open('speed')"
            >调速</a-button
          >
          <a-button
            v-if="state !== 'start-sent'"
            type="text"
            size="small"
            html-type="button"
            data-testid="scan-range"
            :disabled="disabled"
            @click="open('left')"
            >设置范围</a-button
          >
        </div>
      </template>
    </div>
  </section>
</template>
