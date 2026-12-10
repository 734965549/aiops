<template>
  <a-space>
    <a-button
      v-if="canRollback"
      status="danger"
      :loading="loading"
      @click="onInitiateRollback"
    >
      发起回滚
    </a-button>
    <a-button
      v-if="canConfirmRollback"
      type="primary"
      status="danger"
      :loading="loading"
      @click="openConfirmModal"
    >
      确认回滚
    </a-button>
    <a-button
      v-if="canConfirmRollback"
      :loading="loading"
      @click="onCancelRollback"
    >
      放弃回滚
    </a-button>
    <a-modal
      v-model:visible="confirmModalVisible"
      title="确认回滚"
      :ok-loading="loading"
      :ok-button-props="{ disabled: confirmText !== 'CONFIRM', status: 'danger' }"
      @before-ok="beforeConfirm"
      @cancel="closeConfirmModal"
    >
      <p class="confirm-hint">
        回滚步骤已物化在执行步骤列表中（带「回滚」标记，按逆序执行）。
        仅建议性文本的步骤不会自动执行。确认后不可撤销，请输入 CONFIRM。
      </p>
      <a-input
        v-model="confirmText"
        placeholder="输入 CONFIRM"
        allow-clear
      />
    </a-modal>
  </a-space>
</template>

<script setup lang="ts">
// 批次 8 回滚编排操作组（ops/execution-contract.md §3.1.1）：
// 入口可见性、发起/确认/放弃动作与确认 modal 集中在本组件；
// 父页只负责传入任务并响应 refreshed 重拉详情。
import { computed, ref } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import * as executionApi from '@/api/execution'
import type { ExecutionTask } from '@/api/execution'

const props = defineProps<{ task: ExecutionTask }>()
const emit = defineEmits<{ (e: 'refreshed'): void }>()

const loading = ref(false)
const confirmModalVisible = ref(false)
const confirmText = ref('')

// 回滚入口仅 failed 且 agent 模式；非 agent（模拟/手动）步骤无真实效果可撤销。
const canRollback = computed(() => props.task.status === 'failed' && props.task.execution_mode === 'agent')
const canConfirmRollback = computed(() => props.task.status === 'rollback_pending')

async function onInitiateRollback() {
  loading.value = true
  try {
    const res = await executionApi.initiateRollback(props.task.id)
    const execCount = res.executable_steps?.length ?? 0
    const advCount = res.advisory_steps?.length ?? 0
    Message.success(
      advCount > 0
        ? `回滚已发起：${execCount} 个步骤将自动回滚，${advCount} 个步骤仅建议性文本不自动执行`
        : `回滚已发起：${execCount} 个步骤将自动回滚`
    )
    emit('refreshed')
  } catch {
    // request.ts 统一提示
  } finally {
    loading.value = false
  }
}

function openConfirmModal() {
  confirmText.value = ''
  confirmModalVisible.value = true
}

function closeConfirmModal() {
  confirmModalVisible.value = false
  confirmText.value = ''
}

async function beforeConfirm() {
  loading.value = true
  try {
    await executionApi.confirmRollback(props.task.id, confirmText.value)
    Message.success('回滚已确认，进入回滚执行')
    closeConfirmModal()
    emit('refreshed')
    return true
  } catch {
    return false
  } finally {
    loading.value = false
  }
}

async function onCancelRollback() {
  loading.value = true
  try {
    await executionApi.cancelRollback(props.task.id)
    Message.success('已放弃回滚，任务回到失败终态')
    emit('refreshed')
  } catch {
    // request.ts 统一提示
  } finally {
    loading.value = false
  }
}
</script>
