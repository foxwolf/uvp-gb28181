<script setup lang="ts">
import { computed, inject, nextTick, ref, watch } from "vue";
import { ArrowDown, ArrowUp, CornerDownLeft, GripVertical, Loader2, Plus, ShieldCheck, X } from "lucide-vue-next";
import SNumberField from "@/components/s-number-field/index.vue";
import ProbeTimelineDialog from "../ProbeTimelineDialog.vue";
import { PLAY_CONSOLE_CONTEXT } from "./playConsoleContext";

const context = inject(PLAY_CONSOLE_CONTEXT) as Record<string, any> | undefined;
if (!context) throw new Error("PlayConsoleDialogs must be rendered inside PlayConsoleLinked");

type NumberFieldInstance = InstanceType<typeof SNumberField>;
const cruiseSpeedField = ref<NumberFieldInstance | null>(null);
const cruiseDwellField = ref<NumberFieldInstance | null>(null);
const cruiseTrackIdField = ref<NumberFieldInstance | null>(null);

const {
  presets,
  canDiagnosePlayback,
  probeTimelineDialogVisible,
  probeResult,
  homeSettingsDialogVisible,
  closeHomeSettingsDialog,
  homeSettingsSubmitting,
  homeDraft,
  homeSettingsTouched,
  homePositionCanSave,
  submitHomeSettings,
  homeSettingsActionLabel,
  canSavePtzPreset,
  savePresetDialogVisible,
  presetDraft,
  presetNameError,
  handleSavePresetBeforeOk,
  closeSavePresetDialog,
  presetNameTouched,
  canControlPtzCruise,
  saveCruiseDialogVisible,
  cruiseDraft,
  cruiseDraftTouched,
  canCloseSaveCruiseDialog,
  handleSaveCruiseBeforeOk,
  closeSaveCruiseDialog,
  cruiseDraftError,
  cruiseDraftSubmitError,
  cruiseStopsListEl,
  moveCruiseStop,
  removeCruiseStop,
  addCruiseStop
} = context;

const settingsOpen = ref(false);
const settingsEl = ref<HTMLElement | null>(null);
watch(settingsOpen, async open => {
  if (!open) return;
  await nextTick();
  settingsEl.value?.scrollIntoView({ block: "nearest" });
});
const dragIndex = ref(-1);
const dropIndex = ref(-1);
const presetNames = computed(
  () => new Map<number, string>(presets.value.map((p: { id: number; name: string }) => [p.id, p.name]))
);
const cruiseNumberError = computed(() => {
  const draft = cruiseDraft.value;
  if (!draft) return "";
  if (draft.sendDwell && cruiseDwellField.value?.error) return `每点停留${cruiseDwellField.value.error}`;
  if (draft.sendSpeed && cruiseSpeedField.value?.error) return `巡航速度${cruiseSpeedField.value.error}`;
  return cruiseTrackIdField.value?.error ? `轨迹编号${cruiseTrackIdField.value.error}` : "";
});
const numberErrorVisible = ref(false);

function clearDrag() {
  dragIndex.value = dropIndex.value = -1;
}
function dropStop(index: number) {
  if (dragIndex.value >= 0) moveCruiseStop(dragIndex.value, index - dragIndex.value);
  clearDrag();
}
watch(saveCruiseDialogVisible, () => {
  settingsOpen.value = false;
  numberErrorVisible.value = false;
  clearDrag();
});
function toggleCruiseSettings() {
  if (settingsOpen.value && cruiseNumberError.value) {
    numberErrorVisible.value = true;
    return;
  }
  settingsOpen.value = !settingsOpen.value;
}
function submitCruise() {
  if (cruiseNumberError.value) {
    numberErrorVisible.value = true;
    settingsOpen.value = true;
    return;
  }
  handleSaveCruiseBeforeOk((ok: boolean) => {
    if (!ok && cruiseDraftError.value) settingsOpen.value = true;
  });
}
</script>

<template>
  <!-- 帧到达时间线详情:侧栏概览条点击后打开。
                 逐帧散点需要的横向空间比概览条大得多,所以单独给弹窗。 -->
  <ProbeTimelineDialog v-if="canDiagnosePlayback" v-model:visible="probeTimelineDialogVisible" :snapshot="probeResult" />

  <a-modal
    v-if="homeSettingsDialogVisible"
    v-model:visible="homeSettingsDialogVisible"
    title="设置看守位"
    modal-class="uvp-system-dialog home-settings-modal"
    :width="430"
    :footer="false"
    :mask-closable="!homeSettingsSubmitting"
    :closable="!homeSettingsSubmitting"
    :esc-to-close="!homeSettingsSubmitting"
    unmount-on-close
    @cancel="closeHomeSettingsDialog"
    @close="closeHomeSettingsDialog"
  >
    <div class="home-settings-form" data-testid="home-settings-dialog">
      <div class="home-settings-field">
        <label for="home-position-preset">归位预置位 <span>*</span></label>
        <a-select
          id="home-position-preset"
          v-model="homeDraft.presetId"
          class="home-preset-select"
          size="small"
          data-testid="home-preset"
          aria-label="归位预置位"
          :disabled="homeSettingsSubmitting"
          @change="homeSettingsTouched = true"
        >
          <a-option :value="null">请选择预置位</a-option>
          <a-option v-for="p in presets" :key="p.id" :value="p.id">#{{ p.id }} · {{ p.name }}</a-option>
        </a-select>
      </div>
      <div class="home-settings-field">
        <label for="home-position-reset-time">无云台操作后 <span>*</span></label>
        <div class="home-settings-time">
          <a-input
            id="home-position-reset-time"
            v-model.number="homeDraft.resetTime"
            data-testid="home-reset-time"
            allow-clear
            type="number"
            inputmode="numeric"
            min="10"
            max="3600"
            step="1"
            :disabled="homeSettingsSubmitting"
            aria-label="无云台操作后自动归位时间"
            @input="homeSettingsTouched = true"
          />
          <span>秒自动归位</span>
        </div>
      </div>
      <p class="home-settings-description">连续无云台操作达到指定时间后，设备将自动返回所选预置位。</p>
      <p v-if="homeSettingsTouched && !homePositionCanSave" class="home-settings-error" data-testid="home-validation">
        请选择一个已存在的预置位，等待时间必须是 10 至 3600 秒整数。
      </p>
      <div class="home-settings-actions">
        <a-button
          type="outline"
          size="small"
          html-type="button"
          class="btn-ghost sm is-neutral"
          :disabled="homeSettingsSubmitting"
          @click="closeHomeSettingsDialog"
        >
          取消
        </a-button>
        <a-button
          type="primary"
          size="small"
          html-type="button"
          class="btn-primary sm"
          data-testid="home-dialog-submit"
          :disabled="homeSettingsSubmitting || !homePositionCanSave"
          @click="submitHomeSettings"
        >
          <Loader2 v-if="homeSettingsSubmitting" :size="13" class="spin" />
          <ShieldCheck v-else :size="13" />
          {{ homeSettingsActionLabel }}
        </a-button>
      </div>
    </div>
  </a-modal>

  <a-modal
    v-if="canSavePtzPreset && savePresetDialogVisible"
    v-model:visible="savePresetDialogVisible"
    title="保存预置位"
    ok-text="保存"
    cancel-text="取消"
    modal-class="uvp-system-dialog preset-save-modal"
    :width="380"
    :mask-closable="false"
    :ok-loading="presetDraft?.submitting || false"
    :on-before-ok="handleSavePresetBeforeOk"
    unmount-on-close
    @cancel="closeSavePresetDialog"
    @close="closeSavePresetDialog"
  >
    <div v-if="presetDraft" class="preset-save-form" data-testid="preset-save-dialog">
      <div class="preset-save-row">
        <label class="preset-save-label">编号</label>
        <span class="preset-save-index">#{{ presetDraft.id }}</span>
      </div>
      <div class="preset-save-row">
        <label class="preset-save-label">名称</label>
        <div class="preset-save-field">
          <a-input
            v-model="presetDraft.name"
            allow-clear
            :max-length="16"
            :placeholder="`预置位 ${presetDraft.id}`"
            :disabled="presetDraft.submitting"
            :error="!!presetNameError"
            data-testid="preset-save-name-input"
            @blur="presetNameTouched = true"
            @press-enter="presetNameTouched = true"
          >
            <template #suffix>
              <span
                class="preset-save-count"
                :class="{ ok: presetDraft.name.trim().length > 0 && presetDraft.name.trim().length <= 16 }"
              >
                {{ presetDraft.name.length }}/16
              </span>
            </template>
          </a-input>
          <p v-if="presetNameError" class="preset-save-error">{{ presetNameError }}</p>
          <p v-else class="preset-save-hint">留空将使用默认名「预置位 {{ presetDraft.id }}」</p>
        </div>
      </div>
    </div>
  </a-modal>

  <a-modal
    v-if="canControlPtzCruise && saveCruiseDialogVisible && cruiseDraft"
    v-model:visible="saveCruiseDialogVisible"
    title="新建巡航轨迹"
    modal-class="uvp-system-dialog cruise-save-modal"
    :width="650"
    :modal-style="{ maxWidth: 'calc(100vw - 20px)' }"
    :mask-closable="false"
    :closable="!cruiseDraft.submitting"
    :esc-to-close="!cruiseDraft.submitting"
    :on-before-cancel="canCloseSaveCruiseDialog"
    unmount-on-close
    @cancel="closeSaveCruiseDialog"
    @close="closeSaveCruiseDialog"
  >
    <a-form :model="cruiseDraft" label-align="left" class="cruise-save-form" data-testid="cruise-save-dialog">
      <a-form-item label="轨迹名称" label-col-flex="78px">
        <a-input
          v-model="cruiseDraft.name"
          allow-clear
          :max-length="32"
          :placeholder="`巡航 ${cruiseDraft.trackId}`"
          :disabled="cruiseDraft.submitting"
          data-testid="cruise-save-name-input"
          aria-label="轨迹名称"
        >
          <template #suffix>
            <span class="preset-save-count" :class="{ ok: cruiseDraft.name.trim().length > 0 }"
              >{{ cruiseDraft.name.length }}/32</span
            >
          </template>
        </a-input>
      </a-form-item>
      <div class="cruise-editor">
        <section>
          <div class="cruise-heading">
            可选预置位<small>{{ cruiseDraft.stops.length >= 32 ? "已达上限" : "点击添加" }}</small>
          </div>
          <div class="cruise-presets">
            <a-button
              v-for="preset in presets"
              :key="preset.id"
              type="text"
              html-type="button"
              class="cruise-pick"
              :data-testid="`cruise-pick-${preset.id}`"
              :disabled="cruiseDraft.submitting || cruiseDraft.stops.length >= 32"
              :aria-label="`添加预置位 #${preset.id} ${preset.name}`"
              :title="`#${preset.id} · ${preset.name}`"
              @click="addCruiseStop(preset.id)"
            >
              <span class="cruise-pick-content"
                ><small>#{{ preset.id }}</small
                ><span>{{ preset.name }}</span
                ><Plus :size="15"
              /></span>
            </a-button>
          </div>
        </section>
        <section>
          <div class="cruise-heading">
            巡航顺序<small aria-live="polite">{{ cruiseDraft.stops.length }} / 32 个点</small>
          </div>
          <div ref="cruiseStopsListEl" class="cruise-stops-list" data-testid="cruise-stops-list">
            <div v-if="!cruiseDraft.stops.length" class="cruise-empty">按巡航顺序点击预置位</div>
            <div
              v-for="(stop, index) in cruiseDraft.stops"
              :key="stop.key"
              class="cruise-stop-row"
              :class="{ 'is-target': dropIndex === index && dragIndex !== index }"
              data-testid="cruise-stop-row"
              :draggable="!cruiseDraft.submitting"
              @dragstart="dragIndex = index"
              @dragover.prevent="dropIndex = dragIndex >= 0 ? index : -1"
              @drop.prevent="dropStop(index)"
              @dragend="clearDrag"
            >
              <GripVertical class="cruise-grip" :size="16" aria-hidden="true" />
              <span class="cruise-stop-idx">{{ index + 1 }}</span>
              <span class="cruise-stop-name" :title="`#${stop.presetId} · ${presetNames.get(stop.presetId) || '已失效'}`">
                {{ presetNames.get(stop.presetId) || `预置位 #${stop.presetId} 已失效` }}
              </span>
              <div class="cruise-actions">
                <a-button
                  type="text"
                  size="small"
                  html-type="button"
                  aria-label="上移巡航点"
                  title="上移"
                  :disabled="cruiseDraft.submitting || index === 0"
                  @click="moveCruiseStop(index, -1)"
                >
                  <template #icon><ArrowUp :size="14" /></template>
                </a-button>
                <a-button
                  type="text"
                  size="small"
                  html-type="button"
                  aria-label="下移巡航点"
                  title="下移"
                  :disabled="cruiseDraft.submitting || index === cruiseDraft.stops.length - 1"
                  @click="moveCruiseStop(index, 1)"
                >
                  <template #icon><ArrowDown :size="14" /></template>
                </a-button>
                <a-button
                  type="text"
                  size="small"
                  html-type="button"
                  aria-label="删除巡航点"
                  title="移出路线"
                  :disabled="cruiseDraft.submitting"
                  @click="removeCruiseStop(index)"
                >
                  <template #icon><X :size="14" /></template>
                </a-button>
              </div>
            </div>
          </div>
          <div v-if="cruiseDraft.stops.length > 1" class="cruise-loop">
            <CornerDownLeft :size="14" />回到{{ presetNames.get(cruiseDraft.stops[0].presetId) || "第一个巡航点" }}，循环巡航
          </div>
          <div v-else-if="cruiseDraft.stops.length" class="cruise-loop">只有一个点，巡航时不会切换位置</div>
        </section>
      </div>
      <div ref="settingsEl" class="cruise-settings">
        <div class="cruise-heading">
          巡航设置
          <span class="cruise-summary" data-testid="cruise-summary"
            >{{ cruiseDraft.sendDwell ? `每点停留 ${cruiseDraft.dwellSec ?? "—"} 秒` : "停留沿用设备" }} ·
            {{ cruiseDraft.sendSpeed ? `速度 ${cruiseDraft.speed ?? "—"}` : "速度沿用设备" }}</span
          >
          <a-button
            type="text"
            size="small"
            html-type="button"
            data-testid="cruise-settings-toggle"
            :aria-expanded="settingsOpen"
            :disabled="cruiseDraft.submitting"
            @click="toggleCruiseSettings"
            >{{ settingsOpen ? "收起" : "调整" }}</a-button
          >
        </div>
        <div v-show="settingsOpen" class="cruise-settings-body">
          <a-form-item label="每点停留" label-col-flex="86px">
            <div class="cruise-param-line">
              <s-number-field
                ref="cruiseDwellField"
                v-model="cruiseDraft.dwellSec"
                :min="1"
                :max="4095"
                required
                :disabled="cruiseDraft.submitting || !cruiseDraft.sendDwell"
                data-testid="cruise-save-dwell"
              />秒
              <a-checkbox
                :model-value="!cruiseDraft.sendDwell"
                :disabled="cruiseDraft.submitting"
                data-testid="cruise-send-dwell"
                @update:model-value="cruiseDraft.sendDwell = !$event"
                >沿用设备设置</a-checkbox
              >
            </div>
          </a-form-item>
          <a-form-item label="巡航速度" label-col-flex="86px">
            <div class="cruise-param-line">
              <s-number-field
                ref="cruiseSpeedField"
                v-model="cruiseDraft.speed"
                :min="1"
                :max="4095"
                required
                :disabled="cruiseDraft.submitting || !cruiseDraft.sendSpeed"
                data-testid="cruise-save-speed"
              />
              <a-checkbox
                :model-value="!cruiseDraft.sendSpeed"
                :disabled="cruiseDraft.submitting"
                data-testid="cruise-send-speed"
                @update:model-value="cruiseDraft.sendSpeed = !$event"
                >沿用设备设置</a-checkbox
              >
            </div>
          </a-form-item>
          <small>整条轨迹共用停留时间和速度，均可填 1–4095 的整数。实际转速因设备而异。</small>
          <a-form-item label="轨迹编号" label-col-flex="86px">
            <div class="cruise-param-line">
              <s-number-field
                ref="cruiseTrackIdField"
                v-model="cruiseDraft.trackId"
                :min="0"
                :max="255"
                required
                :disabled="cruiseDraft.submitting"
                data-testid="cruise-save-track-id"
                @update:model-value="cruiseDraft.replaceExisting = false"
                @blur="cruiseDraftTouched = true"
              />
              <small>自动分配，可改为 0–255</small>
            </div>
          </a-form-item>
          <a-checkbox v-model="cruiseDraft.replaceExisting" data-testid="cruise-save-replace" :disabled="cruiseDraft.submitting"
            >覆盖设备上的同编号轨迹（不可撤销）</a-checkbox
          >
        </div>
      </div>
      <p
        v-if="(numberErrorVisible && cruiseNumberError) || cruiseDraftError || cruiseDraftSubmitError"
        role="alert"
        class="preset-save-error"
        data-testid="cruise-save-error"
      >
        {{ (numberErrorVisible && cruiseNumberError) || cruiseDraftError || cruiseDraftSubmitError }}
      </p>
    </a-form>
    <template #footer>
      <div class="cruise-footer">
        <span v-if="cruiseDraft.replaceExisting" class="cruise-warning"
          >将先清空设备上的轨迹 #{{ cruiseDraft.trackId }}，不可撤销</span
        >
        <span v-else>写入设备后，需手动开始巡航</span>
        <a-button html-type="button" :disabled="cruiseDraft.submitting" @click="closeSaveCruiseDialog">取消</a-button>
        <a-button
          type="primary"
          html-type="button"
          :status="cruiseDraft.replaceExisting ? 'danger' : 'normal'"
          data-testid="cruise-submit"
          :loading="cruiseDraft.submitting"
          :disabled="!cruiseDraft.stops.length || cruiseDraft.submitting"
          @click="submitCruise"
        >
          {{ cruiseDraft.replaceExisting ? "覆盖并下发" : "创建并下发" }}
        </a-button>
      </div>
    </template>
  </a-modal>
</template>

<style scoped lang="scss">
/* 保存预置位对话框 */
.preset-save-form {
  display: grid;
  gap: 14px;
  padding: 4px 2px 0;
}
.preset-save-row {
  display: grid;
  grid-template-columns: 48px minmax(0, 1fr);
  gap: 12px;
  align-items: start;
}
.preset-save-label {
  padding-top: 6px;
  font-size: 12px;
  color: var(--uvp-text-secondary);
}
.preset-save-index {
  display: inline-flex;
  align-items: center;
  padding: 4px 10px;
  font-family: ui-monospace, Menlo, monospace;
  font-size: 12px;
  font-weight: 600;
  color: var(--uvp-brand);
  background: var(--uvp-brand-soft);
  border-radius: 5px;
}
.preset-save-field {
  display: grid;
  gap: 4px;
}
.preset-save-count {
  font-size: 11px;
  color: var(--uvp-text-secondary);
}
.preset-save-count.ok {
  font-weight: 600;
  color: var(--uvp-success);
}
.preset-save-hint {
  margin: 0;
  font-size: 11px;
  color: var(--uvp-text-secondary);
}
.preset-save-error {
  margin: 0;
  font-size: 11px;
  color: var(--uvp-danger);
}

/* 新建巡航轨迹对话框 */
.cruise-save-form {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 16px;
  max-height: calc(100dvh - 180px);
  overflow-y: auto;
  overscroll-behavior: contain;
  font-size: 13px;
  color: var(--uvp-text-primary);

  :deep(.arco-form-item) {
    margin-bottom: 0;
  }
  small,
  .cruise-summary,
  .cruise-loop {
    font-size: 12px;
    font-weight: 400;
    color: var(--uvp-text-secondary);
  }
}
.cruise-editor {
  display: grid;
  grid-template-columns: minmax(0, 0.85fr) minmax(0, 1.35fr);
  gap: 20px;
}
.cruise-heading,
.cruise-pick-content,
.cruise-actions,
.cruise-stop-row,
.cruise-loop,
.cruise-param-line,
.cruise-footer {
  display: flex;
  gap: 8px;
  align-items: center;
}
.cruise-heading {
  min-height: 24px;
  font-weight: 600;
  small {
    margin-left: auto;
  }
}
.cruise-presets,
.cruise-stops-list {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  align-content: start;
  max-height: clamp(168px, 30vh, 260px);
  margin-top: 8px;
  overflow-y: auto;
  overscroll-behavior: contain;
}
.cruise-presets,
.cruise-empty,
.cruise-settings-body {
  background: var(--uvp-list-toolbar-bg);
  border-radius: 8px;
}
.cruise-presets {
  gap: 3px;
  padding: 5px;
}
.cruise-pick {
  width: 100%;
  min-width: 0;
}
.cruise-pick-content {
  width: 100%;
  min-width: 0;
  min-height: 32px;
  font-weight: 400;
  text-align: left;
  small {
    min-width: 26px;
  }
  svg {
    flex-shrink: 0;
  }
}
.cruise-pick-content > span {
  color: var(--uvp-text-primary);
}
.cruise-pick-content > span,
.cruise-stop-name {
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.cruise-stops-list {
  gap: 7px;
}
.cruise-empty {
  display: grid;
  place-items: center;
  min-height: 130px;
  color: var(--uvp-text-secondary);
  border: 1px dashed var(--uvp-panel-border);
}
.cruise-stop-row {
  padding: 7px 6px 7px 10px;
  border: 1px solid var(--uvp-panel-border);
  border-radius: 8px;
  &[draggable="true"] {
    cursor: grab;
  }
  &.is-target {
    background: var(--uvp-brand-soft);
    border-color: var(--uvp-brand);
  }
}
.cruise-grip {
  color: var(--uvp-text-secondary);
}
.cruise-stop-idx {
  display: grid;
  flex: 0 0 23px;
  place-items: center;
  height: 23px;
  font-size: 12px;
  font-weight: 600;
  color: var(--uvp-brand);
  background: var(--uvp-brand-soft);
  border-radius: 50%;
}
.cruise-actions {
  gap: 0;
}
.cruise-loop {
  margin-top: 10px;
  overflow-wrap: anywhere;
}
.cruise-settings {
  padding-top: 10px;
  border-top: 1px solid var(--uvp-panel-border);
}
.cruise-summary {
  flex: 1;
}
.cruise-settings-body {
  display: grid;
  gap: 12px;
  padding: 14px;
  margin-top: 8px;
}
.cruise-param-line {
  flex-wrap: wrap;
  width: min(100%, 285px);
  .s-number-field {
    width: 100px;
  }
  :deep(.arco-checkbox) {
    margin-left: auto;
  }
}
.cruise-footer {
  gap: 10px;
  justify-content: flex-end;
  width: 100%;
  font-size: 12px;
  color: var(--uvp-text-secondary);
  > span {
    margin-right: auto;
  }
  .cruise-warning {
    color: var(--uvp-danger);
  }
}

@media (width <= 600px) {
  .cruise-save-form {
    max-height: calc(100dvh - 226px);
  }
  .cruise-editor {
    grid-template-columns: minmax(0, 1fr);
    gap: 14px;
  }
  .cruise-presets {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    max-height: 120px;
  }
  .cruise-grip {
    display: none;
  }
  .cruise-footer {
    flex-wrap: wrap;
    > span {
      flex-basis: 100%;
    }
  }
  .cruise-param-line :deep(.arco-checkbox) {
    margin-left: 0;
  }
}

/* 主区(视频):stage 仅保留语义,子项直接参与外层网格 */

.home-settings-form {
  display: grid;
  gap: 18px;
  padding-top: 4px;
}
.home-settings-field {
  display: grid;
  gap: 7px;
}
.home-settings-field > label {
  font-size: 12px;
  font-weight: 600;
  color: var(--uvp-text-secondary);
}
.home-settings-field > label > span {
  color: var(--uvp-danger);
}
.home-settings-field :deep(.arco-select-view-single),
.home-settings-field :deep(.arco-input-wrapper) {
  box-sizing: border-box;
  width: 100%;
  height: 36px;
  font-size: 12px;
  color: var(--uvp-text-primary);
  background: var(--uvp-list-toolbar-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 6px;
}
.home-settings-field :deep(.arco-select-view-single:focus-within),
.home-settings-field :deep(.arco-input-wrapper:focus-within) {
  border-color: var(--uvp-brand);
}
.home-settings-field :deep(.arco-select-view-single),
.home-settings-field :deep(.arco-input) {
  padding: 0 10px;
}
.home-settings-time {
  display: grid;
  grid-template-columns: 110px minmax(0, 1fr);
  gap: 10px;
  align-items: center;
}
.home-settings-time > span {
  font-size: 12px;
  color: var(--uvp-text-secondary);
}
.home-settings-description,
.home-settings-error {
  margin: -4px 0 0;
  font-size: 11px;
  line-height: 1.6;
}
.home-settings-description {
  color: var(--uvp-text-secondary);
}
.home-settings-error {
  color: var(--uvp-danger);
}
.home-settings-actions {
  display: flex;
  gap: 8px;
  justify-content: flex-end;
  padding-top: 2px;
}
.home-settings-actions button.arco-btn[type="button"] {
  display: inline-flex;
  gap: 5px;
  align-items: center;
  justify-content: center;
  min-width: 86px;
}
</style>
