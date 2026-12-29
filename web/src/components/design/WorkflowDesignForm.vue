<script setup lang="ts">
// 流程设计可视化表单：所属资源、状态机与流转定义（与后端 WorkflowDefinition 校验对齐）。
import { computed } from 'vue'
import { useSchemaStore } from '@/stores/schema'
import {
  newWorkflowState,
  newWorkflowTransition,
  type WorkflowDefinitionDraft,
} from '@/design/definition'

const model = defineModel<WorkflowDefinitionDraft>({ required: true })
defineProps<{ disabled: boolean }>()
const schemaStore = useSchemaStore()

const resourceOptions = computed(() => {
  const options = schemaStore.schemas.map((schema) => ({
    value: schema.resourceId,
    label: `${schema.label}（${schema.namespace ?? ''}.${schema.resource ?? ''}）`,
  }))
  if (model.value.resourceId && !options.some((o) => o.value === model.value.resourceId)) {
    options.unshift({ value: model.value.resourceId, label: `当前值（${model.value.resourceId}）` })
  }
  return options
})

const stateCodeOptions = computed(() => model.value.states.map((s) => s.code).filter(Boolean))

function addState(): void {
  model.value.states.push(newWorkflowState(''))
}

function removeState(index: number): void {
  model.value.states.splice(index, 1)
}

function addTransition(): void {
  model.value.transitions.push(newWorkflowTransition())
}

function removeTransition(index: number): void {
  model.value.transitions.splice(index, 1)
}

function onSignModeChange(state: { code: string; signMode?: string; signers?: string[] }): void {
  if (state.signMode !== 'all') {
    state.signers = []
    for (const transition of model.value.transitions) {
      if (transition.from === state.code) transition.veto = false
    }
  }
}

function onFinalChange(state: { final: boolean; signMode?: string; signers?: string[] }): void {
  if (state.final && state.signMode === 'all') {
    state.signMode = 'single'
    state.signers = []
  }
}

function transitionFromCountersign(from: string): boolean {
  return model.value.states.some((state) => state.code === from && state.signMode === 'all' && !state.final)
}

function onTransitionFromChange(transition: { from: string; veto?: boolean }): void {
  if (!transitionFromCountersign(transition.from)) transition.veto = false
}
</script>

<template>
  <fieldset class="design-fieldset" :disabled="disabled">
    <div class="design-section">
      <h3 class="design-section-title">流程基本信息</h3>
      <div class="design-grid design-grid-4">
        <label class="design-item">
          <span class="design-label">所属资源 resourceId *</span>
          <el-select
            v-model="model.resourceId"
            aria-label="所属资源"
            filterable
            allow-create
            default-first-option
            placeholder="选择已发布资源（UUID）"
          >
            <el-option
              v-for="option in resourceOptions"
              :key="option.value"
              :label="option.label"
              :value="option.value"
            />
          </el-select>
        </label>
        <label class="design-item">
          <span class="design-label">流程标识 logicalId *</span>
          <el-input v-model="model.logicalId" aria-label="流程标识" placeholder="如 inspection_flow" maxlength="48" />
        </label>
        <label class="design-item">
          <span class="design-label">流程名称 name *</span>
          <el-input v-model="model.name" aria-label="流程名称" placeholder="如 检验单审批" maxlength="120" />
        </label>
        <label class="design-item">
          <span class="design-label">初始状态 initialState *</span>
          <el-select
            v-model="model.initialState"
            aria-label="初始状态"
            filterable
            allow-create
            default-first-option
            placeholder="选择一个状态编码"
          >
            <el-option
              v-for="code in stateCodeOptions"
              :key="code"
              :label="code"
              :value="code"
            />
          </el-select>
        </label>
      </div>
      <p class="design-hint">
        流程定义绑定到已发布资源；待办归属与流转权限均以权限动作表达（如 document.update）。注册即生成新的流程定义版本。
      </p>
    </div>

    <div class="design-section">
      <div class="design-list-head">
        <h3 class="design-section-title">状态（{{ model.states.length }}）</h3>
        <el-button size="small" :disabled="disabled" data-testid="add-state" @click="addState">添加状态</el-button>
      </div>
      <div v-for="(state, index) in model.states" :key="index" class="design-subcard">
        <div class="design-subcard-head">
          <span class="muted">状态 #{{ index + 1 }}</span>
          <el-button
            size="small"
            type="danger"
            text
            :disabled="disabled"
            :data-testid="`remove-state-${index}`"
            @click="removeState(index)"
          >
            移除状态
          </el-button>
        </div>
        <div class="design-grid design-grid-5">
          <label class="design-item">
            <span class="design-label">状态编码 code *</span>
            <el-input
              v-model="state.code"
              :aria-label="`状态编码 ${index + 1}`"
              placeholder="如 reviewing"
              maxlength="48"
            />
          </label>
          <label class="design-item">
            <span class="design-label">状态名称 name *</span>
            <el-input v-model="state.name" :aria-label="`状态名称 ${index + 1}`" placeholder="如 审核中" maxlength="120" />
          </label>
          <label class="design-item">
            <span class="design-label">待办权限 assigneePermission</span>
            <el-input
              v-model="state.assigneePermission"
              :aria-label="`待办权限 ${index + 1}`"
              placeholder="如 document.update（可留空）"
            />
          </label>
          <label class="design-item">
            <span class="design-label">超时分钟数 timeoutMinutes</span>
            <el-input-number
              v-model="state.timeoutMinutes"
              :min="0"
              :max="525600"
              :step="1"
              :aria-label="`超时分钟数 ${index + 1}`"
              controls-position="right"
            />
          </label>
          <label class="design-item">
            <span class="design-label">升级权限 escalatePermission</span>
            <el-input
              v-model="state.escalatePermission"
              :aria-label="`升级权限 ${index + 1}`"
              placeholder="需待办权限且超时>0"
            />
          </label>
        </div>
        <div class="design-grid design-grid-4 mt-12">
          <label class="design-item">
            <span class="design-label">签核模式 signMode</span>
            <el-select
              v-model="state.signMode"
              :disabled="state.final"
              :aria-label="`签核模式 ${index + 1}`"
              @change="onSignModeChange(state)"
            >
              <el-option label="单人处理 single" value="single" />
              <el-option label="全员会签 all" value="all" />
            </el-select>
          </label>
          <label class="design-item">
            <span class="design-label">会签人 signers（用户 ID，回车添加）</span>
            <el-select
              v-model="state.signers"
              :disabled="state.signMode !== 'all' || state.final"
              :aria-label="`会签人 ${index + 1}`"
              multiple
              filterable
              allow-create
              default-first-option
              :reserve-keyword="false"
              placeholder="如 alice、bob；需与待办权限对应"
            >
              <el-option v-for="signer in state.signers" :key="signer" :label="signer" :value="signer" />
            </el-select>
          </label>
        </div>
        <p v-if="state.signMode === 'all'" class="design-hint">
          全员会签：需填写待办权限与至少一名会签人（不可重复），全部指定会签人通过后才流转；任一否决（veto）流转直接结束。终态不可设置会签。
        </p>
        <el-checkbox v-model="state.final" :disabled="disabled" @change="onFinalChange(state)">
          终态（进入后流程结束，不可再流转）
        </el-checkbox>
      </div>
    </div>

    <div class="design-section">
      <div class="design-list-head">
        <h3 class="design-section-title">流转（{{ model.transitions.length }}）</h3>
        <el-button size="small" :disabled="disabled" data-testid="add-transition" @click="addTransition">
          添加流转
        </el-button>
      </div>
      <div v-for="(transition, index) in model.transitions" :key="index" class="design-subcard">
        <div class="design-subcard-head">
          <span class="muted">流转 #{{ index + 1 }}</span>
          <el-button
            size="small"
            type="danger"
            text
            :disabled="disabled"
            :data-testid="`remove-transition-${index}`"
            @click="removeTransition(index)"
          >
            移除流转
          </el-button>
        </div>
        <div class="design-grid design-grid-4">
          <label class="design-item">
            <span class="design-label">动作 action *</span>
            <el-input
              v-model="transition.action"
              :aria-label="`流转动作 ${index + 1}`"
              placeholder="如 approve"
              maxlength="64"
            />
          </label>
          <label class="design-item">
            <span class="design-label">起始状态 from *</span>
            <el-select
              v-model="transition.from"
              :aria-label="`起始状态 ${index + 1}`"
              filterable
              allow-create
              default-first-option
              placeholder="状态编码"
              @change="onTransitionFromChange(transition)"
            >
              <el-option v-for="code in stateCodeOptions" :key="code" :label="code" :value="code" />
            </el-select>
          </label>
          <label class="design-item">
            <span class="design-label">目标状态 to *</span>
            <el-select
              v-model="transition.to"
              :aria-label="`目标状态 ${index + 1}`"
              filterable
              allow-create
              default-first-option
              placeholder="状态编码"
            >
              <el-option v-for="code in stateCodeOptions" :key="code" :label="code" :value="code" />
            </el-select>
          </label>
          <label class="design-item">
            <span class="design-label">流转权限 permission</span>
            <el-input
              v-model="transition.permission"
              :aria-label="`流转权限 ${index + 1}`"
              placeholder="如 document.update（可留空）"
            />
          </label>
        </div>
        <el-checkbox
          v-model="transition.veto"
          :disabled="disabled || !transitionFromCountersign(transition.from)"
        >
          否决流转 veto（仅会签状态可用：任一有权限会签人触发即直接完成流转，不等待全员）
        </el-checkbox>
      </div>
    </div>
  </fieldset>
</template>

<style scoped>
.design-fieldset {
  border: 0;
  margin: 0;
  padding: 0;
  min-width: 0;
}

.design-section {
  margin-bottom: 16px;
}

.design-section-title {
  margin: 0 0 10px;
  font-size: 15px;
}

.design-list-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 8px;
}

.design-list-head .design-section-title {
  margin: 0;
}

.design-grid {
  display: grid;
  gap: 10px 12px;
}

.design-grid-4 {
  grid-template-columns: repeat(auto-fit, minmax(190px, 1fr));
}

.design-grid-5 {
  grid-template-columns: repeat(auto-fit, minmax(170px, 1fr));
}

.design-item {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.design-label {
  font-size: 12px;
  color: var(--mw-sub);
}

.design-hint {
  margin: 8px 0 0;
  color: var(--mw-muted);
  font-size: 12px;
  line-height: 1.6;
}

.design-subcard {
  border: 1px dashed #cdd6e2;
  border-radius: 8px;
  padding: 10px 12px;
  margin-bottom: 10px;
  background: #fff;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.design-subcard-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
}
</style>
