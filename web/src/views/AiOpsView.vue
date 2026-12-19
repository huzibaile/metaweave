<script setup lang="ts">
import { computed, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/api'
import { ApiError, friendlyError } from '@/api/client'
import type { AsyncJob, AsyncJobCounts, AsyncJobStatus, EvalDashboard, EvalRun } from '@/api/types'
import { formatCost, formatDateTime, formatPercent } from '@/utils/format'

const tokenInput = ref('')
// 运维令牌只存在于当前页面内存（不写 localStorage/sessionStorage），离开页面即丢失。
const opsToken = ref('')
const tokenLoaded = computed(() => opsToken.value !== '')

const loading = ref(false)
const jobsLoading = ref(false)
const evalLoading = ref(false)
const errorText = ref('')
const lastLoadedAt = ref('')

const jobStatus = ref<AsyncJobStatus | ''>('')
const jobAction = ref('')
const jobs = ref<AsyncJob[]>([])
const counts = ref<AsyncJobCounts>({ queued: 0, running: 0, succeeded: 0, failed: 0 })

const suite = ref('')
const days = ref(30)
const dashboard = ref<EvalDashboard>({ points: [], versions: [] })
const runs = ref<EvalRun[]>([])

const statusOptions: Array<{ value: AsyncJobStatus | ''; label: string }> = [
  { value: '', label: '全部状态' },
  { value: 'queued', label: '排队中' },
  { value: 'running', label: '执行中' },
  { value: 'succeeded', label: '成功' },
  { value: 'failed', label: '失败' },
]

function opsError(caught: unknown): string {
  if (caught instanceof ApiError) {
    if (caught.code === 'operations_disabled') return '服务端尚未配置运维令牌（METAWEAVE_OPERATIONS_TOKEN），运维接口已禁用。'
    if (caught.code === 'operations_forbidden') return '运维令牌无效，请检查 METAWEAVE_OPERATIONS_TOKEN 后重试。'
  }
  return friendlyError(caught)
}

function applyToken(): void {
  const next = tokenInput.value.trim()
  if (!next) {
    errorText.value = '请输入运维令牌（METAWEAVE_OPERATIONS_TOKEN）。'
    return
  }
  opsToken.value = next
  tokenInput.value = ''
  void loadAll()
}

function clearToken(): void {
  opsToken.value = ''
  jobs.value = []
  runs.value = []
  dashboard.value = { points: [], versions: [] }
  counts.value = { queued: 0, running: 0, succeeded: 0, failed: 0 }
  errorText.value = ''
  lastLoadedAt.value = ''
}

async function loadJobs(): Promise<void> {
  if (!tokenLoaded.value) return
  jobsLoading.value = true
  try {
    const result = await api.listAiJobs(
      {
        status: jobStatus.value,
        action: jobAction.value.trim() || undefined,
        limit: 100,
      },
      opsToken.value,
    )
    jobs.value = result.jobs ?? []
    counts.value = {
      queued: result.counts?.queued ?? 0,
      running: result.counts?.running ?? 0,
      succeeded: result.counts?.succeeded ?? 0,
      failed: result.counts?.failed ?? 0,
    }
  } finally {
    jobsLoading.value = false
  }
}

async function loadEvaluation(): Promise<void> {
  if (!tokenLoaded.value) return
  evalLoading.value = true
  try {
    const params = { suite: suite.value.trim() || undefined, days: days.value }
    const [report, recent] = await Promise.all([
      api.getAiEvalDashboard({ suite: params.suite, days: params.days }, opsToken.value),
      api.listAiEvalRuns({ ...params, limit: 30 }, opsToken.value),
    ])
    dashboard.value = { suite: report.suite, points: report.points ?? [], versions: report.versions ?? [] }
    runs.value = recent.runs ?? []
  } finally {
    evalLoading.value = false
  }
}

async function loadAll(): Promise<void> {
  if (!tokenLoaded.value) {
    errorText.value = '请先输入并载入运维令牌。'
    return
  }
  loading.value = true
  errorText.value = ''
  try {
    await Promise.all([loadJobs(), loadEvaluation()])
    lastLoadedAt.value = new Date().toISOString()
  } catch (caught) {
    errorText.value = opsError(caught)
  } finally {
    loading.value = false
  }
}

async function refreshJobs(): Promise<void> {
  if (!tokenLoaded.value) return
  jobsLoading.value = true
  errorText.value = ''
  try {
    await loadJobs()
  } catch (caught) {
    errorText.value = opsError(caught)
  } finally {
    jobsLoading.value = false
  }
}

async function refreshEvaluation(): Promise<void> {
  if (!tokenLoaded.value) return
  evalLoading.value = true
  errorText.value = ''
  try {
    await loadEvaluation()
  } catch (caught) {
    errorText.value = opsError(caught)
  } finally {
    evalLoading.value = false
  }
}

function copyJobId(job: unknown): void {
  const id = (job as AsyncJob).id
  if (!navigator.clipboard) {
    ElMessage.info(id)
    return
  }
  void navigator.clipboard.writeText(id).then(
    () => ElMessage.success('已复制任务 ID'),
    () => ElMessage.info(id),
  )
}

function statusTagType(status: AsyncJobStatus): 'info' | 'warning' | 'success' | 'danger' {
  if (status === 'succeeded') return 'success'
  if (status === 'failed') return 'danger'
  if (status === 'running') return 'warning'
  return 'info'
}

function statusLabel(status: AsyncJobStatus): string {
  return statusOptions.find((item) => item.value === status)?.label ?? status
}
</script>

<template>
  <div class="page ai-ops-page">
    <div class="page-header">
      <div>
        <h1 class="page-title">AI 运维看板</h1>
        <p class="page-subtitle">异步 AI 任务队列与离线评测留存：查看积压、失败、延迟、token 与成本。</p>
      </div>
      <div class="page-actions">
        <el-button v-if="tokenLoaded" :loading="loading" data-testid="ai-ops-refresh" @click="loadAll">刷新全部</el-button>
      </div>
    </div>

    <div class="card ops-token-card" data-testid="ai-ops-token-card">
      <div class="ops-token-head">
        <div>
          <strong>运维令牌</strong>
          <p class="muted">
            运维只读接口要求 X-Operations-Token。令牌仅保存在当前页面内存，不写入 localStorage/sessionStorage；刷新或离开页面后需重新输入。
          </p>
        </div>
        <el-tag v-if="tokenLoaded" size="small" type="success" effect="plain" data-testid="ai-ops-token-loaded">已载入（仅内存）</el-tag>
        <el-tag v-else size="small" type="info" effect="plain">未载入</el-tag>
      </div>
      <div class="ops-token-form">
        <el-input
          v-model="tokenInput"
          type="password"
          show-password
          autocomplete="off"
          placeholder="输入服务端 METAWEAVE_OPERATIONS_TOKEN"
          class="ops-token-input"
          data-testid="ai-ops-token-input"
          @keyup.enter="applyToken"
        />
        <el-button type="primary" :loading="loading" data-testid="ai-ops-token-apply" @click="applyToken">载入并查看</el-button>
        <el-button v-if="tokenLoaded" data-testid="ai-ops-token-clear" @click="clearToken">清除令牌</el-button>
      </div>
      <p v-if="lastLoadedAt" class="muted ops-loaded-at">最近刷新：{{ formatDateTime(lastLoadedAt) }}</p>
    </div>

    <el-alert
      v-if="errorText"
      :title="errorText"
      type="error"
      show-icon
      :closable="false"
      class="mb-12"
      data-testid="ai-ops-error"
    />

    <div v-if="!tokenLoaded" class="card muted ops-placeholder">
      载入运维令牌后显示异步任务列表、各状态积压数量、评测趋势与版本对比。
    </div>

    <template v-else>
      <div class="ops-counts">
        <div class="card ops-count" data-testid="ai-ops-count-queued">
          <span class="muted">排队中</span>
          <span class="stat-value">{{ counts.queued }}</span>
        </div>
        <div class="card ops-count" data-testid="ai-ops-count-running">
          <span class="muted">执行中</span>
          <span class="stat-value">{{ counts.running }}</span>
        </div>
        <div class="card ops-count" data-testid="ai-ops-count-succeeded">
          <span class="muted">成功</span>
          <span class="stat-value">{{ counts.succeeded }}</span>
        </div>
        <div class="card ops-count" data-testid="ai-ops-count-failed">
          <span class="muted">失败</span>
          <span class="stat-value">{{ counts.failed }}</span>
        </div>
      </div>

      <div class="card mb-12" data-testid="ai-ops-jobs-card">
        <div class="ops-section-head">
          <div>
            <h2 class="ops-section-title">异步 AI 任务</h2>
            <p class="muted">任务负载不会出现在任何对外 JSON 或审计明细中；仅展示摘要、尝试次数与错误。</p>
          </div>
          <div class="ops-filters">
            <el-select v-model="jobStatus" size="small" style="width: 130px" data-testid="ai-ops-status-filter" @change="refreshJobs">
              <el-option v-for="item in statusOptions" :key="item.value" :label="item.label" :value="item.value" />
            </el-select>
            <el-input
              v-model="jobAction"
              size="small"
              clearable
              placeholder="动作名，如 ticket.classify"
              style="width: 210px"
              data-testid="ai-ops-action-filter"
              @keyup.enter="refreshJobs"
              @clear="refreshJobs"
            />
            <el-button size="small" :loading="jobsLoading" data-testid="ai-ops-jobs-refresh" @click="refreshJobs">查询任务</el-button>
          </div>
        </div>

        <div v-if="jobsLoading && jobs.length === 0" class="ops-placeholder muted">正在加载异步任务…</div>
        <el-empty v-else-if="jobs.length === 0" description="暂无符合条件的异步任务" />
        <el-table v-else :data="jobs" stripe row-key="id" size="small" data-testid="ai-ops-jobs-table">
          <el-table-column label="任务" min-width="180">
            <template #default="{ row }">
              <button type="button" class="ops-link mono" title="点击复制任务 ID" @click="copyJobId(row)">{{ row.id }}</button>
              <div class="muted">{{ row.actionName }}</div>
            </template>
          </el-table-column>
          <el-table-column label="状态" width="130">
            <template #default="{ row }">
              <el-tag size="small" :type="statusTagType(row.status)" effect="plain">{{ statusLabel(row.status) }}</el-tag>
              <div v-if="row.error" class="ops-error-text" :title="row.error">{{ row.error }}</div>
            </template>
          </el-table-column>
          <el-table-column label="尝试" width="90">
            <template #default="{ row }">
              <span class="mono">{{ row.attempts }}/{{ row.maxAttempts }}</span>
            </template>
          </el-table-column>
          <el-table-column label="Token（入/出）" width="130">
            <template #default="{ row }">
              <span class="mono">{{ row.inputTokens }} / {{ row.outputTokens }}</span>
            </template>
          </el-table-column>
          <el-table-column label="提交者" min-width="150">
            <template #default="{ row }">
              <span class="mono" :title="row.principalId">{{ row.principalId.slice(0, 8) }}…</span>
            </template>
          </el-table-column>
          <el-table-column label="调用 ID" min-width="140">
            <template #default="{ row }">
              <span v-if="row.invocationId" class="mono" :title="row.invocationId">{{ row.invocationId.slice(0, 8) }}…</span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <el-table-column label="创建 / 完成" width="180">
            <template #default="{ row }">
              <div>{{ formatDateTime(row.createdAt) }}</div>
              <div class="muted">{{ row.finishedAt ? formatDateTime(row.finishedAt) : '—' }}</div>
            </template>
          </el-table-column>
        </el-table>
      </div>

      <div class="card mb-12" data-testid="ai-ops-eval-card">
        <div class="ops-section-head">
          <div>
            <h2 class="ops-section-title">离线评测趋势与版本对比</h2>
            <p class="muted">按 UTC 日期聚合留存报告；评测通过率、平均延迟、Token 与成本来自 metaweave-eval 回传的数据。</p>
          </div>
          <div class="ops-filters">
            <el-input
              v-model="suite"
              size="small"
              clearable
              placeholder="评测集名称，如 ticket-classification"
              style="width: 230px"
              data-testid="ai-ops-suite-filter"
              @keyup.enter="refreshEvaluation"
              @clear="refreshEvaluation"
            />
            <el-select v-model="days" size="small" style="width: 110px" data-testid="ai-ops-days-filter" @change="refreshEvaluation">
              <el-option label="近 7 天" :value="7" />
              <el-option label="近 30 天" :value="30" />
              <el-option label="近 90 天" :value="90" />
            </el-select>
            <el-button size="small" :loading="evalLoading" data-testid="ai-ops-eval-refresh" @click="refreshEvaluation">查询评测</el-button>
          </div>
        </div>

        <div v-if="evalLoading && runs.length === 0 && dashboard.points.length === 0" class="ops-placeholder muted">正在加载评测数据…</div>
        <template v-else>
          <h3 class="ops-subtitle">按日趋势</h3>
          <el-empty v-if="dashboard.points.length === 0" description="所选范围内暂无评测留存" :image-size="60" />
          <el-table v-else :data="dashboard.points" stripe row-key="day" size="small" data-testid="ai-ops-trend-table">
            <el-table-column prop="day" label="日期（UTC）" width="120" />
            <el-table-column label="次数" width="70">
              <template #default="{ row }"><span class="mono">{{ row.runs }}</span></template>
            </el-table-column>
            <el-table-column label="通过 / 总数" width="110">
              <template #default="{ row }"><span class="mono">{{ row.passed }} / {{ row.total }}</span></template>
            </el-table-column>
            <el-table-column label="通过率" width="150">
              <template #default="{ row }">
                <div class="ops-rate">
                  <el-progress :percentage="Math.round(row.passRate * 100)" :stroke-width="8" :show-text="false" />
                  <span class="mono">{{ formatPercent(row.passRate) }}</span>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="平均延迟" width="105">
              <template #default="{ row }"><span class="mono">{{ row.avgLatencyMs }} ms</span></template>
            </el-table-column>
            <el-table-column label="输入 / 输出 Token" width="150">
              <template #default="{ row }"><span class="mono">{{ row.inputTokens }} / {{ row.outputTokens }}</span></template>
            </el-table-column>
            <el-table-column label="成本" width="110">
              <template #default="{ row }"><span class="mono">{{ formatCost(row.costMicroUsd) }}</span></template>
            </el-table-column>
          </el-table>

          <h3 class="ops-subtitle">版本对比</h3>
          <el-empty v-if="dashboard.versions.length === 0" description="暂无版本留存" :image-size="60" />
          <el-table v-else :data="dashboard.versions" stripe row-key="version" size="small" data-testid="ai-ops-versions-table">
            <el-table-column prop="version" label="版本" width="110">
              <template #default="{ row }"><span class="mono">{{ row.version }}</span></template>
            </el-table-column>
            <el-table-column label="能力 / 提供方 / 模型" min-width="190">
              <template #default="{ row }">
                <div>{{ row.capability }}</div>
                <div class="muted">{{ row.provider || '—' }} / {{ row.model || '—' }}</div>
              </template>
            </el-table-column>
            <el-table-column label="次数" width="70">
              <template #default="{ row }"><span class="mono">{{ row.runs }}</span></template>
            </el-table-column>
            <el-table-column label="通过 / 总数" width="110">
              <template #default="{ row }"><span class="mono">{{ row.passed }} / {{ row.total }}</span></template>
            </el-table-column>
            <el-table-column label="通过率" width="150">
              <template #default="{ row }">
                <div class="ops-rate">
                  <el-progress :percentage="Math.round(row.passRate * 100)" :stroke-width="8" :show-text="false" />
                  <span class="mono">{{ formatPercent(row.passRate) }}</span>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="平均延迟" width="105">
              <template #default="{ row }"><span class="mono">{{ row.avgLatencyMs }} ms</span></template>
            </el-table-column>
            <el-table-column label="输入 / 输出 Token" width="150">
              <template #default="{ row }"><span class="mono">{{ row.inputTokens }} / {{ row.outputTokens }}</span></template>
            </el-table-column>
            <el-table-column label="成本" width="110">
              <template #default="{ row }"><span class="mono">{{ formatCost(row.costMicroUsd) }}</span></template>
            </el-table-column>
            <el-table-column label="最近评测" width="150">
              <template #default="{ row }">{{ formatDateTime(row.latestAt) }}</template>
            </el-table-column>
          </el-table>

          <h3 class="ops-subtitle">最近评测留存</h3>
          <el-empty v-if="runs.length === 0" description="暂无评测留存记录" :image-size="60" />
          <el-table v-else :data="runs" stripe row-key="id" size="small" data-testid="ai-ops-runs-table">
            <el-table-column label="开始时间" width="150">
              <template #default="{ row }">{{ formatDateTime(row.startedAt) }}</template>
            </el-table-column>
            <el-table-column label="评测集" min-width="150">
              <template #default="{ row }">
                <div>{{ row.suite }}</div>
                <div class="muted">{{ row.capability }} · {{ row.provider || '—' }} / {{ row.model || '—' }}</div>
              </template>
            </el-table-column>
            <el-table-column label="版本" width="90">
              <template #default="{ row }"><span class="mono">{{ row.version }}</span></template>
            </el-table-column>
            <el-table-column label="通过 / 总数" width="110">
              <template #default="{ row }"><span class="mono">{{ row.passed }} / {{ row.total }}</span></template>
            </el-table-column>
            <el-table-column label="通过率" width="90">
              <template #default="{ row }"><span class="mono">{{ formatPercent(row.passRate) }}</span></template>
            </el-table-column>
            <el-table-column label="平均延迟" width="105">
              <template #default="{ row }"><span class="mono">{{ row.avgLatencyMs }} ms</span></template>
            </el-table-column>
            <el-table-column label="输入 / 输出 Token" width="150">
              <template #default="{ row }"><span class="mono">{{ row.inputTokens }} / {{ row.outputTokens }}</span></template>
            </el-table-column>
            <el-table-column label="成本" width="110">
              <template #default="{ row }"><span class="mono">{{ formatCost(row.costMicroUsd) }}</span></template>
            </el-table-column>
          </el-table>
        </template>
      </div>
    </template>
  </div>
</template>

<style scoped>
.ops-token-card {
  margin-bottom: 12px;
}
.ops-token-head {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 12px;
}
.ops-token-head p {
  margin: 4px 0 0;
  line-height: 1.6;
}
.ops-token-form {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 12px;
  flex-wrap: wrap;
}
.ops-token-input {
  max-width: 360px;
  flex: 1;
}
.ops-loaded-at {
  margin: 8px 0 0;
}
.ops-placeholder {
  padding: 28px 16px;
  text-align: center;
}
.ops-counts {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
  margin-bottom: 12px;
}
.ops-count {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.ops-section-head {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 12px;
}
.ops-section-head p {
  margin: 4px 0 0;
}
.ops-section-title {
  margin: 0;
  font-size: 15px;
}
.ops-subtitle {
  margin: 18px 0 10px;
  font-size: 13px;
  color: var(--mw-sub);
}
.ops-filters {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.ops-link {
  border: none;
  background: transparent;
  padding: 0;
  color: var(--mw-primary);
  cursor: pointer;
  font-size: 12px;
}
.ops-error-text {
  margin-top: 4px;
  font-size: 11px;
  color: var(--el-color-danger);
  max-width: 180px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.ops-rate {
  display: flex;
  align-items: center;
  gap: 8px;
}
.ops-rate .el-progress {
  flex: 1;
  min-width: 50px;
}
@media (max-width: 960px) {
  .ops-counts {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
