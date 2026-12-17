<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api } from '@/api/api'
import { friendlyError } from '@/api/client'
import type { DmsDocument, DmsNode, DmsTemplate } from '@/api/types'
import { useDmsPermissionStore, type DmsCapability } from '@/stores/dmsPermissions'
import {
  docStateLabel,
  docStateTagType,
  formatDateTime,
  isLockActive,
  nodeTypeLabel,
} from '@/utils/format'

interface TreeNode extends DmsNode {
  children: TreeNode[]
}

const router = useRouter()
const dmsPermissions = useDmsPermissionStore()

const nodes = ref<DmsNode[]>([])
const treeLoading = ref(true)
const treeError = ref('')
const selectedId = ref('')

const docs = ref<DmsDocument[]>([])
const docLoading = ref(false)
const docError = ref('')
const uploaders = reactive<Record<string, string>>({})

const docTypeFilter = ref('')
const stateFilter = ref('')
const lockFilter = ref('')
const updaterFilter = ref('')

const nodeDialog = reactive({
  visible: false,
  parentId: '',
  parentName: '',
  type: 'space',
  name: '',
  sequence: 0,
  saving: false,
  error: '',
})

const docDialog = reactive({
  visible: false,
  title: '',
  docType: '',
  templateId: '',
  saving: false,
  error: '',
})

const templates = ref<DmsTemplate[]>([])

function can(capability: DmsCapability): boolean {
  return dmsPermissions.permissions[capability] === true
}

const tree = computed<TreeNode[]>(() => {
  const map = new Map<string, TreeNode>()
  for (const node of nodes.value) map.set(node.id, { ...node, children: [] })
  const roots: TreeNode[] = []
  for (const node of nodes.value) {
    const item = map.get(node.id)
    if (!item) continue
    const parent = item.parentId ? map.get(item.parentId) : undefined
    if (parent) parent.children.push(item)
    else roots.push(item)
  }
  const visited = new Set<string>()
  const sortNodes = (list: TreeNode[]): void => {
    list.sort((a, b) => a.sequence - b.sequence || a.name.localeCompare(b.name, 'zh'))
    for (const node of list) {
      if (visited.has(node.id)) {
        node.children = []
        continue
      }
      visited.add(node.id)
      sortNodes(node.children)
    }
  }
  sortNodes(roots)
  return roots
})

const selectedNode = computed(() => nodes.value.find((node) => node.id === selectedId.value) ?? null)

const docTypeOptions = computed(() =>
  Array.from(new Set(docs.value.map((doc) => doc.docType))).filter(Boolean).sort(),
)

const updaterOf = (doc: DmsDocument): string => uploaders[doc.id] || doc.createdBy

const updaterOptions = computed(() =>
  Array.from(new Set(docs.value.map(updaterOf))).filter(Boolean).sort(),
)

const filteredDocs = computed(() => {
  return docs.value
    .filter((doc) => {
      if (docTypeFilter.value && doc.docType !== docTypeFilter.value) return false
      if (stateFilter.value && doc.state !== stateFilter.value) return false
      if (lockFilter.value === 'locked' && !isLockActive(doc)) return false
      if (lockFilter.value === 'unlocked' && isLockActive(doc)) return false
      if (updaterFilter.value && updaterOf(doc) !== updaterFilter.value) return false
      return true
    })
    .sort((a, b) => Date.parse(b.updatedAt) - Date.parse(a.updatedAt))
})

const hasDocFilters = computed(
  () =>
    docTypeFilter.value !== '' ||
    stateFilter.value !== '' ||
    lockFilter.value !== '' ||
    updaterFilter.value !== '',
)

function clearDocFilters(): void {
  docTypeFilter.value = ''
  stateFilter.value = ''
  lockFilter.value = ''
  updaterFilter.value = ''
}

async function loadTree(): Promise<void> {
  treeLoading.value = true
  treeError.value = ''
  try {
    const result = await api.listTree()
    nodes.value = result.nodes ?? []
    if (selectedId.value && !nodes.value.some((node) => node.id === selectedId.value)) {
      selectedId.value = ''
    }
    if (!selectedId.value) {
      const first = tree.value[0]
      if (first) selectedId.value = first.id
    }
  } catch (caught) {
    treeError.value = friendlyError(caught)
  } finally {
    treeLoading.value = false
  }
}

async function loadDocuments(nodeId: string): Promise<void> {
  docLoading.value = true
  docError.value = ''
  try {
    const result = await api.listDmsDocuments(nodeId)
    if (selectedId.value !== nodeId) return
    docs.value = result.documents ?? []
    clearDocFilters()
    await Promise.all(
      docs.value.map(async (doc) => {
        try {
          const versions = await api.listDmsVersions(doc.id)
          const latest = [...(versions.versions ?? [])].sort((a, b) => b.versionNo - a.versionNo)[0]
          uploaders[doc.id] = latest?.uploader || doc.createdBy
        } catch {
          uploaders[doc.id] = doc.createdBy
        }
      }),
    )
  } catch (caught) {
    if (selectedId.value === nodeId) {
      docs.value = []
      docError.value = friendlyError(caught)
    }
  } finally {
    if (selectedId.value === nodeId) docLoading.value = false
  }
}

watch(selectedId, (id) => {
  if (id) {
    void loadDocuments(id)
  } else {
    docs.value = []
  }
})

function onNodeClick(node: TreeNode): void {
  selectedId.value = node.id
}

function openCreateRoot(): void {
  nodeDialog.parentId = ''
  nodeDialog.parentName = ''
  nodeDialog.type = 'space'
  nodeDialog.name = ''
  nodeDialog.sequence = 0
  nodeDialog.error = ''
  nodeDialog.visible = true
}

function nextChildType(type: string): string {
  switch (type) {
    case 'space':
      return 'project'
    case 'project':
      return 'module'
    case 'module':
      return 'phase'
    default:
      return 'phase'
  }
}

function openCreateChild(node: TreeNode): void {
  nodeDialog.parentId = node.id
  nodeDialog.parentName = node.name
  nodeDialog.type = nextChildType(node.type)
  nodeDialog.name = ''
  nodeDialog.sequence = 0
  nodeDialog.error = ''
  nodeDialog.visible = true
}

async function submitNode(): Promise<void> {
  nodeDialog.error = ''
  const name = nodeDialog.name.trim()
  if (name === '') {
    nodeDialog.error = '请输入节点名称。'
    return
  }
  if (name.length > 100) {
    nodeDialog.error = '节点名称不能超过 100 个字符。'
    return
  }
  nodeDialog.saving = true
  try {
    const created = await api.createNode({
      parentId: nodeDialog.parentId,
      type: nodeDialog.type,
      name,
      sequence: Number(nodeDialog.sequence) || 0,
    })
    nodeDialog.visible = false
    ElMessage.success('节点已创建')
    await loadTree()
    selectedId.value = created.id
  } catch (caught) {
    nodeDialog.error = friendlyError(caught)
  } finally {
    nodeDialog.saving = false
  }
}

async function removeNode(node: TreeNode): Promise<void> {
  try {
    await ElMessageBox.confirm(`确定删除节点「${node.name}」吗？仅空节点（无子节点、无文档）可以删除。`, '删除节点', {
      type: 'warning',
      confirmButtonText: '删除',
      cancelButtonText: '取消',
    })
  } catch {
    return
  }
  try {
    await api.deleteNode(node.id)
    ElMessage.success('节点已删除')
    if (selectedId.value === node.id) selectedId.value = ''
    await loadTree()
  } catch (caught) {
    ElMessage.error(friendlyError(caught))
  }
}

async function openCreateDocument(): Promise<void> {
  docDialog.title = ''
  docDialog.docType = ''
  docDialog.templateId = ''
  docDialog.error = ''
  docDialog.visible = true
  if (templates.value.length === 0) {
    try {
      const result = await api.listDmsTemplates()
      templates.value = result.templates ?? []
    } catch {
      templates.value = []
    }
  }
}

function onTemplateChange(templateId: string): void {
  const found = templates.value.find((template) => template.id === templateId)
  if (found) docDialog.docType = found.docType
}

async function submitDocument(): Promise<void> {
  docDialog.error = ''
  if (!selectedId.value || !selectedNode.value) return
  const title = docDialog.title.trim()
  if (title === '') {
    docDialog.error = '请输入文档标题。'
    return
  }
  if (title.length > 200) {
    docDialog.error = '文档标题不能超过 200 个字符。'
    return
  }
  const docType = docDialog.docType.trim()
  if (docType === '') {
    docDialog.error = '请输入文档类型，或选择一个模板。'
    return
  }
  docDialog.saving = true
  try {
    const created = await api.createDmsDocument({
      nodeId: selectedId.value,
      docType,
      title,
      templateId: docDialog.templateId || undefined,
    })
    docDialog.visible = false
    ElMessage.success('文档已创建')
    void router.push({ name: 'dms-document', params: { id: created.id } })
  } catch (caught) {
    docDialog.error = friendlyError(caught)
  } finally {
    docDialog.saving = false
  }
}

function openDocument(doc: DmsDocument): void {
  void router.push({ name: 'dms-document', params: { id: doc.id } })
}

onMounted(() => {
  void dmsPermissions.load()
  void loadTree()
})
</script>

<template>
  <div class="page">
    <div class="page-header">
      <div>
        <h1 class="page-title">DMS 项目文档</h1>
        <p class="page-subtitle">空间树 → 节点文档 → 版本、锁与定稿。</p>
      </div>
      <div class="page-actions">
        <el-button @click="loadTree">刷新</el-button>
        <router-link :to="{ name: 'dms-templates' }">
          <el-button>模板中心</el-button>
        </router-link>
      </div>
    </div>

    <div v-if="treeError" class="card">
      <el-result icon="warning" title="无法加载空间树" :sub-title="treeError">
        <template #extra>
          <el-button @click="loadTree">重试</el-button>
        </template>
      </el-result>
    </div>

    <div v-else class="dms-layout">
      <div class="card dms-sidebar">
        <div class="sidebar-head">
          <h2 class="section-title">空间树</h2>
          <el-button v-if="can('write')" size="small" @click="openCreateRoot">新建空间</el-button>
        </div>
        <div v-if="treeLoading" class="muted">正在加载…</div>
        <el-empty v-else-if="tree.length === 0" description="还没有节点" :image-size="60" />
        <el-tree
          v-else
          :data="tree"
          node-key="id"
          :props="{ label: 'name', children: 'children' }"
          :expand-on-click-node="false"
          default-expand-all
          highlight-current
          :current-node-key="selectedId"
          @node-click="onNodeClick"
        >
          <template #default="{ data }">
            <span class="node-row">
              <span class="node-row-name" :title="data.name">{{ data.name }}</span>
              <span class="node-row-actions">
                <el-tag size="small" type="info" effect="plain">{{ nodeTypeLabel(data.type) }}</el-tag>
                <el-button
                  v-if="can('write')"
                  link
                  size="small"
                  type="primary"
                  title="新建子节点"
                  @click.stop="openCreateChild(data)"
                >
                  ＋
                </el-button>
                <el-button
                  v-if="can('admin')"
                  link
                  size="small"
                  type="danger"
                  @click.stop="removeNode(data)"
                >
                  删除
                </el-button>
              </span>
            </span>
          </template>
        </el-tree>
        <p v-if="!can('write') && !treeLoading && !treeError" class="hint mt-12">
          当前账号只能查看空间树。
        </p>
      </div>

      <div class="dms-main card">
        <template v-if="!selectedNode">
          <el-empty description="请在左侧选择一个节点" />
        </template>

        <template v-else>
          <div class="doc-head">
            <div>
              <h2 class="section-title">
                {{ selectedNode.name }}
                <el-tag size="small" type="info" effect="plain">{{ nodeTypeLabel(selectedNode.type) }}</el-tag>
              </h2>
              <p class="hint">
                节点 <span class="mono">{{ selectedNode.id }}</span> · 创建人 {{ selectedNode.createdBy }} ·
                {{ formatDateTime(selectedNode.createdAt) }}
              </p>
            </div>
            <div class="page-actions">
              <el-button
                type="primary"
                :disabled="!can('write') || selectedNode.type === 'space'"
                @click="openCreateDocument"
              >
                新建文档
              </el-button>
            </div>
          </div>

          <div v-if="selectedNode.type === 'space'" class="info-banner info mt-12">
            空间节点不挂载文档，请选择或新建其下的项目 / 模块 / 阶段节点。
          </div>

          <div class="toolbar mt-12">
            <div class="filter-item">
              <span class="filter-label">文档类型</span>
              <el-select v-model="docTypeFilter" clearable placeholder="全部类型">
                <el-option v-for="item in docTypeOptions" :key="item" :label="item" :value="item" />
              </el-select>
            </div>
            <div class="filter-item">
              <span class="filter-label">流程状态</span>
              <el-select v-model="stateFilter" clearable placeholder="全部状态">
                <el-option label="编辑中" value="editing" />
                <el-option label="已定稿" value="finalized" />
              </el-select>
            </div>
            <div class="filter-item">
              <span class="filter-label">锁状态</span>
              <el-select v-model="lockFilter" clearable placeholder="全部">
                <el-option label="已锁定" value="locked" />
                <el-option label="未锁定" value="unlocked" />
              </el-select>
            </div>
            <div class="filter-item">
              <span class="filter-label">更新人</span>
              <el-select v-model="updaterFilter" clearable filterable placeholder="全部更新人">
                <el-option v-for="item in updaterOptions" :key="item" :label="item" :value="item" />
              </el-select>
            </div>
            <div class="filter-actions">
              <el-button v-if="hasDocFilters" @click="clearDocFilters">重置筛选</el-button>
            </div>
          </div>

          <div class="mt-16">
            <el-alert v-if="docError" :title="docError" type="error" show-icon :closable="false" class="mb-12">
              <template #default>
                <el-button size="small" @click="loadDocuments(selectedId)">重试</el-button>
              </template>
            </el-alert>

            <div v-if="docLoading" class="muted">正在加载文档…</div>
            <el-empty v-else-if="!docError && filteredDocs.length === 0" description="暂无文档">
              <el-button
                v-if="can('write') && selectedNode.type !== 'space'"
                type="primary"
                @click="openCreateDocument"
              >
                新建文档
              </el-button>
            </el-empty>

            <div v-else class="doc-list">
              <div v-for="doc in filteredDocs" :key="doc.id" class="doc-row">
                <div class="doc-main">
                  <div class="doc-row-title">
                    <a href="#" @click.prevent="openDocument(doc)">{{ doc.title }}</a>
                  </div>
                  <div class="doc-row-meta">
                    <el-tag size="small" effect="plain">{{ doc.docType }}</el-tag>
                    <el-tag size="small" :type="docStateTagType(doc.state)">
                      {{ docStateLabel(doc.state) }}
                    </el-tag>
                    <span>v{{ doc.currentVersion }}</span>
                    <span v-if="isLockActive(doc)">已锁定 · {{ doc.lockedBy }}</span>
                    <span v-else>未锁定</span>
                    <span>更新人 {{ updaterOf(doc) }}</span>
                    <span>{{ formatDateTime(doc.updatedAt) }}</span>
                  </div>
                </div>
                <el-button size="small" @click="openDocument(doc)">查看</el-button>
              </div>
            </div>
          </div>
        </template>
      </div>
    </div>

    <el-dialog v-model="nodeDialog.visible" :title="nodeDialog.parentId ? '新建子节点' : '新建空间'" width="460px">
      <el-form label-position="top" @submit.prevent>
        <el-form-item v-if="nodeDialog.parentId" label="父节点">
          <span>{{ nodeDialog.parentName }}</span>
        </el-form-item>
        <el-form-item label="节点类型" required>
          <el-select v-model="nodeDialog.type" style="width: 100%">
            <el-option v-for="(label, value) in { space: '空间', project: '项目', module: '模块', phase: '阶段' }" :key="value" :label="label" :value="value" />
          </el-select>
        </el-form-item>
        <el-form-item label="名称" required>
          <el-input v-model="nodeDialog.name" maxlength="100" show-word-limit placeholder="节点名称" />
        </el-form-item>
        <el-form-item label="排序号">
          <el-input-number v-model="nodeDialog.sequence" :step="1" />
        </el-form-item>
        <el-alert v-if="nodeDialog.error" :title="nodeDialog.error" type="error" :closable="false" show-icon />
      </el-form>
      <template #footer>
        <el-button @click="nodeDialog.visible = false">取消</el-button>
        <el-button type="primary" :loading="nodeDialog.saving" @click="submitNode">创建</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="docDialog.visible" title="新建文档" width="520px">
      <el-form label-position="top" @submit.prevent>
        <el-form-item label="标题" required>
          <el-input v-model="docDialog.title" maxlength="200" show-word-limit placeholder="文档标题" />
        </el-form-item>
        <el-form-item label="从模板创建（可选）">
          <el-select
            v-model="docDialog.templateId"
            clearable
            filterable
            placeholder="不使用模板"
            style="width: 100%"
            @change="onTemplateChange"
          >
            <el-option
              v-for="template in templates"
              :key="template.id"
              :label="`${template.name}（${template.docType} · v${template.currentVersion}）`"
              :value="template.id"
            />
          </el-select>
          <div class="hint mt-12">使用模板将自动生成 v1 版本（模板内容快照）；不使用模板时创建空文档，需上传首个版本。</div>
        </el-form-item>
        <el-form-item label="文档类型" required>
          <el-input
            v-model="docDialog.docType"
            :disabled="docDialog.templateId !== ''"
            placeholder="例如：设计说明、测试报告"
          />
        </el-form-item>
        <el-alert v-if="docDialog.error" :title="docDialog.error" type="error" :closable="false" show-icon />
      </el-form>
      <template #footer>
        <el-button @click="docDialog.visible = false">取消</el-button>
        <el-button type="primary" :loading="docDialog.saving" @click="submitDocument">创建</el-button>
      </template>
    </el-dialog>
  </div>
</template>
