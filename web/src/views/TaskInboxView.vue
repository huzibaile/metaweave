<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useRouter, type RouteLocationRaw } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api, newIdempotencyKey } from '@/api/api'
import { friendlyError, isForbidden } from '@/api/client'
import type {
  WorkflowDefinition,
  WorkflowHistory,
  WorkflowInstance,
  WorkflowTask,
} from '@/api/types'
import ForbiddenState from '@/components/ForbiddenState.vue'
import { useAuthStore } from '@/stores/auth'
import { useSchemaStore } from '@/stores/schema'
import { formatDateTime } from '@/utils/format'

type TaskFilter = 'all' | 'overdue' | 'escalated'

const router = useRouter()
const auth = useAuthStore()
const schemaStore = useSchemaStore()

const tasks = ref<WorkflowTask[]>([])
const loading = ref(true)
const error = ref('')
const forbidden = ref(false)
const now = ref(Date.now())
const filter = ref<TaskFilter>('all')

// 每个资源的工作流定义，用于把状态码翻译为状态名并计算可用流转。
const definitions = reactive<Record<string, WorkflowDefinition[]>>({})

function isEscalated(task: WorkflowTask): boolean {
  return Boolean(task.escalatedAt)
}

function isOverdue(task: WorkflowTask): boolean {
  if (task.escalatedAt || !task.dueAt) return false
  const due = new Date(task.dueAt).getTime()
  return !Number.isNaN(due) && due < now.value
}

const overdueCount = computed(() => tasks.value.filter(isOverdue).length)
const escalatedCount = computed(() => tasks.value.filter(isEscalated).length)

const filteredTasks = computed(() => {
  if (filter.value === 'overdue') return tasks.value.filter(isOverdue)
  if (filter.value === 'escalated') return tasks.value.filter(isEscalated)
  return tasks.value
})

function definitionsFor(resourceId: string): WorkflowDefinition[] {
  return definitions[resourceId] ?? []
}

function stateNameFor(resourceId: string, code: string): string {
  for (const def of definitionsFor(resourceId)) {
    const state = def.states.find((item) => item.code === code)
    if (state && state.name) return state.name
  }
  return code
}

function resourceLabel(resourceId: string): string {
  const schema = schemaStore.byResourceId(resourceId)
  if (!schema) return resourceId
  return schema.label || schema.name || schema.resourceId
}

function documentLink(task: WorkflowTask): RouteLocationRaw | null {
  const schema = schemaStore.byResourceId(task.resourceId)
  if (!schema || !schema.namespace || !schema.resource) return null
  return {
    name: 'resource-detail',
    params: { namespace: schema.namespace, resource: schema.resource, id: task.documentId },
  }
}

async function loadDefinitions(resourceIds: string[]): Promise<void> {
  await Promise.all(
    resourceIds.map(async (rid) => {
      if (definitions[rid]) return
      try {
        const result = await api.listWorkflows(rid)
        definitions[rid] = result.workflows ?? []
      } catch {
        definitions[rid] = []
      }
    }),
  )
}

async function load(): Promise<void> {
  loading.value = true
  error.value = ''
  forbidden.value = false
  try {
    const result = await api.listWorkflowTasks()
    tasks.value = result.items ?? []
    now.value = Date.now()
    const ids = [...new Set(tasks.value.map((task) => task.resourceId))]
    await loadDefinitions(ids)
  } catch (caught) {
    forbidden.value = isForbidden(caught)
    error.value = friendlyError(caught)
    tasks.value = []
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  void schemaStore.load().catch(() => {})
  void load()
})

const detail = reactive({
  visible: false,
  task: null as WorkflowTask | null,
  instance: null as WorkflowInstance | null,
  history: [] as WorkflowHistory[],
  loading: false,
  error: '',
  acting: '',
  actionError: '',
})

const allowedPermissions = reactive<Record<string, boolean>>({})

const definition = computed<WorkflowDefinition | null>(() => {
  const task = detail.task
  const inst = detail.instance
  if (!task || !inst) return null
  return definitionsFor(task.resourceId).find((item) => item.id === inst.workflowId) ?? null
})

const stateMeta = computed(() => {
  const code = detail.instance?.currentState
  if (!code) return null
  return definition.value?.states.find((item) => item.code === code) ?? null
})

const currentStateLabel = computed(() => {
  const code = detail.instance?.currentState ?? ''
  if (stateMeta.value?.name) return `${stateMeta.value.name}（${code}）`
  return code
})

const stateMismatch = computed(
  () =>
    Boolean(detail.instance) &&
    Boolean(detail.task) &&
    detail.instance!.currentState !== detail.task!.state,
)

const isCountersign = computed(
  () => stateMeta.value?.signMode === 'all' || detail.task?.signMode === 'all',
)
const iAmSigner = computed(
  () => Boolean(auth.principalId) && (detail.task?.signers ?? []).includes(auth.principalId ?? ''),
)
const mySignoff = computed(
  () => (detail.task?.signoffs ?? []).find((item) => item.signerId === auth.principalId) ?? null,
)

function approvedCount(task: WorkflowTask): number {
  const approved = new Set(
    (task.signoffs ?? []).filter((item) => item.decision === 'approve').map((item) => item.signerId),
  )
  return (task.signers ?? []).filter((signer) => approved.has(signer)).length
}

function signerState(task: WorkflowTask, signer: string): string {
  const signoff = (task.signoffs ?? []).find((item) => item.signerId === signer)
  if (!signoff) return '待签'
  return signoff.decision === 'veto' ? '已否决' : '已同意'
}

function signersSummary(task: WorkflowTask): string {
  return (task.signers ?? [])
    .map((signer) => `${signer}（${signerState(task, signer)}）`)
    .join('、')
}

const availableTransitions = computed(() => {
  const inst = detail.instance
  const def = definition.value
  if (!inst || !def) return []
  if (isCountersign.value) {
    // 会签状态只允许指定会签人操作，且同一会签人提交一次意见后不再重复提交。
    const me = auth.principalId ?? ''
    if (!me || !(detail.task?.signers ?? []).includes(me)) return []
    if ((detail.task?.signoffs ?? []).some((item) => item.signerId === me)) return []
  }
  return def.transitions.filter((tr) => {
    if (tr.from !== inst.currentState) return false
    if (!tr.permission) return true
    return allowedPermissions[tr.permission] === true
  })
})

const hiddenTransitionCount = computed(() => {
  const inst = detail.instance
  const def = definition.value
  if (!inst || !def) return 0
  return def.transitions.filter(
    (tr) => tr.from === inst.currentState && Boolean(tr.permission) && allowedPermissions[tr.permission!] !== true,
  ).length
})

async function ensureDecisions(task: WorkflowTask, def: WorkflowDefinition | null, state: string): Promise<void> {
  if (!def) return
  const perms = new Set(
    def.transitions
      .filter((tr) => tr.from === state && tr.permission)
      .map((tr) => tr.permission as string),
  )
  await Promise.all(
    [...perms].map(async (permission) => {
      if (permission in allowedPermissions) return
      try {
        const decision = await api.decide(auth.principalId ?? '', task.resourceId, permission)
        allowedPermissions[permission] = decision.allowed === true
      } catch {
        allowedPermissions[permission] = false
      }
    }),
  )
}

async function loadDetail(task: WorkflowTask): Promise<void> {
  detail.loading = true
  detail.error = ''
  detail.actionError = ''
  detail.instance = null
  detail.history = []
  try {
    if (!definitions[task.resourceId]) {
      await loadDefinitions([task.resourceId])
    }
    const [instance, history] = await Promise.all([
      api.getWorkflowInstance(task.instanceId),
      api.getWorkflowHistory(task.instanceId),
    ])
    detail.instance = instance
    const listed = history as { items?: WorkflowHistory[]; history?: WorkflowHistory[] }
    detail.history = listed.items ?? listed.history ?? []
    const def = definitionsFor(task.resourceId).find((item) => item.id === instance.workflowId) ?? null
    await ensureDecisions(task, def, instance.currentState)
  } catch (caught) {
    detail.error = friendlyError(caught)
  } finally {
    detail.loading = false
  }
}

function openTask(task: WorkflowTask): void {
  detail.task = task
  detail.visible = true
  void loadDetail(task)
}

async function doTransition(action: string): Promise<void> {
  const task = detail.task
  const inst = detail.instance
  if (!task || !inst) return
  const countersign = isCountersign.value
  const veto = definition.value?.transitions.some(
    (tr) => tr.action === action && tr.from === inst.currentState && tr.veto === true,
  )
  const confirmText = countersign
    ? veto
      ? `将作为会签人执行否决流转「${action}」，直接推进到「${stateNameFor(task.resourceId, definition.value?.transitions.find((tr) => tr.action === action && tr.from === inst.currentState)?.to ?? '')}」。是否继续？`
      : `将作为会签人同意流转「${action}」。全部指定会签人通过后才会推进到下一状态；是否继续？`
    : `将对当前状态「${currentStateLabel.value}」执行流转「${action}」。流转后不可撤销，是否继续？`
  try {
    await ElMessageBox.confirm(
      confirmText,
      '确认流转',
      { type: 'warning', confirmButtonText: '执行', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  detail.acting = action
  detail.actionError = ''
  try {
    const result = await api.transition(task.instanceId, action, newIdempotencyKey())
    if (result.history && result.history.fromState === result.history.toState) {
      ElMessage.success(
        veto ? '已提交会签否决' : '已记录会签同意，等待其他会签人完成',
      )
      await load()
      const refreshed = tasks.value.find((item) => item.id === task.id)
      if (refreshed) {
        detail.task = refreshed
        await loadDetail(refreshed)
      }
      return
    }
    const newCode = result.instance?.currentState ?? ''
    const newName = newCode ? stateNameFor(task.resourceId, newCode) : ''
    ElMessage.success(`已执行「${action}」${newCode ? `，新状态：${newName || newCode}` : ''}`)
    detail.visible = false
    await load()
  } catch (caught) {
    detail.actionError = friendlyError(caught)
  } finally {
    detail.acting = ''
  }
}

function openDocument(task: WorkflowTask): void {
  const target = documentLink(task)
  if (!target) return
  detail.visible = false
  void router.push(target)
}
</script>

<template>
  <div class="page">
    <div class="page-header">
      <div>
        <h1 class="page-title">任务箱</h1>
        <p class="page-subtitle">
          有待办处理权限的审批任务。转到关联文档表单可查看文档详情；任务本身只显示你能处理的待办。
        </p>
      </div>
      <div class="page-actions">
        <el-button @click="load">刷新</el-button>
      </div>
    </div>

    <div class="card">
      <div class="toolbar">
        <div class="stat-grid">
          <div class="stat-card">
            <div class="stat-value">{{ tasks.length }}</div>
            <div class="stat-label">待办总数</div>
          </div>
          <div class="stat-card">
            <div class="stat-value">{{ overdueCount }}</div>
            <div class="stat-label">已超时未升级</div>
          </div>
          <div class="stat-card">
            <div class="stat-value">{{ escalatedCount }}</div>
            <div class="stat-label">已升级</div>
          </div>
        </div>
        <el-radio-group v-model="filter">
          <el-radio-button label="all" value="all">全部</el-radio-button>
          <el-radio-button label="overdue" value="overdue">已超时</el-radio-button>
          <el-radio-button label="escalated" value="escalated">已升级</el-radio-button>
        </el-radio-group>
      </div>
      <p class="hint mt-12">
        任务来自工作流引擎（S3-013）。首版只在界面内展示，不做邮件 / IM 通知；逾期升级由服务端定时任务执行（可通过运维接口触发）。
      </p>
    </div>

    <div v-if="loading" class="card muted">正在加载待办任务…</div>

    <div v-else-if="forbidden" class="card">
      <ForbiddenState>
        <template #extra>
          <el-button @click="load">重试</el-button>
        </template>
      </ForbiddenState>
    </div>

    <div v-else-if="error" class="card">
      <el-result icon="warning" title="无法加载任务箱" :sub-title="error">
        <template #extra>
          <el-button @click="load">重试</el-button>
        </template>
      </el-result>
    </div>

    <div v-else class="card">
      <el-empty
        v-if="filteredTasks.length === 0"
        :description="tasks.length === 0 ? '当前没有待你处理的审批任务' : '该筛选条件下没有任务'"
      />
      <el-table v-else :data="filteredTasks" border style="width: 100%">
        <el-table-column label="状态" min-width="130">
          <template #default="{ row }">
            <el-tag type="warning" size="small">{{ stateNameFor(row.resourceId, row.state) }}</el-tag>
            <div class="hint">{{ row.state }}</div>
          </template>
        </el-table-column>
        <el-table-column label="所属资源" min-width="130">
          <template #default="{ row }">
            <span>{{ resourceLabel(row.resourceId) }}</span>
            <div class="hint mono">{{ row.resourceId }}</div>
          </template>
        </el-table-column>
        <el-table-column label="关联文档" min-width="170">
          <template #default="{ row }">
            <router-link v-if="documentLink(row as WorkflowTask)" :to="documentLink(row as WorkflowTask)!" class="mono">
              {{ row.documentId }}
            </router-link>
            <span v-else class="mono">{{ row.documentId }}</span>
            <div class="hint">实例 {{ row.instanceId.slice(0, 8) }}…</div>
          </template>
        </el-table-column>
        <el-table-column label="处理权限点" min-width="140">
          <template #default="{ row }">
            <span class="mono">{{ row.requiredPermission }}</span>
          </template>
        </el-table-column>
        <el-table-column label="签核方式" min-width="190">
          <template #default="{ row }">
            <template v-if="row.signMode === 'all'">
              <el-tag type="warning" size="small">
                全员会签 {{ approvedCount(row as WorkflowTask) }}/{{ row.signers?.length ?? 0 }}
              </el-tag>
              <div class="hint">{{ signersSummary(row as WorkflowTask) }}</div>
            </template>
            <el-tag v-else type="info" size="small">单人处理</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="到期 / 升级" width="190">
          <template #default="{ row }">
            <div>{{ row.dueAt ? formatDateTime(row.dueAt) : '无期限' }}</div>
            <el-tag v-if="row.escalatedAt" type="danger" size="small">
              已升级 · {{ formatDateTime(row.escalatedAt) }}
            </el-tag>
            <el-tag v-else-if="isOverdue(row as WorkflowTask)" type="warning" size="small">已超时</el-tag>
            <span v-else-if="row.escalatePermission" class="hint">
              逾期后升级至 {{ row.escalatePermission }}
            </span>
          </template>
        </el-table-column>
        <el-table-column label="创建时间" width="160">
          <template #default="{ row }">{{ formatDateTime(row.createdAt) }}</template>
        </el-table-column>
        <el-table-column label="操作" width="110" fixed="right">
          <template #default="{ row }">
            <el-button type="primary" link @click="openTask(row as WorkflowTask)">处理</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <el-dialog v-model="detail.visible" title="处理待办任务" width="700px" destroy-on-close>
      <template v-if="detail.task">
        <div v-if="detail.loading" class="muted">正在加载任务详情…</div>
        <el-result v-else-if="detail.error" icon="warning" title="无法加载任务详情" :sub-title="detail.error">
          <template #extra>
            <el-button @click="loadDetail(detail.task!)">重试</el-button>
          </template>
        </el-result>
        <template v-else-if="detail.instance">
          <div class="detail-meta">
            <span>资源 <b>{{ resourceLabel(detail.task.resourceId) }}</b></span>
            <span>文档 <span class="mono">{{ detail.task.documentId }}</span></span>
            <span>实例 <span class="mono">{{ detail.task.instanceId }}</span></span>
            <span>流程 <b>{{ definition?.name || detail.instance.workflowId }}</b></span>
          </div>

          <div class="info-banner info mt-12">
            任务状态：<b>{{ stateNameFor(detail.task.resourceId, detail.task.state) }}</b>
            · 实例当前状态：<b>{{ currentStateLabel }}</b>
            <template v-if="detail.task.dueAt"> · 到期时间 {{ formatDateTime(detail.task.dueAt) }}</template>
            <template v-if="detail.task.escalatedAt">
              · <b>已升级</b>（{{ formatDateTime(detail.task.escalatedAt) }}，要求权限 {{ detail.task.requiredPermission }}）
            </template>
            <template v-else-if="isOverdue(detail.task)">
              · <b>已超时</b>（仍未升级，处理权限 {{ detail.task.requiredPermission }}）
            </template>
          </div>

          <el-alert
            v-if="stateMismatch"
            type="warning"
            :closable="false"
            show-icon
            class="mt-12"
            title="任务状态与实例当前状态不一致：该待办可能已被处理或实例已继续流转。请刷新任务箱后再操作。"
          />
          <el-alert
            v-if="detail.instance.disposedAt"
            type="warning"
            :closable="false"
            show-icon
            class="mt-12"
            title="关联文档已删除，流程实例已处置，不能再执行流转。"
          />

          <template v-if="isCountersign">
            <div class="info-banner info mt-12">
              <b>全员会签</b>：已同意 {{ approvedCount(detail.task) }}/{{ detail.task.signers?.length ?? 0 }}，全部指定会签人通过后才推进状态；任一会签人执行否决流转则直接完成。
              <div v-for="signer in detail.task.signers ?? []" :key="signer" class="mt-12">
                <span class="mono">{{ signer }}</span>
                <el-tag
                  size="small"
                  :type="signerState(detail.task, signer) === '已同意' ? 'success' : signerState(detail.task, signer) === '已否决' ? 'danger' : 'info'"
                  style="margin-left: 8px"
                >
                  {{ signerState(detail.task, signer) }}
                </el-tag>
                <span v-if="signer === auth.principalId" class="hint">（当前账号）</span>
              </div>
            </div>
            <el-alert
              v-if="!iAmSigner"
              type="warning"
              :closable="false"
              show-icon
              class="mt-12"
              title="当前账号不是该任务指定的会签人，不能提交会签意见。请切换到指定会签人账号处理。"
            />
            <el-alert
              v-else-if="mySignoff"
              type="info"
              :closable="false"
              show-icon
              class="mt-12"
              :title="`当前账号已提交会签意见「${mySignoff.decision === 'approve' ? '同意' : '否决'}」，同一会签人只能提交一次，请等待其他会签人处理。`"
            />
          </template>

          <h3 class="section-title mt-16">可执行流转</h3>
          <p v-if="!definition" class="hint">
            未找到该实例对应的工作流定义（可能缺少权限或定义已被移除），无法在此列出可用流转。
          </p>
          <p v-else-if="availableTransitions.length === 0" class="hint">
            当前状态「{{ currentStateLabel }}」下当前账号没有可执行的流转。
            <template v-if="hiddenTransitionCount > 0">
              有 {{ hiddenTransitionCount }} 个流转需要你未获授权的权限点。
            </template>
            <template v-if="stateMeta?.final"> 该状态为终态。</template>
          </p>
          <div v-else class="toolbar mt-12">
            <el-button
              v-for="tr in availableTransitions"
              :key="tr.action"
              type="primary"
              :disabled="stateMismatch || Boolean(detail.instance.disposedAt) || Boolean(detail.acting)"
              :loading="detail.acting === tr.action"
              :title="tr.permission ? `需要权限 ${tr.permission}` : '无额外权限要求'"
              @click="doTransition(tr.action)"
            >
              流转：{{ tr.action }} → {{ stateNameFor(detail.task.resourceId, tr.to) }}
            </el-button>
          </div>
          <p v-if="availableTransitions.length > 0" class="hint mt-12">
            服务端会再次校验任务归属权限、流转权限与数据范围；若被拒绝，错误会显示在下方。幂等键随每次操作只生成一次，失败重试复用。
          </p>
          <el-alert
            v-if="detail.actionError"
            :title="detail.actionError"
            type="error"
            :closable="false"
            show-icon
            class="mt-12"
          />

          <h3 class="section-title mt-16">流转历史</h3>
          <el-empty v-if="detail.history.length === 0" description="还没有流转记录" :image-size="50" />
          <el-table v-else :data="detail.history" border>
            <el-table-column label="动作" prop="action" width="130" />
            <el-table-column label="从" min-width="140">
              <template #default="{ row }">{{ stateNameFor(detail.task!.resourceId, row.fromState) }}</template>
            </el-table-column>
            <el-table-column label="到" min-width="140">
              <template #default="{ row }">
                {{ stateNameFor(detail.task!.resourceId, row.toState) }}
                <el-tag v-if="row.fromState === row.toState" size="small" type="info">会签记录（状态未变）</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="操作人" prop="actor" width="110" />
            <el-table-column label="时间" width="160">
              <template #default="{ row }">{{ formatDateTime(row.createdAt) }}</template>
            </el-table-column>
          </el-table>
        </template>
      </template>
      <template #footer>
        <el-button
          v-if="detail.task && documentLink(detail.task)"
          @click="openDocument(detail.task)"
        >
          打开关联文档
        </el-button>
        <el-button @click="detail.visible = false">关闭</el-button>
      </template>
    </el-dialog>
  </div>
</template>
