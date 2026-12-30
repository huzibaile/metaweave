<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api } from '@/api/api'
import { friendlyError, isForbidden } from '@/api/client'
import type { DocumentRecord, UIField, UISchema } from '@/api/types'
import ForbiddenState from '@/components/ForbiddenState.vue'
import { useSchemaStore } from '@/stores/schema'
import { formatDateTime, formatValue } from '@/utils/format'

const route = useRoute()
const router = useRouter()
const schemaStore = useSchemaStore()

const namespace = computed(() => String(route.params.namespace))
const resource = computed(() => String(route.params.resource))

const schema = ref<UISchema | null>(null)
const schemaLoading = ref(true)
const schemaError = ref('')
const schemaForbidden = ref(false)

const records = ref<DocumentRecord[]>([])
const total = ref(0)
const loading = ref(false)
const listError = ref('')
const forbidden = ref(false)

const page = ref(1)
const pageSize = ref(20)
const sort = ref('-created_at')
const filterValues = reactive<Record<string, string>>({})

const fieldsByName = computed(
  () => new Map((schema.value?.fields ?? []).map((field) => [field.name, field])),
)

const columns = computed<UIField[]>(() =>
  (schema.value?.list.columns ?? [])
    .map((name) => fieldsByName.value.get(name))
    .filter((field): field is UIField => field !== undefined),
)

const filterFields = computed<UIField[]>(() =>
  (schema.value?.list.filters ?? [])
    .map((name) => fieldsByName.value.get(name))
    .filter((field): field is UIField => field !== undefined),
)

const title = computed(() => schema.value?.label || schema.value?.name || resource.value)

function resetListState(next: UISchema): void {
  page.value = 1
  pageSize.value = next.list.pageSize || 20
  sort.value = next.list.sort || '-created_at'
  for (const key of Object.keys(filterValues)) delete filterValues[key]
  for (const field of next.fields) filterValues[field.name] = ''
  records.value = []
  total.value = 0
}

async function loadRecords(): Promise<void> {
  if (!schema.value) return
  loading.value = true
  listError.value = ''
  forbidden.value = false
  try {
    const filters: Record<string, string> = {}
    for (const field of filterFields.value) {
      const value = (filterValues[field.name] ?? '').trim()
      if (value !== '') filters[field.name] = value
    }
    const result = await api.listRecords(namespace.value, resource.value, {
      limit: pageSize.value,
      offset: (page.value - 1) * pageSize.value,
      sort: sort.value,
      filters,
    })
    records.value = result.items ?? []
    total.value = result.total ?? 0
  } catch (caught) {
    records.value = []
    total.value = 0
    if (isForbidden(caught)) forbidden.value = true
    listError.value = friendlyError(caught)
  } finally {
    loading.value = false
  }
}

async function init(): Promise<void> {
  schemaLoading.value = true
  schemaError.value = ''
  schemaForbidden.value = false
  schema.value = null
  try {
    const next = await schemaStore.ensure(namespace.value, resource.value)
    schema.value = next
    resetListState(next)
    await loadRecords()
  } catch (caught) {
    schemaForbidden.value = isForbidden(caught)
    schemaError.value = friendlyError(caught)
  } finally {
    schemaLoading.value = false
  }
}

// 首次进入与在同一视图中切换资源（namespace/resource 变化）都要重新加载 Schema 与列表。
watch(
  [namespace, resource],
  () => {
    void init()
  },
  { immediate: true },
)

function search(): void {
  page.value = 1
  void loadRecords()
}

function resetFilters(): void {
  for (const key of Object.keys(filterValues)) filterValues[key] = ''
  search()
}

function onPageChange(value: number): void {
  page.value = value
  void loadRecords()
}

function onSizeChange(value: number): void {
  pageSize.value = value
  page.value = 1
  void loadRecords()
}

function onSortChange(event: { prop?: string | null; order?: string | null }): void {
  if (!event.order || !event.prop) {
    sort.value = schema.value?.list.sort || '-created_at'
  } else {
    sort.value = event.order === 'ascending' ? event.prop : `-${event.prop}`
  }
  page.value = 1
  void loadRecords()
}

function openRecord(record: DocumentRecord): void {
  void router.push({
    name: 'resource-detail',
    params: { namespace: namespace.value, resource: resource.value, id: record.id },
  })
}

function createRecord(): void {
  void router.push({
    name: 'resource-create',
    params: { namespace: namespace.value, resource: resource.value },
  })
}

async function removeRecord(record: DocumentRecord): Promise<void> {
  const label = columns.value.length > 0 ? formatValue(record.data[columns.value[0].name], columns.value[0].type) : record.id
  try {
    await ElMessageBox.confirm(`确定删除「${label}」吗？删除后列表中将不再显示该记录。`, '删除确认', {
      type: 'warning',
      confirmButtonText: '删除',
      cancelButtonText: '取消',
    })
  } catch {
    return
  }
  try {
    await api.deleteRecord(namespace.value, resource.value, record.id)
    ElMessage.success('已删除')
    if (page.value > 1 && records.value.length === 1) page.value -= 1
    await loadRecords()
  } catch (caught) {
    ElMessage.error(friendlyError(caught))
  }
}
</script>

<template>
  <div class="page">
    <div class="page-header">
      <div>
        <h1 class="page-title">{{ title }}</h1>
        <p class="page-subtitle">
          <span class="mono">{{ namespace }}/{{ resource }}</span>
          <span v-if="schema?.description"> · {{ schema.description }}</span>
        </p>
      </div>
      <div class="page-actions">
        <el-button @click="init">刷新</el-button>
        <el-button type="primary" :disabled="!schema" @click="createRecord">新建{{ title }}</el-button>
      </div>
    </div>

    <div v-if="schemaLoading" class="card muted">正在加载资源定义…</div>

    <div v-else-if="schemaForbidden" class="card">
      <ForbiddenState>
        <template #extra>
          <el-button @click="init">重试</el-button>
          <el-button @click="router.push('/')">返回数据空间</el-button>
        </template>
      </ForbiddenState>
    </div>

    <div v-else-if="schemaError" class="card">
      <el-result icon="warning" title="无法打开资源" :sub-title="schemaError">
        <template #extra>
          <el-button @click="init">重试</el-button>
          <el-button @click="router.push('/')">返回数据空间</el-button>
        </template>
      </el-result>
    </div>

    <template v-else-if="schema">
      <div v-if="filterFields.length > 0" class="card filter-card">
        <div class="toolbar">
          <div v-for="field in filterFields" :key="field.name" class="filter-item">
            <span class="filter-label">{{ field.label }}</span>
            <el-select
              v-if="field.type === 'boolean'"
              v-model="filterValues[field.name]"
              clearable
              placeholder="全部"
              @change="search"
            >
              <el-option label="是" value="true" />
              <el-option label="否" value="false" />
            </el-select>
            <el-input
              v-else
              v-model="filterValues[field.name]"
              clearable
              placeholder="按值筛选"
              @keyup.enter="search"
              @clear="search"
            />
          </div>
          <div class="filter-actions">
            <el-button type="primary" @click="search">查询</el-button>
            <el-button @click="resetFilters">重置</el-button>
          </div>
        </div>
      </div>

      <div class="card">
        <ForbiddenState v-if="forbidden">
          <template #extra>
            <el-button @click="router.push('/')">返回数据空间</el-button>
          </template>
        </ForbiddenState>

        <div v-else-if="loading && records.length === 0 && !listError" class="muted">正在加载记录…</div>

        <div v-else>
          <el-alert v-if="listError" :title="listError" type="error" show-icon :closable="false" class="mb-12">
            <template #default>
              <el-button size="small" @click="loadRecords">重试</el-button>
            </template>
          </el-alert>

          <el-table
            v-loading="loading"
            :data="records"
            border
            empty-text="暂无数据"
            style="width: 100%"
            @sort-change="onSortChange"
          >
            <el-table-column
              v-for="field in columns"
              :key="field.name"
              :prop="field.name"
              :label="field.label"
              sortable="custom"
              min-width="150"
              show-overflow-tooltip
            >
              <template #default="{ row }">
                {{ formatValue(row.data?.[field.name], field.type) }}
              </template>
            </el-table-column>
            <el-table-column prop="updated_at" label="更新时间" sortable="custom" width="170">
              <template #default="{ row }">
                {{ formatDateTime(row.updatedAt) }}
              </template>
            </el-table-column>
            <el-table-column label="操作" width="150" fixed="right">
              <template #default="{ row }">
                <el-button link type="primary" @click="openRecord(row as DocumentRecord)">查看</el-button>
                <el-button link type="danger" @click="removeRecord(row as DocumentRecord)">删除</el-button>
              </template>
            </el-table-column>
          </el-table>

          <div class="pagination-row">
            <el-pagination
              :current-page="page"
              :page-size="pageSize"
              :total="total"
              :page-sizes="[10, 20, 50, 100]"
              layout="total, sizes, prev, pager, next"
              background
              @current-change="onPageChange"
              @size-change="onSizeChange"
            />
          </div>
        </div>
      </div>
    </template>
  </div>
</template>
