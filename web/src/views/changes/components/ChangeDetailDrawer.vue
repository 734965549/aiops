<template>
  <a-drawer
    :visible="visible"
    :width="680"
    title="变更详情"
    @cancel="close"
  >
    <a-spin
      v-if="loading"
      style="width: 100%"
    />
    <div v-else-if="change">
      <div class="head">
        <h3>{{ change.title }}</h3>
        <div class="tags">
          <a-tag :color="statusColor(change.status)">{{ statusLabel(change.status) }}</a-tag>
          <a-tag :color="riskColor(change.risk_level)">风险：{{ riskLabel(change.risk_level) }}</a-tag>
          <a-tag>{{ typeLabel(change.change_type) }}</a-tag>
        </div>
      </div>
      <p class="desc">{{ change.description || '（无描述）' }}</p>
      <a-descriptions
        :column="2"
        size="small"
        class="meta"
      >
        <a-descriptions-item label="应用">{{ change.application_name || change.application_id || '-' }}</a-descriptions-item>
        <a-descriptions-item label="版本">{{ change.version || '-' }}</a-descriptions-item>
        <a-descriptions-item label="负责人">{{ change.owner_name || change.owner_id }}</a-descriptions-item>
        <a-descriptions-item label="排期">{{ formatTime(change.scheduled_at || '') }}</a-descriptions-item>
        <a-descriptions-item
          v-if="change.approval_id"
          label="审批单"
        >
          {{ change.approval_id }}
        </a-descriptions-item>
        <a-descriptions-item label="创建时间">{{ formatTime(change.created_at) }}</a-descriptions-item>
      </a-descriptions>

      <div class="actions">
        <a-button
          v-if="change.status === 'draft'"
          size="small"
          type="primary"
          :loading="actionLoading"
          @click="doSubmitApproval"
        >
          提交审批
        </a-button>
        <a-button
          v-for="next in nextStatuses(change.status)"
          :key="next"
          size="small"
          :status="next === 'rolled_back' || next === 'cancelled' ? 'danger' : 'normal'"
          @click="doTransition(next)"
        >
          {{ transitionLabel(next) }}
        </a-button>
        <a-button
          v-if="change.status === 'done' || change.status === 'rolled_back'"
          size="small"
          @click="reportVisible = true"
        >
          填写变更报告
        </a-button>
        <a-button
          v-if="change.status === 'draft' || change.status === 'pending_approval'"
          size="small"
          type="outline"
          :loading="riskLoading"
          @click="doAnalyzeRisk"
        >
          AI 风险分析
        </a-button>
      </div>
      <p
        v-if="change.status === 'pending_approval'"
        class="hint"
      >
        审批中：内容已冻结，审批通过后自动进入「已批准」。审批操作请在审批中心进行。
      </p>

      <template v-if="change.ai_risk_analysis">
        <a-divider orientation="left">AI 风险分析</a-divider>
        <pre class="plan-text">{{ change.ai_risk_analysis }}</pre>
        <p class="hint">分析时间：{{ formatTime(change.ai_risk_analyzed_at || '') }}（输入：变更事实 + 同应用历史回滚率 + 当前告警状态）</p>
      </template>

      <template v-if="(change.steps || []).length">
        <a-divider orientation="left">发布步骤</a-divider>
        <div class="steps">
          <div
            v-for="step in change.steps"
            :key="step.step_no"
            class="step-row"
          >
            <a-tag
              :color="stepStatusColor(step.status)"
              size="small"
            >
              {{ stepStatusLabel(step.status) }}
            </a-tag>
            <span class="step-name">{{ step.step_no }}. {{ step.name }}</span>
            <span
              v-if="step.batch_label"
              class="step-batch"
            >{{ step.batch_label }}</span>
            <a-tag
              v-if="step.pause_before"
              size="small"
              color="purple"
            >暂停点</a-tag>
            <a-link
              v-if="step.exec_task_id"
              class="step-task"
              @click="goTask(step.exec_task_id)"
            >执行任务</a-link>
            <span class="step-actions">
              <a-button
                v-if="change.status === 'releasing' && step.status === 'active'"
                size="mini"
                type="primary"
                @click="doCompleteStep(step.step_no)"
              >完成本步</a-button>
              <a-button
                v-if="change.status === 'releasing' && step.status === 'pending' && step.pause_before"
                size="mini"
                @click="doResumeStep(step.step_no)"
              >恢复执行</a-button>
            </span>
          </div>
        </div>
      </template>
      <div
        v-if="canDefineSteps"
        class="actions"
      >
        <a-button
          size="small"
          @click="stepsEditorVisible = true"
        >
          {{ (change.steps || []).length ? '重设发布步骤' : '定义发布步骤' }}
        </a-button>
      </div>

      <a-tabs class="detail-tabs">
        <a-tab-pane key="plan" title="发布计划">
          <pre class="plan-text">{{ change.release_plan || '（未填写）' }}</pre>
        </a-tab-pane>
        <a-tab-pane key="rollback" title="回滚方案">
          <pre class="plan-text">{{ change.rollback_plan || '（未填写）' }}</pre>
        </a-tab-pane>
        <a-tab-pane key="verify" title="验证清单">
          <pre class="plan-text">{{ change.verify_checklist || '（未填写）' }}</pre>
        </a-tab-pane>
        <a-tab-pane
          v-if="change.change_report"
          key="report"
          title="变更报告"
        >
          <pre class="plan-text">{{ change.change_report }}</pre>
        </a-tab-pane>
      </a-tabs>

      <a-divider orientation="left">时间线</a-divider>
      <a-timeline class="timeline">
        <a-timeline-item
          v-for="(item, idx) in change.timeline || []"
          :key="idx"
        >
          <div class="timeline-meta">
            <span class="timeline-type">{{ eventLabel(item.event_type) }}</span>
            <span class="timeline-time">{{ formatTime(item.created_at) }}</span>
          </div>
          <div class="timeline-body">
            {{ item.message || eventLabel(item.event_type) }}
            <span
              v-if="item.actor_name"
              class="timeline-actor"
            >— {{ item.actor_name }}</span>
          </div>
        </a-timeline-item>
      </a-timeline>
    </div>

    <a-modal
      v-model:visible="reportVisible"
      title="填写变更报告"
      @before-ok="submitReport"
    >
      <a-textarea
        v-model="reportText"
        :rows="6"
        placeholder="发布结果、观察指标、遗留问题"
      />
    </a-modal>

    <a-modal
      v-model:visible="stepsEditorVisible"
      title="定义发布步骤"
      :width="720"
      @before-ok="submitSteps"
    >
      <div
        v-for="(step, idx) in stepsForm"
        :key="idx"
        class="step-edit-row"
      >
        <a-input
          v-model="step.name"
          placeholder="步骤名称（如：第一批 10%）"
          style="width: 200px"
        />
        <a-input
          v-model="step.batch_label"
          placeholder="批次标签"
          style="width: 110px"
        />
        <a-input
          v-model="step.runbook_template_id"
          placeholder="Runbook 模板 ID（可选）"
          style="width: 170px"
        />
        <a-checkbox v-model="step.pause_before">暂停点</a-checkbox>
        <a-button
          size="mini"
          status="danger"
          @click="stepsForm.splice(idx, 1)"
        >
          删
        </a-button>
      </div>
      <a-button
        size="small"
        style="margin-top: 8px"
        @click="stepsForm.push({ name: '', batch_label: '', pause_before: false, runbook_template_id: '' })"
      >
        添加步骤
      </a-button>
    </a-modal>
  </a-drawer>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { Message, Modal } from '@arco-design/web-vue'
import {
  getChange, submitChangeApproval, transitionChange, recordChangeReport,
  analyzeChangeRisk, defineChangeSteps, completeChangeStep, resumeChangeStep,
  type ChangeItem, type ReleaseStepInput
} from '@/api/change'

const props = defineProps<{ visible: boolean; changeId: string }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'changed'): void
}>()

const change = ref<ChangeItem | null>(null)
const loading = ref(false)
const actionLoading = ref(false)
const reportVisible = ref(false)
const reportText = ref('')
const riskLoading = ref(false)
const stepsEditorVisible = ref(false)
const stepsForm = reactive<ReleaseStepInput[]>([{ name: '', batch_label: '', pause_before: false, runbook_template_id: '' }])

const canDefineSteps = computed(() => {
  if (!change.value) return false
  return ['draft', 'approved', 'scheduled'].includes(change.value.status)
})

async function doAnalyzeRisk() {
  if (!change.value) return
  riskLoading.value = true
  try {
    await analyzeChangeRisk(change.value.change_id)
    Message.success('风险分析完成')
    await load()
  } catch {
    /* 拦截器已提示。 */
  } finally {
    riskLoading.value = false
  }
}

async function doCompleteStep(stepNo: number) {
  if (!change.value) return
  try {
    await completeChangeStep(change.value.change_id, stepNo)
    await load()
    emit('changed')
  } catch {
    /* 拦截器已提示。 */
  }
}

async function doResumeStep(stepNo: number) {
  if (!change.value) return
  try {
    await resumeChangeStep(change.value.change_id, stepNo)
    await load()
    emit('changed')
  } catch {
    /* 拦截器已提示。 */
  }
}

async function submitSteps() {
  if (!change.value) return false
  const valid = stepsForm.filter((s) => s.name.trim())
  if (!valid.length) {
    Message.warning('至少保留一个命名步骤')
    return false
  }
  try {
    await defineChangeSteps(change.value.change_id, valid)
    Message.success('发布步骤已保存')
    await load()
    return true
  } catch {
    return false
  }
}

function goTask(taskId: string) {
  window.open('/executions?task_id=' + encodeURIComponent(taskId), '_blank')
}

function stepStatusLabel(s: string) {
  return { pending: '待执行', active: '执行中', done: '已完成', skipped: '已跳过' }[s] || s
}

function stepStatusColor(s: string) {
  return { pending: 'gray', active: 'blue', done: 'green', skipped: 'orange' }[s] || 'gray'
}

async function load() {
  if (!props.changeId) return
  loading.value = true
  try {
    change.value = await getChange(props.changeId)
  } catch {
    /* 错误已由拦截器提示。 */
  } finally {
    loading.value = false
  }
}

watch(() => [props.visible, props.changeId], ([visible]) => {
  if (visible) load()
})

function close() {
  emit('update:visible', false)
}

function nextStatuses(status: string): string[] {
  const table: Record<string, string[]> = {
    draft: [],
    pending_approval: [],
    approved: ['scheduled', 'cancelled'],
    scheduled: ['releasing', 'cancelled'],
    releasing: ['verifying', 'rolled_back'],
    verifying: ['done', 'rolled_back'],
    done: [],
    rolled_back: [],
    cancelled: []
  }
  return table[status] || []
}

function transitionLabel(s: string) {
  return {
    scheduled: '确认排期', releasing: '开始发布', verifying: '进入验证',
    done: '验证通过完成', rolled_back: '执行回滚', cancelled: '取消变更'
  }[s] || s
}

async function doSubmitApproval() {
  if (!change.value) return
  actionLoading.value = true
  try {
    await submitChangeApproval(change.value.change_id)
    Message.success('已提交审批')
    await load()
    emit('changed')
  } catch {
    /* 拦截器已提示。 */
  } finally {
    actionLoading.value = false
  }
}

async function doTransition(target: string) {
  if (!change.value) return
  if (target === 'rolled_back' || target === 'cancelled') {
    const confirmed = await new Promise<boolean>((resolve) => {
      Modal.confirm({
        title: target === 'rolled_back' ? '确认执行回滚？' : '确认取消变更？',
        content: target === 'rolled_back' ? '回滚后变更为终态，请确认回滚方案已就绪。' : '取消后变更为终态，不可恢复。',
        onOk: () => resolve(true),
        onCancel: () => resolve(false)
      })
    })
    if (!confirmed) return
  }
  try {
    await transitionChange(change.value.change_id, target)
    Message.success('状态已流转')
    await load()
    emit('changed')
  } catch {
    /* 拦截器已提示。 */
  }
}

async function submitReport() {
  if (!change.value || !reportText.value.trim()) {
    Message.warning('请填写报告内容')
    return false
  }
  try {
    await recordChangeReport(change.value.change_id, reportText.value.trim())
    reportText.value = ''
    await load()
    return true
  } catch {
    return false
  }
}

function statusLabel(s: string) {
  return {
    draft: '草稿', pending_approval: '审批中', approved: '已批准', scheduled: '已排期',
    releasing: '发布中', verifying: '验证中', done: '已完成', rolled_back: '已回滚', cancelled: '已取消'
  }[s] || s
}

function statusColor(s: string) {
  return {
    draft: 'gray', pending_approval: 'orange', approved: 'arcoblue', scheduled: 'cyan',
    releasing: 'blue', verifying: 'purple', done: 'green', rolled_back: 'red', cancelled: 'gray'
  }[s] || 'gray'
}

function riskLabel(s: string) {
  return { low: '低', medium: '中', high: '高', critical: '紧急' }[s] || s
}

function riskColor(s: string) {
  return { low: 'green', medium: 'gold', high: 'orange', critical: 'red' }[s] || 'gray'
}

function typeLabel(s: string) {
  return { normal: '常规变更', standard: '标准变更', emergency: '紧急变更' }[s] || s
}

function eventLabel(s: string) {
  return {
    created: '创建', updated: '编辑', submit_approval: '提交审批', approved: '审批通过',
    approval_rejected: '审批拒绝', approval_canceled: '审批撤回', scheduled: '排期',
    release_started: '开始发布', verify_started: '进入验证', done: '完成',
    rolled_back: '回滚', cancelled: '取消'
  }[s] || s
}

function formatTime(t: string) {
  return t ? new Date(t).toLocaleString() : '-'
}
</script>

<style scoped>
.head h3 {
  margin: 0 0 6px;
}
.tags {
  display: flex;
  gap: 6px;
  margin-bottom: 8px;
}
.desc {
  color: var(--color-text-2);
  white-space: pre-wrap;
}
.meta {
  margin-top: 8px;
}
.actions {
  display: flex;
  gap: 8px;
  margin: 12px 0;
  flex-wrap: wrap;
}
.hint {
  color: var(--color-text-3);
  font-size: 12px;
  margin: 4px 0 8px;
}
.detail-tabs {
  margin-top: 8px;
}
.plan-text {
  white-space: pre-wrap;
  font-family: inherit;
  color: var(--color-text-2);
  margin: 0;
}
.timeline {
  margin-top: 8px;
}
.timeline-meta {
  display: flex;
  gap: 8px;
  align-items: center;
}
.timeline-type {
  font-size: 13px;
}
.timeline-time {
  font-size: 12px;
  color: var(--color-text-3);
}
.timeline-body {
  margin-top: 2px;
  white-space: pre-wrap;
}
.timeline-actor {
  color: var(--color-text-3);
  font-size: 12px;
}
.steps {
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.step-row {
  display: flex;
  align-items: center;
  gap: 8px;
}
.step-name {
  font-size: 13px;
}
.step-batch {
  font-size: 12px;
  color: var(--color-text-3);
}
.step-task {
  font-size: 12px;
}
.step-actions {
  margin-left: auto;
}
.step-edit-row {
  display: flex;
  gap: 8px;
  align-items: center;
  margin-bottom: 8px;
}
</style>
