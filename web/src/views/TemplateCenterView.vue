<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api } from '@/api/api'
import { downloadFile, friendlyError, isForbidden } from '@/api/client'
import type { DmsTemplate, DmsTemplateVersion } from '@/api/types'
import { useDmsPermissionStore } from '@/stores/dmsPermissions'
import { formatBytes, formatDateTime } from '@/utils/format'

const router = useRouter()
const dmsPermissions = useDmsPermissionStore()

const templates = ref<DmsTemplate[]>([])
const versionsById = reactive<Record<string, DmsTemplateVersion[]>>({})
const versionsError = reactive<Record<string, string>>({})
const loading = ref(true)
const error = ref('')
const forbidden = ref(false)

const canWrite = computed(() => dmsPermissions.permissions.write === true)

const createDialog = reactive({
  visible: false,
  docType: '',
  name: '',
  saving: false,
  error: '',
})

const uploadDialog = reactive({
  visible: false,
  template: null as DmsTemplate | null,
  file: null as File | null,
  saving: false,
  error: '',
})

const versionsDialog = reactive({
  visible: false,
  template: null as DmsTemplate | null,
})

const fileInput = ref<HTMLInputElement | null>(null)
const downloadingId = ref('')

function enc(value: string): string {
  return encodeURIComponent(value)
}

async function loadVersions(id: string): Promise<void> {
  versionsError[id] = ''
  try {
    const result = await api.listDmsTemplateVersions(id)
    versionsById[id] = [...(result.versions ?? [])].sort((a, b) => b.versionNo - a.versionNo)
  } catch (caught) {
    versionsError[id] = friendlyError(caught)
    versionsById[id] = []
  }
}

async function load(): Promise<void> {
  loading.value = true
  error.value = ''
  forbidden.value = false
  try {
    const result = await api.listDmsTemplates()
    templates.value = [...(result.templates ?? [])].sort((a, b) =>
      String(b.createdAt).localeCompare(String(a.createdAt)),
    )
    await Promise.all(templates.value.map((template) => loadVersions(template.id)))
  } catch (caught) {
    templates.value = []
    if (isForbidden(caught)) forbidden.value = true
    error.value = friendlyError(caught)
  } finally {
    loading.value = false
  }
}

async function refresh(): Promise<void> {
  await dmsPermissions.load(true)
  await load()
}

onMounted(() => {
  void dmsPermissions.load()
  void load()
})

function openCreate(): void {
  createDialog.docType = ''
  createDialog.name = ''
  createDialog.error = ''
  createDialog.visible = true
}

async function submitCreate(): Promise<void> {
  createDialog.error = ''
  const docType = createDialog.docType.trim()
  const name = createDialog.name.trim()
  if (docType === '') {
    createDialog.error = '请输入文档类型。'
    return
  }
  if ([...docType].length > 50) {
    createDialog.error = '文档类型不能超过 50 个字符。'
    return
  }
  if (name === '') {
    createDialog.error = '请输入模板名称。'
    return
  }
  if ([...name].length > 100) {
    createDialog.error = '模板名称不能超过 100 个字符。'
    return
  }
  createDialog.saving = true
  try {
    const created = await api.createDmsTemplate({ docType, name })
    createDialog.visible = false
    ElMessage.success('模板已创建，请上传模板文件作为 v1')
    await load()
    openVersions(created)
  } catch (caught) {
    createDialog.error = friendlyError(caught)
  } finally {
    createDialog.saving = false
  }
}

function openVersions(template: DmsTemplate): void {
  versionsDialog.template = template
  versionsDialog.visible = true
  if (!versionsById[template.id]) void loadVersions(template.id)
}

function openUpload(template: DmsTemplate): void {
  uploadDialog.template = template
  uploadDialog.file = null
  uploadDialog.error = ''
  uploadDialog.visible = true
}

function pickFile(): void {
  fileInput.value?.click()
}

function onFilePicked(event: Event): void {
  const target = event.target as HTMLInputElement
  uploadDialog.file = target.files && target.files[0] ? target.files[0] : null
}

async function submitUpload(): Promise<void> {
  if (!uploadDialog.template) return
  uploadDialog.error = ''
  if (!uploadDialog.file) {
    uploadDialog.error = '请选择模板文件。'
    return
  }
  uploadDialog.saving = true
  try {
    const template = uploadDialog.template
    const created = await api.uploadDmsTemplateVersion(template.id, uploadDialog.file)
    uploadDialog.visible = false
    ElMessage.success(`模板已上传为 v${created.versionNo}`)
    await load()
  } catch (caught) {
    uploadDialog.error = friendlyError(caught)
  } finally {
    uploadDialog.saving = false
  }
}

async function downloadVersion(template: DmsTemplate, version: DmsTemplateVersion): Promise<void> {
  downloadingId.value = `${template.id}:${version.versionNo}`
  try {
    await downloadFile(
      `/dms/templates/${enc(template.id)}/versions/${version.versionNo}/download`,
      version.filename || template.name,
    )
  } catch (caught) {
    ElMessage.error(friendlyError(caught))
  } finally {
    downloadingId.value = ''
  }
}

async function downloadCurrent(template: DmsTemplate): Promise<void> {
  if (template.currentVersion < 1) {
    ElMessage.warning('该模板还没有版本，请先上传模板文件。')
    return
  }
  if (!versionsById[template.id]) await loadVersions(template.id)
  const latest = (versionsById[template.id] ?? []).find(
    (item) => item.versionNo === template.currentVersion,
  )
  if (!latest) {
    ElMessage.error(versionsError[template.id] || '未找到模板当前版本，请刷新后重试。')
    return
  }
  await downloadVersion(template, latest)
}

function goDocuments(): void {
  void router.push({ name: 'dms' })
}
</script>

<template>
  <div class="page">
    <div class="page-header">
      <div>
        <h1 class="page-title">模板中心</h1>
        <p class="page-subtitle">
          DMS 文档模板与模板版本。创建文档时选择模板，模板当前版本的内容会成为文档的 v1。
        </p>
      </div>
      <div class="page-actions">
        <el-button @click="refresh">刷新</el-button>
        <el-button @click="goDocuments">去 DMS 文档区</el-button>
        <el-button v-if="canWrite && !forbidden" type="primary" @click="openCreate">
          新建模板
        </el-button>
      </div>
    </div>

    <div v-if="loading" class="card muted">正在加载模板…</div>

    <div v-else-if="forbidden" class="card">
      <el-result
        icon="warning"
        title="无权访问模板中心"
        sub-title="当前账号没有 DMS 的读取权限（dms.read）。如需访问，请联系管理员授权。"
      >
        <template #extra>
          <el-button @click="goDocuments">返回 DMS 文档区</el-button>
        </template>
      </el-result>
    </div>

    <div v-else-if="error" class="card">
      <el-result icon="warning" title="无法加载模板" :sub-title="error">
        <template #extra>
          <el-button @click="load">重试</el-button>
        </template>
      </el-result>
    </div>

    <div v-else class="card">
      <div class="toolbar">
        <p class="hint">
          共 {{ templates.length }} 个模板。模板版本不可修改：上传新文件会成为新的当前版本，历史版本仍可下载。
          <template v-if="!canWrite">当前账号为只读权限（dms.write），不能新建模板或上传模板版本。</template>
          新建/上传模板版本由服务端按 <span class="mono">dms.write</span> 授权。
        </p>
      </div>

      <el-empty v-if="templates.length === 0" description="还没有模板">
        <el-button v-if="canWrite" type="primary" @click="openCreate">新建第一个模板</el-button>
      </el-empty>

      <el-table v-else :data="templates" border style="width: 100%">
        <el-table-column label="模板名称" min-width="180">
          <template #default="{ row }">
            <b>{{ row.name }}</b>
          </template>
        </el-table-column>
        <el-table-column label="文档类型" prop="docType" min-width="120" />
        <el-table-column label="当前版本" width="110">
          <template #default="{ row }">
            <el-tag v-if="row.currentVersion >= 1" type="success" size="small">
              v{{ row.currentVersion }}
            </el-tag>
            <el-tag v-else type="info" size="small">暂无版本</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="创建人" prop="createdBy" width="120" />
        <el-table-column label="创建时间" width="160">
          <template #default="{ row }">{{ formatDateTime(row.createdAt) }}</template>
        </el-table-column>
        <el-table-column label="操作" width="300" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="openVersions(row as DmsTemplate)">版本管理</el-button>
            <el-button
              link
              type="primary"
              :disabled="row.currentVersion < 1"
              :loading="downloadingId === `${row.id}:${row.currentVersion}`"
              @click="downloadCurrent(row as DmsTemplate)"
            >
              下载当前版本
            </el-button>
            <el-button v-if="canWrite" link type="success" @click="openUpload(row as DmsTemplate)">
              上传新版本
            </el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <div class="card">
      <h2 class="section-title">从模板实例化文档</h2>
      <p class="hint">
        在「DMS 文档」中选择项目/模块/阶段节点后点击「新建文档」，在弹窗里选择「模板」即可。选择模板后文档类型必须与模板类型一致，
        模板当前版本的文件会作为新文档的 v1（标签“从模板初始化”），无需再次上传。
      </p>
      <div class="mt-12">
        <el-button @click="goDocuments">前往 DMS 文档区</el-button>
      </div>
    </div>

    <el-dialog v-model="createDialog.visible" title="新建模板" width="480px">
      <el-form label-position="top" @submit.prevent>
        <el-form-item label="文档类型" required>
          <el-input
            v-model="createDialog.docType"
            maxlength="50"
            placeholder="如：技术方案 / 需求规格 / 会议纪要"
          />
          <div class="hint mt-12">文档类型为自由文本，最多 50 个字符；创建文档时可与之对应。</div>
        </el-form-item>
        <el-form-item label="模板名称" required>
          <el-input v-model="createDialog.name" maxlength="100" placeholder="模板展示名称，最多 100 个字符" />
        </el-form-item>
        <el-alert
          v-if="createDialog.error"
          :title="createDialog.error"
          type="error"
          :closable="false"
          show-icon
        />
      </el-form>
      <template #footer>
        <el-button @click="createDialog.visible = false">取消</el-button>
        <el-button type="primary" :loading="createDialog.saving" @click="submitCreate">创建</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="versionsDialog.visible" title="模板版本管理" width="780px">
      <template v-if="versionsDialog.template">
        <p>
          <b>{{ versionsDialog.template.name }}</b>
          <span class="muted"> · 类型 {{ versionsDialog.template.docType }} · 当前 v{{ versionsDialog.template.currentVersion }}</span>
        </p>
        <p v-if="versionsError[versionsDialog.template.id]" class="hint">
          {{ versionsError[versionsDialog.template.id] }}
        </p>
        <el-empty
          v-else-if="(versionsById[versionsDialog.template.id] ?? []).length === 0"
          description="该模板还没有版本，请上传模板文件"
          :image-size="60"
        />
        <el-table v-else :data="versionsById[versionsDialog.template.id]" border class="mt-12">
          <el-table-column label="版本" width="120">
            <template #default="{ row }">
              <el-tag
                v-if="row.versionNo === versionsDialog.template.currentVersion"
                type="success"
                size="small"
              >
                v{{ row.versionNo }} · 当前
              </el-tag>
              <span v-else>v{{ row.versionNo }}</span>
            </template>
          </el-table-column>
          <el-table-column label="文件" min-width="180">
            <template #default="{ row }">
              <span class="version-file">{{ row.filename }}</span>
              <div class="hint">{{ formatBytes(row.size) }} · {{ row.contentType }}</div>
            </template>
          </el-table-column>
          <el-table-column label="SHA-256" width="140">
            <template #default="{ row }">
              <span class="mono" :title="row.sha256">{{ row.sha256.slice(0, 12) }}…</span>
            </template>
          </el-table-column>
          <el-table-column label="上传者" prop="uploader" width="120" />
          <el-table-column label="时间" width="160">
            <template #default="{ row }">{{ formatDateTime(row.createdAt) }}</template>
          </el-table-column>
          <el-table-column label="操作" width="100">
            <template #default="{ row }">
              <el-button
                link
                type="primary"
                :loading="downloadingId === `${versionsDialog.template.id}:${row.versionNo}`"
                @click="downloadVersion(versionsDialog.template, row as DmsTemplateVersion)"
              >
                下载
              </el-button>
            </template>
          </el-table-column>
        </el-table>
      </template>
      <template #footer>
        <el-button @click="versionsDialog.visible = false">关闭</el-button>
        <el-button
          v-if="canWrite && versionsDialog.template"
          type="primary"
          @click="openUpload(versionsDialog.template)"
        >
          上传新版本
        </el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="uploadDialog.visible" title="上传模板新版本" width="520px" destroy-on-close>
      <template v-if="uploadDialog.template">
        <p>
          为模板 <b>{{ uploadDialog.template.name }}</b>
          （类型 {{ uploadDialog.template.docType }}）上传新版本，将生成 v{{ uploadDialog.template.currentVersion + 1 }} 并设为当前版本。
        </p>
        <el-form label-position="top" class="mt-12" @submit.prevent>
          <el-form-item label="模板文件" required>
            <div class="upload-picker">
              <el-button @click="pickFile">选择文件</el-button>
              <span v-if="uploadDialog.file" class="version-file">
                {{ uploadDialog.file.name }} · {{ formatBytes(uploadDialog.file.size) }}
              </span>
              <span v-else class="hint">未选择文件</span>
            </div>
            <input ref="fileInput" type="file" class="hidden-file-input" @change="onFilePicked" />
            <div class="hint mt-12">
              可上传 PDF、Word、Excel、PPT、Markdown、纯文本等文件；单文件默认不超过 200 MB（以服务端配置为准）。
            </div>
          </el-form-item>
          <el-alert
            v-if="uploadDialog.error"
            :title="uploadDialog.error"
            type="error"
            :closable="false"
            show-icon
          />
        </el-form>
      </template>
      <template #footer>
        <el-button @click="uploadDialog.visible = false">取消</el-button>
        <el-button type="primary" :loading="uploadDialog.saving" @click="submitUpload">上传</el-button>
      </template>
    </el-dialog>
  </div>
</template>
