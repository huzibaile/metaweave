<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api } from '@/api/api'
import { friendlyError, isForbidden } from '@/api/client'
import type { DmsDocument, DmsNode, DmsSearchHit, DmsTemplate } from '@/api/types'
import ForbiddenState from '@/components/ForbiddenState.vue'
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
const treeForbidden = ref(false)
const selectedId = ref('')

const docs = ref<DmsDocument[]>([])
const docLoading = ref(false)
const docError = ref('')
const docForbidden = ref(false)
const uploaders = reactive<Record<string, string>>({})
const linkDialog = reactive({
  visible: false,
  sourceNodeId: '',
  sourceDocs: [] as DmsDocument[],
  documentId: '',
  loading: false,
  saving: false,
  error: '',
})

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

const searchInput = ref('')
const searchQuery = ref('')
const searchHits = ref<DmsSearchHit[]>([])
const searchLoading = ref(false)
const searchError = ref('')
const searchForbidden = ref(false)
const searchHasRun = ref(false)
const reindexing = ref(false)

const MATCHED_IN_LABELS: Record<string, string> = {
  title: '标题命中',
  content: '正文命中',
  both: '标题与正文命中',
}
const INDEX_STATUS_LABELS: Record<string, string> = {
  ok: '正文已索引',
  empty: '空文本',
  unsupported: '不支持提取正文',
  failed: '正文提取失败',
}

function matchedInLabel(value: string): string {
  return MATCHED_IN_LABELS[value] ?? value
}

function indexStatusLabel(value: string): string {
  return INDEX_STATUS_LABELS[value] ?? value
}

async function runSearch(): Promise<void> {
  const query = searchInput.value.trim()
  searchError.value = ''
  searchForbidden.value = false
  if (query === '') {
    searchError.value = '请输入检索词。'
    return
  }
  if (Array.from(query).length > 200) {
    searchError.value = '检索词不能超过 200 个字符。'
    return
  }
  searchLoading.value = true
  try {
    const result = await api.searchDmsDocuments(query)
    searchHits.value = result.items ?? []
    searchQuery.value = query
    searchHasRun.value = true
  } catch (caught) {
    searchHits.value = []
    searchQuery.value = query
    searchHasRun.value = false
    searchForbidden.value = isForbidden(caught)
    searchError.value = searchForbidden.value ? '' : friendlyError(caught)
  } finally {
    searchLoading.value = false
  }
}

function clearSearch(): void {
  searchInput.value = ''
  searchQuery.value = ''
  searchHits.value = []
  searchError.value = ''
  searchForbidden.value = false
  searchHasRun.value = false
}

function openSearchHit(hit: DmsSearchHit): void {
  void router.push({ name: 'dms-document', params: { id: hit.documentId } })
}

async function reindexSearch(): Promise<void> {
  try {
    await ElMessageBox.confirm('将为全部文档的当前版本重新提取正文并重建检索索引，可能耗时较长。', '重建索引', {
      type: 'warning',
      confirmButtonText: '开始重建',
      cancelButtonText: '取消',
    })
  } catch {
    return
  }
  reindexing.value = true
  try {
    const report = await api.reindexDmsSearch()
    ElMessage.success(
      `索引重建完成：共 ${report.total} 篇，可检索 ${report.indexed}，空文本 ${report.empty}，不支持提取 ${report.unsupported}，失败 ${report.failed}，跳过 ${report.skipped}`,
    )
    if (searchHasRun.value && searchQuery.value) {
      searchInput.value = searchQuery.value
      await runSearch()
    }
  } catch (caught) {
    ElMessage.error(friendlyError(caught))
  } finally {
    reindexing.value = false
  }
}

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
  treeForbidden.value = false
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
    treeForbidden.value = isForbidden(caught)
    treeError.value = treeForbidden.value ? '' : friendlyError(caught)
  } finally {
    treeLoading.value = false
  }
}

async function loadDocuments(nodeId: string): Promise<void> {
  docLoading.value = true
  docError.value = ''
  docForbidden.value = false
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
      docForbidden.value = isForbidden(caught)
      docError.value = docForbidden.value ? '' : friendlyError(caught)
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

function nodePath(nodeId: string): string {
  const names: string[] = []
  const visited = new Set<string>()
  let current = nodes.value.find((node) => node.id === nodeId)
  while (current && !visited.has(current.id)) {
    visited.add(current.id)
    names.unshift(current.name)
    current = current.parentId ? nodes.value.find((node) => node.id === current?.parentId) : undefined
  }
  return names.join(' / ')
}

const linkSourceNodes = computed(() =>
  nodes.value
    .filter((node) => node.type !== 'space' && node.id !== selectedId.value)
    .sort((a, b) => nodePath(a.id).localeCompare(nodePath(b.id), 'zh')),
)

async function loadLinkSourceDocs(): Promise<void> {
  const nodeId = linkDialog.sourceNodeId
  linkDialog.documentId = ''
  linkDialog.sourceDocs = []
  if (!nodeId) return
  linkDialog.loading = true
  linkDialog.error = ''
  try {
    const result = await api.listDmsDocuments(nodeId)
    if (linkDialog.sourceNodeId !== nodeId) return
    linkDialog.sourceDocs = (result.documents ?? []).filter((doc) => doc.nodeId !== selectedId.value)
  } catch (caught) {
    linkDialog.error = friendlyError(caught)
  } finally {
    if (linkDialog.sourceNodeId === nodeId) linkDialog.loading = false
  }
}

function openLinkDocument(): void {
  linkDialog.visible = true
  linkDialog.documentId = ''
  linkDialog.sourceDocs = []
  linkDialog.error = ''
  linkDialog.sourceNodeId = linkSourceNodes.value[0]?.id ?? ''
  if (linkDialog.sourceNodeId) void loadLinkSourceDocs()
}

async function submitLink(): Promise<void> {
  if (!selectedId.value || !linkDialog.documentId) return
  linkDialog.saving = true
  linkDialog.error = ''
  try {
    await api.linkDmsDocument(linkDialog.documentId, selectedId.value)
    ElMessage.success('已引用到当前节点，文档本体与版本仍全局唯一')
    linkDialog.visible = false
    await loadDocuments(selectedId.value)
  } catch (caught) {
    linkDialog.error = friendlyError(caught)
  } finally {
    linkDialog.saving = false
  }
}

async function removeLink(doc: DmsDocument): Promise<void> {
  if (!selectedId.value) return
  try {
    await ElMessageBox.confirm(`将「${doc.title}」从当前节点移出引用？文档的主归属与全部版本不受影响。`, '移出引用', {
      type: 'warning',
      confirmButtonText: '移出引用',
      cancelButtonText: '取消',
    })
  } catch {
    return
  }
  try {
    await api.unlinkDmsDocument(doc.id, selectedId.value)
    ElMessage.success('已移出引用')
    await loadDocuments(selectedId.value)
  } catch (caught) {
    ElMessage.error(friendlyError(caught))
  }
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

    <div class="card dms-search">
      <div class="search-head">
        <div>
          <h2 class="section-title">全文检索</h2>
          <p class="hint">检索文档当前版本的标题与正文；历史版本和无法提取正文的文件不会命中正文。</p>
        </div>
        <el-button v-if="can('admin')" :loading="reindexing" @click="reindexSearch">重建索引</el-button>
      </div>
      <el-form class="dms-search-form" @submit.prevent="runSearch">
        <el-input
          v-model="searchInput"
          class="dms-search-input"
          clearable
          maxlength="200"
          placeholder="输入关键词，例如：验收、接口设计、Report"
          @keyup.enter="runSearch"
        />
        <el-button type="primary" native-type="submit" :loading="searchLoading">搜索</el-button>
        <el-button v-if="searchHasRun || searchInput" @click="clearSearch">清除</el-button>
      </el-form>
      <ForbiddenState v-if="searchForbidden" class="mt-12" />
      <el-alert v-else-if="searchError" :title="searchError" type="error" show-icon :closable="false" class="mt-12" />
      <div v-if="searchLoading" class="muted mt-12">正在检索…</div>
      <div v-else-if="searchHasRun" class="mt-12 search-results" data-testid="dms-search-results">
        <p class="hint">关键词「{{ searchQuery }}」命中 {{ searchHits.length }} 篇文档（最多显示 50 条）。</p>
        <el-empty v-if="searchHits.length === 0" description="没有找到匹配的文档" :image-size="60" />
        <div v-for="hit in searchHits" :key="hit.documentId" class="search-row">
          <div class="search-row-main">
            <div class="doc-row-title">
              <a href="#" @click.prevent="openSearchHit(hit)">{{ hit.title }}</a>
            </div>
            <div class="doc-row-meta">
              <el-tag size="small" effect="plain">{{ hit.docType }}</el-tag>
              <el-tag size="small" :type="docStateTagType(hit.state)">{{ docStateLabel(hit.state) }}</el-tag>
              <span>v{{ hit.currentVersion }}</span>
              <span>节点 {{ hit.nodeName || '—' }}</span>
              <el-tag size="small" type="success" effect="plain">{{ matchedInLabel(hit.matchedIn) }}</el-tag>
              <el-tag v-if="hit.indexStatus && hit.indexStatus !== 'ok'" size="small" type="info" effect="plain">
                {{ indexStatusLabel(hit.indexStatus) }}
              </el-tag>
              <span>{{ formatDateTime(hit.updatedAt) }}</span>
            </div>
            <div v-if="hit.snippet" class="search-snippet">{{ hit.snippet }}</div>
            <div v-else class="hint">标题命中；当前版本没有可展示的正文摘要。</div>
          </div>
          <el-button size="small" @click="openSearchHit(hit)">查看</el-button>
        </div>
      </div>
    </div>

    <div v-if="treeForbidden" class="card">
      <ForbiddenState>
        <template #extra>
          <el-button @click="loadTree">重试</el-button>
        </template>
      </ForbiddenState>
    </div>

    <div v-else-if="treeError" class="card">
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
                v-if="can('write') && selectedNode.type !== 'space'"
                :disabled="linkSourceNodes.length === 0"
                @click="openLinkDocument"
              >
                引用已有文档
              </el-button>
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
            <ForbiddenState v-if="docForbidden">
              <template #extra>
                <el-button @click="loadDocuments(selectedId)">重试</el-button>
              </template>
            </ForbiddenState>

            <el-alert v-else-if="docError" :title="docError" type="error" show-icon :closable="false" class="mb-12">
              <template #default>
                <el-button size="small" @click="loadDocuments(selectedId)">重试</el-button>
              </template>
            </el-alert>

            <div v-if="docLoading" class="muted">正在加载文档…</div>
            <el-empty v-else-if="!docError && !docForbidden && filteredDocs.length === 0" description="暂无文档">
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
                    <el-tag v-if="doc.linked" size="small" type="warning" effect="plain">引用</el-tag>
                    <el-tag v-else size="small" type="success" effect="plain">主归属</el-tag>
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
                <div class="page-actions">
                  <el-button size="small" @click="openDocument(doc)">查看</el-button>
                  <el-button
                    v-if="doc.linked && can('write')"
                    size="small"
                    type="danger"
                    plain
                    @click="removeLink(doc)"
                  >
                    移出引用
                  </el-button>
                </div>
              </div>
            </div>
          </div>
        </template>
      </div>
    </div>

    <el-dialog v-model="linkDialog.visible" title="引用已有文档到当前节点" width="520px">
      <el-alert type="info" :closable="false" show-icon class="mb-12">
        多归属只增加节点引用：同一文档、版本历史、检出锁与定稿状态全局唯一，可在任意引用入口查看同一份文档。
      </el-alert>
      <el-form label-position="top" @submit.prevent>
        <el-form-item label="来源节点" required>
          <el-select
            v-model="linkDialog.sourceNodeId"
            filterable
            placeholder="选择文档所在的主归属节点"
            style="width: 100%"
            @change="loadLinkSourceDocs"
          >
            <el-option
              v-for="node in linkSourceNodes"
              :key="node.id"
              :label="nodePath(node.id)"
              :value="node.id"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="来源文档" required>
          <el-select
            v-model="linkDialog.documentId"
            filterable
            :loading="linkDialog.loading"
            :disabled="!linkDialog.sourceNodeId"
            placeholder="选择要引用的文档"
            style="width: 100%"
          >
            <el-option
              v-for="doc in linkDialog.sourceDocs"
              :key="doc.id"
              :label="`${doc.title}（v${doc.currentVersion} · ${doc.linked ? '引用副本' : '主归属'}）`"
              :value="doc.id"
            />
          </el-select>
        </el-form-item>
        <p v-if="!linkDialog.loading && linkDialog.sourceNodeId && linkDialog.sourceDocs.length === 0" class="hint">
          该节点暂无可引用的文档。
        </p>
        <el-alert v-if="linkDialog.error" :title="linkDialog.error" type="error" :closable="false" show-icon />
      </el-form>
      <template #footer>
        <el-button @click="linkDialog.visible = false">取消</el-button>
        <el-button
          type="primary"
          :loading="linkDialog.saving"
          :disabled="!linkDialog.documentId"
          @click="submitLink"
        >
          确认引用
        </el-button>
      </template>
    </el-dialog>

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
