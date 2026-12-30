<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api } from '@/api/api'
import { friendlyError, isForbidden } from '@/api/client'
import type { DesignDraft, DesignDraftExport, DesignKind } from '@/api/types'
import ForbiddenState from '@/components/ForbiddenState.vue'
import { DESIGN_KINDS, defaultDefinition, serializeDefinition } from '@/design/definition'
import { formatDateTime } from '@/utils/format'
import { emptyDesignPermissions, loadDesignPermissions, type DesignPermissions } from '@/design/permissions'
import { designExportFilename, parseDesignExport, serializeDesignExport } from '@/design/transfer'

const router = useRouter()

const kindFilter = ref<'all' | DesignKind>('all')
const drafts = ref<DesignDraft[]>([])
const loading = ref(false)
const loadError = ref('')
const forbidden = ref(false)
const permissions = ref<DesignPermissions>(emptyDesignPermissions())

function kindLabel(kind: DesignKind): string {
  return DESIGN_KINDS.find((k) => k.value === kind)?.label ?? kind
}

function shortId(id: string): string {
  return id.slice(0, 8)
}

async function load(): Promise<void> {
  loading.value = true
  loadError.value = ''
  forbidden.value = false
  try {
    const [result, granted] = await Promise.all([
      api.listDesignDrafts(kindFilter.value === 'all' ? undefined : kindFilter.value),
      loadDesignPermissions(),
    ])
    permissions.value = granted
    if (!granted.read) {
      // 与 HTTP 403（code=forbidden）同一语义：统一展示 R2 裁决的无权限文案。
      drafts.value = []
      forbidden.value = true
      return
    }
    drafts.value = result.drafts ?? []
  } catch (caught) {
    drafts.value = []
    forbidden.value = isForbidden(caught)
    loadError.value = forbidden.value ? '' : friendlyError(caught)
  } finally {
    loading.value = false
  }
}

watch(kindFilter, () => {
  void load()
})

onMounted(() => {
  void load()
})

const createVisible = ref(false)
const createKind = ref<DesignKind>('metadata')
const createName = ref('')
const creating = ref(false)
const createError = ref('')

function openCreate(kind: DesignKind): void {
  createKind.value = kind
  createName.value = ''
  createError.value = ''
  createVisible.value = true
}

async function submitCreate(): Promise<void> {
  const name = createName.value.trim()
  if (!name) {
    createError.value = '请输入设计名称。'
    return
  }
  creating.value = true
  createError.value = ''
  try {
    const draft = await api.createDesignDraft({
      kind: createKind.value,
      name,
      definition: serializeDefinition(defaultDefinition(createKind.value)),
    })
    createVisible.value = false
    ElMessage.success('已创建草稿，开始设计吧。')
    await router.push({ name: 'design-editor', params: { id: draft.id } })
  } catch (caught) {
    createError.value = friendlyError(caught)
  } finally {
    creating.value = false
  }
}

// ---- 导入/导出（DEF-034）：导出仅含可移植字段；导入总是创建新草稿，不覆盖已有草稿。 ----
const exportingId = ref('')

async function exportDraft(row: unknown): Promise<void> {
  if (exportingId.value) return
  const draft = row as DesignDraft
  exportingId.value = draft.id
  try {
    const envelope = await api.exportDesignDraft(draft.id)
    const blob = new Blob([serializeDesignExport(envelope)], { type: 'application/json' })
    const url = URL.createObjectURL(blob)
    const anchor = document.createElement('a')
    anchor.href = url
    anchor.download = designExportFilename(envelope.name)
    document.body.appendChild(anchor)
    anchor.click()
    anchor.remove()
    window.setTimeout(() => URL.revokeObjectURL(url), 1000)
    ElMessage.success(`已导出草稿「${envelope.name}」。`)
  } catch (caught) {
    ElMessage.error(friendlyError(caught))
  } finally {
    exportingId.value = ''
  }
}

const importVisible = ref(false)
const importing = ref(false)
const importError = ref('')
const importFileName = ref('')
const importPayload = ref<DesignDraftExport | null>(null)
const importInputKey = ref(0)

function openImport(): void {
  importVisible.value = true
  importError.value = ''
  importFileName.value = ''
  importPayload.value = null
  importInputKey.value += 1
}

async function onImportFile(event: Event): Promise<void> {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  importError.value = ''
  importPayload.value = null
  importFileName.value = file?.name ?? ''
  if (!file) return
  if (file.size > 700 * 1024) {
    importError.value = '导入文件过大（上限约 700 KiB）。'
    return
  }
  try {
    importPayload.value = parseDesignExport(await file.text())
  } catch (caught) {
    importError.value = caught instanceof Error ? caught.message : '无法解析导入文件。'
  }
}

async function submitImport(): Promise<void> {
  if (!importPayload.value) {
    importError.value = '请先选择有效的设计草稿导出文件（.json）。'
    return
  }
  importing.value = true
  importError.value = ''
  try {
    const draft = await api.importDesignDraft(importPayload.value)
    importVisible.value = false
    ElMessage.success(`已导入为新草稿「${draft.name}」（r${draft.revision}），不会覆盖已有草稿。`)
    await router.push({ name: 'design-editor', params: { id: draft.id } })
  } catch (caught) {
    importError.value = friendlyError(caught)
  } finally {
    importing.value = false
  }
}

function openDraft(id: unknown): void {
  void router.push({ name: 'design-editor', params: { id: String(id) } })
}

function openRow(row: unknown): void {
  openDraft((row as { id?: unknown }).id)
}
</script>

<template>
  <div class="page design-list">
    <div class="page-header">
      <div>
        <h1 class="page-title">设计工作台</h1>
        <p class="page-subtitle">
          可视化编辑元数据包（资源、字段、公式字段）与工作流定义（状态、流转与待办权限）草稿；保存后可发布到运行态。多人可同时编辑同一草稿（在线状态可见），保存按修订号乐观锁防止静默覆盖；是否可新建、编辑、发布由设计工作台权限（design.read / design.write / design.publish）决定。
        </p>
      </div>
      <div v-if="permissions.write" class="page-actions">
        <el-button type="primary" data-testid="new-metadata-design" @click="openCreate('metadata')">
          新建元数据设计
        </el-button>
        <el-button data-testid="new-workflow-design" @click="openCreate('workflow')">
          新建流程设计
        </el-button>
        <el-button data-testid="design-import-open" @click="openImport">导入草稿</el-button>
      </div>
    </div>

    <div class="card">
      <div class="design-toolbar">
        <el-radio-group v-model="kindFilter" size="small">
          <el-radio-button value="all">全部</el-radio-button>
          <el-radio-button
            v-for="kind in DESIGN_KINDS"
            :key="kind.value"
            :value="kind.value"
          >
            {{ kind.label }}
          </el-radio-button>
        </el-radio-group>
        <el-button size="small" :loading="loading" @click="load">刷新</el-button>
        <el-tag v-if="!loading && !loadError && !forbidden && !permissions.write" size="small" type="info" effect="plain" data-testid="design-readonly-tag">
          只读（design.read）
        </el-tag>
      </div>

      <ForbiddenState v-if="forbidden">
        <template #extra>
          <el-button size="small" @click="load">重试</el-button>
        </template>
      </ForbiddenState>

      <template v-else>
        <el-alert
          v-if="loadError"
          :title="loadError"
          type="error"
          show-icon
          :closable="false"
          class="mb-12"
        />

        <div v-if="loading && drafts.length === 0" class="design-empty">正在加载设计草稿…</div>
        <el-empty
          v-else-if="drafts.length === 0 && !loadError"
          description="还没有设计草稿。点击右上角“新建元数据设计”或“新建流程设计”开始。"
        />
        <el-table v-else :data="drafts" stripe row-key="id" @row-dblclick="openRow">
        <el-table-column label="名称" min-width="220">
          <template #default="{ row }">
            <button type="button" class="design-name-link" @click="openDraft(row.id)">
              {{ row.name }}
            </button>
          </template>
        </el-table-column>
        <el-table-column label="类型" width="120">
          <template #default="{ row }">
            <el-tag size="small" :type="row.kind === 'workflow' ? 'warning' : 'primary'" effect="plain">
              {{ kindLabel(row.kind) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="修订" width="80">
          <template #default="{ row }">
            <span class="mono">r{{ row.revision }}</span>
          </template>
        </el-table-column>
        <el-table-column label="最近更新" width="170">
          <template #default="{ row }">{{ formatDateTime(row.updatedAt) }}</template>
        </el-table-column>
        <el-table-column label="在线协作" min-width="210">
          <template #default="{ row }">
            <span v-if="(row.editors?.length ?? 0) > 0" class="design-lease-tag">
              <el-tag size="small" type="warning" effect="plain">{{ row.editors?.length }} 人在线</el-tag>
              <span class="muted mono" :title="(row.editors ?? []).map((e: { principalId: string }) => e.principalId).join(', ')">
                {{ (row.editors ?? []).map((e: { principalId: string }) => shortId(e.principalId)).join('、') }}
              </span>
            </span>
            <span v-else class="muted">暂无人在线</span>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="200" fixed="right">
          <template #default="{ row }">
            <el-button size="small" @click="openDraft(row.id)">打开编辑器</el-button>
            <el-button
              size="small"
              text
              type="primary"
              :loading="exportingId === row.id"
              data-testid="design-export-row"
              @click="exportDraft(row)"
            >
              导出
            </el-button>
          </template>
        </el-table-column>
      </el-table>
      </template>
    </div>

    <el-dialog v-model="createVisible" title="新建设计草稿" width="460px" append-to-body>
      <el-form label-width="80px" @submit.prevent="submitCreate">
        <el-form-item label="设计类型">
          <el-radio-group v-model="createKind">
            <el-radio-button
              v-for="kind in DESIGN_KINDS"
              :key="kind.value"
              :value="kind.value"
            >
              {{ kind.label }}
            </el-radio-button>
          </el-radio-group>
          <p class="design-hint">
            {{ DESIGN_KINDS.find((k) => k.value === createKind)?.hint }}
          </p>
        </el-form-item>
        <el-form-item label="设计名称">
          <el-input
            v-model="createName"
            maxlength="120"
            show-word-limit
            placeholder="例如：检验单设计 / 检验复核流程"
            data-testid="design-name-input"
            @keyup.enter="submitCreate"
          />
        </el-form-item>
      </el-form>
      <el-alert v-if="createError" :title="createError" type="error" :closable="false" show-icon />
      <template #footer>
        <el-button @click="createVisible = false">取消</el-button>
        <el-button type="primary" :loading="creating" data-testid="design-create-submit" @click="submitCreate">
          创建并进入编辑
        </el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="importVisible" title="导入设计草稿" width="500px" append-to-body>
      <p class="design-hint design-import-hint">
        选择由本工作台导出的 <code>.design.json</code> 文件。导入只读取 format、kind、name 与 definition，并创建一份新草稿（修订号 r1，归属当前用户），不会覆盖或修改已有草稿；需要写权限（design.write）。
      </p>
      <input
        :key="importInputKey"
        type="file"
        accept=".json,application/json"
        class="design-import-file"
        data-testid="design-import-file"
        @change="onImportFile"
      />
      <div v-if="importPayload" class="design-import-preview" data-testid="design-import-preview">
        <strong>{{ importPayload.name }}</strong>
        <el-tag size="small" effect="plain">{{ kindLabel(importPayload.kind) }}</el-tag>
        <span class="muted">文件：{{ importFileName }}</span>
      </div>
      <el-alert v-if="importError" :title="importError" type="error" :closable="false" show-icon data-testid="design-import-error" />
      <template #footer>
        <el-button @click="importVisible = false">取消</el-button>
        <el-button
          type="primary"
          :loading="importing"
          :disabled="!importPayload"
          data-testid="design-import-submit"
          @click="submitImport"
        >
          导入为新草稿
        </el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.design-toolbar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  margin-bottom: 12px;
  flex-wrap: wrap;
}

.design-empty {
  padding: 40px 0;
  text-align: center;
  color: var(--mw-muted);
}

.design-name-link {
  border: none;
  background: transparent;
  padding: 0;
  color: var(--mw-primary);
  font-size: 14px;
  font-weight: 500;
  cursor: pointer;
  text-align: left;
}

.design-name-link:hover {
  text-decoration: underline;
}

.design-lease-tag {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  flex-wrap: wrap;
}

.design-hint {
  margin: 6px 0 0;
  width: 100%;
  color: var(--mw-muted);
  font-size: 12px;
  line-height: 1.6;
}

.design-import-hint {
  margin: 0 0 12px;
}

.design-import-file {
  display: block;
  width: 100%;
  margin-bottom: 12px;
  font-size: 13px;
}

.design-import-preview {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  margin-bottom: 12px;
  padding: 10px 12px;
  border: 1px solid var(--mw-border);
  border-radius: 6px;
  background: var(--mw-bg);
}
</style>
