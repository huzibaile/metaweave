<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api } from '@/api/api'
import type { UIField, UISchema } from '@/api/types'
import { useSchemaStore } from '@/stores/schema'
import { formatValue } from '@/utils/format'

const props = defineProps<{
  field: UIField
  modelValue?: unknown
  disabled?: boolean
}>()
const emit = defineEmits<{ 'update:modelValue': [value: string | null] }>()

const schemaStore = useSchemaStore()
const options = ref<Array<{ value: string; label: string }>>([])
const loading = ref(false)
const usable = ref(false)

const target = computed<UISchema | undefined>(() =>
  schemaStore.byResourceId(props.field.referenceResourceId ?? ''),
)
const selected = computed(() => (typeof props.modelValue === 'string' ? props.modelValue : ''))

async function load(): Promise<void> {
  const current = target.value
  usable.value = false
  options.value = []
  if (!current?.namespace || !current.resource) return
  loading.value = true
  try {
    const result = await api.listRecords(current.namespace, current.resource, {
      limit: 100,
      sort: '-updated_at',
    })
    const labelField = current.fields.find(
      (f) => f.type === 'string' && !f.readPermission && !f.deprecated,
    )?.name
    options.value = result.items.map((record) => ({
      value: record.id,
      label: labelField
        ? `${formatValue(record.data[labelField])} · ${record.id.slice(0, 8)}`
        : record.id,
    }))
    usable.value = true
  } catch {
    usable.value = false
  } finally {
    loading.value = false
  }
}

function onPick(value: unknown): void {
  emit('update:modelValue', typeof value === 'string' && value !== '' ? value : null)
}

watch(() => props.field.referenceResourceId, load)
onMounted(load)
</script>

<template>
  <el-select
    v-if="usable"
    :model-value="selected"
    filterable
    clearable
    :loading="loading"
    :disabled="disabled"
    :placeholder="`选择${field.label}`"
    style="width: 100%"
    @update:model-value="onPick"
  >
    <el-option v-for="option in options" :key="option.value" :label="option.label" :value="option.value" />
  </el-select>
  <el-input
    v-else
    :model-value="selected"
    :disabled="disabled"
    :placeholder="`${field.label}（关联文档 ID）`"
    @update:model-value="onPick"
  />
</template>
