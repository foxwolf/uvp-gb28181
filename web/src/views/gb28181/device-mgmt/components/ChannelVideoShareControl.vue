<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { Message, Modal } from "@arco-design/web-vue";
import { Share2 } from "@lucide/vue";
import {
  acquireChannelVideoShareLink,
  getChannelVideoShare,
  setChannelVideoShare,
  type ChannelVideoShareState
} from "@/api/gb28181";

const props = defineProps<{
  channelId: number;
  channelName: string;
  initialState?: ChannelVideoShareState;
  mode: "switch" | "action";
  /**
   * `action` 模式的呈现形态（老板 2026-12-11：「分享按钮样式和其他按钮 UI 不统一」）：
   * - `link`：表格行内的文字链接（uvp-table-action--share），默认值；
   * - `icon`：卡片视图里的图标方块，真按钮由调用方经 `#action` 插槽传入 ——
   *   `.icon-btn` 的几何与配色是本页真源（web/src/views/gb28181/device-mgmt/index.vue），
   *   在子组件里复制一份就成了双源，所以这里只提供行为和 tooltip。
   */
  appearance?: "link" | "icon";
}>();
const emit = defineEmits<{ change: [state: ChannelVideoShareState] }>();
const state = ref<ChannelVideoShareState>({ enabled: false, pending: false, revision: 0 });
const busy = ref(true);
const blockedPageURL = ref("");
const expiresText = computed(() => {
  if (state.value.expired) return "链接已到期，已有观看可继续；点击分享图标获取新链接";
  if (!state.value.expiresAt) return state.value.pending ? "取得分享页时开始计时" : "开启通道视频分享";
  return `链接有效期至 ${new Date(state.value.expiresAt).toLocaleString()}`;
});
let expiryTimer: ReturnType<typeof setTimeout> | undefined;
let receivedInitialState = false;
watch(state, current => {
  clearTimeout(expiryTimer);
  if (props.mode !== "switch" || !current.enabled || current.expired || !current.expiresAt) return;
  const now = current.serverTime ? Date.parse(current.serverTime) : Date.now();
  const delay = Math.max(0, Date.parse(current.expiresAt) - now);
  expiryTimer = setTimeout(() => void load(), Math.min(delay + 50, 2_147_483_647));
});
watch(
  () => props.initialState,
  value => {
    if (value) {
      applyState(value);
      if (!receivedInitialState) busy.value = false;
      receivedInitialState = true;
    }
  },
  { immediate: true }
);

function applyState(value: ChannelVideoShareState) {
  if (value.revision !== state.value.revision || !value.enabled || value.expired) blockedPageURL.value = "";
  state.value = value;
  emit("change", value);
}

async function load() {
  try {
    const response = await getChannelVideoShare(props.channelId);
    if (response.code !== 0 || !response.data) throw new Error(response.message || "读取分享状态失败");
    applyState(response.data);
  } catch (error: any) {
    Message.error(error?.message || "读取分享状态失败");
  } finally {
    busy.value = false;
  }
}

async function changeEnabled(enabled: boolean) {
  if (busy.value) return;
  const confirmed = await new Promise<boolean>(resolve => {
    Modal.confirm({
      title: enabled ? "开启视频分享" : "关闭视频分享",
      content: enabled
        ? "开启后立即开始计时，有效期采用统一全局配置，通道不可单独调整。"
        : "关闭后，已发出的链接、二维码和嵌入页面将失效，正在观看的会话也会停止。",
      okText: enabled ? "开启分享" : "关闭分享",
      cancelText: "取消",
      onOk: () => resolve(true),
      onCancel: () => resolve(false)
    });
  });
  if (!confirmed) return;
  busy.value = true;
  try {
    const response = await setChannelVideoShare(props.channelId, enabled, state.value.revision);
    if (response.code !== 0 || !response.data) throw new Error(response.message || "分享状态保存失败");
    applyState(response.data);
    Message.success(enabled ? "已开启分享" : "已关闭分享");
  } catch (error: any) {
    Message.error(error?.message || "分享状态保存失败");
    await load();
  } finally {
    busy.value = false;
  }
}

async function requestShareLink() {
  const response = await acquireChannelVideoShareLink(props.channelId, state.value.revision);
  if (response.code === 409 || response.code === 410) throw { response: { status: response.code } };
  const link = response.data;
  if (response.code !== 0 || !link?.publicId || !link.signature) throw new Error(response.message || "取得分享链接失败");
  return { ...link, publicId: link.publicId, signature: link.signature };
}

async function acquireCurrentLink() {
  try {
    return await requestShareLink();
  } catch (error: any) {
    if (error?.response?.status !== 409) throw error;
    const response = await getChannelVideoShare(props.channelId);
    if (response.code !== 0 || !response.data) throw new Error(response.message || "读取分享状态失败");
    applyState(response.data);
    if (!state.value.enabled) throw { response: { status: 410 } };
    return requestShareLink();
  }
}

async function openShare() {
  if (busy.value || !state.value.enabled) return;
  const page = window.open("", "_blank");
  if (page) page.opener = null;
  busy.value = true;
  try {
    const link = await acquireCurrentLink();
    const fragment = new URLSearchParams({ id: link.publicId, sig: link.signature });
    const sharePagePath = `${import.meta.env.BASE_URL.replace(/\/$/, "")}/share.html`;
    const url = new URL(`${sharePagePath}#${fragment.toString()}`, window.location.origin).toString();
    applyState(link);
    if (page) page.location.replace(url);
    else {
      blockedPageURL.value = url;
      Message.warning("浏览器拦截了新窗口，请点击旁边的“打开分享页”。");
    }
  } catch (error: any) {
    page?.close();
    blockedPageURL.value = "";
    if (error?.response?.status === 410) {
      Message.warning("分享已关闭或访问权限已变更，无法取得分享链接。");
      if (state.value.enabled) await load();
    } else if (error?.response?.status === 409) {
      Message.error("分享状态正在更新，请稍后再试");
    } else Message.error(error?.message || "取得分享链接失败");
  } finally {
    busy.value = false;
  }
}

function refreshWhenVisible() {
  if (props.mode === "switch" && document.visibilityState === "visible" && !busy.value) void load();
}
onMounted(() => {
  if (!props.initialState) void load();
  document.addEventListener("visibilitychange", refreshWhenVisible);
});
onUnmounted(() => {
  clearTimeout(expiryTimer);
  document.removeEventListener("visibilitychange", refreshWhenVisible);
});
</script>

<template>
  <div class="channel-video-share-control" :data-share-mode="mode" @click.stop @dblclick.stop>
    <a-tooltip v-if="mode === 'switch'" :content="expiresText" position="top">
      <a-switch
        :model-value="state.enabled"
        :loading="busy"
        size="small"
        aria-label="开启通道视频分享"
        @change="(value: boolean) => changeEnabled(value)"
      />
    </a-tooltip>
    <!-- 老板 2026-12-11：「分享页按钮 ui 样式和其他按钮不一样」——
         原来是自造的 26px 描边小方块，落在「播放/详情/更多」这排文字链接里像个异物。
         改成行内动作的同一形态：uvp-table-action + 图标 + 文字，颜色与其它动作并列分工。
         ⛔ aria-label 是既有用例的唯一抓手（十几条测试按它找按钮），改名等于全红。 -->
    <template v-else-if="state.enabled">
      <!-- 卡片视图：按钮由父组件的 #action 插槽给出（插槽内容在父作用域编译，
           能吃到本页 .icon-btn 一族的 scoped 样式）。⛔ 别在这里自造按钮。 -->
      <a-tooltip v-if="appearance === 'icon'" :content="state.expired ? expiresText : '分享'" position="top">
        <slot name="action" :open="openShare" :busy="busy" />
      </a-tooltip>
      <a-tooltip v-else :content="state.expired ? expiresText : '分享页'" position="top">
        <a-link class="uvp-table-action uvp-table-action--share" aria-label="打开通道分享页" :disabled="busy" @click="openShare">
          <template #icon><Share2 :size="13" /></template>
          <span>分享</span>
        </a-link>
      </a-tooltip>
      <a v-if="blockedPageURL" :href="blockedPageURL" target="_blank" rel="noopener noreferrer" aria-label="手动打开分享页"
        >打开分享页</a
      >
    </template>
  </div>
</template>

<style scoped>
.channel-video-share-control {
  display: inline-flex;
  gap: 6px;
  align-items: center;
}

/* 只给「弹窗被拦」时那条兜底链接着色，别波及行内动作（那是 uvp-table-action 的地盘）。 */
.channel-video-share-control a[aria-label="手动打开分享页"] {
  font-size: 12px;
  color: var(--uvp-brand);
}
</style>
