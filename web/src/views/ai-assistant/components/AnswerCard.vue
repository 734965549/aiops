<template>
  <div class="answer-card" :class="{ 'answer-card--casual': isCasual, 'answer-card--followup': isFollowup }">
    <div v-if="!isCasual && showAnswerHead" class="answer-head">
      <div class="answer-tags">
        <a-tag v-if="showRiskLevel" :color="riskColor(answer.risk_level)">
          风险等级：{{ riskLabel(answer.risk_level) }}
        </a-tag>
        <a-tag v-if="answer.require_confirm" :color="answer.require_confirm ? 'orange' : 'gray'">
          {{ answer.require_confirm ? '需要人工确认' : '无需人工确认' }}
        </a-tag>
        <a-tag
          v-if="answer.incomplete"
          color="orange"
        >
          生成中断
        </a-tag>
        <a-tag
          v-else-if="answer.degraded"
          color="red"
        >
          降级回答
        </a-tag>
        <a-tag
          v-else-if="answer.insufficient_context"
          color="gray"
        >
          上下文不足
        </a-tag>
      </div>
    </div>

    <section class="answer-section answer-summary">
      <h4 v-if="!isCasual && !isFollowup">结论摘要</h4>
      <div
        v-if="isFollowup && answer.summary"
        class="answer-followup-markdown"
        v-html="followupSummaryHtml"
      />
      <p v-else>{{ answer.summary || '（模型未返回摘要）' }}</p>
    </section>

    <div v-if="!isCasual && criticalEvidenceGapSummary" class="answer-gap-inline">{{ criticalEvidenceGapSummary }}</div>

    <template v-if="!isCasual">
    <section
      v-if="answer.recommendations.length"
      class="answer-section"
    >
      <h4>推荐操作</h4>
      <ol>
        <li
          v-for="(item, index) in visibleRecommendations"
          :key="`recommendation-${index}`"
        >
          {{ item }}
          <RecommendationSourceTag :item="recommendationItem(index)" />
        </li>
      </ol>
    </section>


    <details v-if="hasAnalysisDetails" class="answer-details">
      <summary v-if="isFollowup">证据与生成信息（{{ evidenceDetailCount }} 条证据 · {{ missingDetailCount }} 项缺失）</summary>
      <summary v-else>查看分析依据（{{ evidenceDetailCount }} 条证据 · {{ missingDetailCount }} 项缺失）</summary>
    <section
      v-if="answer.diagnosis"
      class="answer-section diagnosis-root"
    >
      <h4>诊断结论</h4>
      <p>
        <a-tag :color="rootCauseStatusColor(answer.diagnosis.root_cause.status)">
          {{ rootCauseStatusLabel(answer.diagnosis.root_cause.status) }}
        </a-tag>
        {{ answer.diagnosis.root_cause.statement }}
      </p>
      <small v-if="answer.diagnosis.root_cause.evidence_ids.length">
        证据：<template
          v-for="(id, index) in answer.diagnosis.root_cause.evidence_ids"
          :key="id"
        ><a-link
          class="evidence-id-link"
          @click="openEvidence(id)"
        >{{ id }}</a-link><span v-if="index < answer.diagnosis.root_cause.evidence_ids.length - 1">、</span></template>
      </small>
    </section>

    <section
      v-if="answer.diagnosis?.facts.length"
      class="answer-section"
    >
      <h4>已确认事实</h4>
      <ul>
        <li
          v-for="(fact, index) in answer.diagnosis.facts"
          :key="`diagnosis-fact-${index}`"
        >
          {{ fact.statement }}
          <small v-if="fact.evidence_id" class="diagnosis-ref">
            <a-link
              class="evidence-id-link"
              @click="openEvidence(fact.evidence_id!)"
            >{{ fact.evidence_id }}</a-link>{{ fact.pointer || '' }}
          </small>
        </li>
      </ul>
    </section>

    <section v-if="answer.diagnosis" class="answer-section">
      <h4>分析推断与置信度</h4>
      <ul v-if="answer.diagnosis.inferences?.length">
        <li v-for="(item, index) in answer.diagnosis.inferences" :key="`inference-${index}`">
          {{ item.statement }} <small>（置信度 {{ item.confidence }}）</small>
          <small v-for="anchor in item.evidence" :key="anchor.evidence_id + anchor.pointer" class="diagnosis-ref">
            <a-link class="evidence-id-link" @click="openEvidence(anchor.evidence_id)">{{ anchor.evidence_id }}</a-link>{{ anchor.pointer || '' }}
          </small>
        </li>
      </ul>
      <div v-else class="inference-empty">本轮没有可核验推断</div>
    </section>

    <section
      v-if="answer.diagnosis?.hypotheses.length"
      class="answer-section answer-uncertainty"
    >
      <h4>待验证假设</h4>
      <ul>
        <li
          v-for="hypothesis in answer.diagnosis.hypotheses"
          :key="hypothesis.code"
        >
          {{ hypothesis.statement }}（缺少：{{ hypothesis.missing_evidence.join('、') || '待补证据' }}）
        </li>
      </ul>
    </section>

    <AnswerEvidenceGaps
      v-if="answer.diagnosis"
      :diagnosis="answer.diagnosis"
      :session-id="sessionId"
      :message-id="messageId"
      :busy="busy"
      @open-evidence="openEvidence"
    />

    <section
      v-if="answer.evidence.length"
      class="answer-section"
    >
      <h4>分析依据</h4>
      <ul>
        <li
          v-for="(item, index) in answer.evidence"
          :key="`evidence-${index}`"
        >
          <EvidenceRefText
            :text="item"
            @open="openEvidence"
          />
        </li>
      </ul>
    </section>

    <section
      v-if="answer.impact.length"
      class="answer-section"
    >
      <h4>影响范围</h4>
      <ul>
        <li
          v-for="(item, index) in answer.impact"
          :key="`impact-${index}`"
        >
          {{ item }}
        </li>
      </ul>
    </section>

    <section
      v-if="answer.rollback"
      class="answer-section"
    >
      <h4>回滚建议</h4>
      <p>{{ answer.rollback }}</p>
    </section>

    <section
      v-if="pendingItems.length"
      class="answer-section answer-uncertainty"
    >
      <h4>待确认事项</h4>
      <ul>
        <li
          v-for="(item, index) in pendingItems"
          :key="`pending-${index}`"
        >
          {{ item }}
        </li>
      </ul>
    </section>

    <section
      v-if="toolCalls.length"
      class="answer-section"
    >
      <h4>工具调用</h4>
      <div class="tool-tags">
        <a-tooltip
          v-for="(call, index) in toolCalls"
          :key="`${call.tool_code}-${index}`"
          :content="toolTooltip(call)"
        >
          <a-tag :color="call.allowed ? 'arcoblue' : 'red'">
            {{ toolLabel(call.tool_code) }}
            <span class="tool-status">{{ call.allowed ? call.status : '被拒绝' }}</span>
          </a-tag>
        </a-tooltip>
      </div>
    </section>

    <section
      v-if="references.length"
      class="answer-section"
    >
      <h4>
        引用数据
        <span
          v-if="memoryCaseCount"
          class="reference-hint"
        >
          参考了 {{ memoryCaseCount }} 条历史案例
        </span>
        <span
          v-if="knowledgeItemCount"
          class="reference-hint"
        >
          命中 {{ knowledgeItemCount }} 条知识沉淀
        </span>
      </h4>
      <div class="reference-list">
        <a-link
          v-for="ref in references"
          :key="`${ref.type}-${ref.id}`"
          :disabled="!ref.url"
          @click="onNavigate(ref.url)"
        >
          <template #icon>
            <IconLink v-if="ref.url" />
            <IconHistory v-else />
          </template>
          {{ ref.label || ref.id }}
        </a-link>
      </div>
    </section>

    <section
      v-if="answer.analysis"
      class="answer-section answer-meta"
    >
      <h4>生成与追踪</h4>
      <div class="answer-meta-grid">
        <span>模型</span><code>{{ analysisModelLabel }}</code>
        <span>Prompt 版本</span><code>{{ answer.analysis.prompt_version || '未记录' }}</code>
        <span>分析时间</span><code>{{ analysisTimeLabel }}</code>
        <span>trace_id</span><code>{{ answer.analysis.trace_id || '未记录' }}</code>
      </div>
    </section>

    </details>

    <div
      v-if="answer.actions.length"
      class="answer-actions"
    >
      <a-tooltip
        v-for="action in answer.actions"
        :key="action.code"
        :content="action.allowed ? '' : action.reason || '当前不可执行'"
        :disabled="action.allowed"
      >
        <a-button
          size="small"
          :type="action.code === 'execution.propose' ? 'primary' : 'outline'"
          :disabled="!action.allowed || busy"
          :loading="action.code === 'execution.propose' && busy"
          @click="onAction(action)"
        >
          {{ action.label }}
        </a-button>
      </a-tooltip>
      <span class="action-hint">执行类动作只创建待确认任务，不会直接执行</span>
      <span
        v-if="deniedReason"
        class="action-denied"
      >
        不可执行原因：{{ deniedReason }}
      </span>
    </div>

    <div
      v-if="messageId"
      class="answer-feedback answer-feedback--bottom"
    >
      <a-button
        size="mini"
        type="text"
        :disabled="busy"
        @click="copyAnswer"
      >
        <template #icon>
          <IconCopy />
        </template>
        复制全文
      </a-button>
      <a-button
        size="mini"
        type="text"
        :class="{ 'is-active': feedback === 'valid' }"
        :disabled="busy"
        @click="emit('feedback', messageId, 'valid')"
      >
        <template #icon>
          <IconThumbUp />
        </template>
        有效
      </a-button>
      <a-button
        size="mini"
        type="text"
        :class="{ 'is-active--bad': feedback === 'invalid' }"
        :disabled="busy"
        @click="emit('feedback', messageId, 'invalid')"
      >
        <template #icon>
          <IconThumbDown />
        </template>
        无效
      </a-button>
    </div>


    </template>

    <EvidenceDrawer
      v-model:visible="evidenceDrawerVisible"
      v-model:evidence-id="evidenceDrawerId"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { IconCopy, IconHistory, IconLink, IconThumbDown, IconThumbUp } from '@arco-design/web-vue/es/icon'
import { type ChatAction, type ChatAnswer, type ChatReference, type ChatToolCall } from '@/api/ai'
import EvidenceDrawer from '@/components/EvidenceDrawer.vue'
import AnswerEvidenceGaps from './AnswerEvidenceGaps.vue'
import EvidenceRefText from './EvidenceRefText.vue'
import { copyText } from '../composables/useCopy'
import RecommendationSourceTag from '@/components/RecommendationSourceTag.vue'
import { toolReasonLabel } from '../toolReason'

const props = defineProps<{
  answer: ChatAnswer
  toolCalls?: ChatToolCall[]
  references?: ChatReference[]
  feedback?: string
  messageId?: string
  sessionId?: string
  busy?: boolean
}>()

const emit = defineEmits<{
  (e: 'feedback', messageId: string, feedback: 'valid' | 'invalid'): void
  (e: 'propose', answer: ChatAnswer, messageId?: string): void
  (e: 'navigate', url: string): void
}>()

const toolCalls = computed(() => props.toolCalls ?? [])
const references = computed(() => props.references ?? [])
const isCasual = computed(() => props.answer.conversation_mode === 'casual')
const isFollowup = computed(() => props.answer.conversation_mode === 'followup' && !props.answer.degraded && !props.answer.incomplete)

// markdownLite 是追问回答的安全最小渲染：先整体 HTML 转义，再套粗体/行内代码/标题/列表行，
// 不引入外部依赖、不支持原始 HTML，避免模型输出注入。
function markdownLite(text: string): string {
  const escaped = text
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
  const inline = (value: string) => value
    .replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')
    .replace(/`([^`]+)`/g, '<code>$1</code>')
  const blocks: string[] = []
  let listOpen = false
  for (const rawLine of escaped.split(String.fromCharCode(10))) {
    const line = rawLine.trimEnd()
    const trimmed = line.trim()
    if (/^[-*]\s+/.test(trimmed)) {
      if (!listOpen) {
        blocks.push('<ul>')
        listOpen = true
      }
      blocks.push(`<li>${inline(trimmed.replace(/^[-*]\s+/, ''))}</li>`)
      continue
    }
    if (listOpen) {
      blocks.push('</ul>')
      listOpen = false
    }
    if (!trimmed) {
      blocks.push('')
    } else if (/^#{1,4}\s+/.test(trimmed)) {
      blocks.push(`<p class="md-heading">${inline(trimmed.replace(/^#{1,4}\s+/, ''))}</p>`)
    } else {
      blocks.push(`<p>${inline(trimmed)}</p>`)
    }
  }
  if (listOpen) blocks.push('</ul>')
  return blocks.filter((b, i) => b !== '' || (blocks[i - 1] !== '' && i !== 0)).join('')
}

const followupSummaryHtml = computed(() => markdownLite(props.answer.summary || ''))
const visibleRecommendations = computed(() => (props.answer.recommendations ?? []).slice(0, 3))
const showRiskLevel = computed(() => ['medium', 'high', 'critical'].includes(props.answer.risk_level))
const showAnswerHead = computed(() => showRiskLevel.value || props.answer.require_confirm || props.answer.incomplete || props.answer.degraded || props.answer.insufficient_context)
const evidenceDetailCount = computed(() => (props.answer.evidence?.length ?? 0) + (props.answer.diagnosis?.facts.length ?? 0))
const missingDetailCount = computed(() => {
  const coverageMissing = (props.answer.diagnosis?.evidence_coverage?.items ?? []).filter((item) => ['missing', 'failed', 'partial'].includes(item.status)).length
  return Math.max(coverageMissing, props.answer.diagnosis?.missing_evidence.length ?? 0)
})
const criticalEvidenceGapSummary = computed(() => {
  const items = (props.answer.diagnosis?.evidence_coverage?.items ?? []).filter((item) =>
    ['required', 'root_classification_required', 'lock_conclusion_required'].includes(item.level) &&
    ['missing', 'failed'].includes(item.status)
  )
  if (!items.length) return ''
  return `关键证据缺口：${items.map((item) => item.evidence).join('、')}，结论需人工复核`
})
const hasAnalysisDetails = computed(() => Boolean(
  props.answer.diagnosis || props.answer.evidence.length || props.answer.impact.length || props.answer.rollback ||
  pendingItems.value.length || toolCalls.value.length || references.value.length || props.answer.analysis
))

// 证据抽屉：点击事实/根因/分析依据中的 ev-* 证据 ID 打开详情（ops/cloud-observability-contract.md §5.5）。
const evidenceDrawerVisible = ref(false)
const evidenceDrawerId = ref('')

function openEvidence(evidenceId: string) {
  if (!evidenceId) return
  evidenceDrawerId.value = evidenceId
  evidenceDrawerVisible.value = true
}

const analysisModelLabel = computed(() => {
  const meta = props.answer.analysis
  if (!meta) return '未记录'
  const provider = meta.provider_name || meta.provider_id || ''
  if (provider && meta.model) return `${provider} / ${meta.model}`
  return provider || meta.model || '未记录'
})

const analysisTimeLabel = computed(() => {
  const ts = props.answer.analysis?.analyzed_at
  return ts ? new Date(ts * 1000).toLocaleString() : '未记录'
})

function coverageEvidenceLabel(evidence: string): string {
  const labels: Record<string, string> = {
    alert_rule_snapshot: '告警/规则快照',
    ces_metric_points: 'CES 指标点',
    unique_resource_resolution: '唯一资源定位',
    postgres_activity: 'PostgreSQL 历史会话现场',
    postgres_lock: 'PostgreSQL 锁阻塞关系',
    resource_saturation_metrics: '资源饱和度伴随指标',
    application_logs_changes: '应用日志/变更证据',
  }
  return labels[evidence] || evidence
}

function coverageStatusLabel(status: string): string {
  const labels: Record<string, string> = {
    ok: '可用',
    missing: '缺失',
    failed: '失败',
    context_only: '仅上下文',
    optional_missing: '可选未采集',
    skipped: '跳过',
    error: '失败',
  }
  return labels[status] || status
}
// 历史案例引用只在记忆命中时出现（ops/ai-contract.md §10.14.3）。
const memoryCaseCount = computed(
  () => references.value.filter((ref) => ref.type === 'memory_case').length
)
// 知识沉淀引用只在命中生效知识时出现（ops/ai-contract.md §10.15.3）。
const knowledgeItemCount = computed(
  () => references.value.filter((ref) => ref.type === 'knowledge_item').length
)
// 被拒绝的动作必须在界面上直接说明原因，不能只依赖禁用态 tooltip。
const deniedReason = computed(
  () => props.answer.actions?.find((action) => !action.allowed && action.reason)?.reason ?? ''
)
const pendingItems = computed(() => collectPendingItems(props.answer))

function rootCauseStatusLabel(status: string): string {
  const labels: Record<string, string> = {
    undetermined: '原因未定',
    suspected: '疑似根因（未人工确认）',
    confirmed: '分类已确认',
  }
  return labels[status] || status
}

function rootCauseStatusColor(status: string): string {
  if (status === 'confirmed') return 'green'
  if (status === 'suspected') return 'orange'
  return 'gray'
}

const RISK_COLORS: Record<string, string> = {
  low: 'green',
  medium: 'orange',
  high: 'red',
  info: 'gray'
}

const RISK_LABELS: Record<string, string> = {
  low: '低风险',
  medium: '中风险',
  high: '高风险',
  info: '信息'
}

const TOOL_LABELS: Record<string, string> = {
  'alarm.analyze': '读取告警快照',
  'metrics.query': '查询指标证据',
  'alert.rules.list': '查询告警规则',
  'alert.rules.health': '批量规则体检',
  'rds.backup.query': '查询 RDS 备份策略与记录',
  'accounts.list': '列出集成账号',
  'resource.analyze': '读取资源上下文',
  'resources.list': '发现云同步资源',
  'execution.tasks.propose': '生成执行计划权限'
}

function riskColor(level: string) {
  return RISK_COLORS[level] ?? 'gray'
}

function riskLabel(level: string) {
  return RISK_LABELS[level] ?? level
}

function toolLabel(code: string) {
  return TOOL_LABELS[code] ?? code
}

function formatMarkdownList(items?: string[]): string {
  return (items ?? [])
    .map((item) => (item ?? '').trim())
    .filter(Boolean)
    .map((item) => `- ${item}`)
    .join('\n')
}

function collectPendingItems(answer: ChatAnswer): string[] {
  const rootStatement = answer.diagnosis?.root_cause.statement.trim() || ''
  const missingEvidence = answer.diagnosis?.missing_evidence.filter(Boolean) ?? []
  const missingText = missingEvidence.length ? `缺失证据：${missingEvidence.join('、')}` : ''
  const items: string[] = []
  const seen = new Set<string>()
  for (const rawItem of answer.uncertainties) {
    const item = (rawItem ?? '').trim()
    if (!item || item === rootStatement || item === missingText || seen.has(item)) continue
    seen.add(item)
    items.push(item)
  }
  return items
}

// recommendationItem 返回该条建议的服务端来源标注；无标注时为空。
function recommendationItem(index: number) {
  const items = props.answer.recommendation_items
  if (!items || index >= items.length) return undefined
  return items[index]
}

/** 复制全文：拼成可直接贴入工单/值班报告的 Markdown。 */
function answerMarkdown(answer: ChatAnswer): string {
  const sections: string[] = []
  sections.push(
    `# AI 运维分析\n\n风险等级：${riskLabel(answer.risk_level)}；${answer.require_confirm ? '需要人工确认' : '无需人工确认'}`
  )
  sections.push(`## 结论摘要\n${answer.summary || '（无）'}`)
  if (answer.diagnosis) {
    const diagnosis = answer.diagnosis
    sections.push(`## 诊断结论\n${rootCauseStatusLabel(diagnosis.root_cause.status)}：${diagnosis.root_cause.statement}`)
    const facts = diagnosis.facts.map((fact) => `${fact.statement}${fact.evidence_id ? `（${fact.evidence_id}${fact.pointer || ''}）` : ''}`)
    if (facts.length) sections.push(`## 已确认事实\n${facts.map((item) => `- ${item}`).join('\n')}`)
    if (diagnosis.hypotheses.length) {
      sections.push(`## 待验证假设\n${diagnosis.hypotheses.map((item) => `- ${item.statement}`).join('\n')}`)
    }
    if (diagnosis.missing_evidence.length) {
      sections.push(`## 缺失/失败证据\n${diagnosis.missing_evidence.map((item) => `- ${item}`).join('\n')}`)
    }
  }
  const evidence = formatMarkdownList(answer.evidence)
  if (evidence) sections.push(`## 分析依据\n${evidence}`)
  const impact = formatMarkdownList(answer.impact)
  if (impact) sections.push(`## 影响范围\n${impact}`)
const recommendations = formatMarkdownList(answer.recommendations)
  if (recommendations) sections.push(`## 推荐操作\n${recommendations}`)
  if (answer.rollback) sections.push(`## 回滚建议\n${answer.rollback}`)
  const pending = formatMarkdownList(collectPendingItems(answer))
  if (pending) sections.push(`## 待确认事项\n${pending}`)
  return sections.join('\n\n')
}

async function copyAnswer() {
  await copyText(answerMarkdown(props.answer), '已复制回答')
}

function toolTooltip(call: ChatToolCall) {
  const parts = [call.summary || toolLabel(call.tool_code)]
  if (!call.allowed && call.reason) parts.push(`原因：${toolReasonLabel(call.reason)}`)
  if (call.mode) parts.push(`模式：${call.mode}`)
  return parts.join(' · ')
}

function onAction(action: ChatAction) {
  if (!action.allowed) return
  if (action.code === 'execution.propose') {
    emit('propose', props.answer, props.messageId)
    return
  }
  onNavigate(action.target)
}

function onNavigate(url?: string) {
  if (url) emit('navigate', url)
}
</script>

<style scoped>

.answer-details {
  border-top: 1px solid var(--color-border-2);
  padding-top: 6px;
}

.answer-details summary {
  cursor: pointer;
  color: var(--color-text-3);
  font-size: 12px;
  user-select: none;
}

.answer-gap-inline {
  margin: -2px 0 6px;
  color: var(--color-warning-6, #d46b08);
  font-size: 12px;
}

.answer-card--casual {
  display: inline-flex;
  max-width: 82%;
  padding: 9px 12px;
  border: none;
  border-radius: 14px;
  background: rgba(47, 125, 79, 0.1);
  box-shadow: none;
}

.answer-card--casual .answer-summary p {
  font-size: 14px;
  font-weight: 400;
  line-height: 1.6;
}

.answer-card {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 12px 14px;
  border: 1px solid rgba(81, 102, 63, 0.14);
  border-radius: var(--radius-md);
  background: rgba(255, 255, 255, 0.86);
}

.answer-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 8px;
}

.answer-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.answer-feedback {
  display: flex;
  align-items: center;
  gap: 2px;
  flex-shrink: 0;
}

.answer-feedback--bottom {
  justify-content: flex-end;
  padding-top: 8px;
  border-top: 1px dashed rgba(81, 102, 63, 0.16);
}

.answer-feedback .is-active {
  color: #2f7d4f;
  background: rgba(47, 125, 79, 0.1);
}

.answer-feedback .is-active--bad {
  color: #b4483f;
  background: rgba(180, 72, 63, 0.1);
}

.answer-section h4 {
  margin: 0 0 4px;
  font-size: 12px;
  font-weight: 600;
  color: var(--color-text-2);
  letter-spacing: 0.02em;
}

.reference-hint {
  margin-left: 8px;
  color: var(--color-text-3);
  font-size: 11px;
  font-weight: 400;
}

.answer-section p {
  margin: 0;
  font-size: 13px;
  line-height: 1.65;
  color: var(--color-text-1);
  white-space: pre-wrap;
}

.answer-section ul,
.answer-section ol {
  margin: 0;
  padding-left: 18px;
  font-size: 13px;
  line-height: 1.7;
  color: var(--color-text-1);
}

.answer-summary p {
  font-size: 14px;
  font-weight: 500;
}

.answer-uncertainty {
  padding: 8px 10px;
  border-radius: var(--radius-sm);
  background: rgba(255, 196, 105, 0.12);
}

.answer-uncertainty h4 {
  color: #97661b;
}

.diagnosis-ref {
  display: block;
  color: var(--color-text-3);
  font-size: 11px;
}

.evidence-id-link {
  font-size: 11px;
  font-family: var(--font-family-mono, monospace);
}

.answer-uncertainty ul {
  color: #7d5a1f;
}


.answer-meta-grid {
  display: grid;
  grid-template-columns: auto 1fr;
  gap: 3px 10px;
  font-size: 11px;
  color: var(--color-text-3);
}

.answer-meta-grid code {
  font-family: var(--font-family-mono, monospace);
  color: var(--color-text-2);
  word-break: break-all;
}

.tool-tags,
.reference-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.tool-status {
  margin-left: 2px;
  opacity: 0.75;
  font-size: 11px;
}

.reference-list {
  flex-direction: column;
  align-items: flex-start;
  gap: 2px;
}

.reference-list :deep(.arco-link) {
  font-size: 12px;
}

.answer-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding-top: 4px;
  border-top: 1px dashed rgba(81, 102, 63, 0.16);
}

.action-hint {
  color: var(--color-text-3);
  font-size: 11px;
}

.action-denied {
  width: 100%;
  color: #b4483f;
  font-size: 11px;
  line-height: 1.5;
}

.answer-card--followup .answer-summary {
  border-left: none;
  padding-left: 0;
}

.answer-followup-markdown p {
  margin: 0 0 8px;
  line-height: 1.7;
}

.answer-followup-markdown p:last-child {
  margin-bottom: 0;
}

.answer-followup-markdown .md-heading {
  font-weight: 600;
  margin-top: 10px;
}

.answer-followup-markdown ul {
  margin: 4px 0 8px;
  padding-left: 20px;
}

.answer-followup-markdown li {
  line-height: 1.65;
}

.answer-followup-markdown code {
  padding: 1px 5px;
  background: var(--color-fill-2);
  border-radius: 4px;
  font-size: 12px;
}
</style>
