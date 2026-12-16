<template>
  <span v-if="visible">
    <a-button
      size="mini"
      type="text"
      status="warning"
      :loading="loading"
      @click="onClick"
    >
      重试
    </a-button>
    <a-modal
      v-model:visible="confirmVisible"
      :title="`重试步骤 #${step.step_order} ${step.name}`"
      :ok-loading="loading"
      :ok-button-props="{ disabled: !isConfirmTextValid(confirmText) }"
      @before-ok="beforeConfirm"
      @cancel="closeConfirm"
    >
      <p class="retry-hint">
        将重新执行该失败步骤（第 {{ (step.attempt ?? 1) + 1 }} 次），任务回到执行中；历史轮次的日志会保留。
        这是一次真实的再次执行，请输入 CONFIRM 确认。
      </p>
      <a-input
        v-model="confirmText"
        placeholder="输入 CONFIRM"
        allow-clear
      />
    </a-modal>
  </span>
</template>

<script setup lang="ts">
// 批次 L5d 失败步骤手动重试入口（ops/execution-contract.md §3.5）：
// 入口可见性与确认门槛集中在 executionTaskLogic 纯函数；
// medium 及以上风险任务必须输入 CONFIRM，低风险直接重试。父页只传入任务/步骤并响应 refreshed。
import { computed, ref } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import * as executionApi from '@/api/execution'
import type { ExecutionStep, ExecutionTask } from '@/api/execution'
import { canRetryStep, isConfirmTextValid, retryNeedsConfirm } from '../composables/executionTaskLogic'

const props = defineProps<{ task: ExecutionTask; step: ExecutionStep }>()
const emit = defineEmits<{ (e: 'refreshed'): void }>()

const loading = ref(false)
const confirmVisible = ref(false)
const confirmText = ref('')

const visible = computed(() => canRetryStep(props.task, props.step))

function onClick() {
  if (retryNeedsConfirm(props.task.risk_level)) {
    confirmText.value = ''
    confirmVisible.value = true
    return
  }
  void submit()
}

function closeConfirm() {
  confirmVisible.value = false
  confirmText.value = ''
}

async function submit(text?: string): Promise<boolean> {
  loading.value = true
  try {
    await executionApi.retryExecutionStep(props.task.id, props.step.id, text)
    Message.success(`步骤 #${props.step.step_order} 已重新进入执行`)
    emit('refreshed')
    return true
  } catch {
    // request.ts 统一提示（412 = 任务/步骤状态已变化或命令规格已被禁用）
    return false
  } finally {
    loading.value = false
  }
}

async function beforeConfirm() {
  const ok = await submit(confirmText.value)
  if (ok) closeConfirm()
  return ok
}
</script>

<style scoped>
.retry-hint {
  margin-bottom: 12px;
  color: var(--color-text-2);
}
</style>
