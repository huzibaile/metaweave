<script setup lang="ts">
// 元数据设计可视化表单：包信息、资源、字段（含公式/引用/读写权限提示）。
// 直接编辑父组件传入的草稿定义模型；disabled 时整块只读。
import {
  FIELD_TYPES,
  PACKAGE_KINDS,
  RESOURCE_KINDS,
  newField,
  newResource,
  type MetadataDefinition,
} from '@/design/definition'

const model = defineModel<MetadataDefinition>({ required: true })
defineProps<{ disabled: boolean }>()

function addResource(): void {
  model.value.resources.push(newResource())
}

function removeResource(index: number): void {
  model.value.resources.splice(index, 1)
}

function addField(resourceIndex: number): void {
  const resource = model.value.resources[resourceIndex]
  resource.fields.push(newField(resource.fields.length + 1))
}

function removeField(resourceIndex: number, fieldIndex: number): void {
  model.value.resources[resourceIndex].fields.splice(fieldIndex, 1)
}
</script>

<template>
  <fieldset class="design-fieldset" :disabled="disabled">
    <div class="design-section">
      <h3 class="design-section-title">元数据包</h3>
      <div class="design-grid design-grid-4">
        <label class="design-item">
          <span class="design-label">命名空间 namespace *</span>
          <el-input
            v-model="model.namespace"
            aria-label="包命名空间"
            placeholder="如 inspection"
            maxlength="48"
          />
        </label>
        <label class="design-item">
          <span class="design-label">包名称 name *</span>
          <el-input v-model="model.name" aria-label="包名称" placeholder="如 检验管理" maxlength="120" />
        </label>
        <label class="design-item">
          <span class="design-label">包类型 kind</span>
          <el-select v-model="model.kind" aria-label="包类型">
            <el-option v-for="k in PACKAGE_KINDS" :key="k.value" :label="k.label" :value="k.value" />
          </el-select>
        </label>
        <label class="design-item">
          <span class="design-label">发布版本 version *</span>
          <el-input v-model="model.version" aria-label="发布版本" placeholder="如 1.0.0" />
        </label>
      </div>
      <p class="design-hint">
        发布时将依次调用“注册包 → 注册资源 → 注册字段 → 发布包”，运行态只读取已发布版本。
      </p>
    </div>

    <div v-for="(resource, rIndex) in model.resources" :key="rIndex" class="design-resource">
      <div class="design-resource-head">
        <strong>资源 #{{ rIndex + 1 }}</strong>
        <el-button
          size="small"
          type="danger"
          text
          :disabled="disabled"
          :data-testid="`remove-resource-${rIndex}`"
          @click="removeResource(rIndex)"
        >
          移除资源
        </el-button>
      </div>

      <div class="design-grid design-grid-5">
        <label class="design-item">
          <span class="design-label">资源标识 logicalId *</span>
          <el-input
            v-model="resource.logicalId"
            aria-label="资源标识"
            placeholder="如 inspection"
            maxlength="48"
          />
        </label>
        <label class="design-item">
          <span class="design-label">资源名称 name *</span>
          <el-input v-model="resource.name" aria-label="资源名称" placeholder="如 inspection" maxlength="120" />
        </label>
        <label class="design-item">
          <span class="design-label">资源类型 kind</span>
          <el-select v-model="resource.kind" aria-label="资源类型">
            <el-option v-for="k in RESOURCE_KINDS" :key="k.value" :label="k.label" :value="k.value" />
          </el-select>
        </label>
        <label class="design-item">
          <span class="design-label">显示名 label *</span>
          <el-input v-model="resource.label" aria-label="资源显示名" placeholder="如 检验单" maxlength="120" />
        </label>
        <label class="design-item">
          <span class="design-label">复数显示名 pluralLabel</span>
          <el-input v-model="resource.pluralLabel" aria-label="资源复数为" placeholder="如 检验单" maxlength="120" />
        </label>
      </div>

      <div class="design-fields-head">
        <span class="design-label">字段（{{ resource.fields.length }}）</span>
        <el-button
          size="small"
          :disabled="disabled"
          :data-testid="`add-field-${rIndex}`"
          @click="addField(rIndex)"
        >
          添加字段
        </el-button>
      </div>

      <div v-for="(field, fIndex) in resource.fields" :key="fIndex" class="design-field">
        <div class="design-field-head">
          <span class="muted">字段 #{{ fIndex + 1 }}</span>
          <el-button
            size="small"
            type="danger"
            text
            :disabled="disabled"
            :data-testid="`remove-field-${rIndex}-${fIndex}`"
            @click="removeField(rIndex, fIndex)"
          >
            移除字段
          </el-button>
        </div>
        <div class="design-grid design-grid-4">
          <label class="design-item">
            <span class="design-label">字段标识 logicalId *</span>
            <el-input
              v-model="field.logicalId"
              :aria-label="`字段标识 ${fIndex + 1}`"
              placeholder="如 code"
              maxlength="48"
            />
          </label>
          <label class="design-item">
            <span class="design-label">字段名称 name *</span>
            <el-input
              v-model="field.name"
              :aria-label="`字段名称 ${fIndex + 1}`"
              placeholder="默认与标识一致"
              maxlength="120"
            />
          </label>
          <label class="design-item">
            <span class="design-label">显示名 label *</span>
            <el-input
              v-model="field.label"
              :aria-label="`字段显示名 ${fIndex + 1}`"
              placeholder="如 检验编号"
              maxlength="120"
            />
          </label>
          <label class="design-item">
            <span class="design-label">字段类型 type</span>
            <el-select v-model="field.type" :aria-label="`字段类型 ${fIndex + 1}`">
              <el-option v-for="t in FIELD_TYPES" :key="t.value" :label="t.label" :value="t.value" />
            </el-select>
          </label>
        </div>

        <div class="design-grid design-grid-4">
          <label class="design-item">
            <span class="design-label">排序号 sortOrder</span>
            <el-input-number
              v-model="field.sortOrder"
              :min="0"
              :max="9999"
              :step="1"
              :aria-label="`排序号 ${fIndex + 1}`"
              controls-position="right"
            />
          </label>
          <label class="design-item">
            <span class="design-label">默认值 defaultValue</span>
            <el-input v-model="field.defaultValue" :aria-label="`默认值 ${fIndex + 1}`" placeholder="可留空" />
          </label>
          <label class="design-item">
            <span class="design-label">读权限 readPermission</span>
            <el-input
              v-model="field.readPermission"
              :aria-label="`读权限 ${fIndex + 1}`"
              placeholder="如 document.read（可留空）"
            />
          </label>
          <label class="design-item">
            <span class="design-label">写权限 writePermission</span>
            <el-input
              v-model="field.writePermission"
              :aria-label="`写权限 ${fIndex + 1}`"
              placeholder="如 document.update（可留空）"
            />
          </label>
        </div>

        <div class="design-inline-flags">
          <el-checkbox v-model="field.required" :disabled="disabled">必填 required</el-checkbox>
          <el-checkbox v-model="field.unique" :disabled="disabled">唯一 unique</el-checkbox>
          <el-checkbox v-model="field.indexed" :disabled="disabled">索引 indexed</el-checkbox>
        </div>

        <div v-if="field.type === 'formula'" class="design-formula">
          <label class="design-item">
            <span class="design-label">公式 formula *（如 qty * price）</span>
            <el-input
              v-model="field.formula"
              :aria-label="`公式 ${fIndex + 1}`"
              placeholder="公式表达式，由前端公式引擎求值"
              class="mono"
            />
          </label>
        </div>
        <div v-if="field.type === 'reference'" class="design-formula">
          <label class="design-item">
            <span class="design-label">被引用资源 referenceResourceId *</span>
            <el-input
              v-model="field.referenceResourceId"
              :aria-label="`被引用资源 ${fIndex + 1}`"
              placeholder="本设计内的资源标识（logicalId），或已发布资源 ID"
            />
          </label>
        </div>
      </div>
    </div>

    <div>
      <el-button :disabled="disabled" data-testid="add-resource" @click="addResource">添加资源</el-button>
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

.design-grid {
  display: grid;
  gap: 10px 12px;
}

.design-grid-4 {
  grid-template-columns: repeat(auto-fit, minmax(190px, 1fr));
}

.design-grid-5 {
  grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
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

.design-resource {
  border: 1px solid var(--mw-border);
  border-radius: 10px;
  padding: 14px;
  margin-bottom: 14px;
  background: #fbfcfe;
}

.design-resource-head,
.design-fields-head,
.design-field-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
}

.design-resource-head {
  margin-bottom: 10px;
}

.design-fields-head {
  margin: 14px 0 8px;
}

.design-field {
  border: 1px dashed #cdd6e2;
  border-radius: 8px;
  padding: 10px 12px;
  margin-bottom: 10px;
  background: #fff;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.design-inline-flags {
  display: flex;
  gap: 16px;
  flex-wrap: wrap;
}

.design-formula {
  max-width: 520px;
}
</style>
