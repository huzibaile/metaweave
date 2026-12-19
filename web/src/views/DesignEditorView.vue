<script setup lang="ts">
// 设计工作台编辑器（DEF-034）：可视化/JSON 双向编辑、编辑租约与心跳、乐观锁保存与发布。
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { onBeforeRouteLeave, useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api } from '@/api/api'
import { ApiError, friendlyError } from '@/api/client'
import type { DesignDraft } from '@/api/types'
import { useAuthStore } from '@/stores/auth'
import { useSchemaStore } from '@/stores/schema'
import {
  DESIGN_KINDS,
  definitionFromDraft,
  definitionToJson,
  newMetadataDefinition,
  newWorkflowDefinition,
  parseDefinitionJson,
  serializeDefinition,
  validateDefinition,
  type DesignDefinition,
  type DesignDraftKind,
  type MetadataDefinition,
  type WorkflowDefinitionDraft,
} from '@/design/definition'
import { publishMetadataDesign, publishWorkflowDesign, type PublishResult } from '@/design/publish'
import { registerActiveLeaseRelease, unregisterActiveLeaseRelease } from '@/design/activeLease'
import MetadataDesignForm from '@/components/design/MetadataDesignForm.vue'
import WorkflowDesignForm from '@/components/design/WorkflowDesignForm.vue'
import { formatDateTime } from '@/utils/format'

const HEARTBEAT_MS = 30_000

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const schemaStore = useSchemaStore()

const draftId = computed(() => String(route.params.id ?? ''))
const draft = ref<DesignDraft | null>(null)
const kind = ref<DesignDraftKind>('metadata')
const name = ref('')
const mode = ref<'visual' | 'json'>('visual')
const metadataForm = ref<MetadataDefinition>(newMetadataDefinition())
const workflowForm = ref<WorkflowDefinitionDraft>(newWorkflowDefinition())
const jsonText = ref('')
const jsonError = ref('')
const savedSnapshot = ref('')
const loading = ref(false)
const loadError = ref('')
const actionError = ref('')
const notice = ref('')
const saving = ref(false)
const publishing = ref(false)
const deleting = ref(false)
const leaseState = ref<'none' | 'mine' | 'other'>('none')
const leaseOwner = ref('')
const leaseExpiresAt = ref('')
let heartbeat: ReturnType<typeof setInterval> | undefined
const AUTO_SAVE_IDLE_MS = 2_000
let autoSaveTimer: ReturnType<typeof setTimeout> | undefined
let lastAutoSaveKey = ''
const lastAutoSaveAt = ref('')

const kindLabelText = computed(
  () => DESIGN_KINDS.find((k) => k.value === kind.value)?.label ?? kind.value,
)
const currentDefinition = computed<DesignDefinition>(() =>
  kind.value === 'workflow' ? workflowForm.value : metadataForm.value,
)
const currentSnapshot = computed(() => snapshotOf(name.value, currentDefinition.value))
const dirty = computed(() => {
  // JSON 源码模式下以编辑区文本为准：非法或解析后与已保存快照不同都视为有未保存修改。
  if (mode.value === 'json') {
    const parsed = parseDefinitionJson(kind.value, jsonText.value)
    if (!parsed.ok || !parsed.definition) return true
    return snapshotOf(name.value, parsed.definition) !== savedSnapshot.value
  }
  return currentSnapshot.value !== savedSnapshot.value
})
const validationErrors = computed(() => validateDefinition(kind.value, currentDefinition.value))
const canEdit = computed(() => leaseState.value === 'mine' && !loading.value)
const autoSaveEligible = computed(() => {
  if (leaseState.value !== 'mine' || !dirty.value || saving.value || publishing.value || deleting.value) return false
  if (mode.value === 'json') {
    const parsed = parseDefinitionJson(kind.value, jsonText.value)
    if (!parsed.ok || !parsed.definition) return false
    return validateDefinition(kind.value, parsed.definition).length === 0
  }
  return validationErrors.value.length === 0
})
const autoSaveKey = computed(() => (autoSaveEligible.value ? currentSnapshot.value : ''))

function snapshotOf(value: string, definition: DesignDefinition): string {
  return JSON.stringify({ name: value.trim(), definition: serializeDefinition(definition) })
}

function describeError(caught: unknown): string {
  if (caught instanceof ApiError) {
    if (caught.status === 403) return '需要设计工作台权限（design.manage），请联系管理员授权。'
    if (caught.status === 404) return '设计草稿不存在或已被删除。'
    if (caught.code === 'lease_held') return '草稿正在被其他用户编辑，请等待对方释放或租约到期。'
    if (caught.code === 'revision_conflict') {
      return '草稿已被其他会话更新（修订冲突），请重新加载最新内容后再保存。'
    }
  }
  return friendlyError(caught)
}

function formatClock(value?: string): string {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return '—'
  return date.toLocaleTimeString('zh-CN', { hour12: false })
}

function shortId(id: string): string {
  return id ? id.slice(0, 8) : '—'
}

function stopHeartbeat(): void {
  if (heartbeat !== undefined) {
    clearInterval(heartbeat)
    heartbeat = undefined
  }
}

function replaceForms(definition: DesignDefinition): void {
  if (kind.value === 'workflow') workflowForm.value = definition as WorkflowDefinitionDraft
  else metadataForm.value = definition as MetadataDefinition
}

function applyDraft(d: DesignDraft): void {
  draft.value = d
  kind.value = d.kind === 'workflow' ? 'workflow' : 'metadata'
  name.value = d.name
  const definition = definitionFromDraft(kind.value, d.definition ?? {})
  replaceForms(definition)
  jsonText.value = definitionToJson(definition)
  jsonError.value = ''
  savedSnapshot.value = snapshotOf(d.name, definition)
  leaseOwner.value = d.leaseOwner ?? ''
  leaseExpiresAt.value = d.leaseExpiresAt ?? ''
  leaseState.value = d.leaseOwner && d.leaseOwner !== auth.principalId ? 'other' : 'none'
  mode.value = 'visual'
}

async function refreshLeaseInfo(): Promise<void> {
  try {
    const latest = await api.getDesignDraft(draftId.value)
    leaseOwner.value = latest.leaseOwner ?? ''
    leaseExpiresAt.value = latest.leaseExpiresAt ?? ''
  } catch {
    // 只读信息刷新失败不打断当前页面
  }
}

async function renewLease(): Promise<void> {
  if (leaseState.value !== 'mine' || !draftId.value) return
  try {
    const renewed = await api.acquireDesignLease(draftId.value)
    leaseOwner.value = renewed.leaseOwner ?? auth.principalId
    leaseExpiresAt.value = renewed.leaseExpiresAt ?? leaseExpiresAt.value
  } catch (caught) {
    stopHeartbeat()
    unregisterActiveLeaseRelease(releaseLease)
    if (caught instanceof ApiError && caught.code === 'lease_held') {
      leaseState.value = 'other'
      actionError.value = '续租失败：草稿已被其他用户接管，当前为只读。'
      await refreshLeaseInfo()
    } else {
      leaseState.value = 'none'
      actionError.value = `续租失败：${describeError(caught)}`
    }
  }
}

function startHeartbeat(): void {
  stopHeartbeat()
  heartbeat = setInterval(() => {
    void renewLease()
  }, HEARTBEAT_MS)
}

async function releaseLease(): Promise<void> {
  stopHeartbeat()
  unregisterActiveLeaseRelease(releaseLease)
  if (leaseState.value !== 'mine') return
  leaseState.value = 'none'
  leaseOwner.value = ''
  leaseExpiresAt.value = ''
  try {
    await api.releaseDesignLease(draftId.value)
  } catch {
    // 释放失败时租约到期后由服务端自动回收
  }
}

async function tryAcquire(): Promise<boolean> {
  actionError.value = ''
  try {
    const leased = await api.acquireDesignLease(draftId.value)
    leaseState.value = 'mine'
    leaseOwner.value = leased.leaseOwner ?? auth.principalId
    leaseExpiresAt.value = leased.leaseExpiresAt ?? ''
    registerActiveLeaseRelease(releaseLease)
    startHeartbeat()
    return true
  } catch (caught) {
    if (caught instanceof ApiError && caught.code === 'lease_held') {
      leaseState.value = 'other'
      await refreshLeaseInfo()
    } else if (caught instanceof ApiError && caught.status === 404) {
      loadError.value = '设计草稿不存在或已被删除。'
    } else {
      actionError.value = `获取编辑租约失败：${describeError(caught)}`
    }
    return false
  }
}

async function acquireClick(): Promise<void> {
  if (!draft.value) return
  const ok = await tryAcquire()
  if (ok) ElMessage.success('已获得编辑租约，可以编辑与保存。')
  else if (leaseState.value === 'other') {
    ElMessage.warning('草稿正在被其他用户编辑，请稍后重试或等待租约到期。')
  }
}

async function loadAndEnter(): Promise<void> {
  loading.value = true
  loadError.value = ''
  actionError.value = ''
  notice.value = ''
  try {
    const loaded = await api.getDesignDraft(draftId.value)
    applyDraft(loaded)
    if (kind.value === 'workflow' && schemaStore.schemas.length === 0) {
      void schemaStore.load().catch(() => {})
    }
    if (leaseState.value === 'none') await tryAcquire()
  } catch (caught) {
    loadError.value = describeError(caught)
  } finally {
    loading.value = false
  }
}

async function reloadFromServer(): Promise<void> {
  await releaseLease()
  await loadAndEnter()
  if (!loadError.value && leaseState.value === 'other') {
    ElMessage.warning('最新草稿仍被其他用户编辑，当前为只读。')
  }
}

function onJsonEdited(): void {
  if (mode.value !== 'json') return
  const parsed = parseDefinitionJson(kind.value, jsonText.value)
  if (!parsed.ok || !parsed.definition) {
    jsonError.value = parsed.error ?? '定义不是合法的 JSON 对象。'
    return
  }
  jsonError.value = ''
  replaceForms(parsed.definition)
}

watch(jsonText, () => {
  if (mode.value === 'json') onJsonEdited()
})

const modeProxy = computed<'visual' | 'json'>({
  get: () => mode.value,
  set: (next) => {
    if (next === mode.value) return
    if (next === 'json') {
      actionError.value = ''
      jsonError.value = ''
      jsonText.value = definitionToJson(currentDefinition.value)
      mode.value = 'json'
      return
    }
    const parsed = parseDefinitionJson(kind.value, jsonText.value)
    if (!parsed.ok || !parsed.definition) {
      jsonError.value = parsed.error ?? '定义不是合法的 JSON 对象。'
      return
    }
    replaceForms(parsed.definition)
    jsonError.value = ''
    mode.value = 'visual'
  },
})

function cancelAutoSave(): void {
  if (autoSaveTimer !== undefined) {
    clearTimeout(autoSaveTimer)
    autoSaveTimer = undefined
  }
}

watch(autoSaveKey, (key) => {
  cancelAutoSave()
  if (!key || key === lastAutoSaveKey) return
  autoSaveTimer = setTimeout(() => {
    autoSaveTimer = undefined
    void autoSave()
  }, AUTO_SAVE_IDLE_MS)
})

async function autoSave(): Promise<void> {
  if (!autoSaveEligible.value) return
  const key = autoSaveKey.value
  if (!key) return
  lastAutoSaveKey = key
  await save({ silent: true })
}

async function save(options?: { silent?: boolean }): Promise<boolean> {
  actionError.value = ''
  notice.value = ''
  if (leaseState.value !== 'mine') {
    actionError.value = '当前没有编辑租约，无法保存。请先获取编辑租约。'
    return false
  }
  if (saving.value) return false
  if (mode.value === 'json') {
    const parsed = parseDefinitionJson(kind.value, jsonText.value)
    if (!parsed.ok || !parsed.definition) {
      const message = parsed.error ?? '定义不是合法的 JSON 对象。'
      jsonError.value = message
      actionError.value = `保存失败：${message}`
      return false
    }
    replaceForms(parsed.definition)
  }
  const trimmed = name.value.trim()
  if (!trimmed) {
    actionError.value = '保存失败：设计名称不能为空。'
    return false
  }
  const sentDefinition = currentDefinition.value
  const sentSnapshot = snapshotOf(trimmed, sentDefinition)
  const definition = serializeDefinition(sentDefinition)
  const baseRevision = draft.value?.revision ?? 0
  saving.value = true
  try {
    const updated = await api.saveDesignDraft(draftId.value, {
      name: trimmed,
      definition,
      baseRevision,
    })
    if (draft.value) draft.value = { ...draft.value, ...updated }
    if (name.value.trim() === trimmed) name.value = updated.name
    savedSnapshot.value = sentSnapshot
    if (options?.silent) lastAutoSaveAt.value = formatClock(new Date().toISOString())
    else ElMessage.success('草稿已保存。')
    return true
  } catch (caught) {
    if (caught instanceof ApiError && caught.code === 'lease_held') {
      leaseState.value = 'other'
      stopHeartbeat()
      unregisterActiveLeaseRelease(releaseLease)
      await refreshLeaseInfo()
    }
    actionError.value = `保存失败：${describeError(caught)}`
    return false
  } finally {
    saving.value = false
  }
}

async function saveAndPublish(): Promise<void> {
  if (publishing.value) return
  actionError.value = ''
  notice.value = ''
  if (leaseState.value !== 'mine') {
    actionError.value = '需要先获得编辑租约（成为编辑器）才能发布。'
    return
  }
  if (mode.value === 'json' && jsonError.value) {
    actionError.value = `发布前需先修正 JSON：${jsonError.value}`
    return
  }
  cancelAutoSave()
  publishing.value = true
  try {
    // 若自动保存正在进行，等待它完成后再决定是否还需要保存，避免互相取消。
    while (saving.value) await new Promise((resolve) => setTimeout(resolve, 20))
    if (dirty.value) {
      const saved = await save()
      if (!saved) return
    }
    const definition = currentDefinition.value
    const errors = validateDefinition(kind.value, definition)
    if (errors.length > 0) {
      actionError.value = `发布前需先解决 ${errors.length} 个校验问题（见下方校验清单）。`
      return
    }
    let result: PublishResult
    if (kind.value === 'workflow') {
      result = await publishWorkflowDesign(workflowForm.value)
    } else {
      result = await publishMetadataDesign(metadataForm.value)
      await schemaStore.load(true).catch(() => {})
    }
    notice.value = result.summary
    ElMessage.success('发布成功。')
  } catch (caught) {
    if (caught instanceof ApiError && caught.status === 403) {
      actionError.value = '发布失败：需要相应的元数据/流程注册权限。'
    } else {
      actionError.value = `发布失败：${friendlyError(caught)}`
    }
  } finally {
    publishing.value = false
  }
}

async function removeDraft(): Promise<void> {
  if (leaseState.value !== 'mine') {
    actionError.value = '只有持有编辑租约的用户可以删除草稿；请先获取编辑租约。'
    return
  }
  try {
    await ElMessageBox.confirm(
      `确定删除草稿「${name.value.trim() || '未命名'}」吗？已发布到运行态的版本不受影响。`,
      '删除草稿',
      { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  deleting.value = true
  actionError.value = ''
  try {
    await api.deleteDesignDraft(draftId.value)
    stopHeartbeat()
    unregisterActiveLeaseRelease(releaseLease)
    leaseState.value = 'none'
    leaseOwner.value = ''
    leaseExpiresAt.value = ''
    ElMessage.success('草稿已删除。')
    await router.replace({ name: 'design' })
  } catch (caught) {
    if (caught instanceof ApiError && caught.code === 'lease_held') {
      leaseState.value = 'other'
      stopHeartbeat()
      unregisterActiveLeaseRelease(releaseLease)
      await refreshLeaseInfo()
    }
    actionError.value = `删除失败：${describeError(caught)}`
  } finally {
    deleting.value = false
  }
}

function releaseOnPageHide(): void {
  if (leaseState.value !== 'mine' || !auth.token || !draftId.value) return
  try {
    void fetch(`/api/v1/design/drafts/${encodeURIComponent(draftId.value)}/lease`, {
      method: 'DELETE',
      headers: { Authorization: `Bearer ${auth.token}` },
      keepalive: true,
    }).catch(() => {})
  } catch {
    // 页面关闭阶段的尽力释放；失败时租约到期自动回收
  }
}

watch(draftId, async (next, previous) => {
  if (!next || next === previous) return
  await releaseLease()
  await loadAndEnter()
})

onMounted(() => {
  window.addEventListener('pagehide', releaseOnPageHide)
  void loadAndEnter()
})

onBeforeRouteLeave(async () => {
  await releaseLease()
  return true
})

onBeforeUnmount(() => {
  window.removeEventListener('pagehide', releaseOnPageHide)
  cancelAutoSave()
  void releaseLease()
})
</script>

<template>
  <div class="page design-editor">
    <div class="page-header">
      <div>
        <h1 class="page-title">
          {{ draft?.name || '设计草稿' }}
          <el-tag size="small" :type="kind === 'workflow' ? 'warning' : 'primary'" effect="plain">
            {{ kindLabelText }}
          </el-tag>
        </h1>
        <p class="page-subtitle">
          修订 <span class="mono">r{{ draft?.revision ?? '—' }}</span>
          · 最近保存 {{ formatDateTime(draft?.updatedAt) }}
          · 同一草稿同时只允许一位编辑者；保存后可将草稿发布到运行态。
        </p>
      </div>
      <div class="page-actions">
        <router-link to="/design">
          <el-button>返回列表</el-button>
        </router-link>
        <el-button
          :loading="saving"
          :disabled="!canEdit"
          data-testid="design-save"
          @click="save()"
        >
          保存草稿
        </el-button>
        <el-button
          type="primary"
          :loading="publishing"
          :disabled="!canEdit"
          data-testid="design-publish"
          @click="saveAndPublish"
        >
          保存并发布
        </el-button>
        <el-button
          type="danger"
          plain
          :loading="deleting"
          :disabled="!canEdit"
          data-testid="design-delete"
          @click="removeDraft"
        >
          删除草稿
        </el-button>
      </div>
    </div>

    <el-alert
      v-if="loadError"
      :title="loadError"
      type="error"
      show-icon
      :closable="false"
      data-testid="design-load-error"
    />

    <template v-if="draft && !loadError">
      <div v-if="loading" class="design-loading">正在加载设计草稿…</div>

      <el-alert
        v-if="!loading && leaseState === 'mine'"
        type="success"
        :closable="false"
        show-icon
        data-testid="design-lease-mine"
      >
        <template #title>你正在编辑此草稿</template>
        <template #default>
          已持有编辑租约（至 {{ formatClock(leaseExpiresAt) }}；每 30 秒自动续租，离开页面自动释放）。
        </template>
      </el-alert>
      <el-alert
        v-else-if="!loading && leaseState === 'other'"
        type="warning"
        :closable="false"
        show-icon
        data-testid="design-lease-other"
      >
        <template #title>只读：草稿正在被其他用户编辑</template>
        <template #default>
          当前编辑者 <span class="mono">{{ shortId(leaseOwner) }}</span>，租约至
          {{ formatClock(leaseExpiresAt) }}。租约到期或对方释放后可接管编辑。
          <el-button
            size="small"
            class="design-lease-btn"
            data-testid="design-take-lease"
            @click="acquireClick"
          >
            重新尝试接管
          </el-button>
        </template>
      </el-alert>
      <el-alert
        v-else-if="!loading"
        type="info"
        :closable="false"
        show-icon
        data-testid="design-lease-none"
      >
        <template #title>尚未持有编辑租约（只读）</template>
        <template #default>
          同一草稿同时只允许一位用户编辑；获取租约后才能保存、发布与删除。
          <el-button
            size="small"
            class="design-lease-btn"
            data-testid="design-take-lease"
            @click="acquireClick"
          >
            获取编辑租约
          </el-button>
        </template>
      </el-alert>

      <div v-if="actionError" class="design-alert-row" data-testid="design-error">
        <el-alert
          :title="actionError"
          type="error"
          show-icon
          :closable="false"
          class="design-alert-flex"
        />
        <el-button size="small" :loading="loading" data-testid="design-reload" @click="reloadFromServer">
          重新加载草稿
        </el-button>
      </div>
      <el-alert
        v-if="notice"
        :title="notice"
        type="success"
        show-icon
        :closable="false"
        data-testid="design-notice"
      />

      <div class="card">
        <div class="design-editor-bar">
          <label class="design-bar-item design-bar-name">
            <span class="design-label">设计名称</span>
            <el-input
              v-model="name"
              aria-label="设计名称"
              placeholder="草稿名称（必填）"
              maxlength="120"
              :disabled="!canEdit"
              data-testid="design-title-input"
            />
          </label>
          <div class="design-bar-item">
            <span class="design-label">编辑方式</span>
            <el-radio-group v-model="modeProxy" size="small" data-testid="design-mode">
              <el-radio-button value="visual">可视化编辑</el-radio-button>
              <el-radio-button value="json">JSON 源码</el-radio-button>
            </el-radio-group>
          </div>
          <div class="design-bar-item">
            <span class="design-label">保存状态</span>
            <el-tag v-if="dirty" type="warning" effect="plain" data-testid="design-dirty">未保存修改</el-tag>
            <el-tag v-else type="success" effect="plain" data-testid="design-saved">已保存</el-tag>
            <span v-if="lastAutoSaveAt" class="design-hint" data-testid="design-autosaved">
              自动保存于 {{ lastAutoSaveAt }}
            </span>
          </div>
        </div>

        <div class="design-editor-body">
          <template v-if="mode === 'visual'">
            <MetadataDesignForm
              v-if="kind === 'metadata'"
              v-model="metadataForm"
              :disabled="!canEdit"
            />
            <WorkflowDesignForm v-else v-model="workflowForm" :disabled="!canEdit" />
          </template>
          <template v-else>
            <p class="design-hint">
              JSON 源码模式直接编辑草稿定义；合法 JSON 会实时同步到可视化表单，保存或切回可视化时按设计结构收敛字段。非法 JSON 不会被保存。
            </p>
            <el-input
              v-model="jsonText"
              type="textarea"
              :rows="26"
              class="design-json"
              aria-label="定义 JSON"
              spellcheck="false"
              :disabled="!canEdit"
              data-testid="design-json-input"
            />
            <el-alert
              v-if="jsonError"
              :title="jsonError"
              type="error"
              show-icon
              :closable="false"
              class="mt-12"
              data-testid="design-json-error"
            />
          </template>
        </div>
      </div>

      <div v-if="!loading && validationErrors.length > 0" class="card design-validation" data-testid="design-validation">
        <h3 class="design-validation-title">校验清单（发布前需全部解决，共 {{ validationErrors.length }} 项）</h3>
        <ul>
          <li v-for="(error, index) in validationErrors" :key="index">{{ error }}</li>
        </ul>
      </div>
      <div v-else-if="!loading" class="card design-validation design-validation-ok" data-testid="design-validation-ok">
        校验通过：当前定义满足发布要求。
      </div>
    </template>
  </div>
</template>

<style scoped>
.design-editor .page-title {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.design-loading {
  padding: 32px 0;
  text-align: center;
  color: var(--mw-muted);
}

.design-alert-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.design-alert-flex {
  flex: 1;
  min-width: 240px;
}

.design-lease-btn {
  margin-left: 8px;
}

.design-editor-bar {
  display: flex;
  align-items: flex-end;
  gap: 16px;
  flex-wrap: wrap;
  padding-bottom: 14px;
  margin-bottom: 14px;
  border-bottom: 1px solid var(--mw-border);
}

.design-bar-item {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.design-bar-name {
  flex: 1;
  min-width: 220px;
  max-width: 460px;
}

.design-label {
  font-size: 12px;
  color: var(--mw-sub);
}

.design-hint {
  margin: 0 0 10px;
  color: var(--mw-muted);
  font-size: 12px;
  line-height: 1.6;
}

.design-json :deep(textarea) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 12px;
  line-height: 1.5;
}

.design-validation-title {
  margin: 0 0 8px;
  font-size: 14px;
  color: #b45309;
}

.design-validation ul {
  margin: 0;
  padding-left: 20px;
  color: var(--mw-sub);
  font-size: 13px;
  line-height: 1.8;
}

.design-validation-ok {
  color: #15803d;
  font-size: 13px;
}
</style>
