<template>
  <div class="snow-page cascade-page">
    <div class="snow-inner uvp-page-shell-flat cascade-shell">
      <a-alert v-if="!canView" type="warning" class="cascade-alert"> 无权查看国标级联，请联系管理员分配查看权限。 </a-alert>

      <template v-else>
        <section class="cascade-summary" aria-label="级联平台摘要">
          <article class="cascade-summary-card">
            <span class="cascade-summary-card__icon is-brand"><Building2 :size="19" /></span>
            <div class="cascade-summary-card__content">
              <strong>{{ platforms.length }}</strong>
              <span>平台总数</span>
            </div>
          </article>
          <article class="cascade-summary-card">
            <span class="cascade-summary-card__icon is-enabled"><CircleCheck :size="19" /></span>
            <div class="cascade-summary-card__content">
              <strong>{{ summary.enabled }}</strong>
              <span>已启用</span>
            </div>
          </article>
          <article class="cascade-summary-card">
            <span class="cascade-summary-card__icon is-online"><RadioTower :size="19" /></span>
            <div class="cascade-summary-card__content">
              <strong class="is-online">{{ summary.online }}</strong>
              <span>在线</span>
            </div>
          </article>
          <article class="cascade-summary-card">
            <span class="cascade-summary-card__icon is-attention"><TriangleAlert :size="19" /></span>
            <div class="cascade-summary-card__content">
              <strong :class="{ 'is-attention': summary.attention > 0 }">{{ summary.attention }}</strong>
              <span>需关注</span>
            </div>
          </article>
        </section>

        <a-alert v-if="errorMessage" type="error" class="cascade-alert">{{ errorMessage }}</a-alert>

        <s-layout-search class="cascade-search-panel">
          <template #fields>
            <a-input-search v-model="keyword" allow-clear placeholder="平台名称 / 编码 / 地址" class="cascade-search" />
            <div class="cascade-status-filter" :class="{ 'is-all': statusFilter === 'all' }">
              <a-select v-model="statusFilter">
                <a-option value="all">全部状态</a-option>
                <a-option value="online">在线</a-option>
                <a-option value="offline">离线</a-option>
                <a-option value="disabled">已停用</a-option>
              </a-select>
            </div>
          </template>
          <template #actions>
            <div class="cascade-search-actions">
              <a-button
                class="uvp-page-action-btn uvp-refresh-btn"
                :title="`自动刷新倒计时 ${autoRefreshCountdown} 秒`"
                @click="refresh"
              >
                <template #icon><RefreshCw :size="15" /></template>
                刷新 <span class="refresh-countdown">{{ autoRefreshCountdown }}s</span>
              </a-button>
              <a-button class="uvp-page-action-btn" data-action="quick-access" :disabled="!canManage" @click="openQuickAccess">
                <template #icon><Link2 :size="15" /></template>
                快速接入
              </a-button>
              <a-button class="uvp-page-action-btn uvp-create-btn" type="primary" :disabled="!canManage" @click="openCreate">
                <template #icon><Plus :size="15" /></template>
                新增上级
              </a-button>
            </div>
          </template>
        </s-layout-search>

        <a-table
          class="uvp-data-table cascade-table"
          row-key="id"
          :data="filteredPlatforms"
          :bordered="false"
          :pagination="false"
          :scroll="{ x: '100%', minWidth: 2020 }"
        >
          <template #columns>
            <a-table-column title="上级平台" :width="230">
              <template #cell="{ record }">
                <div class="entity-cell">
                  <strong>{{ record.name }}</strong>
                  <code>{{ record.upstreamServerId }}</code>
                  <small class="entity-cell__endpoint"
                    >{{ record.host }}:{{ record.port }}{{ record.transport ? " · " + record.transport : "" }}</small
                  >
                  <a-tag v-if="record.credentialNeedsReset" color="orange">需重新填写认证密码</a-tag>
                </div>
              </template>
            </a-table-column>
            <a-table-column title="本平台身份" :width="200">
              <template #cell="{ record }">
                <div class="entity-cell">
                  <code>{{ record.localDeviceId }}</code
                  ><small>{{ record.localSipIp }}:{{ record.localSipPort }}</small>
                </div>
              </template>
            </a-table-column>
            <a-table-column title="共享通道" :width="150">
              <template #cell="{ record }">
                <a-link class="shared-channels-link" :disabled="!canView" @click="openSharedDirectory(record)">
                  <ListVideo :size="14" />
                  <span>{{ sharedSummary(record.id) }}</span>
                </a-link>
              </template>
            </a-table-column>
            <a-table-column title="运行状态" :width="100">
              <template #cell="{ record }">
                <a-tooltip :content="cascadeStatus(record).detail">
                  <a-tag :color="cascadeStatus(record).color">{{ cascadeStatus(record).label }}</a-tag>
                </a-tooltip>
              </template>
            </a-table-column>
            <a-table-column title="启用" :width="86" align="center">
              <template #cell="{ record }">
                <a-tooltip :content="record.enabled ? '已启用，向上级保持注册；关闭即注销' : '已停用，开启后向上级发起注册'">
                  <a-switch
                    :model-value="record.enabled"
                    :loading="actionId === record.id"
                    :disabled="!canEnable"
                    @change="(value: boolean | string | number) => toggleEnabled(record, Boolean(value))"
                  />
                </a-tooltip>
              </template>
            </a-table-column>
            <a-table-column title="上级订阅" :width="280">
              <template #cell="{ record }">
                <UpstreamSubscriptions :subscriptions="record.subscriptions" :stale="Boolean(errorMessage)" />
              </template>
            </a-table-column>
            <a-table-column title="注册 / 心跳周期（秒）" :width="170">
              <template #cell="{ record }">{{ cascadeCycleLabel(record) }}</template>
            </a-table-column>
            <a-table-column title="协议" :width="112">
              <template #cell="{ record }">
                <div class="entity-cell">
                  <span>GB/T {{ record.effectiveVersion || "2016" }}</span
                  ><small>{{ profileLabel(record.profileOverride) }}</small>
                </div>
              </template>
            </a-table-column>
            <a-table-column title="最近注册" :width="180">
              <template #cell="{ record }">{{ formatRelative(record.registerAt) }}</template>
            </a-table-column>
            <a-table-column title="最近心跳" :width="180">
              <template #cell="{ record }">{{ formatRelative(record.heartbeatAt) }}</template>
            </a-table-column>
            <a-table-column title="创建时间" :width="180">
              <template #cell="{ record }">{{ formatRelative(record.createdAt) }}</template>
            </a-table-column>
            <a-table-column title="修改时间" :width="180">
              <template #cell="{ record }">{{ formatRelative(record.updatedAt) }}</template>
            </a-table-column>
            <a-table-column title="操作" :width="340" align="center" :fixed="isMobile ? '' : 'right'">
              <template #cell="{ record }">
                <div class="uvp-table-actions cascade-actions">
                  <a-link
                    class="uvp-table-action uvp-table-action--assign"
                    data-action="shared-directory"
                    :disabled="!canView"
                    @click="openSharedDirectory(record)"
                    ><Building2 :size="14" />共享与目录</a-link
                  >
                  <a-link class="uvp-table-action uvp-table-action--edit" :disabled="!canManage" @click="openEdit(record)"
                    ><Settings2 :size="14" />编辑</a-link
                  >
                  <a-tooltip content="把当前共享给该上级的设备/通道目录主动报送一遍">
                    <a-link
                      class="uvp-table-action uvp-table-action--sync"
                      :disabled="!canShare || !record.enabled"
                      :loading="actionId === record.id"
                      @click="pushCatalog(record)"
                      ><Send :size="14" />推送</a-link
                    >
                  </a-tooltip>
                  <a-popconfirm
                    type="warning"
                    ok-text="删除"
                    cancel-text="取消"
                    :ok-button-props="{ status: 'danger' }"
                    :disabled="!canManage"
                    @ok="deletePlatform(record)"
                  >
                    <template #content>
                      <div class="uvp-confirm-title">删除上级平台？</div>
                      <div class="uvp-confirm-desc">将删除“{{ record.name }}”。存在活动媒体会话时服务端会拒绝删除。</div>
                    </template>
                    <a-link class="uvp-table-action uvp-table-action--delete" :disabled="!canManage"
                      ><Trash2 :size="14" />删除</a-link
                    >
                  </a-popconfirm>
                </div>
              </template>
            </a-table-column>
          </template>
          <template #empty><a-empty description="暂无符合条件的上级平台" /></template>
        </a-table>
      </template>
    </div>

    <a-modal
      v-model:visible="editorVisible"
      width="min(820px, calc(100vw - 24px))"
      modal-class="uvp-system-dialog cascade-platform-dialog"
      :mask-closable="!saving"
      :closable="!saving"
      :esc-to-close="!saving"
      unmount-on-close
    >
      <template #title>{{ editing ? "编辑上级平台" : quickMode ? "快速接入上级平台" : "新增上级平台" }}</template>
      <a-form :model="form" layout="vertical" class="cascade-form">
        <CascadeQuickAccess
          v-if="quickMode && editorVisible"
          :disabled="saving"
          @resolved="applyQuickAccess"
          @invalidated="invalidateQuickAccess"
          @busy="resolvingQuickAccess = $event"
        />
        <a-steps :current="editorStep" v-if="!quickMode || quickResolved" class="cascade-editor-steps">
          <a-step title="上级平台" /><a-step title="本平台身份" /><a-step title="注册与协议" /><a-step
            title="目录与发布"
          /><a-step title="完成确认" />
        </a-steps>
        <section v-show="editorStep === 1 && (!quickMode || quickResolved)" class="form-section">
          <div class="form-grid">
            <a-form-item label="平台名称" required :validate-status="fieldErrors.name ? 'error' : ''" :help="fieldErrors.name">
              <a-input v-model="form.name" maxlength="128" allow-clear @blur="touched.name = true" />
            </a-form-item>
            <a-form-item
              label="上级平台 ID"
              required
              :validate-status="fieldErrors.upstreamServerId ? 'error' : ''"
              :help="fieldErrors.upstreamServerId"
            >
              <a-input
                v-model="form.upstreamServerId"
                maxlength="20"
                allow-clear
                @input="updateUpstreamDomain"
                @blur="touched.upstreamServerId = true"
              >
                <template #suffix><s-counter-suffix :value="form.upstreamServerId.length" :total="20" /></template>
              </a-input>
            </a-form-item>
            <a-form-item
              label="上级域"
              required
              :validate-status="fieldErrors.upstreamDomain ? 'error' : ''"
              :help="fieldErrors.upstreamDomain"
            >
              <a-input v-model="form.upstreamDomain" maxlength="10" allow-clear @blur="touched.upstreamDomain = true">
                <template #suffix><s-counter-suffix :value="form.upstreamDomain.length" :total="10" /></template>
              </a-input>
            </a-form-item>
            <a-form-item label="上级地址" required :validate-status="fieldErrors.host ? 'error' : ''" :help="fieldErrors.host">
              <a-input v-model="form.host" placeholder="请输入 IPv4 或 IPv6 地址" allow-clear @blur="touched.host = true" />
            </a-form-item>
            <a-form-item label="上级端口" required>
              <s-number-field ref="portField" v-model="form.port" :min="1" :max="65535" required />
            </a-form-item>
            <a-form-item label="传输协议" required>
              <a-radio-group v-model="form.transport" type="button">
                <a-radio value="UDP">UDP</a-radio>
                <a-radio value="TCP">TCP</a-radio>
              </a-radio-group>
            </a-form-item>
            <a-form-item label="认证用户名">
              <a-input v-model="form.authUsername" maxlength="20" allow-clear>
                <template #suffix><s-counter-suffix :value="form.authUsername.length" :total="20" /></template>
              </a-input>
            </a-form-item>
            <a-form-item label="认证密码">
              <a-alert v-if="editing?.credentialNeedsReset" type="warning"
                >原认证密码无法读取，请重新填写上级平台提供的密码后保存。</a-alert
              >
              <a-input-password
                v-model="form.password"
                allow-clear
                autocomplete="new-password"
                :placeholder="editing?.hasPassword ? '留空则保持原密码' : '未配置可留空'"
              />
            </a-form-item>
          </div>
        </section>

        <section v-show="editorStep === 2" class="form-section">
          <div class="form-grid">
            <a-form-item
              label="本平台设备 ID"
              required
              :validate-status="fieldErrors.localDeviceId ? 'error' : ''"
              :help="fieldErrors.localDeviceId"
            >
              <a-input v-model="form.localDeviceId" maxlength="20" allow-clear @blur="touched.localDeviceId = true">
                <template #suffix><s-counter-suffix :value="form.localDeviceId.length" :total="20" /></template>
              </a-input>
            </a-form-item>
            <a-form-item
              label="本平台域"
              required
              :validate-status="fieldErrors.localDomain ? 'error' : ''"
              :help="fieldErrors.localDomain"
            >
              <a-input v-model="form.localDomain" maxlength="10" allow-clear @blur="touched.localDomain = true">
                <template #suffix><s-counter-suffix :value="form.localDomain.length" :total="10" /></template>
              </a-input>
            </a-form-item>
            <a-form-item
              label="本地 SIP 地址"
              required
              :validate-status="fieldErrors.localSipIp ? 'error' : ''"
              :help="fieldErrors.localSipIp"
            >
              <a-select
                v-model="form.localSipIp"
                :loading="networkLoading"
                allow-search
                allow-create
                placeholder="选择本机网卡或输入宣告地址"
                @blur="touched.localSipIp = true"
              >
                <a-option v-for="item in localSipAddresses" :key="item.ip" :value="item.ip" :label="item.ip">
                  {{ item.ip }} <span v-if="item.interfaceName">（{{ item.interfaceName }}）</span>
                  <a-tag v-if="item.recommended" size="small" color="green">推荐</a-tag>
                  <a-tag v-if="item.virtual" size="small">虚拟网卡</a-tag>
                </a-option>
              </a-select>
            </a-form-item>
            <a-form-item label="本地 SIP 端口" :help="localPortHint">
              <s-number-field :model-value="form.localSipPort" disabled :allow-clear="false" />
            </a-form-item>
          </div>
          <details ref="mediaSettings" class="media-settings" :open="!!editing?.mediaAdvertiseIp">
            <summary>
              高级配置
              <span>媒体服务地址 · {{ mediaMode === "auto" ? "跟随媒体服务配置" : form.mediaAdvertiseIp || "待填写" }}</span>
            </summary>
            <a-form-item
              label="媒体服务地址"
              :help="mediaMode === 'auto' ? '视频跟随媒体服务配置，语音广播使用本地 SIP 地址。' : ''"
            >
              <a-radio-group v-model="mediaMode">
                <a-radio value="auto">跟随媒体服务配置</a-radio>
                <a-radio value="manual">手动指定</a-radio>
              </a-radio-group>
            </a-form-item>
            <a-form-item
              v-if="mediaMode === 'manual'"
              label="媒体服务 IP"
              required
              :validate-status="fieldErrors.mediaAdvertiseIp ? 'error' : ''"
              :help="fieldErrors.mediaAdvertiseIp || '跨公网或多网卡部署时，填写上级平台可访问的本方媒体 IPv4 地址。'"
            >
              <a-input
                v-model="form.mediaAdvertiseIp"
                placeholder="例如 192.168.1.20"
                allow-clear
                @blur="touched.mediaAdvertiseIp = true"
              />
            </a-form-item>
          </details>
        </section>

        <section v-show="editorStep === 3" class="form-section">
          <div class="form-grid">
            <a-form-item label="协议版本"
              ><a-select v-model="form.profileOverride"
                ><a-option value="auto">自动协商</a-option><a-option value="2016">固定 2016</a-option
                ><a-option value="2022">固定 2022</a-option></a-select
              ></a-form-item
            >
            <a-form-item label="字符集" help="跟随协议版本时：2016 使用 GB2312，2022 使用 GB18030。">
              <a-select v-model="form.charsetOverride">
                <a-option value="">跟随协议版本（默认）</a-option>
                <a-option value="GB2312">GB2312</a-option>
                <a-option value="GB18030">GB18030</a-option>
                <a-option value="UTF-8">UTF-8（兼容扩展）</a-option>
              </a-select>
            </a-form-item>
            <a-form-item label="注册有效期（秒）"
              ><s-number-field ref="registerExpiresField" v-model="form.registerExpires" :min="3600" :max="86400" required
            /></a-form-item>
            <a-form-item label="心跳间隔（秒）"
              ><s-number-field ref="keepaliveIntervalField" v-model="form.keepaliveInterval" :min="5" :max="3600" required
            /></a-form-item>
          </div>
        </section>

        <section v-show="editorStep === 4" class="form-section">
          <div class="publish-grid" role="group" aria-label="传输设置">
            <a-form-item label="每批最大目录条数" required :help="catalogBatchHint">
              <a-select v-model="form.catalogBatchSize" @change="touched.catalogBatchSize = true">
                <a-option
                  v-if="editing && !CASCADE_CATALOG_BATCH_SIZES.includes(editing.catalogBatchSize)"
                  :value="editing.catalogBatchSize"
                  disabled
                >
                  {{ editing.catalogBatchSize }} 条（原配置）
                </a-option>
                <a-option v-for="size in CASCADE_CATALOG_BATCH_SIZES" :key="size" :value="size"
                  >{{ size }} 条{{ size === recommendedBatchSize ? "（推荐）" : "" }}</a-option
                >
              </a-select>
            </a-form-item>
            <a-form-item label="最大并发流" help="0 表示不限制并发流。"
              ><s-number-field ref="maxStreamsField" v-model="form.maxStreams" :min="0" :max="10000" required
            /></a-form-item>
            <a-form-item label="RTCP 保活" help="适用于 UDP 媒体传输。">
              <a-switch v-model="form.rtcpKeepalive" aria-label="RTCP 保活" />
            </a-form-item>
          </div>
          <div class="publish-group" role="group" aria-label="目录发布">
            <div class="publish-heading">
              <strong><FolderTree :size="16" />目录发布</strong>
              <a-tooltip content="目录共享需先建立业务根和虚拟组织，未归类通道仍保留共享。">
                <a-tag size="small" color="blue">{{ form.publishGroup ? "按照目录共享" : "按照通道共享" }}</a-tag>
              </a-tooltip>
              <span>保存后可在“共享与目录”中调整共享方式和通道</span>
            </div>
            <div class="switch-grid">
              <label><span>发布平台目录</span><a-switch v-model="form.publishPlatform" /></label>
              <label><span>发布行政区划</span><a-switch v-model="form.publishCivil" /></label>
              <label title="注册成功后主动向上级平台推送目录"
                ><span>自动推送目录</span><a-switch v-model="form.autoPushCatalog"
              /></label>
            </div>
          </div>
          <div class="publish-group" role="group" aria-label="上级权限">
            <div class="publish-heading">
              <strong><ShieldCheck :size="16" />上级权限</strong>
              <span>维护权限包含设备重启和存储卡格式化，升级会影响整机</span>
            </div>
            <div class="switch-grid">
              <label><span>云台控制</span><a-switch v-model="form.ptzEnabled" /></label>
              <label><span>录像查询与回放</span><a-switch v-model="form.recordingEnabled" /></label>
              <label title="允许上级对已共享通道执行录像启停、布撤防和报警复位">
                <span>录像与报警控制</span><a-switch v-model="form.deviceControlEnabled" />
              </label>
              <label title="允许上级修改已共享通道及其所属设备的国标配置">
                <span>设备配置</span><a-switch v-model="form.configEnabled" />
              </label>
              <label title="允许上级重启设备和格式化存储卡">
                <span>设备维护</span><a-switch v-model="form.maintenanceEnabled" />
              </label>
              <label title="允许上级通过共享通道升级其所属整机">
                <span>设备升级</span><a-switch v-model="form.upgradeEnabled" />
              </label>
            </div>
          </div>
          <div class="publish-activation" role="group" aria-label="启用级联">
            <strong>启用级联</strong>
            <span>{{ form.enabled ? "保存后向上级平台注册" : "仅保存配置，暂不注册" }}</span>
            <a-switch v-model="form.enabled" aria-label="启用级联" />
          </div>
        </section>
        <section v-show="editorStep === 5" class="cascade-confirm">
          <a-form-item
            v-if="quickMode"
            label="平台名称"
            required
            :validate-status="fieldErrors.name ? 'error' : ''"
            :help="fieldErrors.name"
          >
            <a-input
              v-model="form.name"
              data-test="quick-access-name"
              maxlength="128"
              allow-clear
              :disabled="saving"
              placeholder="请输入上级平台名称"
              @blur="touched.name = true"
            />
          </a-form-item>
          <div class="cascade-confirm-grid">
            <article class="cascade-confirm-card">
              <header>
                <h4><Building2 :size="16" />上级平台</h4>
                <a-link :disabled="saving" @click="editorStep = 1">修改</a-link>
              </header>
              <dl>
                <div>
                  <dt>平台名称</dt>
                  <dd>{{ form.name }}</dd>
                </div>
                <div>
                  <dt>上级平台 ID</dt>
                  <dd class="is-code">{{ form.upstreamServerId }}</dd>
                </div>
                <div>
                  <dt>上级域</dt>
                  <dd class="is-code">{{ form.upstreamDomain }}</dd>
                </div>
                <div>
                  <dt>上级地址</dt>
                  <dd class="is-code">
                    {{ form.host }}:{{ form.port }} <a-tag size="small">{{ form.transport }}</a-tag>
                  </dd>
                </div>
                <div>
                  <dt>认证用户名</dt>
                  <dd class="is-code">{{ form.authUsername || form.localDeviceId }}</dd>
                </div>
                <div>
                  <dt>认证密码</dt>
                  <dd>{{ form.password ? "已填写" : editing?.hasPassword ? "保留原密码" : "未配置" }}</dd>
                </div>
              </dl>
            </article>
            <article class="cascade-confirm-card">
              <header>
                <h4><Fingerprint :size="16" />本平台身份</h4>
                <a-link :disabled="saving" @click="editorStep = 2">修改</a-link>
              </header>
              <dl>
                <div>
                  <dt>本平台设备 ID</dt>
                  <dd class="is-code">{{ form.localDeviceId }}</dd>
                </div>
                <div>
                  <dt>本平台域</dt>
                  <dd class="is-code">{{ form.localDomain }}</dd>
                </div>
                <div>
                  <dt>本地 SIP 地址</dt>
                  <dd class="is-code">{{ form.localSipIp }}</dd>
                </div>
                <div>
                  <dt>本地 SIP 端口</dt>
                  <dd>{{ form.localSipPort }}</dd>
                </div>
                <div>
                  <dt>媒体服务地址</dt>
                  <dd :class="{ 'is-code': form.mediaAdvertiseIp }">{{ form.mediaAdvertiseIp || "跟随媒体服务配置" }}</dd>
                </div>
              </dl>
            </article>
            <article class="cascade-confirm-card is-wide">
              <header>
                <h4><SlidersHorizontal :size="16" />注册与协议</h4>
                <a-link :disabled="saving" @click="editorStep = 3">修改</a-link>
              </header>
              <dl class="confirm-protocol">
                <div>
                  <dt>协议版本</dt>
                  <dd>{{ form.profileOverride === "auto" ? "自动协商" : `GB/T 28181-${form.profileOverride}` }}</dd>
                </div>
                <div>
                  <dt>字符集</dt>
                  <dd>{{ form.charsetOverride || "跟随协议版本" }}</dd>
                </div>
                <div>
                  <dt>注册有效期</dt>
                  <dd>{{ form.registerExpires }} 秒</dd>
                </div>
                <div>
                  <dt>心跳间隔</dt>
                  <dd>{{ form.keepaliveInterval }} 秒</dd>
                </div>
              </dl>
            </article>
            <article class="cascade-confirm-card is-wide">
              <header>
                <h4>
                  <FolderTree :size="16" />目录与发布
                  <a-tag size="small" color="blue">{{ form.publishGroup ? "按照目录共享" : "按照通道共享" }}</a-tag>
                </h4>
                <a-link :disabled="saving" @click="editorStep = 4">修改</a-link>
              </header>
              <dl class="confirm-publication">
                <div>
                  <dt>每批最大目录条数</dt>
                  <dd>{{ form.catalogBatchSize }} 条 / 批</dd>
                </div>
                <div>
                  <dt>最大并发流</dt>
                  <dd>{{ form.maxStreams === 0 ? "不限制" : `${form.maxStreams} 路` }}</dd>
                </div>
                <div>
                  <dt>RTCP 保活</dt>
                  <dd :class="{ 'is-on': form.rtcpKeepalive }">{{ form.rtcpKeepalive ? "开启" : "关闭" }}</dd>
                </div>
                <div v-for="item in catalogSummary" :key="item.label">
                  <dt>{{ item.label }}</dt>
                  <dd :class="{ 'is-on': item.enabled }">{{ item.status }}</dd>
                </div>
              </dl>
              <dl class="confirm-publication confirm-permissions" aria-label="上级权限">
                <div v-for="item in permissionSummary" :key="item.label">
                  <dt>{{ item.label }}</dt>
                  <dd :class="{ 'is-on': item.enabled }">{{ item.enabled ? "允许" : "禁止" }}</dd>
                </div>
              </dl>
            </article>
          </div>
          <div class="cascade-confirm-hint">
            <a-tag :color="form.enabled ? 'green' : 'gray'">{{
              form.enabled ? "保存后启用级联，向上级注册" : "保存后停用级联，不向上级注册"
            }}</a-tag>
            <span v-if="!editing">配置共享通道后，上级平台才能查看对应的视频资源。</span>
            <span v-else>保存后可到平台列表的“共享与目录”配置通道。</span>
          </div>
        </section>
      </a-form>
      <template #footer>
        <div class="dialog-actions" :class="{ 'has-sharing': editorStep === 5 && canConfigureSharing }">
          <a-button :disabled="saving" @click="editorVisible = false" class="uvp-btn-neutral">取消</a-button>
          <a-button v-if="editorStep > 1" :disabled="saving || resolvingQuickAccess" @click="editorStep--">上一步</a-button>
          <a-button
            v-if="editorStep < 5 && (!quickMode || quickResolved)"
            type="primary"
            :disabled="saving || resolvingQuickAccess"
            @click="nextEditorStep"
            >下一步</a-button
          >
          <template v-else-if="editorStep === 5">
            <a-button
              v-if="canConfigureSharing"
              data-action="save-only"
              :loading="savingAction === 'save'"
              :disabled="!canSave"
              @click="savePlatform('save')"
              >仅保存</a-button
            >
            <a-button
              data-action="confirm-cascade"
              type="primary"
              :loading="savingAction === (canConfigureSharing ? 'share' : 'save')"
              :disabled="!canSave"
              @click="savePlatform(canConfigureSharing ? 'share' : 'save')"
            >
              <template v-if="canConfigureSharing">保存并配置共享 <ArrowRight :size="16" /></template>
              <template v-else>确认保存</template>
            </a-button>
          </template>
        </div>
      </template>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { Message } from "@arco-design/web-vue";
import dayjs from "dayjs";
import {
  ArrowRight,
  Building2,
  CircleCheck,
  Fingerprint,
  FolderTree,
  ListVideo,
  Link2,
  Plus,
  RadioTower,
  RefreshCw,
  Send,
  Settings2,
  ShieldCheck,
  SlidersHorizontal,
  Trash2,
  TriangleAlert
} from "lucide-vue-next";
import {
  createCascadePlatform,
  deleteCascadePlatform,
  fetchSipNetworkInterfaces,
  fetchSipSetupStatus,
  getCascadeShares,
  listCascadePlatforms,
  pushCascadeCatalog,
  setCascadePlatformEnabled,
  updateCascadePlatform,
  type CascadePlatform,
  type CascadeQuickAccessInfo,
  type CascadePlatformInput,
  type CascadeShares,
  type SipNetworkAddress
} from "@/api/gb28181";
import { hasPermission } from "@/hooks/usePermission";
import { useDevicesSize } from "@/hooks/useDevicesSize";
import SCounterSuffix from "@/components/s-counter-suffix/index.vue";
import SNumberField from "@/components/s-number-field/index.vue";
import { useDictLabelMap } from "@/hooks/useDictOptions";
import {
  CASCADE_CATALOG_BATCH_SIZES,
  CASCADE_REGISTER_STATE_LABEL_FALLBACK,
  DICT_CODE_CASCADE_REGISTER_STATE,
  cascadeCycleLabel,
  cascadeFormFieldErrors,
  cascadeLocalIdentityDefaults,
  cascadePresentation,
  cascadeRuntimeSyncPending,
  defaultCascadePlatform,
  validGbId,
  validPort,
  validateCascadeStep,
  validateCascadePlatform
} from "./cascadeState";

import { deriveDomain } from "../sip/sipSetupRules";
import UpstreamSubscriptions from "./UpstreamSubscriptions.vue";
import CascadeQuickAccess from "./CascadeQuickAccess.vue";

const { isMobile } = useDevicesSize();
const router = useRouter();
const canView = computed(() => hasPermission("gb28181:cascade:view"));
const canManage = computed(() => hasPermission("gb28181:cascade:manage"));
const canEnable = computed(() => hasPermission("gb28181:cascade:enable"));
const canShare = computed(() => hasPermission("gb28181:cascade:share"));
function openSharedDirectory(platform: CascadePlatform) {
  return router.push(`/gb28181/cascade/${platform.id}/resources`);
}
/** 上级平台的注册状态文案（`cascade_register_state` 字典；色/说明仍在代码里）。 */
const cascadeRegisterLabels = useDictLabelMap(DICT_CODE_CASCADE_REGISTER_STATE, CASCADE_REGISTER_STATE_LABEL_FALLBACK);
function cascadeStatus(platform: Parameters<typeof cascadePresentation>[0]) {
  return cascadePresentation(platform, cascadeRegisterLabels.value);
}

const platforms = ref<CascadePlatform[]>([]);
const loading = ref(false);
const savingAction = ref<"save" | "share" | null>(null);
const saving = computed(() => savingAction.value !== null);
const actionId = ref<number | null>(null);
const errorMessage = ref("");
const keyword = ref("");
const statusFilter = ref("all");
const editorVisible = ref(false);
const editorStep = ref(1);
const quickMode = ref(false);
const quickResolved = ref(false);
const resolvingQuickAccess = ref(false);
watch(editorVisible, visible => {
  if (!visible) {
    resolvingQuickAccess.value = false;
    if (quickMode.value) invalidateQuickAccess();
  }
});

function invalidateQuickAccess() {
  quickResolved.value = false;
  editorStep.value = 1;
  Object.assign(form, {
    upstreamServerId: "",
    upstreamDomain: "",
    host: "",
    port: 5060,
    transport: "UDP",
    password: ""
  });
}

function applyQuickAccess(info: CascadeQuickAccessInfo) {
  if (!editorVisible.value || !quickMode.value) return;
  Object.assign(form, {
    upstreamServerId: info.serverId,
    upstreamDomain: info.domain,
    host: info.ip,
    port: info.port,
    transport: info.transport.toUpperCase(),
    password: info.password
  });
  quickResolved.value = true;
  editorStep.value = 5;
}

async function openQuickAccess() {
  if (!canManage.value) return;
  if (!(await openCreate())) return;
  quickMode.value = true;
}
function nextEditorStep() {
  const errors = validateCascadeStep(form, editorStep.value, editing.value?.catalogBatchSize);
  const numericError = stepNumberFields(editorStep.value)
    .map(field => field.value?.error || "")
    .find(Boolean);
  if (errors.length || numericError) {
    touchCascadeStep(editorStep.value);
    Message.warning(errors[0] || numericError!);
    return;
  }
  editorStep.value++;
}
const editing = ref<CascadePlatform | null>(null);
const canConfigureSharing = computed(() => !editing.value && canView.value && canShare.value);
const canSave = computed(
  () => !saving.value && canManage.value && !resolvingQuickAccess.value && (!quickMode.value || quickResolved.value)
);
const form = reactive(defaultCascadePlatform());
const catalogSummary = computed(() => [
  { label: "发布平台目录", enabled: form.publishPlatform, status: form.publishPlatform ? "发布" : "不发布" },
  { label: "发布行政区划", enabled: form.publishCivil, status: form.publishCivil ? "发布" : "不发布" },
  { label: "自动推送目录", enabled: form.autoPushCatalog, status: form.autoPushCatalog ? "开启" : "关闭" }
]);
const permissionSummary = computed(() => [
  { label: "云台控制", enabled: form.ptzEnabled },
  { label: "录像查询与回放", enabled: form.recordingEnabled },
  { label: "录像与报警控制", enabled: form.deviceControlEnabled },
  { label: "设备配置", enabled: form.configEnabled },
  { label: "设备维护", enabled: form.maintenanceEnabled },
  { label: "设备升级", enabled: form.upgradeEnabled }
]);
const touched = reactive<Record<string, boolean>>({});
const recommendedBatchSize = computed(() => (form.transport === "TCP" ? 16 : 1));
const catalogBatchHint = computed(() =>
  form.transport === "TCP" ? "TCP 可增大批次，加快目录同步。" : "UDP 报文过大时会自动减少条数。"
);
watch(recommendedBatchSize, size => {
  if (!editing.value && !touched.catalogBatchSize) form.catalogBatchSize = size;
});
const fieldErrors = computed(() => cascadeFormFieldErrors(form, touched));
type NumberFieldInstance = InstanceType<typeof SNumberField>;
const portField = ref<NumberFieldInstance | null>(null);
const registerExpiresField = ref<NumberFieldInstance | null>(null);
const keepaliveIntervalField = ref<NumberFieldInstance | null>(null);
const maxStreamsField = ref<NumberFieldInstance | null>(null);
function stepNumberFields(step: number) {
  if (step === 1) return [portField];
  if (step === 3) return [registerExpiresField, keepaliveIntervalField];
  if (step === 4) return [maxStreamsField];
  return [];
}
function touchCascadeStep(step: number) {
  const fields =
    step === 1
      ? ["name", "upstreamServerId", "upstreamDomain", "host"]
      : step === 2
        ? ["localDeviceId", "localDomain", "localSipIp", "mediaAdvertiseIp"]
        : [];
  fields.forEach(field => (touched[field] = true));
  if (step === 2 && fieldErrors.value.mediaAdvertiseIp && mediaSettings.value) mediaSettings.value.open = true;
}
const mediaSettings = ref<HTMLDetailsElement | null>(null);
const mediaMode = computed({
  get: () => (form.mediaAdvertiseIp === undefined ? "auto" : "manual"),
  set: (mode: string) => {
    form.mediaAdvertiseIp = mode === "auto" ? undefined : "";
    touched.mediaAdvertiseIp = false;
  }
});
const localPortHint = ref("");
const localSipAddresses = ref<SipNetworkAddress[]>([]);
const networkLoading = ref(false);
async function loadLocalSipAddresses() {
  try {
    const response = await fetchSipNetworkInterfaces();
    if (response.code !== 0 || response.data.scanStatus === "failed") throw new Error("network scan failed");
    localSipAddresses.value = response.data.items.filter(item => !item.loopback && !item.listenOnly && item.ip !== "0.0.0.0");
  } catch {
    localSipAddresses.value = [];
    Message.warning("网卡列表读取失败，可手动输入本地 SIP 地址");
  }
}

const summary = computed(() => ({
  enabled: platforms.value.filter(item => item.enabled).length,
  online: platforms.value.filter(item => item.overall === "online").length,
  attention: platforms.value.filter(item => item.enabled && item.overall !== "online").length
}));

const filteredPlatforms = computed(() => {
  const q = keyword.value.trim().toLowerCase();
  return platforms.value.filter(item => {
    const statusMatch =
      statusFilter.value === "all" ||
      (statusFilter.value === "disabled" ? !item.enabled : item.enabled && item.overall === statusFilter.value);
    const keywordMatch =
      !q ||
      [item.name, item.upstreamServerId, item.host, item.localDeviceId].some(value =>
        String(value || "")
          .toLowerCase()
          .includes(q)
      );
    return statusMatch && keywordMatch;
  });
});

const sharedSnapshots = reactive(new Map<number, CascadeShares>());
function sharedSummary(id: number) {
  const snapshot = sharedSnapshots.get(id);
  if (!snapshot) return "查看共享与目录";
  const channels = snapshot.channels.filter(item => item.active !== false);
  return channels.length ? `${channels.length} 个通道` : "未共享";
}
async function loadSharedSnapshot(id: number) {
  const response: any = await getCascadeShares(id);
  const snapshot: CascadeShares = response?.data || response;
  sharedSnapshots.set(id, snapshot);
  return snapshot;
}

async function refresh() {
  if (!canView.value || loading.value) return;
  resetAutoRefreshCountdown();
  loading.value = true;
  errorMessage.value = "";
  try {
    const response: any = await listCascadePlatforms();
    platforms.value = response?.list || response?.data?.list || [];
    const platformIds = new Set(platforms.value.map(platform => platform.id));
    for (const id of sharedSnapshots.keys()) {
      if (!platformIds.has(id)) sharedSnapshots.delete(id);
    }
    await Promise.allSettled(platforms.value.map(platform => loadSharedSnapshot(platform.id)));
  } catch {
    errorMessage.value = "国标级联平台加载失败，请检查服务状态后重试。";
  } finally {
    loading.value = false;
  }
}

async function loadLocalSipConfig(savedPort?: number) {
  networkLoading.value = true;
  try {
    const [response] = await Promise.all([fetchSipSetupStatus().catch(() => null), loadLocalSipAddresses()]);
    const config = response?.data?.config;
    if (response?.code === 0 && config && validPort(config.port)) {
      localPortHint.value =
        savedPort && savedPort !== config.port
          ? `原端口为 ${savedPort}，保存后将同步为 ${config.port}。`
          : "与平台 SIP 监听端口一致，请在 SIP 配置中修改。";
      if (config.advertiseIp || config.listenIp !== "0.0.0.0") return config;
      // 通配监听时优先使用真实网卡，再考虑虚拟网卡。
      const addresses = localSipAddresses.value;
      const advertiseIp =
        addresses.find(item => item.recommended && !item.virtual)?.ip ||
        addresses.find(item => !item.virtual)?.ip ||
        addresses.find(item => item.recommended)?.ip ||
        addresses[0]?.ip ||
        "";
      return { ...config, advertiseIp };
    }
  } finally {
    networkLoading.value = false;
  }
  if (savedPort && validPort(savedPort)) {
    localPortHint.value = `未能核实平台监听端口，保留原端口 ${savedPort}。`;
  } else {
    Message.warning("未能获取本地 SIP 监听端口，请检查平台 SIP 配置和读取权限后重试。");
  }
}

function updateUpstreamDomain(value: string) {
  if (validGbId(value)) form.upstreamDomain = deriveDomain(value);
}

async function openCreate() {
  if (!canManage.value || networkLoading.value) return;
  const config = await loadLocalSipConfig();
  if (!config) return;
  editing.value = null;
  quickMode.value = false;
  quickResolved.value = false;
  Object.keys(touched).forEach(key => delete touched[key]);
  Object.assign(form, defaultCascadePlatform(), cascadeLocalIdentityDefaults(config));
  editorStep.value = 1;
  editorVisible.value = true;
  return true;
}

async function openEdit(platform: CascadePlatform) {
  if (!canManage.value || networkLoading.value) return;
  const config = await loadLocalSipConfig(platform.localSipPort);
  if (!config && !validPort(platform.localSipPort)) return;
  quickMode.value = false;
  quickResolved.value = false;
  editing.value = platform;
  Object.keys(touched).forEach(key => delete touched[key]);
  Object.assign(form, defaultCascadePlatform(), {
    name: platform.name,
    upstreamServerId: platform.upstreamServerId,
    upstreamDomain: platform.upstreamDomain,
    host: platform.host,
    port: platform.port,
    localDeviceId: platform.localDeviceId,
    localDomain: platform.localDomain,
    localSipIp: platform.localSipIp,
    localSipPort: config?.port ?? platform.localSipPort,
    mediaAdvertiseIp: platform.mediaAdvertiseIp || undefined,
    authUsername: platform.authUsername || platform.localDeviceId,
    profileOverride: platform.profileOverride,
    charsetOverride: platform.charsetOverride || "",
    registerExpires: platform.registerExpires,
    keepaliveInterval: platform.keepaliveInterval,
    transport: platform.transport,
    catalogBatchSize: platform.catalogBatchSize,
    publishPlatform: platform.publishPlatform,
    publishCivil: platform.publishCivil,
    publishGroup: platform.publishGroup,
    maxStreams: platform.maxStreams,
    ptzEnabled: platform.ptzEnabled,
    deviceControlEnabled: platform.deviceControlEnabled ?? false,
    maintenanceEnabled: platform.maintenanceEnabled ?? false,
    autoPushCatalog: platform.autoPushCatalog ?? false,
    configEnabled: platform.configEnabled ?? false,
    upgradeEnabled: platform.upgradeEnabled ?? false,
    recordingEnabled: platform.recordingEnabled ?? false,
    rtcpKeepalive: platform.rtcpKeepalive ?? false,
    enabled: platform.enabled,
    password: ""
  });
  editorStep.value = 1;
  editorVisible.value = true;
}

function buildInput(): CascadePlatformInput {
  const data: any = { ...form, mediaAdvertiseIp: form.mediaAdvertiseIp?.trim() || "" };
  if (!data.password) delete data.password;
  return data;
}

async function savePlatform(action: "save" | "share") {
  if (!canSave.value) return;
  for (let step = 1; step <= 4; step++) {
    const errors = validateCascadeStep(form, step, editing.value?.catalogBatchSize);
    const numericError = stepNumberFields(step)
      .map(field => field.value?.error || "")
      .find(Boolean);
    if (errors.length || numericError) {
      editorStep.value = step;
      touchCascadeStep(step);
      Message.warning(errors[0] || numericError!);
      return;
    }
  }
  const fieldError = Object.values(
    cascadeFormFieldErrors(form, Object.fromEntries(Object.keys(touched).map(key => [key, true])))
  ).find(Boolean);
  if (fieldError) {
    Object.keys(fieldErrors.value).forEach(key => (touched[key] = true));
    Message.warning(fieldError);
    return;
  }
  const errors = validateCascadePlatform(form);
  if (errors.length) {
    editorStep.value = errors[0].includes("本平台") || errors[0].includes("本地") ? 2 : 1;
    Message.warning(errors[0]);
    return;
  }
  savingAction.value = action;
  try {
    const response = editing.value
      ? await updateCascadePlatform(editing.value.id, buildInput(), editing.value.configRevision)
      : await createCascadePlatform(buildInput());
    if (cascadeRuntimeSyncPending(response)) {
      Message.warning(response.warning || "配置已保存，但运行时尚未同步；请稍后重试");
    } else {
      Message.success(
        form.enabled
          ? editing.value
            ? "上级平台已保存并启用，正在向上级注册；通道请到“共享与目录”配置"
            : "上级平台已创建并启用，正在向上级注册"
          : editing.value
            ? "上级平台已保存，当前未启用；通道请到“共享与目录”配置"
            : "上级平台已创建，当前未启用"
      );
    }
    editorVisible.value = false;
    if (action === "share" && canConfigureSharing.value) {
      const platform = response && "platform" in response ? response.platform : response;
      if (Number.isSafeInteger(platform?.id) && platform.id > 0) {
        const failure = await openSharedDirectory(platform).catch(() => true);
        if (!failure) return;
      }
      Message.warning("平台已创建，请从平台列表的“共享与目录”继续配置。");
    }
    await refresh();
  } catch (cause: unknown) {
    const failure = cause as { response?: { data?: { message?: string; msg?: string } } };
    Message.error(failure?.response?.data?.message || failure?.response?.data?.msg || "保存上级平台失败，请稍后重试");
  } finally {
    savingAction.value = null;
  }
}

async function pushCatalog(platform: CascadePlatform) {
  if (!platform.enabled) {
    Message.warning("上级平台已停用，启用后才能推送目录");
    return;
  }
  actionId.value = platform.id;
  try {
    const response: any = await pushCascadeCatalog(platform.id);
    const payload = response?.data || response || {};
    Message.success(`目录已推送：${payload.items ?? 0} 个通道，分 ${payload.batches ?? 0} 批发送`);
  } catch (error: any) {
    Message.error(error?.message || "目录推送失败，请确认上级链路后重试");
  } finally {
    actionId.value = null;
  }
}

async function toggleEnabled(platform: CascadePlatform, next: boolean) {
  if (next === platform.enabled) return;
  actionId.value = platform.id;
  try {
    const response: any = await setCascadePlatformEnabled(platform.id, next, platform.configRevision);
    if (cascadeRuntimeSyncPending(response)) {
      Message.warning(next ? "平台已启用，但运行时尚未完成注册同步" : "平台已停用，但运行时尚未完成注销同步");
    } else {
      Message.success(next ? "上级平台已启用，正在向上级注册" : "上级平台已停用，已向上级注销");
    }
    await refresh();
  } catch (error: any) {
    Message.error(error?.message || "启停操作失败，请稍后重试");
    await refresh();
  } finally {
    actionId.value = null;
  }
}

// ⛔ 2026-11-04 起删除走 a-popconfirm 气泡（确认步骤在模板里），这里只负责执行。
async function deletePlatform(platform: CascadePlatform) {
  if (!canManage.value) return;
  try {
    const response = await deleteCascadePlatform(platform.id);
    if (response.runtimeSynced === false) {
      Message.warning(response.deleted ? "上级平台已删除，但运行时尚未同步" : "上级平台已停用，但删除尚未完成");
    } else if (!response.deleted) {
      Message.warning("上级平台删除尚未完成，请刷新后重试");
    } else {
      Message.success("上级平台已删除");
    }
    await refresh();
  } catch (error: any) {
    Message.error(error?.message || "删除上级平台失败，请稍后重试");
  }
}

function profileLabel(value: string) {
  return value === "auto" ? "自动协商" : `固定 ${value}`;
}
function formatRelative(value?: string | null) {
  return value ? dayjs(value).format("YYYY-MM-DD HH:mm:ss") : "暂无记录";
}

const AUTO_REFRESH_INTERVAL_SECONDS = 10;
const autoRefreshCountdown = ref(AUTO_REFRESH_INTERVAL_SECONDS);
let refreshCountdownTimer: number | null = null;

function resetAutoRefreshCountdown() {
  autoRefreshCountdown.value = AUTO_REFRESH_INTERVAL_SECONDS;
}

function startAutoRefresh() {
  if (refreshCountdownTimer !== null) return;
  resetAutoRefreshCountdown();
  refreshCountdownTimer = window.setInterval(() => {
    if (autoRefreshCountdown.value <= 1) {
      resetAutoRefreshCountdown();
      void refresh();
    } else {
      autoRefreshCountdown.value -= 1;
    }
  }, 1000);
}

function stopAutoRefresh() {
  if (refreshCountdownTimer !== null) {
    clearInterval(refreshCountdownTimer);
    refreshCountdownTimer = null;
  }
}

onMounted(() => {
  refresh();
  startAutoRefresh();
});

onUnmounted(() => {
  stopAutoRefresh();
});
</script>

<style scoped lang="scss">
.cascade-page {
  min-height: 100%;
}
.cascade-shell {
  display: flex;
  flex-direction: column;
  gap: 14px;
  min-height: 100%;
}
.cascade-search-actions,
.cascade-actions {
  display: flex;
  gap: 8px;
  align-items: center;
}
.cascade-summary {
  display: grid;
  grid-template-columns: repeat(4, minmax(130px, 1fr));
  gap: 12px;
}
.cascade-summary-card {
  display: flex;
  gap: 12px;
  align-items: center;
  min-width: 0;
  min-height: 78px;
  padding: 14px 16px;
  background: var(--uvp-panel-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: var(--uvp-panel-radius);
  box-shadow: var(--uvp-panel-shadow);
}
.cascade-summary-card__icon {
  display: inline-flex;
  flex: 0 0 40px;
  align-items: center;
  justify-content: center;
  width: 40px;
  height: 40px;
  border-radius: 10px;
}
.cascade-summary-card__icon.is-brand {
  color: var(--uvp-brand);
  background: var(--uvp-brand-soft);
}
.cascade-summary-card__icon.is-enabled {
  color: var(--uvp-brand-strong);
  background: var(--uvp-brand-soft);
}
.cascade-summary-card__icon.is-online {
  color: var(--uvp-brand-cyan);
  background: color-mix(in srgb, var(--uvp-brand-cyan) 12%, transparent);
}
.cascade-summary-card__icon.is-attention {
  color: var(--uvp-warning);
  background: var(--uvp-warning-soft);
}
.cascade-summary-card__content {
  display: flex;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
}
.cascade-summary-card__content strong {
  font-size: 24px;
  font-weight: 600;
  line-height: 1;
  color: var(--uvp-text-primary);
}
.cascade-summary-card__content strong.is-online {
  color: var(--uvp-brand-cyan);
}
.cascade-summary-card__content strong.is-attention {
  color: var(--uvp-warning);
}
.cascade-summary-card__content span {
  font-size: 12px;
  color: var(--uvp-text-tertiary);
}
.cascade-search-panel {
  margin-bottom: 0;
}
.cascade-search {
  flex: 0 0 280px;
  width: 280px;
}
.cascade-status-filter {
  flex: 0 0 148px;
  width: 148px;
}
.cascade-status-filter :deep(.arco-select) {
  box-sizing: border-box;
  width: 100%;
  background: var(--uvp-search-control-bg) !important;
  border: 1px solid var(--uvp-search-secondary-btn-border) !important;
  border-radius: 10px !important;
  box-shadow: var(--uvp-search-control-shadow) !important;
}
.cascade-status-filter :deep(.arco-select-view-focus) {
  border-color: var(--uvp-brand) !important;
  box-shadow: var(--uvp-search-control-focus-shadow) !important;
}
.cascade-status-filter.is-all :deep(.arco-select-view-value) {
  color: var(--uvp-text-tertiary) !important;
}
.cascade-table {
  min-height: 260px;
}
.entity-cell {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}
.entity-cell strong,
.entity-cell span {
  overflow: hidden;
  text-overflow: ellipsis;
  color: var(--color-text-1);
  white-space: nowrap;
}
.entity-cell code,
.entity-cell small {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 12px;
  color: var(--color-text-3);
  letter-spacing: 0;
  white-space: nowrap;
}

/* 上级地址并入“上级平台”列后做次级行：等宽数字便于多行 IP:端口 纵向对齐 */
.entity-cell__endpoint {
  font-variant-numeric: tabular-nums;
}
.cascade-actions :deep(.arco-link) {
  display: inline-flex;
  gap: 4px;
  align-items: center;
  font-size: 13px;
}
.refresh-countdown {
  font-variant-numeric: tabular-nums;
  color: var(--uvp-text-tertiary, var(--color-text-3));
}
.shared-channels-link {
  display: inline-flex;
  gap: 5px;
  align-items: center;
  max-width: 100%;
  color: rgb(var(--link-6));
}
.shared-channels-link span {
  overflow: hidden;
  text-overflow: ellipsis;
  color: inherit;
  white-space: nowrap;
  text-decoration: underline;
  text-underline-offset: 3px;
}
.cascade-table :deep(.shared-channels-link:hover span) {
  color: rgb(var(--link-6));
  text-decoration-thickness: 2px;
}
.cascade-alert {
  flex: 0 0 auto;
}
.cascade-form {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.form-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 16px;
}
.form-grid :deep(.arco-input-number),
.form-grid :deep(.arco-select) {
  width: 100%;
}
.media-settings summary {
  font-weight: 500;
  line-height: 28px;
  color: var(--color-text-1);
  cursor: pointer;
}
.media-settings summary span {
  margin-left: 8px;
  font-size: 12px;
  font-weight: 400;
  color: var(--color-text-3);
  overflow-wrap: anywhere;
}
.media-settings[open] summary {
  margin-bottom: 12px;
}
.media-settings[open] summary span {
  display: none;
}
.publish-grid,
.switch-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 4px 32px;
}
.publish-group {
  margin-block: 16px;
}
.publish-heading,
.publish-activation {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 10px;
  align-items: center;
  font-size: 12px;
  line-height: 20px;
  color: var(--color-text-2);
}
.publish-heading {
  margin-bottom: 6px;
}
.publish-heading strong,
.publish-activation strong {
  display: flex;
  gap: 6px;
  align-items: center;
  font-size: 14px;
  color: var(--color-text-1);
}
.publish-heading svg {
  color: rgb(var(--primary-6));
}
.switch-grid label {
  display: flex;
  align-items: center;
  justify-content: space-between;
  min-height: 36px;
  cursor: pointer;
}
.publish-activation {
  padding: 12px 14px;
  background: var(--color-fill-1);
  border-radius: 8px;
}
.publish-activation :deep(.arco-switch) {
  margin-left: auto;
}
.cascade-confirm {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.cascade-confirm-hint,
.cascade-confirm-card > header {
  display: flex;
  gap: 6px 12px;
  align-items: center;
  justify-content: space-between;
}
.cascade-confirm-hint {
  flex-wrap: wrap;
  font-size: 12px;
  line-height: 20px;
  color: var(--color-text-2);
}
.cascade-confirm-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}
.cascade-confirm-card {
  min-width: 0;
  padding: 8px 14px;
  border: 1px solid var(--color-border-2);
  border-radius: 8px;
}
.cascade-confirm-card.is-wide {
  grid-column: 1 / -1;
}
.cascade-confirm-card > header {
  margin-bottom: 6px;
}
.cascade-confirm-card h4 {
  display: flex;
  gap: 8px;
  align-items: center;
  margin: 0;
  font-size: 14px;
  color: var(--color-text-1);
}
.cascade-confirm-card h4 svg {
  color: rgb(var(--primary-6));
}
.cascade-confirm-card dl {
  display: grid;
  gap: 4px 16px;
  margin: 0;
}
.cascade-confirm-card dl > div {
  display: grid;
  grid-template-columns: 96px minmax(0, 1fr);
  gap: 8px;
  font-size: 13px;
  line-height: 20px;
}
.cascade-confirm-card dt {
  color: var(--color-text-2);
}
.cascade-confirm-card dd {
  min-width: 0;
  margin: 0;
  color: var(--color-text-1);
  overflow-wrap: anywhere;
}
.cascade-confirm-card .confirm-protocol {
  grid-template-columns: repeat(4, minmax(0, 1fr));
}
.cascade-confirm-card .confirm-protocol > div {
  grid-template-columns: auto minmax(0, 1fr);
}
.cascade-confirm-card .confirm-publication {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}
.cascade-confirm-card .confirm-publication > div {
  grid-template-columns: 106px minmax(0, 1fr);
}
.cascade-confirm-card .confirm-permissions {
  padding-top: 8px;
  margin-top: 8px;
  border-top: 1px solid var(--color-border-2);
}
.cascade-confirm-card .is-on {
  color: rgb(var(--success-7));
}
.cascade-confirm-card .is-code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

@media (width <= 760px) {
  .cascade-confirm-card .confirm-protocol,
  .cascade-confirm-card .confirm-publication {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .cascade-editor-steps :deep(.arco-steps-item:not(:last-child)) {
    flex: 1 0 auto;
    margin-right: 6px;
  }
  .cascade-editor-steps :deep(.arco-steps-item-node) {
    margin-right: 6px;
  }
  .cascade-editor-steps :deep(.arco-steps-item:not(.arco-steps-item-active) .arco-steps-item-title) {
    padding-right: 0;
    font-size: 0;
  }
}

@media (width <= 680px) {
  .publish-grid,
  .switch-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    column-gap: 20px;
  }
  .cascade-confirm-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
.dialog-actions {
  display: flex;
  gap: 8px;
  align-items: center;
  justify-content: flex-end;
  width: 100%;
}

@media (width <= 900px) {
  .cascade-summary {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (width <= 560px) {
  .dialog-actions.has-sharing {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .cascade-confirm-card .confirm-protocol,
  .cascade-confirm-card .confirm-publication {
    grid-template-columns: minmax(0, 1fr);
  }
  .cascade-confirm-card .confirm-protocol > div {
    grid-template-columns: 96px minmax(0, 1fr);
  }
  .cascade-search-actions {
    align-items: stretch;
    width: 100%;
  }
  .cascade-search-actions :deep(.arco-btn) {
    flex: 1;
  }
  .cascade-search,
  .cascade-status-filter {
    flex-basis: 100%;
    width: 100%;
  }
  .form-grid,
  .publish-grid,
  .switch-grid {
    grid-template-columns: 1fr;
  }
  .cascade-summary-card {
    min-height: 70px;
    padding: 12px;
  }
}
</style>

<style lang="scss">
.cascade-platform-dialog .arco-modal-body {
  max-height: calc(100dvh - 260px);
  overflow-y: auto;
  overscroll-behavior: contain;
}

@media (width <= 560px) {
  .cascade-platform-dialog .arco-modal-header {
    padding-inline: 16px !important;
  }

  .cascade-platform-dialog .arco-modal-body {
    padding: 18px 16px !important;
  }

  .cascade-platform-dialog .arco-modal-footer {
    padding-inline: 16px !important;
  }
}
</style>
