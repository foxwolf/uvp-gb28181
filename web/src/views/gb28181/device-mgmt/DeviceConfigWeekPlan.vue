<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";
import { ChevronDown, Copy, Info, Plus, Trash2 } from "@lucide/vue";
import { WEEKDAY_LABELS, type ConfigScheduleDay } from "./deviceConfigGroups";
import {
  DAY_MINUTES,
  MAX_DAY_SEGMENTS,
  applyDrag,
  drawSegment,
  parseMinutes,
  percentOfMinutes,
  type DragMode,
  type WeekPlanSegment
} from "./deviceConfigWeekPlanDrag";

const props = defineProps<{ modelValue: ConfigScheduleDay[]; disabled?: boolean }>();
const emit = defineEmits<{ "update:modelValue": [value: ConfigScheduleDay[]] }>();
const days = computed<ConfigScheduleDay[]>(() =>
  WEEKDAY_LABELS.map((_, i) => ({
    weekDayNum: i + 1,
    segments: props.modelValue.find(day => day.weekDayNum === i + 1)?.segments ?? []
  }))
);
const selected = ref<number>();
const current = computed(() => days.value[(selected.value ?? props.modelValue[0]?.weekDayNum ?? 1) - 1] ?? days.value[0]!);
const summaryText = computed(
  () => `${days.value.filter(d => d.segments.length).length} 天 · ${days.value.reduce((n, d) => n + d.segments.length, 0)} 个时段`
);
const editor = ref<HTMLElement>();
const copying = ref(false);
const targets = ref<number[]>([]);
const error = ref("");
const fullDay = { start: "00:00:00", stop: "23:59:59" };
const today = new Date().getDay() || 7;
const now = new Date();
const nowPercent = percentOfMinutes(now.getHours() * 60 + now.getMinutes());
function selectDay(day: number) {
  selected.value = day;
  copying.value = false;
  error.value = "";
}
// 空日整条省略，复制与快捷设置不能让不同日期共用可变的时段对象。
function commit(next: ConfigScheduleDay[]) {
  if (props.disabled) return;
  error.value = "";
  copying.value = false;
  emit(
    "update:modelValue",
    next.filter(d => d.segments.length)
  );
}
function commitDay(day: number, segments: WeekPlanSegment[]) {
  commit(days.value.map(d => (d.weekDayNum === day ? { weekDayNum: day, segments } : d)));
}
function edit(index: number, edge: "start" | "stop", raw: string) {
  commitDay(
    current.value.weekDayNum,
    current.value.segments.map((s, i) => (i === index ? { ...s, [edge]: raw } : s))
  );
}
function add() {
  const { weekDayNum, segments } = current.value;
  if (!segments.length) {
    commitDay(weekDayNum, [{ ...fullDay }]);
    return;
  }
  // 已有计划时只在空档增加一段，不叠加全天录像。
  const starts = [0, ...segments.map(s => (parseMinutes(s.stop) ?? DAY_MINUTES) + 1 / 60)].sort((a, b) => a - b);
  for (const start of starts) {
    const segment = drawSegment(segments, start, start + 60);
    if (segment) {
      commitDay(weekDayNum, [...segments, segment]);
      return;
    }
  }
  error.value = "没有足够的空闲时间，请先调整现有时段。";
}
function preset(key: string | number | Record<string, unknown> | undefined) {
  if (key !== "all" && key !== "work" && key !== "clear") return;
  commit(
    days.value.map(({ weekDayNum }) => ({
      weekDayNum,
      segments:
        key === "all" ? [{ ...fullDay }] : key === "work" && weekDayNum <= 5 ? [{ start: "08:00:00", stop: "18:00:00" }] : []
    }))
  );
}
function chooseTargets(from: number, to: number) {
  targets.value = days.value.map(d => d.weekDayNum).filter(n => n !== current.value.weekDayNum && n >= from && n <= to);
}
function copyDays() {
  if (!targets.value.length) return;
  commit(
    days.value.map(d =>
      targets.value.includes(d.weekDayNum)
        ? { weekDayNum: d.weekDayNum, segments: current.value.segments.map(s => ({ ...s })) }
        : d
    )
  );
}
function segmentStyle(s: WeekPlanSegment) {
  const left = percentOfMinutes(parseMinutes(s.start) ?? 0);
  const right = percentOfMinutes(parseMinutes(s.stop) ?? 0);
  return { left: `${left}%`, width: `${Math.max(0.3, right - left)}%` };
}
function duration(segments: WeekPlanSegment[]) {
  if (!segments.length) return "未排";
  const minutes = segments.reduce((n, s) => n + Math.max(0, (parseMinutes(s.stop) ?? 0) - (parseMinutes(s.start) ?? 0)), 0);
  return `${Number((minutes / 60).toFixed(2))} h`;
}
function segmentLabel(s: WeekPlanSegment) {
  return `${s.start.slice(0, 5)} – ${s.stop === "23:59:59" ? "24:00" : s.stop.slice(0, 5)}`;
}
// 浏览器在拖动松手后也会派发 click，不能让它抢焦点或抹掉拖选错误。
let dragged = false;
async function clickTrack(day: number, index?: number) {
  if (dragged) {
    dragged = false;
    return;
  }
  selectDay(day);
  if (index === undefined || props.disabled) return;
  await nextTick();
  const input = editor.value?.querySelector<HTMLInputElement>(`[data-testid="dcw-start-${day}-${index}"] input`);
  input?.focus();
  input?.select();
}

// 始终基于按下时的快照计算，预览不写入父级草稿。
const drag = ref<{
  id: number;
  day: number;
  index: number;
  mode: DragMode | "draw";
  origin: WeekPlanSegment[];
  x: number;
  width: number;
  anchor: number;
  preview?: WeekPlanSegment[];
}>();
function displayedSegments(day: ConfigScheduleDay) {
  return drag.value?.day === day.weekDayNum && drag.value.preview ? drag.value.preview : day.segments;
}
const tip = computed(() => {
  const d = drag.value;
  const segment = d?.preview?.[d.index];
  if (!segment) return;
  const midpoint = ((parseMinutes(segment.start) ?? 0) + (parseMinutes(segment.stop) ?? 0)) / 2;
  return { left: `clamp(54px, ${percentOfMinutes(midpoint)}%, 100% - 54px)`, text: segmentLabel(segment) };
});
function startDrag(event: PointerEvent, day: ConfigScheduleDay, index: number, mode: DragMode | "draw") {
  if (props.disabled || drag.value || event.button !== 0 || (event.isPrimary === false && event.pointerType === "touch")) return;
  const element = event.currentTarget as HTMLElement;
  const rect = element.closest(".dcw-track")?.getBoundingClientRect();
  if (!rect?.width) return;
  dragged = false;
  selectDay(day.weekDayNum);
  if (mode === "draw" && day.segments.length >= MAX_DAY_SEGMENTS) {
    dragged = true;
    error.value = `每天最多设置 ${MAX_DAY_SEGMENTS} 个时段`;
    return;
  }
  drag.value = {
    id: event.pointerId,
    day: day.weekDayNum,
    index,
    mode,
    origin: day.segments,
    x: event.clientX,
    width: rect.width,
    anchor: ((event.clientX - rect.left) / rect.width) * DAY_MINUTES
  };
  element.setPointerCapture?.(event.pointerId);
  window.addEventListener("pointermove", move);
  window.addEventListener("pointerup", finish);
  window.addEventListener("pointercancel", cancel);
  window.addEventListener("blur", cancel);
  window.addEventListener("keydown", escapeDrag, true);
  event.preventDefault();
}
function move(event: PointerEvent) {
  const d = drag.value;
  if (!d || event.pointerId !== d.id) return;
  const dx = event.clientX - d.x;
  if (!d.preview && Math.abs(dx) < Math.min(3, d.width / 120)) return;
  dragged = true;
  const delta = (dx / d.width) * DAY_MINUTES;
  if (d.mode === "draw") {
    const segment = drawSegment(d.origin, d.anchor, d.anchor + delta);
    if (segment) d.preview = [...d.origin, segment];
    else error.value = "请从至少 15 分钟的空白时段开始拖选，并检查已有时段。";
  } else d.preview = applyDrag(d.origin, d.index, d.mode, delta);
}
function finish(event: PointerEvent) {
  const d = drag.value;
  if (!d || d.id !== event.pointerId) return;
  move(event);
  cancel();
  if (!d.preview || props.disabled) return;
  if (d.mode === "draw") d.preview.sort((a, b) => parseMinutes(a.start)! - parseMinutes(b.start)!);
  commitDay(d.day, d.preview);
}
function escapeDrag(event: KeyboardEvent) {
  if (event.key === "Escape") {
    event.preventDefault();
    event.stopPropagation();
    cancel();
  }
}
function cancel(event?: Event) {
  if (event && "pointerId" in event && event.pointerId !== drag.value?.id) return;
  drag.value = undefined;
  window.removeEventListener("pointermove", move);
  window.removeEventListener("pointerup", finish);
  window.removeEventListener("pointercancel", cancel);
  window.removeEventListener("blur", cancel);
  window.removeEventListener("keydown", escapeDrag, true);
}
watch([() => props.disabled, () => props.modelValue], () => {
  cancel();
  copying.value = false;
});
onBeforeUnmount(cancel);
</script>

<template>
  <div class="dcw">
    <div class="dcw-heading">
      <strong>每周录像时段</strong><span data-testid="dcw-summary">{{ summaryText }}</span>
      <a-dropdown trigger="click" :disabled="disabled" @select="preset">
        <a-button html-type="button" type="outline" size="small" :disabled="disabled" data-testid="dcw-presets"
          >快速设置 <ChevronDown :size="13"
        /></a-button>
        <template #content>
          <a-doption value="all">每天全天</a-doption>
          <a-doption value="work">周一至周五 08:00–18:00，周末不录</a-doption>
          <a-doption value="clear">清空本周时段</a-doption>
        </template>
      </a-dropdown>
    </div>
    <div class="dcw-row dcw-scale" aria-hidden="true">
      <span /><span class="dcw-ticks"
        ><span v-for="h in 9" :key="h" :style="{ left: `${(h - 1) * 12.5}%` }">{{
          String((h - 1) * 3).padStart(2, "0")
        }}</span></span
      ><span>时长</span>
    </div>
    <div
      v-for="day in days"
      :key="day.weekDayNum"
      class="dcw-row dcw-day"
      :class="{ 'is-selected': day === current }"
      :data-testid="`dcw-day-${day.weekDayNum}`"
    >
      <a-link :aria-current="day === current ? 'date' : undefined" @click="selectDay(day.weekDayNum)"
        >周{{ WEEKDAY_LABELS[day.weekDayNum - 1] }}</a-link
      >
      <div
        class="dcw-track"
        :class="{ 'is-readonly': disabled }"
        :data-testid="`dcw-track-${day.weekDayNum}`"
        @pointerdown="startDrag($event, day, day.segments.length, 'draw')"
        @click="clickTrack(day.weekDayNum)"
      >
        <span v-if="!displayedSegments(day).length" class="dcw-empty">{{ disabled ? "未排时段" : "按住拖动，选择时段" }}</span>
        <span
          v-for="(s, i) in displayedSegments(day)"
          :key="i"
          class="dcw-block"
          :style="segmentStyle(s)"
          :data-testid="`dcw-block-${day.weekDayNum}-${i}`"
          :title="`${s.start} – ${s.stop}`"
          @pointerdown.stop="startDrag($event, day, i, 'move')"
          @click.stop="clickTrack(day.weekDayNum, i)"
        >
          <span
            class="dcw-handle start"
            :data-testid="`dcw-handle-start-${day.weekDayNum}-${i}`"
            @pointerdown.stop="startDrag($event, day, i, 'start')"
          />
          <span class="dcw-label">{{ segmentLabel(s) }}</span>
          <span
            class="dcw-handle stop"
            :data-testid="`dcw-handle-stop-${day.weekDayNum}-${i}`"
            @pointerdown.stop="startDrag($event, day, i, 'stop')"
          />
        </span>
        <span v-if="day.weekDayNum === today" class="dcw-now" :style="{ left: `${nowPercent}%` }" title="当前时刻" />
        <output v-if="drag?.day === day.weekDayNum && tip" class="dcw-preview" :style="{ left: tip.left }">{{ tip.text }}</output>
      </div>
      <span>{{ duration(displayedSegments(day)) }}</span>
    </div>
    <div ref="editor" class="dcw-editor">
      <div class="dcw-heading">
        <strong>周{{ WEEKDAY_LABELS[current.weekDayNum - 1] }}时段</strong>
        <a-link
          :disabled="disabled || current.segments.length >= MAX_DAY_SEGMENTS"
          :data-testid="`dcw-add-${current.weekDayNum}`"
          @click="add"
          ><Plus :size="13" />添加时段</a-link
        >
        <a-link
          :disabled="disabled"
          data-testid="dcw-copy"
          @click="
            targets = [];
            copying = !copying;
          "
          ><Copy :size="13" />复制到…</a-link
        >
      </div>
      <div v-if="copying" class="dcw-copy">
        <div class="dcw-line">
          替换所选日期的时段<a-link data-testid="dcw-copy-workdays" @click="chooseTargets(1, 5)">工作日</a-link
          ><a-link @click="chooseTargets(6, 7)">周末</a-link><a-link @click="chooseTargets(1, 7)">其余六天</a-link>
        </div>
        <a-checkbox-group v-model="targets"
          ><a-checkbox v-for="d in days.filter(d => d !== current)" :key="d.weekDayNum" :value="d.weekDayNum"
            >周{{ WEEKDAY_LABELS[d.weekDayNum - 1] }}</a-checkbox
          ></a-checkbox-group
        >
        <div class="dcw-line">
          <a-button html-type="button" type="secondary" size="small" @click="copying = false">取消</a-button
          ><a-button
            html-type="button"
            type="primary"
            size="small"
            :disabled="!targets.length || disabled"
            data-testid="dcw-copy-confirm"
            @click="copyDays"
            >确认复制到 {{ targets.length }} 天</a-button
          >
        </div>
      </div>
      <span v-if="drag?.mode === 'draw' && tip" class="dcw-note">{{ tip.text }} · 松开添加时段</span>
      <span v-else-if="!current.segments.length" class="dcw-note">当天不录像</span>
      <div v-for="(s, i) in current.segments" :key="`${current.weekDayNum}-${i}`" class="dcw-line dcw-segment">
        <span>时段 {{ i + 1 }}</span>
        <template v-for="edge in ['start', 'stop'] as const" :key="edge">
          <span v-if="edge === 'stop'">至</span>
          <a-input
            class="dcw-time"
            size="small"
            :disabled="disabled"
            :model-value="s[edge]"
            allow-clear
            placeholder="HH:MM:SS"
            :aria-label="`时段 ${i + 1} ${edge === 'start' ? '开始' : '结束'}`"
            :data-testid="`dcw-${edge}-${current.weekDayNum}-${i}`"
            @update:model-value="edit(i, edge, $event)"
          />
        </template>
        <a-button
          html-type="button"
          type="text"
          size="small"
          :disabled="disabled"
          :aria-label="`删除时段 ${i + 1}`"
          @click="
            commitDay(
              current.weekDayNum,
              current.segments.filter((_, j) => i !== j)
            )
          "
          ><template #icon><Trash2 :size="14" /></template
        ></a-button>
      </div>
    </div>
    <div v-if="error" role="alert" class="dcw-error">{{ error }}</div>
    <div v-else-if="!disabled" class="dcw-note">
      <Info :size="13" /> 在空白处拖选时段，拖动色块平移，拖两端调整起止时间（按 15 分钟吸附）。
    </div>
  </div>
</template>

<style scoped lang="scss">
.dcw {
  width: 100%;
  min-width: 0;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
  line-height: 1.5;
  color: var(--uvp-text-secondary);
  container-type: inline-size;
}
.dcw-heading,
.dcw-line,
.dcw-note {
  display: flex;
  flex-wrap: wrap;
  gap: 9px;
  align-items: center;
}
.dcw-heading {
  margin-bottom: 6px;
  strong {
    font-size: 14px;
    color: var(--uvp-text-primary);
  }
  > :nth-child(3) {
    margin-left: auto;
  }
}
.dcw-heading :deep(.arco-link),
.dcw-line :deep(.arco-link) {
  font-size: 12px;
}
.dcw-row {
  display: grid;
  grid-template-columns: 40px minmax(0, 1fr) 48px;
  gap: 10px;
  align-items: center;
  padding: 0 6px;
  user-select: none;
  > :last-child {
    text-align: right;
  }
}
.dcw-scale {
  font-size: 11px;
  color: var(--uvp-text-tertiary);
}
.dcw-ticks {
  position: relative;
  > span {
    position: absolute;
    transform: translate(-50%, -50%);
  }
}
.dcw-day {
  min-height: 34px;
  border-radius: 6px;
  :deep(.arco-link) {
    padding-inline: 0;
    font-size: 13px;
    color: inherit;
    white-space: nowrap;
  }
}
.dcw-day.is-selected {
  color: var(--uvp-brand);
  background: var(--uvp-brand-soft);
}
.dcw-track,
.dcw-block,
.dcw-handle {
  touch-action: none;
}
.dcw-track {
  position: relative;
  height: 23px;
  cursor: crosshair;
  background-color: var(--uvp-shell-muted);
  background-image: linear-gradient(to right, transparent calc(100% - 1px), var(--uvp-panel-border) 0);
  background-size: 12.5% 100%;
  border-radius: 4px;
}
.dcw-empty,
.dcw-block {
  position: absolute;
  inset-block: 0;
  display: grid;
  place-items: center;
  overflow: hidden;
  font-size: 11px;
  white-space: nowrap;
  border-radius: 4px;
}
.dcw-empty {
  inset-inline: 0;
  color: var(--uvp-text-tertiary);
  pointer-events: none;
}
.is-selected .dcw-empty {
  color: var(--uvp-brand);
  border: 1px dashed color-mix(in srgb, var(--uvp-brand) 45%, transparent);
}
.dcw-block {
  color: var(--uvp-text-primary);
  cursor: grab;
  background: color-mix(in srgb, var(--uvp-brand) 24%, var(--uvp-panel-bg));
  container-type: inline-size;
}
.is-selected .dcw-block,
.dcw-block:hover {
  color: var(--uvp-solid-text);
  background: var(--uvp-solid-bg);
}
.dcw-label {
  pointer-events: none;
}
.dcw-handle {
  position: absolute;
  inset-block: 0;
  width: min(9px, 33%);
  cursor: ew-resize;
  &.start {
    left: 0;
  }
  &.stop {
    right: 0;
  }
}
.is-selected .dcw-handle::after,
.dcw-block:hover .dcw-handle::after {
  position: absolute;
  inset: 5px auto 5px 40%;
  width: 2px;
  content: "";
  background: currentColor;
  border-radius: 2px;
  opacity: 0.7;
}
.dcw-now {
  position: absolute;
  inset-block: -2px;
  width: 1px;
  pointer-events: none;
  background: var(--uvp-danger);
}
.dcw-preview {
  position: absolute;
  bottom: calc(100% + 5px);
  z-index: 3;
  padding: 3px 10px;
  color: var(--uvp-solid-text);
  white-space: nowrap;
  pointer-events: none;
  background: var(--uvp-solid-bg);
  border-radius: 5px;
  transform: translateX(-50%);
}
.is-readonly,
.is-readonly * {
  cursor: not-allowed;
}
.dcw-editor {
  padding: 9px 12px;
  margin: 9px 0 7px;
  background: var(--uvp-shell-muted);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 8px;
  .dcw-heading > :nth-child(2) {
    margin-left: auto;
  }
  .dcw-heading > :nth-child(3) {
    margin-left: 0;
  }
}
.dcw-time {
  width: 112px;
  max-width: 35%;
}
.dcw-segment + .dcw-segment {
  margin-top: 5px;
}
.dcw-note {
  gap: 5px;
  color: var(--uvp-text-tertiary);
  white-space: normal;
}
.dcw-copy {
  display: grid;
  gap: 9px;
  padding-block: 6px 12px;
}
.dcw-error {
  color: var(--uvp-danger);
}

@container (max-width: 99px) {
  .dcw-label {
    display: none;
  }
}

@container (max-width: 419px) {
  .dcw-ticks span:nth-child(even),
  .dcw-segment > span:first-child {
    display: none;
  }
  .dcw-row {
    grid-template-columns: 32px minmax(0, 1fr) 42px;
    gap: 4px;
    padding: 0;
  }
  .dcw-editor {
    padding: 6px;
  }
  .dcw-line {
    gap: 4px;
  }
}
</style>
