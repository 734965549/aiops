<template>
  <a-drawer
    :visible="visible"
    :title="editing ? '编辑预案模板' : '新建预案模板'"
    :width="720"
    unmount-on-close
    @cancel="onClose"
  >
    <a-spin
      :loading="detailLoading"
      style="width: 100%"
    >
      <a-form
        :model="form"
        layout="vertical"
      >
        <div class="meta-grid">
          <a-form-item
            label="名称"
            required
          >
            <a-input v-model="form.name" />
          </a-form-item>
          <a-form-item
            label="操作类型"
            required
          >
            <a-select v-model="form.operation_type">
              <a-option
                v-for="t in OPERATION_TYPES"
                :key="t"
                :value="t"
              >
                {{ t }}
              </a-option>
            </a-select>
          </a-form-item>
          <a-form-item
            label="风险等级"
            required
          >
            <a-select v-model="form.risk_level">
              <a-option
                v-for="r in RISK_LEVELS"
                :key="r"
                :value="r"
              >
                {{ r }}
              </a-option>
            </a-select>
          </a-form-item>
          <a-form-item label="启用">
            <a-switch v-model="form.enabled" />
          </a-form-item>
        </div>
        <a-form-item label="描述">
          <a-textarea
            v-model="form.description"
            :auto-size="{ minRows: 2, maxRows: 4 }"
          />
        </a-form-item>
        <div class="meta-grid">
          <a-form-item label="匹配告警名">
            <a-input
              v-model="form.match_alert_name"
              placeholder="留空 = 通配"
            />
          </a-form-item>
          <a-form-item label="匹配资源类型">
            <a-input
              v-model="form.match_resource_type"
              placeholder="留空 = 通配"
            />
          </a-form-item>
          <a-form-item label="匹配环境">
            <a-input
              v-model="form.match_environment"
              placeholder="留空 = 通配"
            />
          </a-form-item>
        </div>
        <a-form-item label="模板参数 schema（JSON 对象，可空）">
          <a-textarea
            v-model="form.parameter_schema_text"
            :auto-size="{ minRows: 2, maxRows: 5 }"
          />
        </a-form-item>
        <a-form-item label="模板回滚计划（JSON 对象，可空）">
          <a-textarea
            v-model="form.rollback_plan_text"
            :auto-size="{ minRows: 2, maxRows: 4 }"
          />
        </a-form-item>
        <a-form-item label="并发度上限（0 = 不限）">
          <a-input-number
            v-model="form.max_parallel"
            :min="0"
            :max="MAX_PARALLEL_LIMIT"
            :precision="0"
          />
          <template #extra>
            限制同一任务同时执行的步骤数（对并行 DAG 分支生效），创建任务时快照，不影响在途任务。
          </template>
        </a-form-item>

        <a-divider orientation="left">
          步骤（至少一个，按顺序执行）
        </a-divider>
        <StepEditor v-model="steps" />
      </a-form>
    </a-spin>
    <template #footer>
      <a-space>
        <a-button @click="onClose">
          取消
        </a-button>
        <a-button
          type="primary"
          :loading="submitting"
          @click="onSubmit"
        >
          {{ editing ? '保存' : '创建' }}
        </a-button>
      </a-space>
    </template>
  </a-drawer>
</template>

<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import {
  createRunbookTemplate,
  getRunbookTemplate,
  updateRunbookTemplate,
  type RunbookTemplate
} from '@/api/runbook'
import { getApiError } from '@/api/request'
import StepEditor from './StepEditor.vue'
import {
  MAX_PARALLEL_LIMIT,
  OPERATION_TYPES,
  RISK_LEVELS,
  buildTemplatePayload,
  emptyStep,
  emptyTemplateForm,
  stepFromApi,
  templateFormFromApi,
  type StepFormState
} from './runbookFormLogic'

const props = defineProps<{
  visible: boolean
  editing: RunbookTemplate | null
}>()

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'saved'): void
}>()

const form = reactive(emptyTemplateForm())
const steps = ref<StepFormState[]>([emptyStep()])
const submitting = ref(false)
const detailLoading = ref(false)

// 打开抽屉时初始化：编辑模式拉取完整详情回填（契约 §4.1：更新为全量步骤替换，
// 必须回传完整步骤集合）；创建模式重置为一个空步骤。
watch(
  () => props.visible,
  async (visible) => {
    if (!visible) return
    Object.assign(form, emptyTemplateForm())
    steps.value = [emptyStep()]
    if (!props.editing) return
    detailLoading.value = true
    try {
      const detail = await getRunbookTemplate(props.editing.template_id)
      Object.assign(form, templateFormFromApi(detail.template))
      steps.value = detail.steps.length ? detail.steps.map(stepFromApi) : [emptyStep()]
    } catch (e) {
      Message.error(getApiError(e)?.message || '加载模板详情失败')
      emit('update:visible', false)
    } finally {
      detailLoading.value = false
    }
  }
)

function onClose() {
  emit('update:visible', false)
}

async function onSubmit() {
  const res = buildTemplatePayload(form, steps.value)
  if (!res.ok) {
    Message.warning(res.error || '请检查表单')
    return
  }
  submitting.value = true
  try {
    if (props.editing) {
      await updateRunbookTemplate(props.editing.template_id, res.payload as Record<string, unknown>)
      Message.success('模板已保存')
    } else {
      await createRunbookTemplate(res.payload as Record<string, unknown>)
      Message.success('模板已创建')
    }
    emit('update:visible', false)
    emit('saved')
  } catch (e) {
    Message.error(getApiError(e)?.message || (props.editing ? '保存模板失败' : '创建模板失败'))
  } finally {
    submitting.value = false
  }
}
</script>

<style scoped>
.meta-grid {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  column-gap: 12px;
}
</style>
