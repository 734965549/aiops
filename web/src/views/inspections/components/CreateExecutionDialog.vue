<template>
  <a-modal
    :visible="visible"
    title="建议转执行"
    :width="560"
    :ok-loading="submitting"
    @ok="onSubmit"
    @cancel="onClose"
  >
    <div
      v-if="recommendation"
      class="rec-summary"
    >
      <div class="rec-title">
        {{ recommendation.title }}
      </div>
      <div class="rec-reason">
        {{ recommendation.reason || '—' }}
      </div>
      <a-alert
        v-if="needsConfirm"
        type="warning"
        class="confirm-hint"
      >
        该建议风险等级为 {{ recommendation.risk_level }}，创建后进入待确认状态，需在执行中心人工确认后才会执行。
      </a-alert>
      <a-alert
        v-else
        type="info"
        class="confirm-hint"
      >
        仅创建执行任务，不会在目标环境直接执行。
      </a-alert>
    </div>
    <a-form
      :model="form"
      layout="vertical"
    >
      <a-form-item
        label="执行介体"
        required
      >
        <a-select
          v-model="form.medium_id"
          placeholder="选择执行介体"
          :loading="mediaLoading"
          allow-search
        >
          <a-option
            v-for="m in mediaOptions"
            :key="m.medium_id"
            :value="m.medium_id"
          >
            {{ m.name }}（{{ m.environment || m.medium_type || m.medium_id }}）
          </a-option>
        </a-select>
        <template v-if="!mediaLoading && mediaOptions.length === 0">
          <div class="field-hint">
            暂无可用介体，请先在执行中心登记。
          </div>
        </template>
      </a-form-item>
      <a-form-item label="Command Spec">
        <a-input
          v-model="form.command_spec_id"
          placeholder="留空按建议标题选择默认只读 Spec"
        />
      </a-form-item>
      <a-form-item label="参数（JSON）">
        <a-textarea
          v-model="form.argumentsText"
          placeholder='留空使用默认参数；磁盘类默认 {"mount_point":"/"}'
          :auto-size="{ minRows: 2, maxRows: 6 }"
        />
      </a-form-item>
      <a-form-item label="目标环境">
        <a-input
          v-model="form.environment"
          placeholder="可选，如 prod"
        />
      </a-form-item>
    </a-form>
  </a-modal>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import {
  createExecutionFromRecommendation,
  type CreateExecutionFromRecommendationResult,
  type Recommendation
} from '@/api/inspection'
import { listExecutionMedia, type ExecutionMedium } from '@/api/execution'
import { getApiError } from '@/api/request'

const props = defineProps<{
  visible: boolean
  recommendation: Recommendation | null
}>()

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'created', result: CreateExecutionFromRecommendationResult): void
}>()

const form = reactive({
  medium_id: '',
  command_spec_id: '',
  argumentsText: '',
  environment: ''
})
const mediaOptions = ref<ExecutionMedium[]>([])
const mediaLoading = ref(false)
const submitting = ref(false)

const needsConfirm = computed(() => {
  const risk = props.recommendation?.risk_level
  return risk === 'medium' || risk === 'high' || risk === 'critical'
})

watch(
  () => props.visible,
  (open) => {
    if (!open) return
    form.medium_id = ''
    form.command_spec_id = ''
    form.argumentsText = ''
    form.environment = ''
    loadMedia()
  }
)

async function loadMedia() {
  mediaLoading.value = true
  try {
    const res = await listExecutionMedia({ page: 1, page_size: 100 })
    mediaOptions.value = (res.items || []).filter((m) => m.enabled !== false)
  } catch (err) {
    Message.error(`加载执行介体失败：${getApiError(err)}`)
    mediaOptions.value = []
  } finally {
    mediaLoading.value = false
  }
}

function parseArguments(): Record<string, unknown> | undefined {
  const text = form.argumentsText.trim()
  if (!text) return undefined
  const parsed = JSON.parse(text)
  if (parsed === null || typeof parsed !== 'object' || Array.isArray(parsed)) {
    throw new Error('参数必须是 JSON 对象')
  }
  return parsed as Record<string, unknown>
}

async function onSubmit() {
  if (!props.recommendation) return
  if (!form.medium_id) {
    Message.warning('请选择执行介体')
    return
  }
  let args: Record<string, unknown> | undefined
  try {
    args = parseArguments()
  } catch (err) {
    Message.warning(`参数格式错误：${err instanceof Error ? err.message : String(err)}`)
    return
  }
  submitting.value = true
  try {
    const result = await createExecutionFromRecommendation(props.recommendation.recommendation_id, {
      medium_id: form.medium_id,
      command_spec_id: form.command_spec_id.trim() || undefined,
      arguments: args,
      environment: form.environment.trim() || undefined,
      confirm_intent: 'create_task_only'
    })
    Message.success(`执行任务已创建：${result.task_id}`)
    emit('created', result)
    onClose()
  } catch (err) {
    Message.error(`转执行失败：${getApiError(err)}`)
  } finally {
    submitting.value = false
  }
}

function onClose() {
  emit('update:visible', false)
}
</script>

<style scoped>
.rec-summary {
  margin-bottom: 16px;
}
.rec-title {
  font-weight: 600;
  margin-bottom: 4px;
}
.rec-reason {
  color: var(--color-text-2);
  font-size: 13px;
  margin-bottom: 8px;
  white-space: pre-wrap;
}
.confirm-hint {
  margin-top: 8px;
}
.field-hint {
  color: var(--color-text-3);
  font-size: 12px;
  margin-top: 4px;
}
</style>
