<template>
  <a-modal
    v-model:visible="visible"
    title="AI 告警分析"
    :width="640"
    :ok-loading="loading"
    @before-ok="runAnalysis"
    @cancel="handleCancel"
  >
    <a-form
      :model="form"
      layout="vertical"
    >
      <a-form-item label="时间范围">
        <a-input
          v-model="form.time_range"
          placeholder="按告警时间自动（如 30m、2h、昨天 14:00-16:00）"
        />
        <div class="form-hint">
          留空表示按告警时间自动；填写具体范围时按统一分析窗口计算取证时段。
        </div>
      </a-form-item>
      <a-form-item>
        <a-space direction="vertical">
          <a-checkbox v-model="form.include_logs">
            包含日志
          </a-checkbox>
          <a-checkbox v-model="form.include_metrics">
            包含指标
          </a-checkbox>
          <a-checkbox v-model="form.include_changes">
            包含变更
          </a-checkbox>
        </a-space>
      </a-form-item>
    </a-form>
    <a-alert
      v-if="loading"
      type="info"
      class="analysis-progress"
    >
      <div class="progress-body">
        <span>AI 正在分析，可能需要 1–2 分钟，请稍候…</span>
        <a-button
          size="mini"
          class="cancel-analysis"
          @click="cancelAnalysis"
        >
          取消分析
        </a-button>
      </div>
    </a-alert>
    <a-alert
      v-if="cancelled"
      type="warning"
      class="analysis-cancelled"
    >
      已取消分析
    </a-alert>
    <a-alert
      v-if="errorMessage"
      type="error"
      class="analysis-error"
    >
      分析失败：{{ errorMessage }}
    </a-alert>
    <AlertAIAnalysisResult
      v-if="result"
      :result="result"
      :alert-id="alertId"
    />
  </a-modal>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import { analyzeAlert, type AnalyzeAlertResult } from '@/api/ai'
import * as alertApi from '@/api/alert'
import AlertAIAnalysisResult from './AlertAIAnalysisResult.vue'

const props = defineProps<{
  visible: boolean
  alertId: string
}>()

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'analyzed'): void
}>()

const visible = computed({
  get: () => props.visible,
  set: (value: boolean) => emit('update:visible', value)
})

const loading = ref(false)
const result = ref<AnalyzeAlertResult | null>(null)
const errorMessage = ref('')
const cancelled = ref(false)
let controller: AbortController | null = null

const form = reactive({
  time_range: '',
  include_logs: true,
  include_metrics: true,
  include_changes: true
})

function resetForm() {
  form.time_range = ''
  form.include_logs = true
  form.include_metrics = true
  form.include_changes = true
}

function reset() {
  result.value = null
  errorMessage.value = ''
  cancelled.value = false
}

watch(
  () => props.visible,
  (open) => {
    if (!open) return
    reset()
    resetForm()
  }
)

function isCancelError(error: unknown): boolean {
  if (!error || typeof error !== 'object') return false
  const detail = error as { name?: string; code?: string }
  return detail.name === 'CanceledError' || detail.name === 'AbortError' || detail.code === 'ERR_CANCELED'
}

function describeError(error: unknown): string {
  if (error && typeof error === 'object') {
    const detail = error as { code?: string; message?: string }
    if (detail.code === 'ECONNABORTED') {
      return '请求超时：模型分析时间超过前端等待上限'
    }
    if (detail.message) return detail.message
  }
  return '未知错误'
}

function cancelAnalysis() {
  if (!loading.value) return
  cancelled.value = true
  errorMessage.value = ''
  loading.value = false
  controller?.abort()
}

function handleCancel() {
  controller?.abort()
  controller = null
  loading.value = false
  reset()
}

/** 先写告警时间线与审计，再取分析结果展示；失败原因保留在弹窗内。 */
async function runAnalysis(): Promise<boolean> {
  if (!props.alertId) return false
  reset()
  loading.value = true
  const active = new AbortController()
  controller = active
  try {
    await alertApi.requestAlertAIAnalysis(props.alertId, {
      time_range: form.time_range,
      include_logs: form.include_logs,
      include_metrics: form.include_metrics,
      include_changes: form.include_changes
    })
    if (active.signal.aborted) {
      cancelled.value = true
      return false
    }
    result.value = await analyzeAlert(
      {
        alert_id: props.alertId,
        time_range: form.time_range,
        include_logs: form.include_logs,
        include_metrics: form.include_metrics,
        include_changes: form.include_changes
      },
      active.signal
    )
    Message.success('AI 分析完成')
    emit('analyzed')
    // 保留弹窗以展示分析结果，由用户手动关闭。
    return false
  } catch (error) {
    if (active.signal.aborted || isCancelError(error)) {
      cancelled.value = true
      return false
    }
    errorMessage.value = describeError(error)
    return false
  } finally {
    if (controller === active) {
      controller = null
      loading.value = false
    }
  }
}
</script>

<style scoped lang="scss">
.form-hint {
  margin-top: 4px;
  color: var(--color-text-3);
  font-size: 12px;
  line-height: 1.5;
}

.analysis-progress,
.analysis-cancelled,
.analysis-error {
  margin-bottom: 10px;
}

.progress-body {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
</style>
