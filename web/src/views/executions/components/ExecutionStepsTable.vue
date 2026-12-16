<template>
  <a-card
    title="执行步骤"
    :bordered="false"
    class="steps-card"
  >
    <a-alert
      v-if="toleratedCount > 0"
      type="warning"
      class="tolerated-hint"
    >
      有 {{ toleratedCount }} 个步骤失败，但已按「失败容忍」(continue_on_fail) 声明放行，未使任务失败。
    </a-alert>
    <a-alert
      v-if="task.max_parallel"
      type="info"
      class="tolerated-hint"
    >
      该任务并发度上限为 {{ task.max_parallel }}：同一时刻最多 {{ task.max_parallel }} 个步骤并行执行。
    </a-alert>
    <a-table
      :columns="stepColumns"
      :data="steps"
      :pagination="false"
      row-key="id"
      size="small"
      :row-class="stepRowClass"
    >
      <template #status="{ record }">
        <a-tag :color="stepStatusColor(record.status)">
          {{ record.status }}
        </a-tag>
        <a-tag
          v-if="record.phase === 'rollback'"
          size="small"
          color="orangered"
          style="margin-left: 4px"
        >
          回滚
        </a-tag>
        <a-tag
          v-if="isToleratedFailure(record)"
          size="small"
          color="gold"
          style="margin-left: 4px"
        >
          已容忍
        </a-tag>
        <a-tag
          v-else-if="record.continue_on_fail"
          size="small"
          color="gray"
          style="margin-left: 4px"
        >
          失败可容忍
        </a-tag>
        <a-tag
          v-if="attemptLabel(record)"
          size="small"
          color="purple"
          style="margin-left: 4px"
        >
          {{ attemptLabel(record) }}
        </a-tag>
      </template>
      <template #depends="{ record }">
        <span v-if="record.depends_on && record.depends_on.length">{{ formatDependsForDisplay(record.depends_on) }}</span>
        <span v-else>—</span>
      </template>
      <template #condition="{ record }">
        <a-tooltip
          v-if="record.condition"
          :content="JSON.stringify(record.condition)"
        >
          <a-tag
            size="small"
            color="cyan"
          >
            有条件
          </a-tag>
        </a-tooltip>
        <span v-else>—</span>
      </template>
      <template #medium="{ record }">
        <span v-if="record.medium_id">{{ record.medium_id }}</span>
        <span v-else>—</span>
      </template>
      <template #dry_run="{ record }">
        <a-tag
          v-if="record.dry_run"
          size="small"
          color="arcoblue"
        >
          是
        </a-tag>
        <span v-else>—</span>
      </template>
      <template #parameters="{ record }">
        {{ formatJsonBrief(record.parameters) }}
      </template>
      <template #output="{ record }">
        {{ formatJsonBrief(record.output) }}
      </template>
      <template #error="{ record }">
        <span
          v-if="record.status === 'skipped'"
          class="step-skipped"
        >{{ skipReasonLabel(record) }}<template v-if="record.error_message">：{{ record.error_message }}</template></span>
        <span
          v-else-if="record.error_message"
          class="step-error"
        >{{ record.error_message }}</span>
        <span v-else>—</span>
      </template>
      <template #logs="{ record }">
        <a-button
          size="mini"
          type="text"
          @click="emit('open-logs', record)"
        >
          查看
        </a-button>
        <step-retry-action
          :task="task"
          :step="record"
          @refreshed="emit('refreshed')"
        />
      </template>
    </a-table>
  </a-card>
</template>

<script setup lang="ts">
// 执行步骤表（自 index.vue 抽取，批次 L5d/L5e/L5f 呈现编排控制事实）：
// 依赖/条件/失败容忍/轮次/跳过原因/并发度上限的展示与步骤级重试入口集中于此，
// 页面只负责详情装载与日志弹窗。纯逻辑见 composables/executionTaskLogic.ts。
import { computed } from 'vue'
import type { ExecutionStep, ExecutionTask } from '@/api/execution'
import StepRetryAction from './StepRetryAction.vue'
import {
  attemptLabel,
  buildStepOrderById,
  formatDepends,
  formatJsonBrief,
  isToleratedFailure,
  skipReasonLabel,
  stepRowClass,
  stepStatusColor,
  toleratedFailureCount
} from '../composables/executionTaskLogic'

const props = defineProps<{ task: ExecutionTask; steps: ExecutionStep[] }>()
const emit = defineEmits<{
  (e: 'open-logs', step: ExecutionStep): void
  (e: 'refreshed'): void
}>()

const stepColumns = [
  { title: '#', dataIndex: 'step_order', width: 50 },
  { title: '步骤', dataIndex: 'name', ellipsis: true },
  { title: '依赖', slotName: 'depends', width: 90 },
  { title: '条件', slotName: 'condition', width: 80 },
  { title: '介体', slotName: 'medium', width: 110, ellipsis: true },
  { title: '风险', dataIndex: 'risk_level', width: 80 },
  { title: 'dry-run', slotName: 'dry_run', width: 80 },
  { title: '状态', slotName: 'status', width: 170 },
  { title: '参数', slotName: 'parameters', ellipsis: true },
  { title: '输出', slotName: 'output', ellipsis: true },
  { title: '错误', slotName: 'error', ellipsis: true },
  { title: '日志', slotName: 'logs', width: 110 }
]

// 批次 13：物化依赖 step_id 翻译为可读 #step_order 引用——原始 UUID 无阅读价值。
const stepOrderById = computed(() => buildStepOrderById(props.steps))
const toleratedCount = computed(() => toleratedFailureCount(props.steps))

function formatDependsForDisplay(deps: string[]) {
  return formatDepends(deps, stepOrderById.value)
}
</script>

<style scoped>
.steps-card {
  margin-top: 8px;
}
.tolerated-hint {
  margin-bottom: 8px;
}
:deep(.step-row-failed) {
  background-color: rgba(var(--red-1), 0.35);
}
.step-error {
  color: rgb(var(--red-6));
}
.step-skipped {
  color: var(--color-text-3);
}
</style>
