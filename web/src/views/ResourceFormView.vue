<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api, newIdempotencyKey } from '@/api/api'
import { friendlyError, isForbidden } from '@/api/client'
import type { DocumentRecord, UIField, UISchema } from '@/api/types'
import FieldControl from '@/components/FieldControl.vue'
import ForbiddenState from '@/components/ForbiddenState.vue'
import { useFieldPermissions } from '@/composables/useFieldPermissions'
import { useFormulaPreview } from '@/composables/useFormulaPreview'
import { useSchemaStore } from '@/stores/schema'
import { formatDateTime } from '@/utils/format'

const route = useRoute()
const router = useRouter()
const schemaStore = useSchemaStore()

const namespace = computed(() => String(route.params.namespace))
const resource = computed(() => String(route.params.resource))
const recordId = computed(() => (route.params.id ? String(route.params.id) : ''))
const isEdit = computed(() => recordId.value !== '')

const schema = ref<UISchema | null>(null)
const schemaLoading = ref(true)
const schemaError = ref('')
const schemaForbidden = ref(false)
const record = ref<DocumentRecord | null>(null)
const recordLoading = ref(false)
const recordError = ref('')
const recordForbidden = ref(false)
const saveError = ref('')
const saving = ref(false)
const form = reactive<Record<string, unknown>>({})

const { canRead, canWrite } = useFieldPermissions(schema)
const previews = useFormulaPreview(schema, form)

let epoch = 0
let pendingKey: string | null = null

watch(
  form,
  () => {
    pendingKey = null
  },
  { deep: true },
)

const fieldsByName = computed(
  () => new Map((schema.value?.fields ?? []).map((field) => [field.name, field])),
)

const formFields = computed<UIField[]>(() =>
  (schema.value?.form.fields ?? [])
    .map((name) => fieldsByName.value.get(name))
    .filter((field): field is UIField => field !== undefined),
)

const formulaFields = computed<UIField[]>(() =>
  (schema.value?.form.formula ?? [])
    .map((name) => fieldsByName.value.get(name))
    .filter((field): field is UIField => field !== undefined),
)

const title = computed(() => {
  const label = schema.value?.label || schema.value?.name || resource.value
  return isEdit.value ? `${label}详情` : `新建${label}`
})

function emptyValue(field: UIField): unknown {
  switch (field.type) {
    case 'boolean':
      if (field.defaultValue === 'true') return true
      if (field.defaultValue === 'false') return false
      return false
    case 'integer':
      return null
    default:
      return ''
  }
}

function resetForm(): void {
  for (const key of Object.keys(form)) delete form[key]
  for (const field of schema.value?.fields ?? []) form[field.name] = emptyValue(field)
}

function fillForm(data: Record<string, unknown>): void {
  for (const field of schema.value?.fields ?? []) {
    const value = data[field.name]
    form[field.name] = value === undefined || value === null ? emptyValue(field) : value
  }
}

async function init(): Promise<void> {
  const mine = ++epoch
  schemaError.value = ''
  schemaForbidden.value = false
  recordError.value = ''
  recordForbidden.value = false
  saveError.value = ''
  record.value = null
  schemaLoading.value = true
  recordLoading.value = false
  try {
    const next = await schemaStore.ensure(namespace.value, resource.value)
    if (mine !== epoch) return
    schema.value = next
    resetForm()
    if (recordId.value) {
      recordLoading.value = true
      try {
        const found = await api.getRecord(namespace.value, resource.value, recordId.value)
        if (mine !== epoch) return
        record.value = found
        fillForm(found.data)
      } catch (caught) {
        recordForbidden.value = isForbidden(caught)
        recordError.value = friendlyError(caught)
      } finally {
        if (mine === epoch) recordLoading.value = false
      }
    }
  } catch (caught) {
    schemaForbidden.value = isForbidden(caught)
    schemaError.value = friendlyError(caught)
  } finally {
    if (mine === epoch) schemaLoading.value = false
  }
}

watch(
  () => [route.params.namespace, route.params.resource, route.params.id],
  () => {
    void init()
  },
  { immediate: true },
)

function backToList(): void {
  void router.push({ name: 'resource-list', params: { namespace: namespace.value, resource: resource.value } })
}

function buildPayload(): Record<string, unknown> {
  const data: Record<string, unknown> = {}
  for (const field of schema.value?.fields ?? []) {
    if (field.deprecated || field.formula) continue
    if (!canWrite(field)) continue
    let value = form[field.name]
    if (value === null || value === undefined) continue
    if (typeof value === 'string') {
      if (value === '' && field.type !== 'string' && field.type !== 'text') continue
      if (field.type === 'integer') {
        const parsed = Number(value)
        if (Number.isNaN(parsed)) continue
        value = parsed
      }
    }
    data[field.name] = value
  }
  return data
}

function validate(): string {
  if (!schema.value) return ''
  const missing: string[] = []
  for (const field of schema.value.fields) {
    if (field.deprecated || field.formula || !canWrite(field)) continue
    const value = form[field.name]
    if (!field.required) continue
    if (
      value === null ||
      value === undefined ||
      (typeof value === 'string' && value.trim() === '')
    ) {
      missing.push(field.label || field.name)
    }
  }
  if (missing.length > 0) return `请填写必填字段：${missing.join('、')}`
  return ''
}

async function save(): Promise<void> {
  if (!schema.value || saving.value) return
  saveError.value = ''
  const invalid = validate()
  if (invalid) {
    saveError.value = invalid
    return
  }
  if (isEdit.value && !record.value) return
  if (!pendingKey) pendingKey = newIdempotencyKey()
  const key = pendingKey
  saving.value = true
  try {
    if (isEdit.value && record.value) {
      const updated = await api.updateRecord(
        namespace.value,
        resource.value,
        recordId.value,
        buildPayload(),
        record.value.version,
        key,
      )
      record.value = updated
      fillForm(updated.data)
      pendingKey = null
      ElMessage.success('已保存')
    } else {
      const created = await api.createRecord(namespace.value, resource.value, buildPayload(), key)
      pendingKey = null
      ElMessage.success('已创建')
      await router.replace({
        name: 'resource-detail',
        params: { namespace: namespace.value, resource: resource.value, id: created.id },
      })
    }
  } catch (caught) {
    saveError.value = friendlyError(caught)
  } finally {
    saving.value = false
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
        <el-button @click="backToList">返回列表</el-button>
      </div>
    </div>

    <div v-if="schemaLoading" class="card muted">正在加载资源定义…</div>

    <div v-else-if="schemaForbidden" class="card">
      <ForbiddenState>
        <template #extra>
          <el-button @click="init">重试</el-button>
          <el-button @click="backToList">返回列表</el-button>
        </template>
      </ForbiddenState>
    </div>

    <div v-else-if="schemaError" class="card">
      <el-result icon="warning" title="无法打开资源" :sub-title="schemaError">
        <template #extra>
          <el-button @click="init">重试</el-button>
          <el-button @click="backToList">返回列表</el-button>
        </template>
      </el-result>
    </div>

    <div v-else-if="isEdit && recordLoading" class="card muted">正在加载记录…</div>

    <div v-else-if="isEdit && recordForbidden" class="card">
      <ForbiddenState>
        <template #extra>
          <el-button @click="init">重试</el-button>
          <el-button @click="backToList">返回列表</el-button>
        </template>
      </ForbiddenState>
    </div>

    <div v-else-if="isEdit && recordError" class="card">
      <el-result icon="warning" title="无法打开记录" :sub-title="recordError">
        <template #extra>
          <el-button @click="init">重试</el-button>
          <el-button @click="backToList">返回列表</el-button>
        </template>
      </el-result>
    </div>

    <div v-else-if="isEdit && !record" class="card muted">记录不存在。</div>

    <template v-else-if="schema">
      <div class="card">
        <div v-if="isEdit && record" class="detail-meta mb-12">
          <span>记录 <b class="mono">{{ record.id }}</b></span>
          <span>版本 <b>v{{ record.version }}</b></span>
          <span>创建人 <b>{{ record.createdBy }}</b></span>
          <span>更新时间 <b>{{ formatDateTime(record.updatedAt) }}</b></span>
          <span>状态 <b>{{ record.docStatus === 1 ? '已提交' : record.docStatus === 2 ? '已归档' : '草稿' }}</b></span>
        </div>

        <h2 class="section-title">基本信息</h2>
        <div v-if="formFields.length === 0" class="muted">该资源没有可编辑字段。</div>
        <div v-else class="field-grid">
          <div v-for="field in formFields" :key="field.name" class="field-cell">
            <label class="field-label">
              {{ field.label }}
              <span v-if="field.required" class="required">*</span>
              <span v-if="field.deprecated" class="hint">（已弃用）</span>
            </label>
            <span v-if="!canRead(field)" class="hint">无权查看该字段</span>
            <template v-else>
              <FieldControl
                v-model="form[field.name]"
                :field="field"
                :disabled="!canWrite(field)"
              />
              <span v-if="!canWrite(field)" class="hint">当前账号没有该字段的写入权限，只读展示。</span>
              <span v-else-if="field.type === 'decimal'" class="hint">十进制精确输入，按字符串提交。</span>
            </template>
          </div>
        </div>

        <template v-if="formulaFields.length > 0">
          <h2 class="section-title mt-16">公式字段（只读）</h2>
          <div class="field-grid">
            <div v-for="field in formulaFields" :key="field.name" class="field-cell">
              <label class="field-label">{{ field.label }}</label>
              <span v-if="!canRead(field)" class="hint">无权查看该字段</span>
              <template v-else>
                <div class="formula-box">
                  {{ previews[field.name]?.error ? '—' : previews[field.name]?.text || '—' }}
                </div>
                <span v-if="previews[field.name]?.error" class="formula-error">
                  {{ previews[field.name]?.error }}
                </span>
                <span class="hint">本地预览，保存后以服务端计算值为准。</span>
              </template>
            </div>
          </div>
        </template>

        <el-alert v-if="saveError" :title="saveError" type="error" show-icon :closable="false" class="mt-16" />

        <div class="form-actions">
          <el-button type="primary" :loading="saving" @click="save">
            {{ isEdit ? '保存修改' : '创建' }}
          </el-button>
          <el-button :disabled="saving" @click="backToList">取消</el-button>
          <span class="hint">保存时会自动检查字段必填与权限。</span>
        </div>
      </div>
    </template>
  </div>
</template>
