<template>
  <section v-if="visible" class="business-group-manager" aria-label="共享与目录工作区">
    <header class="business-group-toolbar">
      <a-tooltip content="返回平台列表">
        <a-button
          size="small"
          data-action="close-manager"
          aria-label="返回平台列表"
          :disabled="saving"
          @click="beginExit('close')"
        >
          <template #icon><ArrowLeft :size="16" /></template>
        </a-button>
      </a-tooltip>
      <div class="identity">
        <div>
          <a-tooltip :content="platformName"
            ><h2>{{ platformName }}</h2></a-tooltip
          >
          <a-tooltip v-if="presentation" :content="presentation.detail">
            <a-tag :color="presentation.color" size="small">{{ presentation.label }}</a-tag>
          </a-tooltip>
        </div>
        <code>上级 ID　{{ platformState?.upstreamServerId || "—" }}</code>
      </div>
      <a-tabs
        v-if="snapshot"
        class="business-group-sharing-tabs"
        aria-label="共享方式"
        :active-key="sharingMode"
        @change="selectSharingMode"
      >
        <a-tab-pane key="channel" :disabled="saving"
          ><template #title
            ><span data-action="channel-tab"><Video :size="16" />按通道共享</span></template
          ></a-tab-pane
        >
        <a-tab-pane key="directory" :disabled="saving"
          ><template #title
            ><span data-action="directory-tab"><FolderTree :size="16" />按目录共享</span></template
          ></a-tab-pane
        >
      </a-tabs>
    </header>
    <a-alert v-if="!canWrite" type="info">当前账号只有查看权限，共享与目录为只读。</a-alert>
    <a-alert v-else-if="snapshot && modeChanged && !canManage" type="warning"
      >当前账号没有切换共享方式的管理权限，请切回原方式后保存。</a-alert
    >
    <a-alert v-if="loadError" type="error"
      >{{ loadError }}
      <a-button size="small" data-action="retry-load" @click="load" class="uvp-refresh-btn">重试</a-button></a-alert
    >
    <a-spin v-else-if="loading" loading />
    <template v-else-if="snapshot">
      <a-alert v-if="validationError" type="error" class="business-group-alert">{{ validationError }}</a-alert>
      <a-alert v-if="saveError" type="error" class="business-group-alert">
        {{ saveError }}
        <a-button
          v-if="resourceSyncPending"
          size="small"
          data-action="retry-resource-sync"
          :disabled="!canWrite || saving || revisionConflict"
          @click="save"
          >{{ dirty ? "保存修改并重试同步" : "重试资源同步" }}</a-button
        >
        <template v-if="revisionConflict"
          ><a-button size="small" data-action="reload-latest" @click="requestReloadLatest">重新读取最新目录</a-button></template
        >
      </a-alert>

      <div class="business-group-content">
        <div class="business-group-workspace" :class="{ directory }">
          <BusinessChannelPicker
            :key="platformId"
            :platform-name="platformName"
            :directory="directory"
            :target-code="targetCode"
            :target-path="targetCode ? nodePath(targetCode) : ''"
            :channels="channels"
            :bindings="bindings"
            :nodes="nodes"
            :disabled="!canWrite || saving"
            @apply="applyChannelPicker"
            @unshare="requestUnshare"
            @locate="locateChannel"
            @loaded="mergeChannelStatuses"
          />
          <section class="business-group-detail">
            <aside ref="treePanel" v-if="directory" class="business-group-tree-panel" aria-label="共享目录">
              <div class="pane-title">
                <FolderTree :size="18" /><strong>共享目录</strong>
                <template v-if="rootNode">
                  <a-tooltip content="搜索目录">
                    <a-button
                      type="text"
                      size="small"
                      class="pane-action"
                      aria-label="搜索目录"
                      :aria-expanded="treeSearch"
                      @click="
                        treeSearch = !treeSearch;
                        treeKeyword = '';
                      "
                    >
                      <template #icon><icon-search /></template>
                    </a-button>
                  </a-tooltip>
                  <a-button
                    type="text"
                    size="small"
                    data-action="add-first-level"
                    :disabled="!canWrite || saving"
                    @click="openCreateChildDialog(rootNode)"
                  >
                    <template #icon><icon-plus /></template>新建一级目录
                  </a-button>
                </template>
              </div>
              <a-empty v-if="!rootNode" class="empty">
                <template #image><FolderTree :size="40" /></template><strong>建立共享目录</strong>
                <p>先创建根目录和首个子目录，再勾选要共享的通道。</p>
                <a-button type="primary" data-action="create-root" :disabled="!canWrite || saving" @click="openCreateRootDialog"
                  >建立共享目录</a-button
                >
              </a-empty>
              <a-input v-if="treeSearch" v-model="treeKeyword" aria-label="搜索组织" placeholder="目录名称 / 国标编号" allow-clear
                ><template #prefix><icon-search /></template
              ></a-input>
              <a-tree
                v-if="nodes.length"
                class="business-group-tree uvp-tree-panel__body"
                aria-label="业务目录"
                :data="treeData"
                :selected-keys="selectedNode ? [selectedNode.code] : []"
                :expanded-keys="treeKeyword.trim() ? treeRows.map(row => row.node.code) : expandedNodeCodes"
                @update:expanded-keys="expandedNodeCodes = $event.map(String)"
                :show-line="true"
                :block-node="true"
                @select="selectTreeNode"
              >
                <template #title="node">
                  <a-dropdown
                    trigger="contextMenu"
                    position="bl"
                    :popup-visible="contextMenuCode === node.code"
                    @popup-visible-change="setNodeMenu(node.code, $event)"
                  >
                    <span
                      class="business-group-tree-title"
                      :data-code="node.code"
                      @keydown.enter.self="selectScope(node.code)"
                      tabindex="0"
                      @keydown.shift.f10.prevent="setNodeMenu(node.code, true)"
                      @click.stop="selectScope(node.code)"
                    >
                      <component
                        :is="NODE_ICONS[nodeIconName(node)]"
                        class="uvp-tree-node-icon business-group-tree-icon"
                        :class="`business-group-tree-icon--${node.kind}`"
                        :size="15"
                        :stroke-width="2"
                        aria-hidden="true"
                        data-testid="tree-node-icon"
                        :data-icon="nodeIconName(node)"
                      />
                      <a-tooltip :content="nodePath(node.code)"
                        ><span class="business-group-tree-name">{{ nodeLabel(node) || "未命名节点" }}</span></a-tooltip
                      >
                      <span class="node-count">{{ descendantBindingCount(node.code) }}</span>

                      <span class="business-group-tree-buttons">
                        <a-tooltip :content="node.kind === 'group' ? '新建一级目录' : '新建子目录'">
                          <a-button
                            class="business-group-tree-button"
                            size="small"
                            type="text"
                            data-action="add-organization"
                            :aria-label="`在 ${nodeLabel(node)} 下新建子目录`"
                            :disabled="!canWrite || saving"
                            @click.stop="openCreateChildDialog(node)"
                            ><template #icon><icon-plus /></template
                          ></a-button>
                        </a-tooltip>
                        <a-tooltip content="编辑目录">
                          <a-button
                            class="business-group-tree-button"
                            size="small"
                            type="text"
                            data-action="edit-organization"
                            :aria-label="`编辑 ${nodeLabel(node)}`"
                            :disabled="!canWrite || saving"
                            @click.stop="openEditNodeDialog(node)"
                            ><template #icon><icon-edit /></template
                          ></a-button>
                        </a-tooltip>
                        <a-tooltip :content="nodeDeleteReason(node) || '删除空目录'">
                          <a-popconfirm
                            type="warning"
                            ok-text="删除"
                            cancel-text="取消"
                            :ok-button-props="{ status: 'danger' }"
                            :disabled="!canWrite || saving || Boolean(nodeDeleteReason(node))"
                            @ok="deleteNode(node.code)"
                          >
                            <template #content>
                              <div class="uvp-confirm-title">删除组织？</div>
                              <div class="uvp-confirm-desc">确认删除空组织“{{ nodePath(node.code) }}”吗？</div>
                            </template>
                            <a-button
                              size="small"
                              type="text"
                              status="danger"
                              class="business-group-tree-button"
                              :data-action="node.kind === 'group' ? 'delete-root' : 'delete-node'"
                              :aria-label="`删除 ${nodeLabel(node)}`"
                              :disabled="!canWrite || saving || Boolean(nodeDeleteReason(node))"
                              @click.stop
                              ><template #icon><icon-delete /></template
                            ></a-button>
                          </a-popconfirm>
                        </a-tooltip>
                      </span>
                    </span>
                    <template #content>
                      <a-doption
                        data-action="context-add-organization"
                        :disabled="!canWrite || saving"
                        @click.stop="
                          contextMenuCode = '';
                          openCreateChildDialog(node);
                        "
                        >新建{{ node.kind === "group" ? "一级目录" : "子目录" }}</a-doption
                      >
                      <a-doption
                        data-action="context-edit-organization"
                        :disabled="!canWrite || saving"
                        @click.stop="
                          contextMenuCode = '';
                          openEditNodeDialog(node);
                        "
                        >编辑{{ node.kind === "group" ? "业务根" : "组织" }}</a-doption
                      >
                      <a-doption
                        data-action="context-delete-node"
                        :disabled="!canWrite || saving || Boolean(nodeDeleteReason(node))"
                        @click.stop="
                          contextMenuCode = '';
                          requestDeleteNode(node);
                        "
                        ><a-tooltip :content="nodeDeleteReason(node) || '删除空目录'"
                          ><span>删除空{{ node.kind === "group" ? "根" : "组织" }}</span></a-tooltip
                        ></a-doption
                      >
                    </template>
                  </a-dropdown>
                </template>

                <template #switcher-icon>
                  <ChevronDown class="arco-tree-node-switcher-icon" :size="13" :stroke-width="2.2" />
                </template>
              </a-tree>

              <a-empty v-if="treeKeyword && !treeData.length" description="未找到匹配的目录" />
              <a-button
                v-if="counts.ungroupedChannels"
                type="text"
                class="unassigned"
                :class="{ active: selectedNodeCode === UNASSIGNED_NODE }"
                data-action="unassigned"
                @click="selectScope(UNASSIGNED_NODE)"
              >
                <template #icon><Folder :size="15" /></template>待归类
                <span class="node-count">{{ counts.ungroupedChannels }} 路</span>
              </a-button>
            </aside>
            <template v-if="!directory || rootNode || allSharedRows.length">
              <div v-if="!directory" class="pane-title">
                <ListChecks :size="18" /><strong>共享清单</strong
                ><a-tag color="arcoblue" size="small">{{ counts.sharedChannels }} 路</a-tag>
                <a-link
                  v-if="allSharedRows.length"
                  class="pane-action"
                  href="#"
                  data-action="preview-all"
                  @click.prevent="togglePreview"
                >
                  {{ preview ? "收起筛选" : "查看全部" }}
                </a-link>
              </div>
              <div v-if="directory || preview" class="scope-bar">
                <a-checkbox
                  v-if="canWrite"
                  data-action="select-page"
                  aria-label="选择本页共享通道"
                  :model-value="pageSelectionState === 'all'"
                  :indeterminate="pageSelectionState === 'partial'"
                  :disabled="saving || !currentPageRows.length"
                  @change="toggleVisibleSelection(currentPageRows)"
                />
                <a-tooltip :content="selectedNode ? nodePath(selectedNode.code) : currentScopeTitle"
                  ><strong>{{ currentScopeTitle }}</strong></a-tooltip
                >
                <span>{{ currentScopeChannels.length }} 路</span>
                <a-link v-if="directory" class="pane-action" href="#" data-action="preview-all" @click.prevent="togglePreview">
                  {{ preview ? "返回目录" : "预览全部" }}
                </a-link>
              </div>
              <div v-if="preview" class="filters">
                <a-input v-model="channelKeyword" aria-label="搜索共享通道" placeholder="通道名称 / 编号" allow-clear
                  ><template #prefix><icon-search /></template
                ></a-input>
                <a-select v-model="channelStatusFilter" aria-label="状态筛选"
                  ><a-option value="all">全部状态</a-option><a-option value="online">在线</a-option
                  ><a-option value="offline">离线</a-option><a-option value="unknown">未知</a-option></a-select
                >
              </div>
              <div v-if="selectedChannelIds.length" class="batch">
                <span>已选 {{ selectedChannelIds.length }} 路</span>
                <template v-if="directory">
                  <a-link
                    href="#"
                    data-action="move-selected"
                    :disabled="saving || !organizationNodes.length"
                    @click.prevent="prepareMove(selectedChannelIds)"
                  >
                    移动到
                  </a-link>
                  <a-link
                    href="#"
                    data-action="move-out-selected"
                    :disabled="saving || !selectedBoundCount"
                    @click.prevent="moveOut(selectedChannelIds)"
                  >
                    移出目录
                  </a-link>
                </template>
                <a-link
                  href="#"
                  status="danger"
                  data-action="request-unshare-selected"
                  :disabled="saving"
                  @click.prevent="requestUnshare(selectedChannelIds)"
                >
                  取消共享
                </a-link>
                <a-tooltip content="清除选择"
                  ><a-button type="text" size="small" aria-label="清除选择" @click="selectedChannelIds = []"
                    ><template #icon><X :size="15" /></template></a-button
                ></a-tooltip>
              </div>
              <div class="business-group-channel-table" data-testid="resource-table" ref="listPanel">
                <a-empty v-if="!currentPageRows.length" class="empty">
                  <template v-if="!directory && !preview" #image><img src="./sharing-empty.svg" alt="" /></template>
                  <template v-if="preview"><strong>没有匹配的通道</strong></template>
                  <template v-else-if="directory && !targetCode"
                    ><strong>{{ selectedNodeCode === UNASSIGNED_NODE ? "没有待归类通道" : "请先选择子目录" }}</strong>
                    <p v-if="selectedNodeCode !== UNASSIGNED_NODE">根目录不能直接添加通道。</p></template
                  >
                  <template v-else
                    ><strong>{{ directory ? "此目录还没有直属通道" : "选择要共享的通道" }}</strong>
                    <p>在本地通道列表中勾选，即可加入{{ directory ? "目录" : "清单" }}<br />保存前不会对上级生效</p></template
                  >
                </a-empty>
                <div v-for="row in currentPageRows" :key="row.sourceChannelId" class="shared-row" :class="channelRowClass(row)">
                  <a-checkbox
                    v-if="(directory || preview) && canWrite"
                    :aria-label="`选择 ${row.name}`"
                    :disabled="saving"
                    :model-value="selectedChannelIds.includes(row.sourceChannelId)"
                    @change="toggleChannelSelection(row.sourceChannelId)"
                  />
                  <Video v-else :size="15" />
                  <a-tooltip :content="`查看 ${row.name} 详情`">
                    <a-link class="row-info" href="#" @click.prevent="detail = row">
                      <strong>{{ row.name || sourceChannelId(row.sourceChannelId) }}</strong
                      ><small>{{ directory && !targetCode ? channelBindingPath(row.sourceChannelId) : publication(row) }}</small>
                    </a-link>
                  </a-tooltip>
                  <a-badge v-if="preview" :status="channelOnlineStatus(row)" :text="channelOnlineLabel(row)" />
                  <a-tag v-if="pendingIds.has(row.sourceChannelId)" color="arcoblue" size="small">新增</a-tag>
                  <a-tag v-else-if="!preview" size="small">已共享</a-tag>
                  <a-tooltip v-if="directory && canWrite" content="移动到其他目录">
                    <a-link
                      href="#"
                      class="uvp-table-action uvp-table-action--assign"
                      aria-label="移动到其他目录"
                      data-action="move-channel"
                      :disabled="saving || !organizationNodes.length"
                      @click.prevent="prepareMove([row.sourceChannelId])"
                    >
                      <ArrowRightLeft :size="15" />
                    </a-link>
                  </a-tooltip>
                  <a-tooltip v-else-if="canWrite" content="从共享清单移除">
                    <a-link
                      href="#"
                      status="danger"
                      class="uvp-table-action uvp-table-action--delete"
                      aria-label="从共享清单移除"
                      data-action="request-unshare"
                      :disabled="saving"
                      @click.prevent="requestUnshare([row.sourceChannelId])"
                    >
                      <X :size="16" />
                    </a-link>
                  </a-tooltip>
                </div>
              </div>
              <footer class="business-group-pagination uvp-pagination-bar">
                <a-pagination
                  v-model:current="channelPage"
                  v-model:page-size="channelPageSize"
                  :total="filteredCurrentScopeChannels.length"
                  :page-size-options="[10, 20, 50, 100]"
                  :buffer-size="1"
                  show-total
                  show-page-size
                  show-jumper
                />
              </footer>
            </template>
          </section>
        </div>
        <footer class="business-group-footer">
          <a-link v-if="dirty" href="#" class="changes" data-testid="change-summary" @click.prevent="showChanges = true">
            <a-tag color="orange" size="small">未保存</a-tag>{{ changeSummary }} <ChevronDown :size="14" />
          </a-link>
          <span v-else-if="counts.sharedChannels" class="online"
            ><CheckCircle2 :size="16" />已共享 {{ counts.sharedChannels }} 路</span
          >
          <span v-else><Info :size="15" />仅共享勾选的通道，不影响其他平台</span>
          <div class="footer-actions">
            <a-button v-if="dirty" type="text" data-action="discard-changes" :disabled="saving" @click="requestDiscard"
              ><template #icon><Undo2 :size="15" /></template>撤销修改</a-button
            >
            <a-tooltip
              v-if="!dirty && canWrite && (counts.sharedChannels || revisionSaved || rootNode)"
              :content="
                !platformEnabled
                  ? '启用平台后才能推送目录'
                  : resourceSyncPending
                    ? '资源同步完成后才能推送目录'
                    : '向上级推送已保存的目录'
              "
            >
              <a-button
                class="uvp-btn-neutral"
                data-action="push-catalog"
                :disabled="!platformEnabled || resourceSyncPending || saving"
                @click="confirmPushCatalog"
                ><template #icon><Send :size="15" /></template>推送目录</a-button
              >
            </a-tooltip>
            <a-button
              v-if="canWrite && (dirty || (!counts.sharedChannels && !revisionSaved && !rootNode))"
              type="primary"
              data-action="save"
              :loading="saving"
              :disabled="!dirty || saving || revisionConflict || (modeChanged && !canManage)"
              @click="save"
              ><template #icon><SaveIcon :size="16" /></template>保存共享{{
                dirty ? `（${counts.sharedChannels} 路）` : ""
              }}</a-button
            >
            <a-button v-else class="uvp-btn-neutral" :disabled="saving" @click="beginExit('close')">返回平台列表</a-button>
          </div>
        </footer>
      </div>
    </template>
    <a-modal
      v-model:visible="showChanges"
      title="未保存的修改"
      modal-class="uvp-system-dialog"
      :footer="false"
      width="min(520px, calc(100vw - 32px))"
      ><div class="change-list">
        <p v-for="(line, i) in changeLines" :key="i">{{ line }}</p>
      </div></a-modal
    >
    <a-modal
      :visible="!!detail"
      title="共享通道详情"
      modal-class="uvp-system-dialog"
      :footer="false"
      width="min(480px, calc(100vw - 32px))"
      @cancel="detail = null"
    >
      <dl v-if="detail" class="channel-detail">
        <dt>通道名称</dt>
        <dd>{{ detail.name }}</dd>
        <dt>源编号</dt>
        <dd>{{ sourceChannelNumber(detail) }}</dd>
        <dt>发布编号</dt>
        <dd>{{ publication(detail) }}</dd>
        <dt>在线状态</dt>
        <dd><a-badge :status="channelOnlineStatus(detail)" :text="channelOnlineLabel(detail)" /></dd>
        <dt>所在目录</dt>
        <dd>{{ channelBindingPath(detail.sourceChannelId) }}</dd>
      </dl>
    </a-modal>
    <a-modal
      width="min(480px, calc(100vw - 32px))"
      :visible="nodeDialog.visible"
      @cancel="cancelNodeDialog"
      :title="nodeDialogTitle"
      :closable="!saving"
      :mask-closable="false"
      modal-class="uvp-system-dialog business-group-node-dialog"
      unmount-on-close
    >
      <a-form
        id="cascade-node-form"
        :model="nodeDialog"
        layout="vertical"
        class="business-group-node-form"
        @submit-success="submitNodeDialog"
      >
        <a-form-item field="name" :rules="directoryNameRules(nodeNameLabel)" :validate-trigger="['blur', 'input', 'change']">
          <template #label>{{ nodeNameLabel }} <small>最多 128 个字符</small></template>
          <a-input
            v-model="nodeDialog.name"
            allow-clear
            data-testid="node-name-input"
            aria-label="分组名称"
            :maxlength="128"
            :disabled="!canWrite || saving"
            :placeholder="`请输入${nodeNameLabel}`"
          />
        </a-form-item>
        <template v-if="creatingRoot">
          <a-form-item
            field="firstName"
            label="首个子目录名称"
            :rules="directoryNameRules('首个子目录名称')"
            :validate-trigger="['blur', 'input', 'change']"
          >
            <a-input
              v-model="nodeDialog.firstName"
              allow-clear
              aria-label="首个子目录"
              :maxlength="128"
              placeholder="请输入首个子目录名称"
            />
          </a-form-item>
          <a-alert v-if="allSharedRows.length">已选的 {{ allSharedRows.length }} 路通道将放入首个子目录。</a-alert>
        </template>
        <details :open="!creatingRoot || !!nodeDialogError">
          <summary v-if="creatingRoot">国标编号 · 自动生成，可修改</summary>
          <label>
            <span
              >{{ creatingRoot ? "根目录国标 ID" : "国标 ID" }}
              <small>{{ nodeDialog.mode === "edit" ? "已用于对外发布，不可修改" : "按国标规范自动生成，可修改" }}</small></span
            >
            <a-input
              v-model="nodeDialog.code"
              :allow-clear="nodeDialog.mode === 'create'"
              data-testid="node-code-input"
              aria-label="国标 ID"
              :maxlength="20"
              :readonly="nodeDialog.mode === 'edit'"
              :disabled="!canWrite || saving"
            />
          </label>

          <label v-if="creatingRoot"
            ><span>首个子目录国标 ID</span
            ><a-input v-model="nodeDialog.firstCode" allow-clear aria-label="首个子目录国标 ID" :maxlength="20"
          /></label>
        </details>
        <label v-if="nodeDialog.kind === 'organization'">
          <span>上级目录</span>
          <a-tree-select
            v-model="nodeDialog.parentCode"
            data-testid="node-parent-select"
            aria-label="上级组织"
            :disabled="!canWrite || saving"
            :data="nodeDialogParentTree"
            :field-names="{ key: 'code', title: 'label', children: 'children' }"
            :tree-props="{ defaultExpandAll: true }"
            allow-search
            placeholder="选择上级组织"
          />
        </label>
        <p v-if="nodeDialogError" class="business-group-node-form__error" role="alert">{{ nodeDialogError }}</p>
      </a-form>

      <template #footer>
        <a-button data-action="cancel-node-dialog" :disabled="saving" @click="cancelNodeDialog" class="uvp-btn-neutral"
          >取消</a-button
        >
        <a-button
          type="primary"
          data-action="confirm-node-dialog"
          :disabled="!canWrite || saving || Boolean(nodeDialogError)"
          html-type="submit"
          form="cascade-node-form"
          >{{ nodeDialog.mode === "edit" ? "保存" : creatingRoot ? "创建并继续" : "创建" }}</a-button
        >
      </template>
    </a-modal>

    <a-modal
      width="min(480px, calc(100vw - 32px))"
      v-model:visible="moveDialog.visible"
      title="移动到目录"
      :closable="!saving"
      :mask-closable="false"
      modal-class="uvp-system-dialog business-group-move-dialog"
      unmount-on-close
    >
      <div class="business-group-node-form">
        <p>将选中的 {{ moveDialog.channelIds.length }} 路通道移入目标目录，替换原有归属并保持共享。</p>
        <label>
          <span>目标目录</span>
          <a-select v-model="moveDialog.targetCode" aria-label="移动目标组织" allow-search placeholder="选择目标目录">
            <a-option v-for="node in organizationNodes" :key="node.code" :value="node.code">
              {{ nodePath(node.code) }}
            </a-option>
          </a-select>
        </label>
      </div>
      <template #footer>
        <a-button data-action="cancel-move-dialog" :disabled="saving" @click="moveDialog.visible = false" class="uvp-btn-neutral"
          >取消</a-button
        >
        <a-button
          type="primary"
          data-action="confirm-move-dialog"
          :disabled="!canWrite || saving || !moveDialog.targetCode"
          @click="submitMove"
          >确认移动</a-button
        >
      </template>
    </a-modal>
  </section>
</template>

<script setup lang="ts">
import { cascadePresentation } from "./cascadeState";
import { computed, h, nextTick, onMounted, onUnmounted, reactive, ref, watch } from "vue";
import { IconDelete, IconEdit, IconPlus, IconSearch } from "@arco-design/web-vue/es/icon";
import {
  ArrowLeft,
  ArrowRightLeft,
  CheckCircle2,
  Info,
  ListChecks,
  Save as SaveIcon,
  Send,
  Undo2,
  X,
  ChevronDown,
  Folder,
  FolderOpen,
  FolderTree,
  Video
} from "lucide-vue-next";
import {
  Badge as ABadge,
  Empty as AEmpty,
  Form as AForm,
  FormItem as AFormItem,
  Link as ALink,
  Tag as ATag,
  Tooltip as ATooltip,
  Modal as AModal,
  Tree as ATree,
  Pagination as APagination,
  Tabs as ATabs,
  TabPane as ATabPane,
  Checkbox as ACheckbox,
  Button as AButton,
  Message,
  Modal
} from "@arco-design/web-vue";
import {
  getCascadeBusinessGroup,
  getCascadePlatform,
  pushCascadeCatalog,
  replaceCascadeBusinessGroup,
  type BusinessBinding,
  type BusinessNode,
  type CascadeBusinessGroup,
  type CascadeChannelProjection,
  type CascadePlatform
} from "@/api/gb28181";
import {
  assignBusinessBindings,
  businessNodeLabel,
  businessGroupCounts,
  businessNodeErrors,
  businessNodePath,
  createBusinessNodeCode,
  descendantCodes,
  isBusinessGroupDirty,
  removeBusinessBindings,
  formatBusinessNodePath,
  ungroupedChannels,
  searchBusinessNodeCodes
} from "./businessGroupState";
import BusinessChannelPicker from "./BusinessChannelPicker.vue";
import { getDevice, listChannels as listChannelPage, type ChannelVO } from "@/views/gb28181/device-mgmt/api";
import { useDeviceStatusLabel } from "../useDeviceStatusDict";

const props = defineProps<{
  visible: boolean;
  platformId: number;
  platformName: string;
  localDeviceId: string;
  canWrite: boolean;
  canManage?: boolean;
  platform?: CascadePlatform;
  refreshKey?: number;
}>();
const emit = defineEmits<{
  "update:visible": [value: boolean];
  dirtyChange: [dirty: boolean];
  saved: [snapshot: CascadeBusinessGroup];
  publishGroupUpdated: [platform: CascadePlatform];
}>();

const loading = ref(false);
const saving = ref(false);
const loadError = ref("");
const saveError = ref("");
const revisionConflict = ref(false);
const validationError = ref("");
const snapshot = ref<CascadeBusinessGroup | null>(null);
const nodes = ref<BusinessNode[]>([]);
const bindings = ref<BusinessBinding[]>([]);
const channels = ref<CascadeBusinessGroup["channels"]>([]);
const baselineChannels = computed(() => snapshot.value?.channels || []);
const selectedNodeCode = ref("");
const sharingMode = ref<"channel" | "directory">("channel");
const directoryScopeCode = ref("");
const treeKeyword = ref("");
const channelKeyword = ref("");
type ChannelStatusFilter = "all" | "online" | "offline" | "unknown";
const channelStatusFilter = ref<ChannelStatusFilter>("all");
const channelStatusById = ref<Record<number, number>>({});
const channelPage = ref(1);
const channelPageSize = ref(10);

const selectedChannelIds = ref<number[]>([]);

/**
 * 「离开前有未保存修改」的目标动作 —— 由 `confirmExit()` 这颗 confirm 弹窗挂起，
 * `onOk`（保存并离开）/ `onCancel`（继续编辑）时再取出来继续跑。
 */
const pendingExit = ref<"close" | "route" | "">("");
const moveDialog = reactive({ visible: false, targetCode: "", channelIds: [] as number[] });
const contextMenuCode = ref("");
const expandedNodeCodes = ref<string[]>([]);
const publishGroup = ref(props.platform?.publishGroup ?? false);
const configRevision = ref(props.platform?.configRevision ?? 0);
const platformState = ref<CascadePlatform | null>(props.platform || null);
const modeChanged = computed(() => (sharingMode.value === "directory") !== publishGroup.value);
const resourceSyncPending = ref(false);
const platformEnabled = ref(props.platform?.enabled ?? false);
let exitResolver: ((allowed: boolean) => void) | null = null;

let loadSequence = 0;
const UNASSIGNED_NODE = "__unassigned__";
const ALL_SHARED_NODE = "__all_shared__";

const directory = computed(() => sharingMode.value === "directory");
const targetCode = computed(() =>
  directory.value && selectedNode.value?.kind === "organization" ? selectedNode.value.code : ""
);
const presentation = computed(() => platformState.value && cascadePresentation(platformState.value));
const treeSearch = ref(false);
const revisionSaved = ref(false);
const preview = ref(false);
const listPanel = ref<HTMLElement>();
const detail = ref<CascadeChannelProjection | null>(null);
const showChanges = ref(false);
const sourceCodes = ref<Record<number, string>>({});
const selectedNode = computed(() => nodes.value.find(node => node.code === selectedNodeCode.value));
/**
 * 业务分组根节点：国标规定**有且只有一个**。
 * 空树或只有脏数据（没有 215 根）时为 undefined ⇒ 左侧面板走空态引导（"新建业务分组"）。
 */
const rootNode = computed(() => nodes.value.find(node => node.kind === "group"));
const organizationNodes = computed(() => nodes.value.filter(node => node.kind === "organization"));
const counts = computed(() => businessGroupCounts(nodes.value, bindings.value, channels.value));
const currentChannelIds = computed(() => new Set(channels.value.map(channel => channel.sourceChannelId)));
const originalById = computed(() => new Map(baselineChannels.value.map(row => [row.sourceChannelId, row])));
const pendingShareChannelIds = computed(() =>
  channels.value
    .filter(row => {
      const original = originalById.value.get(row.sourceChannelId);
      return row.active !== false && (!original || original.active === false);
    })
    .map(row => row.sourceChannelId)
);
const pendingIds = computed(() => new Set(pendingShareChannelIds.value));
const unshareChannelIds = computed(() =>
  baselineChannels.value
    .filter(channel => channel.active !== false && !currentChannelIds.value.has(channel.sourceChannelId))
    .map(channel => channel.sourceChannelId)
);
const resourceChanges = computed(() => ({
  shareChannelIds: [...pendingShareChannelIds.value],
  unshareChannelIds: [...unshareChannelIds.value],
  // 新增共享没有逐通道权限编辑入口；不要把草稿默认值当成显式权限变更，
  // 由后端按保存时的平台 PTZ 开关决定新投影的默认权限。
  channelPermissions: []
}));
const dirty = computed(
  () =>
    isBusinessGroupDirty(
      { nodes: snapshot.value?.nodes || [], bindings: snapshot.value?.bindings || [] },
      { nodes: nodes.value, bindings: bindings.value }
    ) ||
    resourceChanges.value.shareChannelIds.length > 0 ||
    resourceChanges.value.unshareChannelIds.length > 0 ||
    resourceChanges.value.channelPermissions.length > 0 ||
    (props.canWrite && modeChanged.value)
);

const treeRows = computed(() => {
  const result: Array<{ node: BusinessNode; depth: number }> = [];
  const visited = new Set<string>();
  const append = (parentCode: string, depth: number) => {
    nodes.value
      .filter(node => node.parentCode === parentCode && !visited.has(node.code))
      .sort((left, right) => left.sort - right.sort || left.code.localeCompare(right.code))
      .forEach(node => {
        visited.add(node.code);
        result.push({ node, depth });
        append(node.code, depth + 1);
      });
  };
  append("", 0);
  nodes.value
    .filter(node => !visited.has(node.code))
    .forEach(node => {
      visited.add(node.code);
      result.push({ node, depth: 0 });
      append(node.code, 1);
    });
  return result;
});
const visibleTreeRows = computed(() => {
  const visibleCodes = searchBusinessNodeCodes(nodes.value, treeKeyword.value);
  return treeRows.value.filter(row => visibleCodes.has(row.node.code));
});
function selectTreeNode(keys: (string | number)[]) {
  if (keys.length) selectScope(String(keys[0]));
}
function channelRowClass(row: CascadeChannelProjection) {
  return `channel-row-${row.sourceChannelId}`;
}
type BusinessTreeNode = BusinessNode & { key: string; title: string; children: BusinessTreeNode[] };
const treeData = computed(() => {
  const entries = new Map(
    visibleTreeRows.value.map(({ node }) => [
      node.code,
      { ...node, key: node.code, title: nodeLabel(node), children: [] as BusinessTreeNode[] }
    ])
  );
  const roots: BusinessTreeNode[] = [];
  entries.forEach(node => {
    const parent = entries.get(node.parentCode);
    if (parent) parent.children.push(node);
    else roots.push(node);
  });
  return roots;
});
const allSharedRows = computed(() => channels.value.filter(channel => channel.active !== false));
const bindingById = computed(() => new Map(bindings.value.map(binding => [binding.sourceChannelId, binding.nodeCode])));
const currentScopeChannels = computed(() => {
  if (selectedNodeCode.value === UNASSIGNED_NODE) return ungroupedChannels(nodes.value, bindings.value, channels.value);
  if (!selectedNode.value) return allSharedRows.value;
  return allSharedRows.value.filter(row => bindingNodeCode(row.sourceChannelId) === selectedNodeCode.value);
});
const searchedCurrentScopeChannels = computed(() => filterChannels(currentScopeChannels.value, channelKeyword.value));
const filteredCurrentScopeChannels = computed(() => {
  const searched = searchedCurrentScopeChannels.value;
  if (channelStatusFilter.value === "all") return searched;
  return searched.filter(row => {
    const status = channelStatusById.value[row.sourceChannelId];
    if (channelStatusFilter.value === "online") return status === 1;
    if (channelStatusFilter.value === "offline") return status === 0;
    return status !== 1 && status !== 0;
  });
});
const currentPageRows = computed(() =>
  filteredCurrentScopeChannels.value.slice(
    (channelPage.value - 1) * channelPageSize.value,
    channelPage.value * channelPageSize.value
  )
);

/**
 * 通道在线状态（表格「在线状态」列）。
 *
 * ⛔ 共享快照里**没有**状态字段，设备管理接口也**只支持按设备筛**（没有"按 id 批量查"这一支），
 * 所以只能把每行归到一个**来源设备编号**上、把该设备的通道清单取回来按通道 id 建索引，
 * 每个设备只取一次并缓存。
 * ⛔ 纯展示：读不到就是「未知」，既不当作离线，也**绝不能**因为查状态失败影响共享/保存流程。
 */
const STATUS_PAGE_SIZE = 200; // 通道列表接口允许的最大页大小
const STATUS_PAGE_LIMIT = 5; // 单设备最多取 5 页（1000 路），防呆
/** 设备主键 → 设备编号（已保存的行只带主键，回查一次拿编号并缓存）。 */
const deviceCodeById = ref<Record<number, string>>({});
const pendingStatusCodes = new Set<string>();
/** ⛔ 只有**取全**了某设备的通道清单才登记；取一半失败不登记，下次翻页/重开会再试。 */
const loadedStatusCodes = new Set<string>();
const channelStatusLabel = useDeviceStatusLabel("未知");

function mergeChannelStatuses(list: ChannelVO[]) {
  const next = { ...channelStatusById.value };
  list.forEach(channel => {
    next[channel.id] = channel.status;
    sourceCodes.value[channel.id] = channel.channelId;
  });
  channelStatusById.value = next;
}

/**
 * 把一行共享通道归到「来源设备编号」上。
 * ⛔⛔ 两条来源**都要认**（2026-10-14 实测踩过，只认 ① 会让草稿行永远显示「未知」）：
 *   ① 已保存的行：只有设备主键 `sourceDeviceId`，先回查拿编号；
 *   ② 刚「添加共享」还没保存的草稿行：`sourceDeviceId` 恒为 0，
 *      **只有编号**（见 `BusinessChannelPicker.toProjection` 的 `sourceDeviceCode`）。
 */
async function resolveRowDeviceCode(row: CascadeChannelProjection) {
  const seq = loadSequence;
  if (row.sourceDeviceCode) return row.sourceDeviceCode;
  if (!(row.sourceDeviceId > 0)) return "";
  const cached = deviceCodeById.value[row.sourceDeviceId];
  if (cached) return cached;
  const response = await getDevice(row.sourceDeviceId);
  const code = response.data?.deviceId || "";
  if (code && seq === loadSequence) deviceCodeById.value = { ...deviceCodeById.value, [row.sourceDeviceId]: code };
  return code;
}

async function ensureChannelStatuses(rows: CascadeChannelProjection[]) {
  if (!rows.length) return;
  const seq = loadSequence;
  const resolved = await Promise.all(
    rows.filter(row => !sourceCodes.value[row.sourceChannelId]).map(row => resolveRowDeviceCode(row).catch(() => ""))
  );
  if (seq !== loadSequence) return;
  const codes = [...new Set(resolved.filter(Boolean))].filter(
    code => !loadedStatusCodes.has(code) && !pendingStatusCodes.has(code)
  );
  if (!codes.length) return;
  codes.forEach(code => pendingStatusCodes.add(code));
  await Promise.all(
    codes.map(async code => {
      try {
        for (let page = 1; page <= STATUS_PAGE_LIMIT; page += 1) {
          const response = await listChannelPage({ deviceId: code, page, pageSize: STATUS_PAGE_SIZE });
          if (seq !== loadSequence || response.code !== 0) return;
          const list = response.data?.list || [];
          mergeChannelStatuses(list);
          if (list.length < STATUS_PAGE_SIZE) {
            loadedStatusCodes.add(code);
            return;
          }
        }
      } catch {
        // 读不到状态不算"已加载"：翻页或重新打开时会再试一次
      } finally {
        if (seq === loadSequence) pendingStatusCodes.delete(code);
      }
    })
  );
}

watch(
  () => (preview.value ? searchedCurrentScopeChannels.value : detail.value ? [detail.value] : []),
  rows => void ensureChannelStatuses(rows)
);
watch([channelKeyword, channelStatusFilter], () => {
  channelPage.value = 1;
  selectedChannelIds.value = [];
});
watch(channelPageSize, () => (channelPage.value = 1));
watch(
  () => filteredCurrentScopeChannels.value.length,
  n => (channelPage.value = Math.min(channelPage.value, Math.max(1, Math.ceil(n / channelPageSize.value))))
);
watch([channelPage, channelPageSize, selectedNodeCode, preview], () => {
  if (listPanel.value) listPanel.value.scrollTop = 0;
});
const currentScopeTitle = computed(() =>
  selectedNodeCode.value === UNASSIGNED_NODE ? "待归类" : selectedNode.value ? nodeLabel(selectedNode.value) : "全部共享"
);
const selectedBoundCount = computed(() => selectedChannelIds.value.filter(id => Boolean(bindingNodeCode(id))).length);
/**
 * 勾选列表头那颗复选框的三态：本页全选中 / 部分选中（半选）/ 未选中。
 * ⛔ 只按**当前页**算 —— 与 `toggleVisibleSelection(currentPageRows)` 的语义严格对齐，
 *   别拿 `filteredCurrentScopeChannels` 算（那是"全部筛选结果"、跨页的语义）。
 *   ⭐ 2026-10-15 起页面上**只剩这一个选范围入口**（旧的「全选筛选结果」按钮已删），
 *   这个"表头只管本页"的口径就更不能含糊了，否则勾了表头却少选/多选了都不知道。
 */
const pageSelectionState = computed<"none" | "partial" | "all">(() => {
  const rows = currentPageRows.value;
  if (!rows.length) return "none";
  const selected = rows.filter(row => selectedChannelIds.value.includes(row.sourceChannelId)).length;
  if (selected === 0) return "none";
  return selected === rows.length ? "all" : "partial";
});
watch(dirty, value => emit("dirtyChange", value), { immediate: true });
watch([sharingMode, saving, treeKeyword], () => {
  contextMenuCode.value = "";
});

function unwrap<T>(response: any): T {
  return (response?.data?.data || response?.data || response) as T;
}

function requestErrorMessage(error: any): string {
  return String(error?.response?.data?.message || error?.response?.data?.msg || error?.message || "");
}

function reset() {
  loadSequence++;
  saving.value = false;
  snapshot.value = null;
  nodes.value = [];
  bindings.value = [];
  channels.value = [];

  selectedNodeCode.value = "";

  selectedChannelIds.value = [];
  moveDialog.visible = false;
  channelStatusFilter.value = "all";
  loadError.value = "";
  saveError.value = "";
  sharingMode.value = "channel";
  directoryScopeCode.value = "";
  resourceSyncPending.value = false;
  revisionConflict.value = false;
  validationError.value = "";
  loading.value = false;
  abortExit();
  sourceCodes.value = {};
  channelStatusById.value = {};
  deviceCodeById.value = {};
  nodeDialog.visible = false;
  detail.value = null;
  showChanges.value = false;
  preview.value = false;
  treeSearch.value = false;
  treeKeyword.value = "";
  channelKeyword.value = "";
  revisionSaved.value = false;
  // 关闭/重开时把「设备清单已取全」的记号清掉，下次打开重新拉一次在线状态（否则会一直沿用它第一次的快照）。
  loadedStatusCodes.clear();
  pendingStatusCodes.clear();
  publishGroup.value = props.platform?.publishGroup ?? false;
  configRevision.value = props.platform?.configRevision ?? 0;
  platformState.value = props.platform || null;
}

async function load() {
  reset();
  const requestSequence = ++loadSequence;
  loading.value = true;
  try {
    const [groupResponse, platformResponse] = await Promise.all([
      getCascadeBusinessGroup(props.platformId),
      getCascadePlatform(props.platformId)
    ]);
    const result = unwrap<CascadeBusinessGroup>(groupResponse);
    const platform = unwrap<CascadePlatform>(platformResponse);
    if (!props.visible || requestSequence !== loadSequence || result.platformId !== props.platformId) return;
    snapshot.value = result;
    nodes.value = result.nodes.map(node => ({ ...node }));
    expandedNodeCodes.value = nodes.value.map(node => node.code);
    bindings.value = result.bindings.map(binding => ({ ...binding }));
    channels.value = result.channels.map(channel => ({ ...channel }));
    publishGroup.value = result.publishGroup ?? platform.publishGroup;
    configRevision.value = result.configRevision ?? platform.configRevision;
    platformState.value = { ...platform, publishGroup: publishGroup.value, configRevision: configRevision.value };
    sharingMode.value = publishGroup.value ? "directory" : "channel";
    directoryScopeCode.value = defaultScope();
    selectedNodeCode.value = sharingMode.value === "directory" ? directoryScopeCode.value : ALL_SHARED_NODE;
    platformEnabled.value = platform.enabled;
    emit("publishGroupUpdated", platformState.value);
  } catch (error: any) {
    if (props.visible && requestSequence === loadSequence) {
      const message = requestErrorMessage(error);
      loadError.value = message ? `业务分组读取失败：${message}` : "业务分组读取失败，请重试。";
    }
  } finally {
    if (requestSequence === loadSequence) loading.value = false;
  }
}

/**
 * 新建 / 编辑业务分组节点的弹窗（2026-10-14 重构）。
 *
 * ⛔ 国标 ID **预填但不锁死**（老板拍板）：默认按国标规则算出唯一编号，用户可改，
 *   边输边校验 —— 20 位数字；第 11–13 位必须是 `215`（业务根）/ `216`（虚拟组织）类型码；
 *   不能与本平台 / 上级平台 / 其它节点 / 已发布通道编号冲突。
 *   ⭐ 为什么不干脆全自动：上级平台对新节点编号有时有约定（指定号段），锁死就没法适配。
 * ⛔ 编辑已有节点时 ID **只读**：这个编号可能已经推送给上级平台了，改了等于换了一个节点。
 */
const nodeDialog = reactive({
  firstCode: "",
  firstName: "",
  returnToChannel: false,
  visible: false,
  mode: "create" as "create" | "edit",
  kind: "group" as BusinessNode["kind"],
  parentCode: "",
  targetCode: "",
  name: "",
  code: ""
});

const creatingRoot = computed(() => nodeDialog.kind === "group" && nodeDialog.mode === "create");
const nodeNameLabel = computed(() => (nodeDialog.kind === "group" ? "根目录名称" : "目录名称"));
function directoryNameRules(label: string) {
  return [
    { required: true, match: /\S/, message: `请输入${label}` },
    { maxLength: 128, message: `${label}最多 128 个字符` }
  ];
}
const nodeDialogTitle = computed(() =>
  creatingRoot.value ? "建立共享目录" : nodeDialog.mode === "edit" ? "编辑目录" : "新建子目录"
);
function cancelNodeDialog() {
  nodeDialog.visible = false;
  if (nodeDialog.returnToChannel) selectSharingMode("channel");
}
/** 弹窗里的实时校验，返回空串即通过。⛔ 提交时必须再走一遍 —— 不能只靠按钮禁用来兜。 */
const nodeDialogError = computed(() => {
  if (creatingRoot.value) {
    const first = nodeDialog.firstCode.trim();
    if (!/^\d{10}216\d{7}$/.test(first)) return "首个子目录国标 ID 必须是 20 位数字，第 11–13 位必须是 216。";
    if (reservedCodes().includes(first) || nodes.value.some(node => node.code === first)) return "首个子目录编号已被占用。";
  }
  const code = nodeDialog.code.trim();
  if (!/^\d{20}$/.test(code)) return "国标 ID 必须是 20 位数字。";
  const expectedType = nodeDialog.kind === "group" ? "215" : "216";
  if (code.slice(10, 13) !== expectedType) {
    return `国标 ID 第 11–13 位必须是 ${expectedType}（${nodeDialog.kind === "group" ? "业务根" : "虚拟组织"}类型码）。`;
  }
  if (nodes.value.some(node => node.code === code && node.code !== nodeDialog.targetCode)) return "该编号已被其它节点占用。";
  if (reservedCodes().includes(code)) return "该编号与本平台、上级平台或已共享通道编号冲突。";
  if (nodeDialog.kind === "organization" && !nodes.value.some(node => node.code === nodeDialog.parentCode)) {
    return "请选择上级组织。";
  }
  return "";
});

/** 上级组织选择器里的一个树节点（弹窗上 `a-tree-select` 的 `field-names` 就是照这个形状配的）。 */
type ParentOption = { code: string; label: string; children: ParentOption[] };

/**
 * 弹窗里「上级组织」的**分层**可选项（2026-10-15 老板要求：换成树组件分层级的那种）。
 *
 * ⛔ 可见集合与旧版扁平下拉**完全一致**：编辑时剔除「自己 + 全部后代」（`allowedParents`）——
 *   漏了这一步就能把一棵子树挂到自己的后代底下，形成环、把目录树写坏。
 * ⛔ 排序口径照抄左侧目录树（`sort` → 编号）：同一个组织在左右两处的位置必须一致。
 * ⭐ 父节点不在可见集合里就**当根处理**（本场景被剔的是一整棵子树、不会留下孤儿，
 *   这里只是兜底 —— 万一以后改了剔除口径，宁可让它升到顶层，也别整支消失）。
 */
const nodeDialogParentTree = computed<ParentOption[]>(() => {
  const editing = nodeDialog.targetCode ? nodes.value.find(node => node.code === nodeDialog.targetCode) : undefined;
  const allowed = editing ? allowedParents(editing) : nodes.value;
  const sortOf = new Map(allowed.map(node => [node.code, node.sort]));
  const entries = new Map(
    allowed.map(node => [
      node.code,
      { parentCode: node.parentCode, option: { code: node.code, label: nodeLabel(node), children: [] as ParentOption[] } }
    ])
  );
  const roots: ParentOption[] = [];
  entries.forEach(entry => {
    const parent = entries.get(entry.parentCode);
    (parent ? parent.option.children : roots).push(entry.option);
  });
  const sortByTreeOrder = (list: ParentOption[]) => {
    list.sort(
      (left, right) => (sortOf.get(left.code) ?? 0) - (sortOf.get(right.code) ?? 0) || left.code.localeCompare(right.code)
    );
    list.forEach(option => sortByTreeOrder(option.children));
  };
  sortByTreeOrder(roots);
  return roots;
});

function openNodeDialog(seed: {
  mode: "create" | "edit";
  kind: BusinessNode["kind"];
  parentCode: string;
  targetCode?: string;
  name?: string;
  code?: string;
}) {
  const suggested = seed.code || createBusinessNodeCode(props.localDeviceId, seed.kind, nodes.value, reservedCodes());
  if (!suggested) {
    validationError.value =
      seed.kind === "group"
        ? "无法根据本平台设备 ID 生成业务根编码，请先检查本平台身份。"
        : "无法生成虚拟组织编码，请检查本平台身份或已用编号。";
    return;
  }
  Object.assign(nodeDialog, {
    visible: true,
    returnToChannel: false,
    firstName: "",
    firstCode:
      seed.kind === "group" && seed.mode === "create"
        ? createBusinessNodeCode(props.localDeviceId, "organization", nodes.value, reservedCodes())
        : "",
    mode: seed.mode,
    kind: seed.kind,
    parentCode: seed.parentCode,
    targetCode: seed.targetCode || "",
    name: seed.name ?? "",
    code: suggested
  });
  validationError.value = "";
  if (!revisionConflict.value && !resourceSyncPending.value) saveError.value = "";
}

function openCreateRootDialog() {
  if (!props.canWrite || saving.value || rootNode.value) return;
  openNodeDialog({ mode: "create", kind: "group", parentCode: "" });
}

function openCreateChildDialog(node: BusinessNode) {
  if (!props.canWrite || saving.value) return;
  openNodeDialog({ mode: "create", kind: "organization", parentCode: node.code });
}

function openEditNodeDialog(node: BusinessNode) {
  if (saving.value) return;
  openNodeDialog({
    mode: "edit",
    kind: node.kind,
    parentCode: node.parentCode,
    targetCode: node.code,
    name: node.name,
    code: node.code
  });
}

function submitNodeDialog() {
  if (!props.canWrite || saving.value || nodeDialogError.value) return;
  const name = nodeDialog.name.trim();
  const code = nodeDialog.code.trim();
  if (nodeDialog.mode === "edit") {
    const node = nodes.value.find(item => item.code === nodeDialog.targetCode);
    if (!node) return;
    node.name = name;
    if (node.kind === "organization") node.parentCode = nodeDialog.parentCode;
  } else if (nodeDialog.kind === "group") {
    if (rootNode.value) return; // 国标：业务根有且只有一个
    nodes.value.push({ code, name, kind: "group", parentCode: "", sort: 0 });
    const firstCode = nodeDialog.firstCode.trim();
    nodes.value.push({ code: firstCode, name: nodeDialog.firstName.trim(), kind: "organization", parentCode: code, sort: 0 });
    bindings.value = allSharedRows.value.map(row => ({ sourceChannelId: row.sourceChannelId, nodeCode: firstCode }));
  } else {
    const parent = nodes.value.find(item => item.code === nodeDialog.parentCode);
    if (!parent) return;
    if (!expandedNodeCodes.value.includes(parent.code)) expandedNodeCodes.value.push(parent.code);
    nodes.value.push({
      code,
      name,
      kind: "organization",
      parentCode: parent.code,
      sort: nodes.value.filter(item => item.parentCode === parent.code).length
    });
  }
  revealScope(creatingRoot.value ? nodeDialog.firstCode.trim() : code);
  nodeDialog.visible = false;
  validationError.value = "";
  if (!revisionConflict.value && !resourceSyncPending.value) saveError.value = "";
}

/**
 * 树节点右键菜单里的删除入口。
 *
 * ⛔ 这条入口**只能留 Modal**：`a-doption` 被点后下拉立刻卸载（`contextMenuCode = ''`），
 *    挂在上面的 a-popconfirm 永远没机会显形 —— 与设备列表同一个结构性限制。
 *    行内那颗常显的删除按钮走气泡（见模板）。
 */
function requestDeleteNode(node: BusinessNode) {
  if (!canDeleteNode(node.code)) return;
  Modal.confirm({
    title: "删除组织",
    content: `确认删除空组织“${nodePath(node.code)}”？`,
    okText: "确认删除",
    cancelText: "取消",
    okButtonProps: { status: "danger" },
    onOk: () => removeNode(node.code)
  });
}

function allowedParents(node: BusinessNode) {
  const excluded = descendantCodes(nodes.value, node.code);
  return nodes.value.filter(candidate => !excluded.has(candidate.code));
}

function nodeHasContents(code: string) {
  return nodes.value.some(node => node.parentCode === code) || bindings.value.some(binding => binding.nodeCode === code);
}

function nodeDeleteReason(node: BusinessNode): string {
  if (node.kind === "group" && publishGroup.value) return "请先切换为通道共享并保存。";
  return nodeHasContents(node.code) ? "请先移动下级组织或直属通道。" : "";
}

/**
 * 删除前的守卫（两个入口共用）：能不能删、为什么不能删。
 * 业务根（215）被禁止删除：它承载整棵共享目录树，`publishGroup` 开着时还会对外发布。
 */
function canDeleteNode(code: string): boolean {
  if (saving.value || !props.canWrite || nodeHasContents(code)) return false;
  if (nodes.value.find(node => node.code === code)?.kind === "group" && publishGroup.value) {
    validationError.value = "发布开启时不能删除业务根，请先关闭业务分组发布。";
    return false;
  }
  return true;
}

function setNodeMenu(code: string, visible: boolean) {
  if (!visible) {
    if (contextMenuCode.value === code) contextMenuCode.value = "";
    return;
  }
  if (saving.value || sharingMode.value !== "directory") return;
  selectScope(code);
  contextMenuCode.value = code;
}

/**
 * 行内删除按钮确认后的执行体 —— 确认步骤在模板的 a-popconfirm 气泡里（2026-11-04 起）。
 */
function deleteNode(code: string) {
  if (!canDeleteNode(code)) return;
  removeNode(code);
}

function removeNode(code: string) {
  const parent = nodes.value.find(node => node.code === code)?.parentCode;
  nodes.value = nodes.value.filter(node => node.code !== code);
  if (selectedNodeCode.value === code) selectScope(parent || defaultScope());
  validationError.value = "";
}

function descendantBindingCount(code: string) {
  return counts.value.inclusiveByNode.get(code) || 0;
}

function nodePath(code: string) {
  return (
    businessNodePath(nodes.value, code)
      .map(node => businessNodeLabel(nodes.value, node))
      .filter(Boolean)
      .join(" / ") || "未分组通道"
  );
}

function nodeLabel(node: BusinessNode) {
  return businessNodeLabel(nodes.value, node);
}

/**
 * 图标名 → 组件。`data-icon` 用的也是这个键（`folder-tree` / `folder-open` / `folder`），
 * 测试直接断它，不依赖 lucide 自己往 svg 上写的类名。
 */
const NODE_ICONS = { "folder-tree": FolderTree, "folder-open": FolderOpen, folder: Folder };

/**
 * 树节点图标（2026-10-14 老板要求「在节点上加上对应的图标」）。
 *
 * ⭐ 语义：业务根（国标 215）= 整棵共享目录树的**根**，固定用 `FolderTree`，不随展开变化；
 *   虚拟组织（国标 216）= 下级**目录**，折叠 `Folder` / 展开 `FolderOpen`。
 *   （正好对应"业务分组根 / 虚拟组织"这组国标概念，图标一眼能分出层次。）
 *
 * ⛔ 图标只能落在 `#title` 插槽里，**不能**改用 Arco 的 `#icon` 插槽：那个插槽只收到
 *   `nodeStatus`（loading / checked / selected / expanded / isLeaf），**拿不到 kind / code**；
 *   而业务根和虚拟组织都可能是"有子节点或者没子节点"，靠 isLeaf 会把两类显示成同一个图标。
 */
function nodeIconName(node: BusinessNode): keyof typeof NODE_ICONS {
  if (node.kind === "group") return "folder-tree";
  return expandedNodeCodes.value.includes(node.code) ? "folder-open" : "folder";
}

function reservedCodes() {
  return [
    props.localDeviceId,
    props.platform?.upstreamServerId || "",
    ...channels.value.map(channel => channel.publishedChannelId)
  ];
}

function sourceChannelId(channelId: number) {
  return `通道记录 #${channelId}`;
}

function bindingNodeCode(channelId: number) {
  return bindingById.value.get(channelId) || "";
}

function sourceChannelNumber(channel: CascadeChannelProjection) {
  return (
    sourceCodes.value[channel.sourceChannelId] ||
    (pendingIds.value.has(channel.sourceChannelId)
      ? channel.publishedChannelId || "暂无源编号"
      : `未知（${sourceChannelId(channel.sourceChannelId)}）`)
  );
}

function channelBindingPath(channelId: number) {
  const code = bindingNodeCode(channelId);
  return code ? nodePath(code) : "待归类";
}

/** 在线状态列的语义色：只有"确定在线"才给绿色，离线/未知一律灰（颜色不撒谎，文案才是判据）。 */
function channelOnlineStatus(row: CascadeChannelProjection) {
  return channelStatusById.value[row.sourceChannelId] === 1 ? ("success" as const) : ("normal" as const);
}

/** 在线状态文案：`1`=在线 / `0`=离线 / 取不到=「未知」（按 `device_status` 字典出词）。 */
function channelOnlineLabel(row: CascadeChannelProjection) {
  return channelStatusLabel(channelStatusById.value[row.sourceChannelId]);
}

function defaultScope() {
  return organizationNodes.value[0]?.code || rootNode.value?.code || ALL_SHARED_NODE;
}
function selectSharingMode(mode: string | number) {
  if ((mode !== "directory" && mode !== "channel") || saving.value || mode === sharingMode.value) return;
  if (directory.value && !preview.value) directoryScopeCode.value = selectedNodeCode.value;
  sharingMode.value = mode;
  selectScope(
    mode === "channel"
      ? ALL_SHARED_NODE
      : nodes.value.some(node => node.code === directoryScopeCode.value)
        ? directoryScopeCode.value
        : defaultScope()
  );
  validationError.value = "";
  if (mode === "directory" && !rootNode.value && props.canWrite && props.canManage) {
    openCreateRootDialog();
    nodeDialog.returnToChannel = true;
  }
}
function selectScope(code: string) {
  contextMenuCode.value = "";
  preview.value = false;
  channelKeyword.value = "";
  channelStatusFilter.value = "all";
  selectedNodeCode.value = code;
  selectedChannelIds.value = [];
  channelPage.value = 1;
  moveDialog.visible = false;
}
function togglePreview() {
  if (preview.value) {
    selectScope(directory.value ? directoryScopeCode.value : ALL_SHARED_NODE);
    return;
  }
  if (directory.value) directoryScopeCode.value = selectedNodeCode.value;
  selectScope(ALL_SHARED_NODE);
  preview.value = true;
}
function revealScope(code: string) {
  treeKeyword.value = "";
  const path = businessNodePath(nodes.value, code);
  expandedNodeCodes.value = [...new Set([...expandedNodeCodes.value, ...path.slice(0, -1).map(node => node.code)])];
  selectScope(code);
  nextTick(() => treePanel.value?.querySelector<HTMLElement>(`[data-code="${code}"]`)?.scrollIntoView?.({ block: "nearest" }));
}
const treePanel = ref<HTMLElement>();
function locateChannel(id: number) {
  if (!directory.value) return;
  revealScope(bindingNodeCode(id) || UNASSIGNED_NODE);
  const index = currentScopeChannels.value.findIndex(row => row.sourceChannelId === id);
  if (index < 0) return;
  channelPage.value = Math.floor(index / channelPageSize.value) + 1;
  nextTick(() => listPanel.value?.querySelector<HTMLElement>(`.channel-row-${id} .row-info`)?.focus());
}
function publication(row: CascadeChannelProjection) {
  return pendingIds.value.has(row.sourceChannelId) ? "保存后生成发布编号" : row.publishedChannelId;
}
function filterChannels(source: CascadeChannelProjection[], query: string) {
  const normalized = query.trim().toLocaleLowerCase();
  if (!normalized) return source;
  return source.filter(item =>
    `${item.name} ${item.sourceChannelId} ${item.publishedChannelId} ${sourceCodes.value[item.sourceChannelId] || ""}`
      .toLocaleLowerCase()
      .includes(normalized)
  );
}

function toggleChannelSelection(channelId: number) {
  selectedChannelIds.value = selectedChannelIds.value.includes(channelId)
    ? selectedChannelIds.value.filter(id => id !== channelId)
    : [...selectedChannelIds.value, channelId];
}

function toggleVisibleSelection(rows: CascadeChannelProjection[]) {
  const ids = rows.map(item => item.sourceChannelId);
  const allSelected = ids.length > 0 && ids.every(id => selectedChannelIds.value.includes(id));
  selectedChannelIds.value = allSelected
    ? selectedChannelIds.value.filter(id => !ids.includes(id))
    : [...new Set([...selectedChannelIds.value, ...ids])];
}

function applyChannelPicker(rows: CascadeChannelProjection[]) {
  if (!props.canWrite || saving.value || (directory.value && !targetCode.value)) return;
  const active = new Set(allSharedRows.value.map(row => row.sourceChannelId));
  const additions = new Map<number, CascadeChannelProjection>();
  for (const row of rows) {
    if (!active.has(row.sourceChannelId))
      additions.set(row.sourceChannelId, { ...(originalById.value.get(row.sourceChannelId) || row), active: true });
  }
  if (!additions.size) return;
  const next = [...additions.values(), ...channels.value.filter(row => !additions.has(row.sourceChannelId))];
  if (targetCode.value) {
    const result = assignBusinessBindings(nodes.value, bindings.value, next, [...additions.keys()], targetCode.value);
    if (result.errors.length) {
      validationError.value = result.errors[0];
      return;
    }
    bindings.value = result.bindings;
  } else {
    const restored =
      snapshot.value?.bindings.filter(
        binding =>
          additions.has(binding.sourceChannelId) &&
          !bindingById.value.has(binding.sourceChannelId) &&
          nodes.value.some(node => node.code === binding.nodeCode)
      ) || [];
    bindings.value.push(...restored);
  }
  channels.value = next;
  selectScope(selectedNodeCode.value);
  if (listPanel.value) listPanel.value.scrollTop = 0;
  validationError.value = "";
}

/**
 * 批量移动：弹窗选择并确认目标后更新草稿，保存时再提交。
 * ⛔ 归属落库前必须过 `assignBusinessBindings` 校验：它可能因为"目标是业务根"之类的规则报错，
 *   报错时只把错误挂到页面顶部，**不能**把 `bindings` 改坏。
 */
function prepareMove(channelIds: number[]) {
  if (!channelIds.length || !props.canWrite || saving.value || !organizationNodes.value.length) return;
  moveDialog.channelIds = [...channelIds];
  moveDialog.targetCode = "";
  moveDialog.visible = true;
}

function submitMove() {
  if (!props.canWrite || saving.value || !moveDialog.targetCode) return;
  const result = assignBusinessBindings(
    nodes.value,
    bindings.value,
    channels.value,
    moveDialog.channelIds,
    moveDialog.targetCode
  );
  if (result.errors.length) {
    validationError.value = result.errors[0];
    return;
  }
  bindings.value = result.bindings;
  revealScope(moveDialog.targetCode);
  selectedChannelIds.value = [];
  moveDialog.visible = false;
  validationError.value = "";
  if (!revisionConflict.value && !resourceSyncPending.value) saveError.value = "";
}

function moveOut(channelIds: number[]) {
  if (!props.canWrite || saving.value || !channelIds.length) return;
  bindings.value = removeBusinessBindings(bindings.value, channelIds);
  selectedChannelIds.value = [];
  validationError.value = "";
  if (!revisionConflict.value && !resourceSyncPending.value) saveError.value = "";
}

/**
 * 取消共享 —— confirm 确认后**只改草稿**（真正停止共享要等保存），所以确认键文案明说"加入草稿"。
 */
function requestUnshare(channelIds: number[]) {
  if (!props.canWrite || saving.value) return;
  const activeIds = new Set(channels.value.map(channel => channel.sourceChannelId));
  const ids = [...new Set(channelIds)].filter(id => activeIds.has(id) && !unshareChannelIds.value.includes(id));
  if (!ids.length) return;
  if (ids.every(id => pendingIds.value.has(id))) {
    confirmUnshare(ids);
    return;
  }
  Modal.confirm({
    title: "取消共享",
    content: `保存后停止向该上级共享 ${ids.length} 路通道，并移除其业务归属，不影响本地通道。`,
    okText: "加入取消共享草稿",
    cancelText: "保留共享",
    okButtonProps: { status: "danger" },
    onOk: () => confirmUnshare(ids)
  });
}

function confirmUnshare(ids: number[]) {
  const target = new Set(ids);
  bindings.value = bindings.value.filter(binding => !target.has(binding.sourceChannelId));
  channels.value = channels.value.filter(channel => !target.has(channel.sourceChannelId));
  selectedChannelIds.value = selectedChannelIds.value.filter(id => !target.has(id));
  if (!allSharedRows.value.length) selectScope(directory.value ? defaultScope() : ALL_SHARED_NODE);
  validationError.value = "";
}

/**
 * 「有未保存修改」confirm 弹窗（2026-10-15 老板要求：页面内嵌的确认条一律改成 confirm 组件）。
 *
 * 离开时可继续编辑、放弃草稿，或保存后继续原动作。
 */
function confirmExit(action: "close" | "route") {
  pendingExit.value = action;
  const dialog = Modal.confirm({
    title: "有未保存修改",
    width: "min(520px, calc(100vw - 32px))",
    content: "当前有未保存修改。可以保存后离开、放弃本次修改，或继续编辑。",
    okText: "保存并离开",
    cancelText: "继续编辑",
    onOk: () => saveAndExit(),
    onCancel: () => abortExit(),
    footer: () => [
      h(
        AButton,
        {
          onClick: () => {
            dialog.close();
            abortExit();
          }
        },
        () => "继续编辑"
      ),
      h(
        AButton,
        {
          type: "outline",
          status: "warning",
          "data-action": "discard-and-leave",
          onClick: () => {
            dialog.close();
            discardAndExit();
          }
        },
        () => "放弃并离开"
      ),
      h(
        AButton,
        {
          type: "primary",
          onClick: () => {
            dialog.close();
            void saveAndExit();
          }
        },
        () => "保存并离开"
      )
    ]
  });
}

const nodeChanges = computed(() => {
  const original = new Map(snapshot.value?.nodes.map(node => [node.code, node]));
  const result: string[] = [];
  for (const node of nodes.value) {
    const before = original.get(node.code);
    if (!before) result.push(`新建目录：${nodePath(node.code)}`);
    else if (before.name !== node.name || before.parentCode !== node.parentCode)
      result.push(`调整目录：${formatBusinessNodePath(snapshot.value!.nodes, node.code)} → ${nodePath(node.code)}`);
    original.delete(node.code);
  }
  for (const node of original.values()) result.push(`删除目录：${formatBusinessNodePath(snapshot.value!.nodes, node.code)}`);
  return result;
});
const reassigned = computed(() => {
  const original = new Map(snapshot.value?.bindings.map(binding => [binding.sourceChannelId, binding.nodeCode]));
  return allSharedRows.value.filter(
    row =>
      !pendingIds.value.has(row.sourceChannelId) &&
      (original.get(row.sourceChannelId) || "") !== bindingNodeCode(row.sourceChannelId)
  );
});
const changeSummary = computed(() =>
  [
    pendingIds.value.size && `新增 ${pendingIds.value.size} 路`,
    unshareChannelIds.value.length && `移除 ${unshareChannelIds.value.length} 路`,
    reassigned.value.length && `调整归属 ${reassigned.value.length} 路`,
    nodeChanges.value.length && `目录变更 ${nodeChanges.value.length} 项`,
    modeChanged.value && "切换共享方式"
  ]
    .filter(Boolean)
    .join(" · ")
);
const changeLines = computed(() => [
  ...(modeChanged.value ? [directory.value ? "改为按目录共享" : "改为按通道共享，保留目录归属"] : []),
  ...nodeChanges.value,
  ...allSharedRows.value
    .filter(row => pendingIds.value.has(row.sourceChannelId))
    .map(row => `新增：${row.name}${directory.value ? " → " + channelBindingPath(row.sourceChannelId) : ""}`),
  ...unshareChannelIds.value.map(id => `取消共享：${originalById.value.get(id)?.name}`),
  ...reassigned.value.map(row => `调整归属：${row.name} → ${channelBindingPath(row.sourceChannelId)}`)
]);
function requestDiscard() {
  if (saving.value || !dirty.value) return;
  Modal.confirm({
    title: "撤销修改",
    content: "将恢复到上次保存的共享清单、目录和共享方式。",
    okText: "撤销修改",
    cancelText: "继续编辑",
    onOk: discardAndExit
  });
}

function discardAndExit() {
  const action = pendingExit.value;
  if (!snapshot.value) return;
  nodes.value = snapshot.value.nodes.map(node => ({ ...node }));
  bindings.value = snapshot.value.bindings.map(binding => ({ ...binding }));
  channels.value = baselineChannels.value.map(channel => ({ ...channel }));
  sharingMode.value = publishGroup.value ? "directory" : "channel";
  directoryScopeCode.value = defaultScope();
  selectScope(sharingMode.value === "directory" ? directoryScopeCode.value : ALL_SHARED_NODE);
  validationError.value = "";
  if (!resourceSyncPending.value && !revisionConflict.value) saveError.value = "";
  continuePendingAction(action);
}

function beginExit(action: "close") {
  if (saving.value) return;
  if (dirty.value) {
    confirmExit(action);
    return;
  }
  continuePendingAction(action);
}

function requestExit(): Promise<boolean> {
  if (saving.value) return Promise.resolve(false);
  if (!dirty.value) return Promise.resolve(true);
  return new Promise(resolve => {
    exitResolver = resolve;
    confirmExit("route");
  });
}

/** 用户在弹窗里选了"继续编辑"（或点了 ×）⇒ 什么都不做地留下。 */
function abortExit() {
  if (pendingExit.value === "route") exitResolver?.(false);
  exitResolver = null;
  pendingExit.value = "";
}

function continuePendingAction(action: "close" | "route" | "") {
  pendingExit.value = "";
  if (action === "close") emit("update:visible", false);
  else if (action === "route") exitResolver?.(true);
  exitResolver = null;
}

async function saveAndExit() {
  // 保存失败就留在页面上（错误已显示在页面顶部），此时**不能**清掉 pendingExit 之外的草稿状态
  if (!(await save())) {
    abortExit();
    return;
  }
  continuePendingAction(pendingExit.value);
}

async function confirmPushCatalog() {
  if (!props.canWrite || dirty.value || saving.value || resourceSyncPending.value) return;
  if (!platformEnabled.value) {
    Message.warning("上级平台已停用，启用后才能推送目录。");
    return;
  }
  Modal.confirm({
    title: "推送上级平台目录",
    content: `${publishGroup.value ? "将推送该上级的完整目录。" : "业务分组发布已关闭，本次不会包含业务分组。"}此操作不会确认上级已展示。`,
    okText: "推送目录",
    cancelText: "取消",
    onOk: async () => {
      try {
        const response: any = await pushCascadeCatalog(props.platformId);
        const result = unwrap<{ items: number; batches: number }>(response);
        Message.success(`目录推送请求已完成：${result.items ?? 0} 项，${result.batches ?? 0} 批。此结果不代表上级已展示。`);
      } catch (error: any) {
        Message.error(`目录推送失败：${requestErrorMessage(error) || "请稍后重试"}`);
      }
    }
  });
}

async function save(): Promise<boolean> {
  if (!snapshot.value || !props.canWrite || saving.value || revisionConflict.value) return false;
  const targetPlatformId = props.platformId;
  const requestSequence = loadSequence;
  const errors = businessNodeErrors(nodes.value, bindings.value, channels.value, reservedCodes());
  if (errors.length) {
    validationError.value = errors[0];
    return false;
  }
  if (modeChanged.value && !props.canManage) {
    validationError.value = "当前账号没有切换共享方式的管理权限。";
    return false;
  }
  if (sharingMode.value === "directory") {
    if (!nodes.value.some(node => node.kind === "group")) {
      validationError.value = "按照目录共享前，请先新建业务根和虚拟组织。";
      return false;
    }
  }
  saving.value = true;
  saveError.value = "";
  validationError.value = "";
  try {
    const result = unwrap<CascadeBusinessGroup>(
      await replaceCascadeBusinessGroup(targetPlatformId, {
        nodes: nodes.value.map(node => ({ ...node })),
        bindings: bindings.value.map(binding => ({ ...binding })),
        expectedProjectionRevision: snapshot.value.revision,
        expectedConfigRevision: configRevision.value,
        publishGroup: sharingMode.value === "directory",
        resourceChanges: { ...resourceChanges.value }
      })
    );
    if (
      !props.visible ||
      requestSequence !== loadSequence ||
      targetPlatformId !== props.platformId ||
      result.platformId !== targetPlatformId
    )
      return false;
    snapshot.value = result;
    publishGroup.value = result.publishGroup ?? publishGroup.value;
    configRevision.value = result.configRevision ?? configRevision.value;
    if (platformState.value) {
      platformState.value = {
        ...platformState.value,
        publishGroup: publishGroup.value,
        configRevision: configRevision.value
      };
      emit("publishGroupUpdated", platformState.value);
    }
    sharingMode.value = publishGroup.value ? "directory" : "channel";
    nodes.value = result.nodes.map(node => ({ ...node }));
    bindings.value = result.bindings.map(binding => ({ ...binding }));
    channels.value = result.channels.map(channel => ({ ...channel }));
    revisionSaved.value = true;
    selectedChannelIds.value = [];
    if (selectedNodeCode.value !== ALL_SHARED_NODE && selectedNodeCode.value !== UNASSIGNED_NODE && !selectedNode.value)
      selectScope(defaultScope());
    emit("saved", result);
    resourceSyncPending.value = result.runtimeSynced === false;
    if (resourceSyncPending.value) {
      saveError.value = `共享与目录已保存，但运行时同步失败：${result.warning || "请稍后重试资源同步"}`;
      // 数据已经存下了，但运行时没同步上 ⇒ 视为"没能干净地离开"，把 route 守卫退回 false 并留在页面上
      abortExit();
      return false;
    }
    Message.success("共享与目录配置已保存；可按需推送平台目录。");
    return true;
  } catch (error: any) {
    if (!props.visible || requestSequence !== loadSequence || targetPlatformId !== props.platformId) return false;
    const message = requestErrorMessage(error);
    const isConflict =
      error?.response?.status === 409 || message.toLowerCase().includes("revision conflict") || message.includes("资源状态冲突");
    if (isConflict) {
      revisionConflict.value = true;
      saveError.value = "数据已被其他操作修改，当前草稿已保留。请重新读取最新目录后再决定如何调整。";
    } else if (message) {
      saveError.value = `${message}（当前草稿已保留）`;
    } else {
      saveError.value = "共享与目录保存失败，当前草稿已保留。";
    }
    return false;
  } finally {
    if (requestSequence === loadSequence) saving.value = false;
  }
}

/** 版本冲突时工具栏那颗 `重新读取最新目录` —— 会丢草稿，所以先 confirm。 */
function requestReloadLatest() {
  Modal.confirm({
    title: "重新读取最新目录",
    content: "重新读取将放弃当前草稿，是否继续？",
    okText: "放弃草稿并重载",
    cancelText: "继续编辑",
    okButtonProps: { status: "warning" },
    onOk: () => reloadLatest()
  });
}

async function reloadLatest() {
  const selectedCode = selectedNodeCode.value;
  await load();
  if (nodes.value.some(node => node.code === selectedCode)) selectedNodeCode.value = selectedCode;
}

function allowBrowserLeave(event: BeforeUnloadEvent) {
  if (!dirty.value) return;
  event.preventDefault();
  event.returnValue = "";
}

watch(
  () => [props.visible, props.platformId, props.refreshKey] as const,
  ([visible]) => {
    if (visible) void load();
    else reset();
  },
  { immediate: true }
);

onMounted(() => window.addEventListener("beforeunload", allowBrowserLeave));
onUnmounted(() => window.removeEventListener("beforeunload", allowBrowserLeave));
defineExpose({ requestExit });
</script>

<style scoped>
.business-group-manager {
  --line: var(--uvp-panel-border);
  --brand: var(--uvp-brand);
  --muted: var(--uvp-text-tertiary);

  gap: 14px;
  font-size: 13px;
  color: var(--uvp-text-primary);
}
.business-group-workspace :deep(.arco-input-wrapper) {
  color: var(--uvp-text-primary);
  background: var(--uvp-dialog-control-bg);
  border-color: var(--uvp-dialog-border);
  border-radius: 8px;
}
.business-group-workspace :deep(.arco-input-wrapper:hover),
.business-group-workspace :deep(.arco-input-wrapper.arco-input-focus) {
  border-color: var(--brand);
}
.business-group-workspace :deep(.arco-empty-description),
.business-group-workspace :deep(.arco-badge-status-text),
.business-group-workspace :deep(.arco-checkbox-label) {
  color: var(--uvp-text-secondary);
}
.business-group-manager,
.business-group-content,
.business-group-detail {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
}
.business-group-toolbar,
.identity > div,
.business-group-sharing-tabs span,
.business-group-footer,
.business-group-footer > span,
.footer-actions,
.pane-title,
.scope-bar,
.shared-row,
.batch {
  display: flex;
  gap: 9px;
  align-items: center;
}
.business-group-toolbar {
  flex: none;
  gap: 12px;
}
.identity {
  flex: 1 0 215px;
  min-width: 0;
}
.identity h2,
.row-info strong,
.row-info small,
.scope-bar strong {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.identity h2 {
  margin: 0;
  font-size: 18px;
  font-weight: 600;
}
.identity code {
  display: block;
  margin-top: 5px;
  font-size: 12px;
  color: var(--muted);
}
.business-group-sharing-tabs {
  flex: none;
  padding: 4px;
  background: var(--uvp-bg-secondary);
  border-radius: 9px;
}
.business-group-sharing-tabs :deep(.arco-tabs-nav)::before,
.business-group-sharing-tabs :deep(.arco-tabs-nav-ink),
.business-group-sharing-tabs :deep(.arco-tabs-content) {
  display: none;
}
.business-group-sharing-tabs :deep(.arco-tabs-tab) {
  padding: 0;
  margin: 0;
  color: var(--uvp-text-secondary);
  border-radius: 6px;
}
.business-group-sharing-tabs :deep(.arco-tabs-tab-active) {
  color: var(--uvp-brand-strong);
  background: var(--uvp-brand-soft);
}
.business-group-sharing-tabs span {
  gap: 6px;
  padding: 9px 14px;
  font-size: 13px;
  font-weight: 500;
}
.business-group-content {
  overflow: hidden;
  background: var(--uvp-panel-bg);
  border: 1px solid var(--line);
  border-radius: 12px;
}
.business-group-workspace {
  --color-text-4: var(--uvp-text-tertiary);

  display: grid;
  flex: 1;
  grid-template-rows: minmax(0, 1fr);
  grid-template-columns: minmax(0, 4fr) minmax(335px, 3fr);
  min-height: 0;
}
.business-group-workspace :deep(.arco-checkbox-icon) {
  --color-bg-2: var(--uvp-dialog-control-bg);
  --color-fill-3: color-mix(in srgb, var(--uvp-text-tertiary) 55%, var(--uvp-panel-border));
  --color-fill-4: var(--uvp-brand);
}
.business-group-workspace :deep(.arco-tag.arco-tag-checked.arco-tag-arcoblue) {
  color: var(--uvp-brand-strong);
  background: var(--uvp-brand-soft);
}
.business-group-detail {
  border-left: 1px solid var(--line);
}
.pane-title,
.filters,
.scope-bar,
.batch,
.shared-row,
.business-group-footer {
  flex: none;
  padding: 0 18px;
}
.pane-title {
  height: 56px;
  font-size: 15px;
  color: var(--brand);
}
.pane-title strong {
  font-weight: 600;
  color: var(--uvp-text-primary);
  white-space: nowrap;
}
.pane-action,
.footer-actions,
.node-count {
  margin-left: auto;
}
.business-group-tree-panel {
  display: flex;
  flex-direction: column;
  min-height: 0;
  max-height: 48%;
}
.business-group-tree-panel > .arco-input-wrapper {
  flex: none;
  width: auto;
  margin: 0 16px 6px;
}
.business-group-tree {
  min-height: 0;
  padding: 0 12px 8px;
  overflow: auto;
}
.business-group-tree :deep(.arco-tree-node-is-leaf .arco-tree-node-switcher-icon) {
  visibility: hidden;
}
.business-group-tree :deep(.arco-tree-node-selected .arco-tree-node-title) {
  color: var(--brand);
  background: var(--uvp-brand-soft);
}
.node-count,
.scope-bar > span,
.shared-row {
  font-size: 12px;
  color: var(--muted);
}
.unassigned {
  display: flex;
  flex: none;
  justify-content: flex-start;
  margin-inline: 12px;
}
.unassigned.active,
.shared-row:focus-within {
  background: var(--uvp-table-row-checked-bg);
}
.scope-bar,
.batch,
.filters {
  min-height: 42px;
  background: var(--uvp-table-header-bg);
  border-block: 1px solid var(--line);
}
.pane-action,
.scope-bar > span {
  flex: none;
}
.filters,
.batch {
  padding-block: 8px;
  border-top: none;
}
.filters {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 114px;
  gap: 9px;
  align-items: center;
}
.batch {
  flex-wrap: wrap;
  gap: 12px;
  font-size: 12px;
}
.batch .arco-link {
  font-size: 12px;
}
.business-group-channel-table {
  flex: 1;
  min-height: 0;
  overflow: auto;
}
.shared-row {
  min-height: 54px;
  background: var(--uvp-table-row-bg);
  border-bottom: 1px solid var(--line);
}
.shared-row:hover {
  background: var(--uvp-table-row-hover-bg);
}
.row-info {
  display: block;
  flex: 1;
  min-width: 0;
  color: var(--uvp-text-primary);
  text-align: left;
}
.row-info strong,
.row-info small {
  display: block;
  font-size: 13px;
  font-weight: 500;
}
.row-info small {
  margin-top: 4px;
  font-size: 12px;
  font-weight: 400;
  color: var(--muted);
}
.empty {
  box-sizing: border-box;
  display: flex;
  flex-direction: column;
  gap: 12px;
  align-items: center;
  justify-content: center;
  min-height: 100%;
  padding: 16px;
  color: var(--muted);
  text-align: center;
}
.empty img {
  width: 150px;
  height: auto;
}
.empty strong {
  font-size: 15px;
  color: var(--uvp-text-primary);
}
.empty p {
  margin: 8px 0;
  line-height: 1.8;
}
.business-group-tree-panel .empty {
  justify-content: flex-start;
  min-height: 0;
  overflow: auto;
}
.business-group-pagination {
  display: flex;
  flex: none;
  align-items: center;
  justify-content: flex-end;
  padding: 10px 16px;
}
.business-group-footer {
  box-sizing: border-box;
  flex-wrap: wrap;
  min-height: 70px;
  padding-block: 10px;
  color: var(--uvp-text-secondary);
  border-top: 1px solid var(--line);
}
.business-group-footer .changes {
  gap: 8px;
  text-align: left;
  overflow-wrap: anywhere;
  white-space: normal;
}
.changes .arco-tag {
  flex: none;
}
.online {
  color: var(--uvp-success);
}
.business-group-node-form details label + label,
.business-group-node-form summary {
  margin-block: 10px;
  cursor: pointer;
}
.channel-detail {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  gap: 14px;
}
.channel-detail dd {
  margin: 0;
  overflow-wrap: anywhere;
}
.channel-detail dt {
  color: var(--uvp-text-tertiary);
}
.change-list {
  max-height: 55vh;
  overflow: auto;
  overflow-wrap: anywhere;
}

@media (width <= 850px) {
  .business-group-workspace {
    display: flex;
    flex-direction: column;
    overflow: auto;
  }
  .business-group-workspace > :first-child {
    flex: none;
    height: 540px;
  }
  .business-group-detail {
    flex: none;
    height: 440px;
    border-top: 1px solid var(--line);
    border-left: none;
  }
  .directory .business-group-detail {
    order: -1;
    height: 510px;
    border-top: none;
    border-bottom: 1px solid var(--line);
  }
  .business-group-toolbar {
    flex-wrap: wrap;
  }
  .business-group-footer {
    gap: 8px;
    min-height: 0;
  }
}

@media (width <= 560px) {
  .identity {
    flex-basis: calc(100% - 48px);
  }
  .business-group-manager {
    gap: 10px;
  }
  .business-group-sharing-tabs {
    margin-inline: auto;
  }
  .pane-title,
  .scope-bar,
  .shared-row,
  .filters,
  .batch,
  .business-group-footer {
    gap: 6px;
    padding-inline: 10px;
  }
  .business-group-footer .changes {
    font-size: 12px;
  }
  .business-group-footer .footer-actions {
    gap: 4px;
  }
  .business-group-sharing-tabs span {
    padding: 8px 11px;
  }
}

/**
 * 行背景左边缘与搜索框左边缘对齐（2026-10-15 老板要求「参照设备列表那棵树，左边和输入框对齐」）。
 *
 * ⛔ 问题出在 Arco 的行结构：`[缩进 indent][展开箭头 switcher][标题块 title]` 是**三个平级兄弟**，
 *   而 `block-node` 让 title 撑满整行 ⇒ 高亮背景块只能从**箭头右边**开始，
 *   比搜索框左边缘整整右了 23px（真机 1440：搜索框 308 / 根节点 title 331）。
 *   设备权限工作台那棵树没开 `block-node`、背景只有内容宽，所以看不出这个毛病；
 *   我们这棵必须保留整行背景（三颗行内按钮要钉在行尾），只能反过来把背景块**拉出去**。
 *
 * ⛔ 两条声明必须成对，且**和恒为 2px**（现在是 `-27px + 29px`；原态是 Arco 自带的 `-4px + 6px`）：
 *   `margin-left` 把背景块左移 23px 去贴搜索框，`padding-left` 再把内容补回同样的 23px ⇒
 *   图标 / 名字 / 计数 / 按钮**一个像素都不动**（真机实测图标恒在 337，改前改后一致）。
 *   只改其中一条 = 整行内容跟着漂（试过不加 padding-left：图标从 337 跑到 314）。
 *
 * ⛔ `.arco-tree-node-switcher` 那条**不是**可选的观感修饰：背景块左移之后正好压住箭头，
 *   而 title 在 DOM 里排在 switcher 后面（同层绘制在后 = 盖在上面）⇒ 不加 `position: relative; z-index`
 *   的话，点在箭头上的鼠标事件会被 title 吃掉，**展开 / 折叠直接点不动**，只剩点标题选中。
 */
.business-group-tree :deep(.arco-tree-node-title) {
  padding-left: 29px;
  margin-left: -27px;
  border-radius: 6px;
}
.business-group-tree :deep(.arco-tree-node-switcher) {
  position: relative;
  z-index: 1;
}

/**
 * ⛔ 想让三颗按钮**统一钉在行尾**，必须把 Arco 自己套的两层容器都松开 —— 少一层都不行：
 *   ① `.arco-tree-node-title-text`：`#title` 插槽外面还有这一层，默认只有内容那么宽 ⇒
 *      我们的 `width: 100%` 只能拿到**它**的宽度，于是每行各按名字长短给自己对齐，
 *      按钮左一个右一个（真机量到 groupRight = 492 / 503 / 561）。
 *      给它 `flex: 1` 才会吃满整行，配合按钮那侧的 `margin-left: auto` 贴到行尾。
 *   ② `.arco-tree-node-title-block`：`flex: 1` 却没配 `min-width: 0` ⇒ 它的自动最小尺寸 =
 *      内容的 min-content = 名字整行宽（`white-space: nowrap`，`overflow: hidden` 改不了**固有宽度**）
 *      ⇒ 名字一长整行撑出面板、按钮被推到可视区外（真机量到 `rightGap = -237px`，按钮完全看不见）。
 *   两条都补上，才是「名字压出省略号 + 按钮钉在行尾」。（`:deep(.arco-tree-*)` 在本仓有先例：
 *   `device-assignment` / `select-department`。）
 */
.business-group-tree :deep(.arco-tree-node-title-block),
.business-group-tree :deep(.arco-tree-node-title-text) {
  min-width: 0;
}
.business-group-tree :deep(.arco-tree-node-title-text) {
  flex: 1;
}

/**
 * ⛔ 别删 `min-width: 0`：它是名字能被压出省略号的前提（见上面 ①②）。
 */
.business-group-tree-title {
  display: flex;
  gap: 8px;
  align-items: center;
  width: 100%;
  min-width: 0;
  min-height: 30px;
  font-size: 13px;
}

/**
 * 节点图标（2026-10-14）：业务根 = 橙，虚拟组织 = 青。
 * 两个颜色直接沿用 `device-assignment` 部门树的 `--branch` / `--leaf`，同级三棵树保持同一套观感。
 * ⛔ **不要**给这里加 `:deep()`：图标是同一个模板渲染出的元素，scoped 属性本来就落在 svg 上，
 *   套 `:deep()` 反倒把特异性抬上去、压过下面那条"悬停/选中走品牌色"的规则。
 * ⛔ 颜色必须比全局 `.uvp-tree-node-icon`（默认灰）特异性高，否则两类节点全是灰的。
 */
.business-group-tree-icon {
  flex: none;
}
.business-group-tree-icon--group {
  color: #c47a18;
}
.business-group-tree-icon--organization {
  color: #0f8b83;
}

/** 悬停 / 选中统一走品牌色 —— 与全局 `.uvp-tree-node-icon` 的三态保持一致（这里只是把特异性补回来）。 */
.business-group-tree :deep(.arco-tree-node-title:hover .business-group-tree-icon),
.business-group-tree :deep(.arco-tree-node-selected .business-group-tree-icon) {
  color: var(--uvp-brand-strong);
}

/**
 * 暗色：两个色在深底上偏闷，各提亮一档。
 * ⛔ 必须有这两条 —— 全局暗色兜底 `body[arco-theme="dark"] .uvp-tree-node-icon` 会把两个修饰类一起盖成灰；
 *   同时它们的特异性要**低于**上面那条悬停/选中规则，暗色下选中才仍然会变品牌色。
 * ⛔⛔ `:global(...)` 必须把**整段选择器**包进去。只让它包住 `body[arco-theme="dark"]`、后面接着写
 *   `.foo :deep(.bar) { … }`（本仓另外几个面板就是这么写的），会被 scoped 编译器**悄悄截断**成
 *   `body[arco-theme="dark"] { … }` —— 后半截选择器整个丢掉，规则与声明全挂在 `<body>` 上
 *   （真机 `document.styleSheets` 里就是这条），看起来"写了暗色适配"、实际一个像素都不生效，
 *   而且**不会报任何错**（2026-10-14 真机抓到的）。
 */
:global(body[arco-theme="dark"] .business-group-tree .business-group-tree-icon--group) {
  color: #e0a355;
}
:global(body[arco-theme="dark"] .business-group-tree .business-group-tree-icon--organization) {
  color: #3fb3a8;
}
.business-group-tree-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/** 计数标签不参与伸缩：否则名字一长，先被挤扁的是它，数字会折行。 */
.business-group-tree-title > .node-count {
  flex: none;
}

/**
 * 树节点上的行内操作按钮：**常显**（2026-10-14 老板要求「需要本身就显示不要悬浮出现」）。
 * ⛔ 别再改回「`opacity: 0` + `:hover` 显形」那套：藏起来的按钮等于告诉用户"这一行没有操作"，
 *   而树的右键菜单本来就不显眼，两个入口都藏着就没人找得到。
 * 计数的自动外边距把按钮推到行尾，`flex: none` 防止名称一长就被挤没。
 * ⚠️ 名字能不能压出省略号**不取决于这里**（别以为写了 `flex: none` 就万事大吉）——
 *   真正卡住宽度的是上面 `title-block` 缺的那个 `min-width: 0`。
 */
.business-group-tree-buttons {
  display: inline-flex;
  flex: none;
  gap: 2px;
  align-items: center;
}
.business-group-tree-button {
  flex: none;
}
:global(body[arco-theme="dark"] .business-group-tree .business-group-tree-button) {
  --uvp-btn-danger-soft-bg: transparent;
  --uvp-btn-danger-soft-border: transparent;
  --uvp-btn-danger-soft-text: #ff829a;

  color: var(--uvp-text-secondary);
}
:global(body[arco-theme="dark"] .business-group-tree-panel [data-action="add-first-level"]:enabled),
:global(body[arco-theme="dark"] .business-group-tree-button[data-action="add-organization"]:enabled) {
  color: var(--uvp-btn-success-ink);
}
:global(body[arco-theme="dark"] .business-group-tree-button[data-action="edit-organization"]:enabled) {
  color: #ffda62;
}
:global(body[arco-theme="dark"] .business-group-tree-button.arco-btn-status-danger:enabled) {
  color: var(--uvp-btn-danger-soft-text);
}
:global(body[arco-theme="dark"] .business-group-tree .business-group-tree-button:enabled) {
  font-size: 15px;
  background: color-mix(in srgb, currentColor 10%, transparent);
}
:global(body[arco-theme="dark"] .business-group-tree .business-group-tree-button:enabled:is(:hover, :focus-visible)) {
  background: color-mix(in srgb, currentColor 22%, transparent);
}
:global(body[arco-theme="dark"] .business-group-workspace.directory .scope-bar .pane-action),
:global(body[arco-theme="dark"] .business-group-workspace.directory .uvp-table-action--assign:not(.arco-link-disabled)) {
  color: var(--uvp-btn-sky-text);
}
.business-group-node-form {
  display: grid;
  gap: 16px;
}
.business-group-node-form > .arco-form-item {
  margin-bottom: 0;
}
.business-group-node-form > label,
.business-group-node-form details label {
  display: grid;
  gap: 8px;
  min-width: 0;
}
.business-group-node-form > label > span:first-child,
.business-group-node-form details label > span:first-child {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 13px;
}
.business-group-node-form small {
  color: var(--uvp-text-tertiary);
}
.business-group-node-form__error {
  margin: 0;
  font-size: 12px;
  color: var(--uvp-danger);
}
</style>
