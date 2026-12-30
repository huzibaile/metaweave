<script setup lang="ts">
// 设计工作台编辑器（DEF-034）：可视化/JSON 双向编辑、多人协作在线状态、修订号乐观锁与发布。
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { onBeforeRouteLeave, useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api } from '@/api/api'
import { ApiError, friendlyError, isForbidden } from '@/api/client'
import type { DesignDraft, DesignEditor } from '@/api/types'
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
import { registerActivePresenceRelease, unregisterActivePresenceRelease } from '@/design/activePresence'
import { emptyDesignPermissions, loadDesignPermissions, type DesignPermissions } from '@/design/permissions'
import ForbiddenState from '@/components/ForbiddenState.vue'
import MetadataDesignForm from '@/components/design/MetadataDesignForm.vue'
import WorkflowDesignForm from '@/components/design/WorkflowDesignForm.vue'
import { formatDateTime } from '@/utils/format'

// 心跳间隔须明显小于后端在线状态 TTL（60 秒）；每次心跳同时带回最新修订与在线协作者。
const HEARTBEAT_MS = 15_000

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
const forbidden = ref(false)
const permissions = ref<DesignPermissions>(emptyDesignPermissions())
const actionError = ref('')
const notice = ref('')
const saving = ref(false)
const publishing = ref(false)
const deleting = ref(false)
// 多人协作：在线协作者（不排他，每人一行在线状态）、服务端已有更新的修订、冲突处理对话框。
const editors = ref<DesignEditor[]>([])
const presenceError = ref('')
// DEF-034 离线口径：不做 CRDT/OT 与离线合并，也不缓存未保存草稿到浏览器存储；
// 断网期间编辑器只读，未保存内容仅留在当前页面内存中，恢复网络后按 revision 乐观锁继续保存或走冲突处理。
const online = ref(typeof navigator === 'undefined' ? true : navigator.onLine !== false)
function handleOffline(): void {
  online.value = false
  cancelAutoSave()
}
function handleOnline(): void {
  online.value = true
}
const remoteRevision = ref<number | null>(null)
const conflictOpen = ref(false)
const conflictLatest = ref<DesignDraft | null>(null)
let heartbeat: ReturnType<typeof setInterval> | undefined
// 已登记在线状态的草稿 ID；路由切换时用它释放旧草稿（此时 draftId 已是新值）。
let joinedDraftId = ''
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
// 多人协作：design.write 持有者都可编辑（design.manage 为兼容别名），不设排他租约（ADR-058）。
const canEdit = computed(
  () => permissions.value.write && online.value && !loading.value && !!draft.value && !loadError.value,
)
// 「保存并发布」按钮入口需 design.publish；发布数据面仍按既有元数据/流程注册权限把关。
const canPublish = computed(() => permissions.value.publish && canEdit.value)
const otherEditors = computed(() =>
  editors.value.filter((editor) => editor.principalId !== auth.principalId),
)
const autoSaveEligible = computed(() => {
  if (!canEdit.value || !dirty.value || saving.value || publishing.value || deleting.value) return false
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
    if (caught.status === 404) return '设计草稿不存在或已被删除。'
    if (caught.code === 'revision_conflict') {
      return '草稿已被其他会话更新（修订冲突），请重新加载最新内容，或用你的内容覆盖保存。'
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

function editorLabel(principalId: string): string {
  return principalId === auth.principalId ? '你' : shortId(principalId)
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

// applyDraft 用服务端草稿覆盖本地编辑区。keepMode=true 用于协作同步（不打断当前可视化/JSON 模式）。
function applyDraft(d: DesignDraft, keepMode = false): void {
  draft.value = d
  kind.value = d.kind === 'workflow' ? 'workflow' : 'metadata'
  name.value = d.name
  const definition = definitionFromDraft(kind.value, d.definition ?? {})
  replaceForms(definition)
  jsonText.value = definitionToJson(definition)
  jsonError.value = ''
  savedSnapshot.value = snapshotOf(d.name, definition)
  editors.value = d.editors ?? []
  if (!keepMode) mode.value = 'visual'
}

// syncFromServer 处理心跳带回来的最新草稿：总是刷新在线协作者；修订更新时，
// 本地无未保存修改则自动加载，否则只提示（绝不静默覆盖本地正在编辑的内容）。
function syncFromServer(latest: DesignDraft): void {
  editors.value = latest.editors ?? []
  const current = draft.value
  if (!current) return
  if (latest.revision > current.revision) {
    if (!dirty.value && !saving.value && !publishing.value && !deleting.value) {
      applyDraft(latest, true)
      remoteRevision.value = null
      notice.value = `已同步其他协作者保存的最新版本（r${latest.revision}）。`
    } else {
      remoteRevision.value = latest.revision
    }
  } else if (latest.revision === current.revision) {
    remoteRevision.value = null
  }
}

async function heartbeatTick(): Promise<void> {
  if (!joinedDraftId) return
  try {
    const latest = await api.touchDesignPresence(joinedDraftId)
    presenceError.value = ''
    syncFromServer(latest)
  } catch (caught) {
    if (caught instanceof ApiError && caught.status === 404) {
      stopHeartbeat()
      joinFailed()
      loadError.value = '设计草稿不存在或已被删除。'
    } else {
      presenceError.value = describeError(caught)
    }
  }
}

function startHeartbeat(): void {
  stopHeartbeat()
  heartbeat = setInterval(() => {
    void heartbeatTick()
  }, HEARTBEAT_MS)
}

function joinFailed(): void {
  joinedDraftId = ''
  unregisterActivePresenceRelease(leavePresence)
}

async function joinPresence(): Promise<void> {
  try {
    const latest = await api.touchDesignPresence(draftId.value)
    presenceError.value = ''
    joinedDraftId = draftId.value
    registerActivePresenceRelease(leavePresence)
    startHeartbeat()
    syncFromServer(latest)
  } catch (caught) {
    if (caught instanceof ApiError && caught.status === 404) {
      loadError.value = '设计草稿不存在或已被删除。'
    } else {
      presenceError.value = describeError(caught)
    }
  }
}

// leavePresence 移除本人的在线状态（不阻塞其他人编辑）；离开页面/退出登录时尽力调用。
async function leavePresence(): Promise<void> {
  stopHeartbeat()
  unregisterActivePresenceRelease(leavePresence)
  const id = joinedDraftId
  joinedDraftId = ''
  if (!id) return
  editors.value = editors.value.filter((editor) => editor.principalId !== auth.principalId)
  try {
    await api.releaseDesignPresence(id)
  } catch {
    // 移除失败时在线状态到期自动消失
  }
}

async function loadAndEnter(): Promise<void> {
  loading.value = true
  loadError.value = ''
  forbidden.value = false
  actionError.value = ''
  notice.value = ''
  presenceError.value = ''
  remoteRevision.value = null
  conflictOpen.value = false
  conflictLatest.value = null
  try {
    const [loaded, granted] = await Promise.all([
      api.getDesignDraft(draftId.value),
      loadDesignPermissions(),
    ])
    permissions.value = granted
    if (!granted.read) {
      // 与 HTTP 403（code=forbidden）同一语义：统一展示 R2 裁决的无权限文案。
      forbidden.value = true
      return
    }
    applyDraft(loaded)
    if (kind.value === 'workflow' && schemaStore.schemas.length === 0) {
      void schemaStore.load().catch(() => {})
    }
    // 只读成员（仅 design.read）不加入在线状态，避免写入心跳被拒绝。
    if (granted.write) await joinPresence()
  } catch (caught) {
    forbidden.value = isForbidden(caught)
    loadError.value = forbidden.value ? '' : describeError(caught)
  } finally {
    loading.value = false
  }
}

// reloadFromServer 丢弃本地未保存修改，重新读取服务端最新草稿（保留当前编辑方式）。
async function reloadFromServer(): Promise<void> {
  loading.value = true
  actionError.value = ''
  try {
    const latest = await api.getDesignDraft(draftId.value)
    applyDraft(latest, mode.value === 'json')
    remoteRevision.value = null
    notice.value = '已加载服务端最新草稿内容。'
  } catch (caught) {
    actionError.value = `重新加载失败：${describeError(caught)}`
  } finally {
    loading.value = false
  }
}

async function openConflict(): Promise<void> {
  try {
    conflictLatest.value = await api.getDesignDraft(draftId.value)
    conflictOpen.value = true
  } catch (caught) {
    actionError.value = `修订冲突，且获取最新版本失败：${describeError(caught)}`
  }
}

// loadConflictLatest 在冲突对话框中选择「加载最新版本」：丢弃本地修改。
function loadConflictLatest(): void {
  const latest = conflictLatest.value
  if (!latest) return
  applyDraft(latest, true)
  conflictOpen.value = false
  conflictLatest.value = null
  actionError.value = ''
  remoteRevision.value = null
  notice.value = `已加载最新版本（r${latest.revision}），本地未保存的修改已丢弃。`
  ElMessage.info('已加载最新版本。')
}

// overwriteConflict 在冲突对话框中选择「覆盖保存」：以最新修订号为基线提交当前内容。
async function overwriteConflict(): Promise<void> {
  const latest = conflictLatest.value
  conflictOpen.value = false
  if (!latest) return
  actionError.value = ''
  const ok = await save({ baseRevisionOverride: latest.revision })
  if (ok) {
    conflictLatest.value = null
    ElMessage.success('已用当前内容覆盖保存。')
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

async function save(options?: { silent?: boolean; baseRevisionOverride?: number }): Promise<boolean> {
  actionError.value = ''
  notice.value = ''
  if (loading.value || !draft.value) {
    actionError.value = '草稿尚未加载完成或不可用，无法保存。'
    return false
  }
  if (saving.value) return false
  if (!permissions.value.write) {
    actionError.value = '保存失败：需要设计工作台编辑权限（design.write 或 design.manage）。'
    return false
  }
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
  const baseRevision = options?.baseRevisionOverride ?? draft.value.revision
  saving.value = true
  try {
    const updated = await api.saveDesignDraft(draftId.value, {
      name: trimmed,
      definition,
      baseRevision,
    })
    if (draft.value) draft.value = { ...draft.value, ...updated }
    editors.value = updated.editors ?? editors.value
    if (name.value.trim() === trimmed) name.value = updated.name
    savedSnapshot.value = sentSnapshot
    remoteRevision.value = null
    if (options?.silent) lastAutoSaveAt.value = formatClock(new Date().toISOString())
    else ElMessage.success('草稿已保存。')
    return true
  } catch (caught) {
    if (caught instanceof ApiError && caught.code === 'revision_conflict') {
      actionError.value = `保存失败：${describeError(caught)}`
      await openConflict()
      return false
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
  if (loading.value || !draft.value) {
    actionError.value = '草稿尚未加载完成或不可用，无法发布。'
    return
  }
  if (!permissions.value.publish) {
    actionError.value = '需要设计工作台发布权限（design.publish 或 design.manage）。'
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
  if (!permissions.value.write) {
    actionError.value = '删除失败：需要设计工作台编辑权限（design.write 或 design.manage）。'
    return
  }
  try {
    await ElMessageBox.confirm(
      `确定删除草稿「${name.value.trim() || '未命名'}」吗？已发布到运行态的版本不受影响；其他在线协作者将看到草稿已被删除。`,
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
    unregisterActivePresenceRelease(leavePresence)
    joinedDraftId = ''
    editors.value = []
    ElMessage.success('草稿已删除。')
    await router.replace({ name: 'design' })
  } catch (caught) {
    actionError.value = `删除失败：${describeError(caught)}`
  } finally {
    deleting.value = false
  }
}

function releaseOnPageHide(): void {
  if (!joinedDraftId || !auth.token) return
  try {
    void fetch(`/api/v1/design/drafts/${encodeURIComponent(joinedDraftId)}/presence`, {
      method: 'DELETE',
      headers: { Authorization: `Bearer ${auth.token}` },
      keepalive: true,
    }).catch(() => {})
  } catch {
    // 页面关闭阶段的尽力释放；失败时在线状态到期自动消失
  }
}

watch(draftId, async (next, previous) => {
  if (!next || next === previous) return
  await leavePresence()
  await loadAndEnter()
})

onMounted(() => {
  window.addEventListener('pagehide', releaseOnPageHide)
  window.addEventListener('offline', handleOffline)
  window.addEventListener('online', handleOnline)
  void loadAndEnter()
})

onBeforeRouteLeave(async () => {
  await leavePresence()
  return true
})

onBeforeUnmount(() => {
  window.removeEventListener('pagehide', releaseOnPageHide)
  window.removeEventListener('offline', handleOffline)
  window.removeEventListener('online', handleOnline)
  cancelAutoSave()
  void leavePresence()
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
          <el-tag v-if="!loading && draft && !loadError && !permissions.write" size="small" type="info" effect="plain" data-testid="design-readonly-tag">
            只读（design.read）
          </el-tag>
        </h1>
        <p class="page-subtitle">
          修订 <span class="mono">r{{ draft?.revision ?? '—' }}</span>
          · 最近保存 {{ formatDateTime(draft?.updatedAt) }}
          · 多人可同时协作编辑（在线状态每 15 秒同步）；保存后可将草稿发布到运行态。
        </p>
      </div>
      <div class="page-actions">
        <router-link to="/design">
          <el-button>返回列表</el-button>
        </router-link>
        <el-button
          v-if="permissions.write"
          :loading="saving"
          :disabled="!canEdit"
          data-testid="design-save"
          @click="save()"
        >
          保存草稿
        </el-button>
        <el-button
          v-if="permissions.write"
          type="primary"
          :loading="publishing"
          :disabled="!canPublish"
          :title="permissions.publish ? '' : '需要设计工作台发布权限（design.publish 或 design.manage）'"
          data-testid="design-publish"
          @click="saveAndPublish"
        >
          保存并发布
        </el-button>
        <el-button
          v-if="permissions.write"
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

    <ForbiddenState v-if="forbidden">
      <template #extra>
        <el-button @click="loadAndEnter">重试</el-button>
      </template>
    </ForbiddenState>

    <el-alert
      v-else-if="loadError"
      :title="loadError"
      type="error"
      show-icon
      :closable="false"
      data-testid="design-load-error"
    />

    <template v-if="draft && !loadError && !forbidden">
      <div v-if="loading" class="design-loading">正在加载设计草稿…</div>

      <el-alert
        v-if="!loading && !permissions.write"
        type="info"
        :closable="false"
        show-icon
        data-testid="design-readonly-hint"
        title="当前账号只有设计工作台查看权限（design.read）：可查看草稿内容，不能编辑、保存或发布，也不参与在线协作。"
      />

      <el-alert
        v-if="!online"
        type="warning"
        :closable="false"
        show-icon
        data-testid="design-offline-hint"
        title="网络已断开：编辑器进入只读离线状态。"
      >
        <template #default>
          当前版本采用在线整稿协作（revision 乐观锁 + 在线状态），不做 CRDT/OT 逐键同步，也不支持离线草稿合并：断网期间不能编辑、保存或发布，未保存修改只保留在本页内存且不写入浏览器缓存；恢复网络后若他人已保存新版本，保存会提示冲突，由你选择加载最新内容或覆盖保存。
        </template>
      </el-alert>

      <el-alert
        v-if="!loading && permissions.write"
        :type="otherEditors.length > 0 ? 'warning' : 'success'"
        :closable="false"
        show-icon
        data-testid="design-presence"
      >
        <template #title>
          多人协作 · 当前在线 {{ editors.length }} 人<template v-if="otherEditors.length > 0">（另有 {{ otherEditors.length }} 位协作者）</template>
        </template>
        <template #default>
          <span class="design-presence-line">
            <el-tag
              v-for="editor in editors"
              :key="editor.principalId"
              size="small"
              effect="plain"
              class="design-editor-tag"
              data-testid="design-editor-tag"
            >{{ editorLabel(editor.principalId) }}</el-tag>
          </span>
          <span class="design-hint design-presence-hint">
            多人可同时编辑同一草稿；保存按修订号校验，不会静默覆盖他人修改。每 15 秒同步在线状态与最新修订。
          </span>
        </template>
      </el-alert>

      <el-alert
        v-if="remoteRevision !== null"
        type="warning"
        :closable="false"
        show-icon
        data-testid="design-remote-newer"
      >
        <template #title>其他协作者已保存新版本（r{{ remoteRevision }}），你本地有未保存修改</template>
        <template #default>
          <el-button size="small" class="design-lease-btn" data-testid="design-remote-reload" @click="reloadFromServer">
            加载最新内容（丢弃我的修改）
          </el-button>
          <el-button size="small" type="warning" plain class="design-lease-btn" data-testid="design-remote-conflict" @click="openConflict">
            用我的内容覆盖保存…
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

      <el-alert
        v-if="presenceError"
        :title="`协作状态同步失败：${presenceError}`"
        type="warning"
        show-icon
        :closable="false"
        data-testid="design-presence-error"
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

    <el-dialog
      v-model="conflictOpen"
      title="草稿已被其他会话更新"
      width="560px"
      append-to-body
      data-testid="design-conflict-dialog"
    >
      <p class="design-conflict-text">
        服务端已是修订 <span class="mono">r{{ conflictLatest?.revision ?? '—' }}</span>（最近保存：
        {{ formatDateTime(conflictLatest?.updatedAt) }}），你的修改基于本地修订
        <span class="mono">r{{ draft?.revision ?? '—' }}</span>。直接保存会以你的当前内容覆盖对方刚保存的版本。
      </p>
      <p class="design-conflict-text">
        建议先「加载最新版本」查看对方修改；如确认以你的内容为准，可选择「覆盖保存」。
      </p>
      <template #footer>
        <el-button data-testid="design-conflict-reload" @click="loadConflictLatest">
          加载最新版本（丢弃我的修改）
        </el-button>
        <el-button type="warning" data-testid="design-conflict-overwrite" @click="overwriteConflict">
          覆盖保存
        </el-button>
      </template>
    </el-dialog>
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

.design-presence-line {
  margin-right: 8px;
}

.design-editor-tag {
  margin-right: 4px;
}

.design-presence-hint {
  display: inline;
}

.design-conflict-text {
  margin: 0 0 10px;
  line-height: 1.7;
  color: var(--mw-sub);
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
