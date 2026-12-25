<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api } from '@/api/api'
import { downloadFile, fetchAuthorizedBlob, friendlyError, isForbidden } from '@/api/client'
import type { DmsDocument, DmsPreviewInfo, DmsVersion } from '@/api/types'
import { useAuthStore } from '@/stores/auth'
import { useDmsPermissionStore, type DmsCapability } from '@/stores/dmsPermissions'
import {
  docStateLabel,
  docStateTagType,
  formatBytes,
  formatDateTime,
  isLockActive,
} from '@/utils/format'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const dmsPermissions = useDmsPermissionStore()

const docId = computed(() => String(route.params.id ?? ''))
const encId = computed(() => encodeURIComponent(docId.value))
const me = computed(() => auth.principalId ?? '')

const doc = ref<DmsDocument | null>(null)
const versions = ref<DmsVersion[]>([])
const loading = ref(true)
const error = ref('')
const forbidden = ref(false)
const busy = ref('')

const latestVersion = computed(
  () => versions.value.find((item) => item.versionNo === doc.value?.currentVersion) ?? null,
)

const isFinalized = computed(() => doc.value?.state === 'finalized')
const locked = computed(() => (doc.value ? isLockActive(doc.value) : false))
const lockedByMe = computed(() => locked.value && doc.value?.lockedBy === me.value)
const lockedByOther = computed(() => locked.value && doc.value?.lockedBy !== me.value)

const canWrite = computed(() => dmsPermissions.permissions.write === true)
const canFinalize = computed(() => dmsPermissions.permissions.finalize === true)
const canAdmin = computed(() => dmsPermissions.permissions.admin === true)

const finalizeBlockReason = computed(() => {
  if (!doc.value || isFinalized.value) return ''
  if (doc.value.currentVersion < 1) return '文档还没有版本，不能定稿。'
  if (lockedByOther.value) return '文档被他人检出，无法定稿。'
  if (latestVersion.value && latestVersion.value.uploader === me.value) {
    return '你是当前版本的上传者，定稿需由其他成员执行（四眼复核）。'
  }
  return ''
})

const uploadDialog = reactive({
  visible: false,
  file: null as File | null,
  label: '',
  comment: '',
  saving: false,
  error: '',
})
const fileInput = ref<HTMLInputElement | null>(null)

const rollbackDialog = reactive({
  visible: false,
  versionNo: 0,
  comment: '',
  saving: false,
  error: '',
})

const reopenDialog = reactive({
  visible: false,
  reason: '',
  saving: false,
  error: '',
})

const renameDialog = reactive({
  visible: false,
  title: '',
  saving: false,
  error: '',
})

function can(capability: DmsCapability): boolean {
  return dmsPermissions.permissions[capability] === true
}

async function load(): Promise<void> {
  loading.value = true
  error.value = ''
  forbidden.value = false
  try {
    const found = await api.getDmsDocument(docId.value)
    doc.value = found
    const list = await api.listDmsVersions(docId.value)
    versions.value = list.versions ?? []
  } catch (caught) {
    doc.value = null
    versions.value = []
    if (isForbidden(caught)) forbidden.value = true
    error.value = friendlyError(caught)
  } finally {
    loading.value = false
  }
}

watch(
  docId,
  () => {
    void load()
  },
  { immediate: true },
)

async function run(name: string, fn: () => Promise<void>): Promise<void> {
  if (busy.value) return
  busy.value = name
  try {
    await fn()
  } catch (caught) {
    ElMessage.error(friendlyError(caught))
  } finally {
    busy.value = ''
  }
}

async function doLock(): Promise<void> {
  if (!doc.value) return
  const renew = lockedByMe.value
  await run('lock', async () => {
    const updated = await api.lockDmsDocument(docId.value)
    doc.value = updated
    ElMessage.success(renew ? '检出锁已续期' : '已检出')
  })
}

async function doUnlock(): Promise<void> {
  await run('unlock', async () => {
    const updated = await api.unlockDmsDocument(docId.value, false)
    doc.value = updated
    ElMessage.success('已释放检出锁')
  })
}

async function doForceUnlock(): Promise<void> {
  if (!doc.value) return
  try {
    await ElMessageBox.confirm(
      `文档当前由 ${doc.value.lockedBy} 检出。强制解锁后对方将无法继续上传。确定强制解锁吗？`,
      '强制解锁',
      { type: 'warning', confirmButtonText: '强制解锁', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  await run('force-unlock', async () => {
    const updated = await api.unlockDmsDocument(docId.value, true)
    doc.value = updated
    ElMessage.success('已强制解锁')
  })
}

async function doFinalize(): Promise<void> {
  if (!doc.value || !doc.value.id) return
  try {
    await ElMessageBox.confirm(
      `定稿后文档不可再修改（仅可查看、下载或复制为新文档），只有有权限的管理员可以填写理由取消定稿。确定将 v${doc.value.currentVersion} 定稿吗？`,
      '定稿确认',
      { type: 'warning', confirmButtonText: '定稿', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  await run('finalize', async () => {
    const updated = await api.finalizeDmsDocument(docId.value)
    doc.value = updated
    ElMessage.success('文档已定稿')
  })
}

function openUpload(): void {
  uploadDialog.file = null
  uploadDialog.label = ''
  uploadDialog.comment = ''
  uploadDialog.error = ''
  uploadDialog.visible = true
}

function onFilePicked(event: Event): void {
  const target = event.target as HTMLInputElement
  uploadDialog.file = target.files && target.files[0] ? target.files[0] : null
}

function pickFile(): void {
  fileInput.value?.click()
}

async function submitUpload(): Promise<void> {
  if (!doc.value) return
  uploadDialog.error = ''
  if (!uploadDialog.file) {
    uploadDialog.error = '请选择要上传的文件。'
    return
  }
  uploadDialog.saving = true
  try {
    const wasLockedByMe = lockedByMe.value
    const created = await api.uploadDmsVersion(docId.value, uploadDialog.file, {
      label: uploadDialog.label.trim() || undefined,
      comment: uploadDialog.comment.trim() || undefined,
      baseVersion: doc.value.currentVersion,
    })
    uploadDialog.visible = false
    ElMessage.success(
      `已上传为 v${created.versionNo}${wasLockedByMe ? '，检出锁已自动释放' : ''}`,
    )
    await load()
  } catch (caught) {
    uploadDialog.error = friendlyError(caught)
  } finally {
    uploadDialog.saving = false
  }
}

function openRollback(version: DmsVersion): void {
  rollbackDialog.versionNo = version.versionNo
  rollbackDialog.comment = ''
  rollbackDialog.error = ''
  rollbackDialog.visible = true
}

async function submitRollback(): Promise<void> {
  if (!doc.value) return
  rollbackDialog.error = ''
  const comment = rollbackDialog.comment.trim()
  if (comment === '') {
    rollbackDialog.error = '回滚必须填写原因。'
    return
  }
  rollbackDialog.saving = true
  try {
    const result = await api.rollbackDmsDocument(docId.value, rollbackDialog.versionNo, comment)
    rollbackDialog.visible = false
    ElMessage.success(`已回滚，生成新版本 v${result.versionNo}`)
    await load()
  } catch (caught) {
    rollbackDialog.error = friendlyError(caught)
  } finally {
    rollbackDialog.saving = false
  }
}

function openReopen(): void {
  reopenDialog.reason = ''
  reopenDialog.error = ''
  reopenDialog.visible = true
}

async function submitReopen(): Promise<void> {
  reopenDialog.error = ''
  const reason = reopenDialog.reason.trim()
  if (reason === '') {
    reopenDialog.error = '取消定稿必须填写理由。'
    return
  }
  reopenDialog.saving = true
  try {
    const updated = await api.reopenDmsDocument(docId.value, reason)
    doc.value = updated
    reopenDialog.visible = false
    ElMessage.success('已取消定稿，文档回到编辑中')
    await load()
  } catch (caught) {
    reopenDialog.error = friendlyError(caught)
  } finally {
    reopenDialog.saving = false
  }
}

function openRename(): void {
  renameDialog.title = doc.value?.title ?? ''
  renameDialog.error = ''
  renameDialog.visible = true
}

async function submitRename(): Promise<void> {
  renameDialog.error = ''
  const title = renameDialog.title.trim()
  if (title === '') {
    renameDialog.error = '请输入文档标题。'
    return
  }
  if (title.length > 200) {
    renameDialog.error = '文档标题不能超过 200 个字符。'
    return
  }
  renameDialog.saving = true
  try {
    const updated = await api.renameDmsDocument(docId.value, title)
    doc.value = updated
    renameDialog.visible = false
    ElMessage.success('标题已更新')
  } catch (caught) {
    renameDialog.error = friendlyError(caught)
  } finally {
    renameDialog.saving = false
  }
}

async function downloadCurrent(): Promise<void> {
  if (!doc.value) return
  try {
    await downloadFile(
      `/dms/documents/${encId.value}/download`,
      latestVersion.value?.filename || doc.value.title || 'document',
    )
  } catch (caught) {
    ElMessage.error(friendlyError(caught))
  }
}

async function downloadVersion(version: DmsVersion): Promise<void> {
  try {
    await downloadFile(
      `/dms/documents/${encId.value}/versions/${version.versionNo}/download`,
      version.filename,
    )
  } catch (caught) {
    ElMessage.error(friendlyError(caught))
  }
}

const preview = reactive({
  visible: false,
  loading: false,
  error: '',
  info: null as DmsPreviewInfo | null,
  url: '',
})

function revokePreviewUrl(): void {
  if (preview.url) {
    URL.revokeObjectURL(preview.url)
    preview.url = ''
  }
}

function closePreview(): void {
  preview.visible = false
  revokePreviewUrl()
}

async function openPreview(): Promise<void> {
  if (!doc.value) return
  revokePreviewUrl()
  preview.info = null
  preview.error = ''
  preview.loading = true
  preview.visible = true
  try {
    const info = await api.getDmsPreviewMeta(docId.value)
    preview.info = info
    if (info.status !== 'ready') {
      preview.error = info.reason || (info.status === 'unsupported' ? '当前格式不支持在线预览，可下载后查看。' : '预览生成失败，可稍后重试或下载原文件。')
      return
    }
    const blob = await fetchAuthorizedBlob(`/dms/documents/${encId.value}/preview`)
    preview.url = URL.createObjectURL(blob)
  } catch (caught) {
    preview.error = friendlyError(caught)
  } finally {
    preview.loading = false
  }
}

onBeforeUnmount(revokePreviewUrl)

const copyBusy = ref(false)

async function copyAsNew(): Promise<void> {
  if (!doc.value || copyBusy.value) return
  try {
    await ElMessageBox.confirm(
      `将创建一个新文档（编辑中），并把当前版本 v${doc.value.currentVersion} 的内容复制为其 v1。新文档标题为「${doc.value.title}（副本）」。`,
      '复制为新文档',
      { type: 'info', confirmButtonText: '复制', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  copyBusy.value = true
  let createdId = ''
  try {
    const blob = await fetchAuthorizedBlob(
      `/dms/documents/${encId.value}/versions/${doc.value.currentVersion}/download`,
    )
    const latest = latestVersion.value
    const created = await api.createDmsDocument({
      nodeId: doc.value.nodeId,
      docType: doc.value.docType,
      title: `${doc.value.title}（副本）`.slice(0, 200),
    })
    createdId = created.id
    const file = new File(
      [blob],
      latest?.filename || doc.value.title || 'document',
      { type: latest?.contentType || blob.type || 'application/octet-stream' },
    )
    await api.uploadDmsVersion(created.id, file, {
      label: `复制自 v${doc.value.currentVersion}`,
    })
    ElMessage.success('已复制为新文档')
    await router.push({ name: 'dms-document', params: { id: created.id } })
  } catch (caught) {
    ElMessage.error(friendlyError(caught))
    if (createdId) await router.push({ name: 'dms-document', params: { id: createdId } })
  } finally {
    copyBusy.value = false
  }
}

function backToDms(): void {
  void router.push({ name: 'dms' })
}

</script>

<template>
  <div class="page">
    <div class="page-header">
      <div>
        <h1 class="page-title">文档详情</h1>
        <p class="page-subtitle">版本、检出锁与定稿状态。</p>
      </div>
      <div class="page-actions">
        <el-button @click="backToDms">返回文档区</el-button>
      </div>
    </div>

    <div v-if="loading" class="card muted">正在加载文档…</div>

    <div v-else-if="forbidden" class="card">
      <el-result icon="warning" title="无权访问该文档" sub-title="当前账号没有查看该文档的权限。如需访问，请联系管理员授权。">
        <template #extra>
          <el-button @click="backToDms">返回文档区</el-button>
        </template>
      </el-result>
    </div>

    <div v-else-if="error" class="card">
      <el-result icon="warning" title="无法打开文档" :sub-title="error">
        <template #extra>
          <el-button @click="load">重试</el-button>
          <el-button @click="backToDms">返回文档区</el-button>
        </template>
      </el-result>
    </div>

    <template v-else-if="doc">
      <div class="card">
        <div class="doc-head">
          <div>
            <h1 class="page-title">
              {{ doc.title }}
              <el-tag :type="docStateTagType(doc.state)" size="small">{{ docStateLabel(doc.state) }}</el-tag>
            </h1>
            <p class="page-subtitle">
              文档类型 {{ doc.docType }} · 当前版本 <b>v{{ doc.currentVersion }}</b> · 文档
              <span class="mono">{{ doc.id }}</span>
            </p>
          </div>
          <div class="page-actions">
            <el-button
              v-if="doc.currentVersion >= 1"
              type="primary"
              :loading="preview.loading"
              @click="openPreview"
            >
              在线预览
            </el-button>
            <el-button
              v-if="doc.currentVersion >= 1"
              type="primary"
              plain
              :loading="busy === 'download'"
              @click="downloadCurrent"
            >
              下载当前版本
            </el-button>
            <el-button
              v-if="canWrite && !isFinalized && !lockedByOther"
              :loading="busy === 'lock'"
              @click="doLock"
            >
              {{ lockedByMe ? '续期检出' : '检出' }}
            </el-button>
            <el-button v-if="canWrite && lockedByMe" :loading="busy === 'unlock'" @click="doUnlock">
              释放检出
            </el-button>
            <el-button
              v-if="canAdmin && lockedByOther"
              type="warning"
              plain
              :loading="busy === 'force-unlock'"
              @click="doForceUnlock"
            >
              强制解锁
            </el-button>
          </div>
        </div>

        <div class="detail-meta mt-12">
          <span>挂载节点 <span class="mono">{{ doc.nodeId }}</span></span>
          <span>创建人 <b>{{ doc.createdBy }}</b> · {{ formatDateTime(doc.createdAt) }}</span>
          <span>最近更新 {{ formatDateTime(doc.updatedAt) }}</span>
          <span v-if="doc.finalizedBy">定稿人 <b>{{ doc.finalizedBy }}</b> · {{ formatDateTime(doc.finalizedAt) }}</span>
        </div>

        <div v-if="isFinalized" class="info-banner ok mt-12">
          文档已定稿（{{ formatDateTime(doc.finalizedAt) }} · {{ doc.finalizedBy }}）。当前为只读：仅可下载、复制为新文档；管理员可填写理由后取消定稿。
        </div>
        <div v-if="lockedByOther" class="info-banner warn mt-12">
          文档已被 <b>{{ doc.lockedBy }}</b> 检出，锁到期时间 {{ formatDateTime(doc.lockExpiresAt) }}。你现在只能查看或下载；<template v-if="canAdmin">管理员可强制解锁。</template><template v-else>需等待对方检入（或锁过期）。</template>
        </div>
        <div v-else-if="lockedByMe" class="info-banner info mt-12">
          你已检出该文档，锁到期时间 {{ formatDateTime(doc.lockExpiresAt) }}。上传新版本或回滚成功后会释放检出锁。
        </div>
        <div v-if="doc.statusReason" class="info-banner info mt-12">
          最近一次取消定稿的理由：{{ doc.statusReason }}
        </div>
        <div v-if="!can('write')" class="hint mt-12">当前账号对 DMS 只有只读权限，不能检出、上传、回滚或定稿。</div>

        <div class="toolbar mt-16">
          <template v-if="canWrite && !isFinalized && !lockedByOther">
            <el-button type="primary" @click="openUpload">上传新版本</el-button>
            <el-button @click="openRename">重命名</el-button>
          </template>

          <el-button
            v-if="canFinalize && !isFinalized && !lockedByOther"
            type="success"
            :disabled="finalizeBlockReason !== ''"
            :loading="busy === 'finalize'"
            @click="doFinalize"
          >
            定稿
          </el-button>
          <el-button v-if="isFinalized && canAdmin" type="warning" plain @click="openReopen">
            取消定稿
          </el-button>
          <el-button
            v-if="canWrite && doc.currentVersion >= 1"
            :loading="copyBusy"
            @click="copyAsNew"
          >
            复制为新文档
          </el-button>
        </div>

        <p v-if="canFinalize && !isFinalized && !lockedByOther && finalizeBlockReason" class="hint mt-12">
          {{ finalizeBlockReason }}
        </p>
        <p v-else-if="isFinalized && canAdmin" class="hint mt-12">
          取消定稿后文档回到编辑中，必须填写理由（会显示在文档状态说明中）。
        </p>
      </div>

      <div v-if="canWrite && !isFinalized && !lockedByOther" class="card">
        <h2 class="section-title">上传新版本</h2>
        <p class="hint">
          上传将生成 v{{ doc.currentVersion + 1 }}（基于当前 v{{ doc.currentVersion }}）。支持常用文档格式（PDF、Word、Excel、PPT、Markdown、纯文本等）；单文件大小默认不超过 200 MB，以服务端配置为准。
          上传成功后若你持有检出锁，锁会自动释放。
        </p>
        <div class="mt-12">
          <el-button type="primary" @click="openUpload">选择文件并上传</el-button>
        </div>
      </div>

      <div class="card">
        <h2 class="section-title">版本历史（{{ versions.length }}）</h2>
        <el-empty v-if="versions.length === 0" description="还没有版本" :image-size="60" />
        <el-table v-else :data="versions" border style="width: 100%">
          <el-table-column label="版本" width="130">
            <template #default="{ row }">
              <el-tag v-if="row.versionNo === doc.currentVersion" type="success" size="small">
                v{{ row.versionNo }} · 当前
              </el-tag>
              <span v-else>v{{ row.versionNo }}</span>
            </template>
          </el-table-column>
          <el-table-column label="标签" min-width="120">
            <template #default="{ row }">{{ row.label || '—' }}</template>
          </el-table-column>
          <el-table-column label="说明" min-width="160" show-overflow-tooltip>
            <template #default="{ row }">{{ row.comment || '—' }}</template>
          </el-table-column>
          <el-table-column label="文件" min-width="180">
            <template #default="{ row }">
              <span class="version-file">{{ row.filename }}</span>
              <div class="hint">{{ formatBytes(row.size) }} · {{ row.contentType }}</div>
            </template>
          </el-table-column>
          <el-table-column label="SHA-256" width="150">
            <template #default="{ row }">
              <span class="mono" :title="row.sha256">{{ row.sha256.slice(0, 12) }}…</span>
            </template>
          </el-table-column>
          <el-table-column label="上传者" width="120">
            <template #default="{ row }">{{ row.uploader }}</template>
          </el-table-column>
          <el-table-column label="时间" width="160">
            <template #default="{ row }">{{ formatDateTime(row.createdAt) }}</template>
          </el-table-column>
          <el-table-column label="操作" width="150" fixed="right">
            <template #default="{ row }">
              <el-button link type="primary" @click="downloadVersion(row as DmsVersion)">下载</el-button>
              <el-button
                v-if="canWrite && !isFinalized && !lockedByOther && row.versionNo !== doc.currentVersion"
                link
                type="warning"
                @click="openRollback(row as DmsVersion)"
              >
                回滚
              </el-button>
            </template>
          </el-table-column>
        </el-table>
        <p v-if="canWrite && !isFinalized && !lockedByOther" class="hint mt-12">
          回滚会基于所选历史版本生成一个新的当前版本（不删除历史），必须填写原因。
        </p>
      </div>
    </template>

    <el-dialog v-model="uploadDialog.visible" title="上传新版本" width="520px" destroy-on-close>
      <el-form label-position="top" @submit.prevent>
        <el-form-item label="文件" required>
          <div class="upload-picker">
            <el-button @click="pickFile">选择文件</el-button>
            <span v-if="uploadDialog.file" class="version-file">
              {{ uploadDialog.file.name }} · {{ formatBytes(uploadDialog.file.size) }}
            </span>
            <span v-else class="hint">未选择文件</span>
          </div>
          <input ref="fileInput" type="file" class="hidden-file-input" @change="onFilePicked" />
          <div class="hint mt-12">
            可上传 PDF、Word、Excel、PPT、Markdown、纯文本等常用文档格式；单文件默认不超过 200 MB（服务端可配置上限）。文件类型服务端不设白名单，请自行确认内容安全。
          </div>
        </el-form-item>
        <el-form-item label="版本标签（可选）">
          <el-input v-model="uploadDialog.label" maxlength="100" placeholder="例如：评审稿 v2" />
        </el-form-item>
        <el-form-item label="变更说明（可选）">
          <el-input v-model="uploadDialog.comment" type="textarea" :rows="3" maxlength="500" />
        </el-form-item>
        <p class="hint">将基于当前版本 v{{ doc?.currentVersion }} 上传为 v{{ (doc?.currentVersion ?? 0) + 1 }}。</p>
        <el-alert v-if="uploadDialog.error" :title="uploadDialog.error" type="error" :closable="false" show-icon class="mt-12" />
      </el-form>
      <template #footer>
        <el-button @click="uploadDialog.visible = false">取消</el-button>
        <el-button type="primary" :loading="uploadDialog.saving" @click="submitUpload">上传</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="rollbackDialog.visible" title="回滚到历史版本" width="480px">
      <p>将基于 <b>v{{ rollbackDialog.versionNo }}</b> 的内容生成一个<b>新的</b>当前版本（v{{ (doc?.currentVersion ?? 0) + 1 }}），历史版本全部保留。</p>
      <el-form label-position="top" class="mt-12" @submit.prevent>
        <el-form-item label="回滚原因" required>
          <el-input v-model="rollbackDialog.comment" type="textarea" :rows="3" maxlength="500" placeholder="必填：为什么回滚到该版本" />
        </el-form-item>
        <el-alert v-if="rollbackDialog.error" :title="rollbackDialog.error" type="error" :closable="false" show-icon />
      </el-form>
      <template #footer>
        <el-button @click="rollbackDialog.visible = false">取消</el-button>
        <el-button type="primary" :loading="rollbackDialog.saving" @click="submitRollback">回滚</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="reopenDialog.visible" title="取消定稿" width="480px">
      <p>取消定稿后文档回到编辑中，允许重新检出、上传与回滚。</p>
      <el-form label-position="top" class="mt-12" @submit.prevent>
        <el-form-item label="取消定稿理由" required>
          <el-input v-model="reopenDialog.reason" type="textarea" :rows="3" maxlength="500" placeholder="必填：取消定稿的理由" />
        </el-form-item>
        <el-alert v-if="reopenDialog.error" :title="reopenDialog.error" type="error" :closable="false" show-icon />
      </el-form>
      <template #footer>
        <el-button @click="reopenDialog.visible = false">取消</el-button>
        <el-button type="warning" :loading="reopenDialog.saving" @click="submitReopen">取消定稿</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="renameDialog.visible" title="重命名文档" width="460px">
      <el-form label-position="top" @submit.prevent>
        <el-form-item label="标题" required>
          <el-input v-model="renameDialog.title" maxlength="200" show-word-limit />
        </el-form-item>
        <el-alert v-if="renameDialog.error" :title="renameDialog.error" type="error" :closable="false" show-icon />
      </el-form>
      <template #footer>
        <el-button @click="renameDialog.visible = false">取消</el-button>
        <el-button type="primary" :loading="renameDialog.saving" @click="submitRename">保存</el-button>
      </template>
    </el-dialog>

    <el-dialog
      :model-value="preview.visible"
      title="文档只读在线预览"
      width="82%"
      top="4vh"
      destroy-on-close
      @update:model-value="(visible: boolean) => (visible ? (preview.visible = true) : closePreview())"
    >
      <div class="preview-head">
        <span v-if="preview.info">当前版本 v{{ preview.info.versionNo }} · {{ preview.info.filename }} · {{ preview.info.format.toUpperCase() }}</span>
        <span v-if="preview.info?.cached" class="muted">（命中缓存）</span>
      </div>
      <div v-if="preview.loading" class="muted">正在生成预览…</div>
      <el-alert v-else-if="preview.error" type="warning" :closable="false" show-icon :title="preview.error" />
      <iframe v-else-if="preview.url" class="preview-frame" :src="preview.url" title="文档预览" />
      <template #footer>
        <span class="muted preview-note">只读预览由服务端转换，不修改文档内容，也不提供在线编辑。</span>
        <el-button @click="closePreview">关闭</el-button>
      </template>
    </el-dialog>
  </div>
</template>
