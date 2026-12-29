<script setup lang="ts">
// 按 UISchema 的字段 type 选择 Element Plus 控件；不包含任何具体业务字段的判断。
import { computed } from 'vue'
import type { UIField } from '@/api/types'
import ReferenceSelect from './ReferenceSelect.vue'

const props = defineProps<{
  field: UIField
  modelValue?: unknown
  disabled?: boolean
}>()
const emit = defineEmits<{ 'update:modelValue': [value: unknown] }>()

const textValue = computed({
  get: () => (props.modelValue === null || props.modelValue === undefined ? '' : String(props.modelValue)),
  set: (value: string) => emit('update:modelValue', value === '' ? null : value),
})

const numberValue = computed({
  get: () => {
    const v = props.modelValue
    if (typeof v === 'number' && Number.isFinite(v)) return v
    if (typeof v === 'string' && v.trim() !== '' && Number.isFinite(Number(v))) return Number(v)
    return undefined
  },
  set: (value: number | undefined | null) => emit('update:modelValue', value ?? null),
})

const boolValue = computed({
  get: () => props.modelValue === true,
  set: (value: boolean) => emit('update:modelValue', value),
})
</script>

<template>
  <el-input
    v-if="field.type === 'string'"
    v-model="textValue"
    :disabled="disabled"
    :placeholder="`请输入${field.label}`"
  />
  <el-input
    v-else-if="field.type === 'text'"
    v-model="textValue"
    type="textarea"
    :rows="3"
    :disabled="disabled"
    :placeholder="`请输入${field.label}`"
  />
  <el-input-number
    v-else-if="field.type === 'integer'"
    v-model="numberValue"
    :disabled="disabled"
    controls-position="right"
    style="width: 100%"
  />
  <el-input
    v-else-if="field.type === 'decimal'"
    v-model="textValue"
    :disabled="disabled"
    placeholder="精确小数，例如 12.50"
  />
  <el-switch v-else-if="field.type === 'boolean'" v-model="boolValue" :disabled="disabled" />
  <el-date-picker
    v-else-if="field.type === 'date'"
    v-model="textValue"
    type="date"
    value-format="YYYY-MM-DD"
    :disabled="disabled"
    style="width: 100%"
    placeholder="选择日期"
  />
  <el-date-picker
    v-else-if="field.type === 'datetime'"
    v-model="textValue"
    type="datetime"
    value-format="YYYY-MM-DDTHH:mm:ssZ"
    format="YYYY-MM-DD HH:mm:ss"
    :disabled="disabled"
    style="width: 100%"
    placeholder="选择日期时间"
  />
  <ReferenceSelect
    v-else-if="field.type === 'reference'"
    :field="field"
    :model-value="modelValue"
    :disabled="disabled"
    @update:model-value="emit('update:modelValue', $event)"
  />
  <el-input v-else v-model="textValue" :disabled="disabled" />
</template>
