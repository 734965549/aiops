<template>
  <a-drawer
    v-model:visible="visible"
    :width="760"
    :title="`发现详情 ${findingId || ''}`"
    :footer="false"
    unmount-on-close
  >
    <a-spin
      :loading="loading"
      style="width: 100%"
    >
      <a-alert
        v-if="error"
        type="error"
        class="detail-alert"
      >
        {{ error }}
      </a-alert>
      <template v-else-if="finding">
        <section class="detail-section">
          <div class="finding-head">
            <a-tag :color="riskColor(finding.risk_level)">
              {{ finding.risk_level }}
            </a-tag>
            <a-tag size="small">
              {{ finding.category || '-' }}
            </a-tag>
            <span class="confidence">置信度 {{ (finding.confidence * 100).toFixed(0) }}%</span>
          </div>
          <h3 class="finding-summary">
            {{ finding.summary }}
          </h3>
          <p
            v-if="finding.detail"
            class="finding-detail"
          >
            {{ finding.detail }}
          </p>
          <div
            v-if="finding.uncertainty"
            class="finding-uncertainty"
          >
            不确定性说明：{{ finding.uncertainty }}
          </div>
          <div
            v-if="finding.affected_resources?.length"
            class="affected-row"
          >
            <span class="muted">受影响资源：</span>
            <a-tag
              v-for="res in finding.affected_resources"
              :key="`${res.type}:${res.id}`"
              size="small"
            >
              {{ res.type }}/{{ res.name || res.id }}
            </a-tag>
          </div>
        </section>

        <section class="detail-section">
          <h4>证据曲线与上下文</h4>
          <a-empty
            v-if="!finding.evidence_details?.length"
            description="该发现无证据曲线快照（历史发现或证据仅含计数摘要）"
          />
          <div
            v-for="(ev, idx) in finding.evidence_details || []"
            :key="ev.evidence_id || idx"
            class="evidence-card"
          >
            <div class="evidence-head">
              <strong>{{ evidenceTitle(ev) }}</strong>
              <span
                v-if="ev.evidence_id"
                class="mono evidence-id"
              >{{ ev.evidence_id }}</span>
            </div>
            <div class="evidence-meta">
              <a-tag size="small">
                {{ ev.type || 'evidence' }}
              </a-tag>
              <a-tag
                v-if="ev.service"
                size="small"
              >
                service: {{ ev.service }}
              </a-tag>
              <a-tag
                v-if="ev.dimension_target"
                size="small"
              >
                维度: {{ ev.dimension_target }}
              </a-tag>
              <span
                v-if="ev.stats?.window_start"
                class="muted"
              >
                {{ formatTs(ev.stats.window_start) }} ~ {{ formatTs(ev.stats.window_end) }}
              </span>
            </div>

            <svg
              v-if="hasCurve(ev)"
              class="curve"
              viewBox="0 0 600 150"
              preserveAspectRatio="none"
              role="img"
              aria-label="指标趋势曲线"
            >
              <line
                v-for="tick in yTicks(ev)"
                :key="`grid-${tick.value}`"
                x1="44"
                :y1="tick.y"
                x2="590"
                :y2="tick.y"
                stroke="var(--color-border-2)"
                stroke-width="0.6"
                stroke-dasharray="2 3"
              />
              <text
                v-for="tick in yTicks(ev)"
                :key="`label-${tick.value}`"
                x="4"
                :y="tick.y + 3"
                class="axis-label"
              >
                {{ tick.label }}
              </text>
              <line
                v-if="thresholdLine(ev)"
                x1="44"
                :y1="thresholdLine(ev)!.y"
                x2="590"
                :y2="thresholdLine(ev)!.y"
                stroke="rgb(var(--red-6))"
                stroke-width="1"
                stroke-dasharray="5 4"
              />
              <text
                v-if="thresholdLine(ev)"
                x="596"
                :y="thresholdLine(ev)!.y - 4"
                text-anchor="end"
                class="threshold-label"
              >
                阈值 {{ ev.operator || '>' }} {{ ev.stats?.threshold ?? ev.threshold }}
              </text>
              <polyline
                :points="curvePoints(ev)"
                fill="none"
                stroke="rgb(var(--arcoblue-6))"
                stroke-width="1.6"
                stroke-linejoin="round"
              />
              <circle
                v-if="peakPoint(ev)"
                :cx="peakPoint(ev)!.x"
                :cy="peakPoint(ev)!.y"
                r="2.8"
                fill="rgb(var(--red-6))"
              />
              <text
                x="44"
                y="146"
                class="axis-label"
              >
                {{ formatTs(ev.series?.[0]?.ts) }}
              </text>
              <text
                x="590"
                y="146"
                text-anchor="end"
                class="axis-label"
              >
                {{ formatTs(ev.series?.[ev.series.length - 1]?.ts) }}
              </text>
            </svg>

            <div
              v-if="ev.stats"
              class="stats-grid"
            >
              <span>首 → 末：{{ fmt(ev.stats.first) }} → {{ fmt(ev.stats.last) }}</span>
              <span>峰值：{{ fmt(ev.stats.peak) }}（{{ ev.stats.peak_at_local || '-' }}）</span>
              <span>均值 / P95：{{ fmt(ev.stats.avg) }} / {{ fmt(ev.stats.p95) }}</span>
              <span>趋势：{{ trendLabel(ev.stats) }}（斜率 {{ ev.stats.slope_per_hour.toFixed(3) }}/h，R² {{ ev.stats.r2.toFixed(2) }}）</span>
              <span>基线偏移：{{ (ev.stats.baseline_deviation_ratio * 100).toFixed(1) }}%</span>
              <span v-if="ev.stats.breach_points">
                越限：{{ ev.stats.breach_points }} 点 / {{ ev.stats.breach_days || 0 }} 天 / {{ ev.stats.breach_episodes || 0 }} 次
                <template v-if="ev.stats.periodic">（周期性）</template>
              </span>
              <span v-if="ev.stats.hours_to_threshold">
                容量预测：约 {{ ev.stats.hours_to_threshold.toFixed(1) }} 小时后达到 {{ ev.stats.capacity_threshold }}%
              </span>
              <span v-if="ev.stats.breach_top_hours?.length">
                越限高峰时段：{{ ev.stats.breach_top_hours.map((h) => `${String(h).padStart(2, '0')}:00`).join(' / ') }}
              </span>
            </div>

            <div
              v-if="ev.context"
              class="context-block"
            >
              {{ ev.context }}
            </div>
          </div>
        </section>

        <section class="detail-section">
          <h4>结构化解决方案</h4>
          <a-empty
            v-if="!finding.recommendations?.length"
            description="暂无建议"
          />
          <div
            v-for="rec in finding.recommendations || []"
            :key="rec.recommendation_id"
            class="solution-card"
          >
            <div class="solution-head">
              <strong>{{ rec.title }}</strong>
              <a-tag
                size="small"
                :color="rec.status === 'dismissed' ? 'gray' : 'orange'"
              >
                {{ recStatusText(rec) }}
              </a-tag>
            </div>
            <div
              v-if="rec.reason"
              class="solution-line"
            >
              <span class="label">依据</span>{{ rec.reason }}
            </div>
            <div
              v-if="rec.suggested_action"
              class="solution-line"
            >
              <span class="label">动作</span>{{ rec.suggested_action }}
            </div>
            <div
              v-if="rec.steps?.length"
              class="solution-line"
            >
              <span class="label">步骤</span>
              <ol class="solution-steps">
                <li
                  v-for="(step, i) in rec.steps"
                  :key="i"
                >
                  {{ step }}
                </li>
              </ol>
            </div>
            <div
              v-if="rec.impact"
              class="solution-line"
            >
              <span class="label">风险与影响</span>{{ rec.impact }}
            </div>
            <div
              v-if="rec.verification"
              class="solution-line"
            >
              <span class="label">验证方式</span>{{ rec.verification }}
            </div>
            <div
              v-if="rec.rollback"
              class="solution-line"
            >
              <span class="label">回滚方案</span>{{ rec.rollback }}
            </div>
            <div
              v-if="rec.expected_effect"
              class="solution-line"
            >
              <span class="label">预期效果</span>{{ rec.expected_effect }}
            </div>
          </div>
        </section>
      </template>
      <a-empty
        v-else-if="!loading"
        description="未选择发现"
      />
    </a-spin>
  </a-drawer>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { getFinding, type EvidenceDetail, type InspectionFinding, type MetricStats, type Recommendation } from '@/api/inspection'
import { getApiError } from '@/api/request'

const visible = defineModel<boolean>('visible', { default: false })
const findingId = defineModel<string>('findingId', { default: '' })

const finding = ref<InspectionFinding | null>(null)
const loading = ref(false)
const error = ref('')

watch(
  () => [visible.value, findingId.value] as const,
  ([isVisible, id]) => {
    if (!isVisible || !id) return
    void load(id)
  }
)

async function load(id: string) {
  loading.value = true
  error.value = ''
  finding.value = null
  try {
    finding.value = await getFinding(id)
  } catch (err) {
    error.value = getApiError(err)?.message || '发现详情加载失败'
  } finally {
    loading.value = false
  }
}

function riskColor(level: string) {
  if (level === 'critical' || level === 'high') return 'red'
  if (level === 'medium') return 'orange'
  return 'arcoblue'
}

function recStatusText(rec: Recommendation): string {
  if (rec.status === 'execution_created') {
    if (rec.execution_status === 'success') return '执行成功'
    if (rec.execution_status === 'failed') return '执行失败'
    return '已转执行'
  }
  if (rec.status === 'dismissed') return '已忽略'
  if (rec.status === 'accepted') return '已采纳'
  return '待处理'
}

function formatTs(ts?: number): string {
  if (!ts) return '-'
  return new Date(ts * 1000).toLocaleString()
}

function fmt(value?: number): string {
  if (value == null || Number.isNaN(value)) return '-'
  return Math.abs(value) >= 100 ? value.toFixed(1) : value.toFixed(2)
}

function evidenceTitle(ev: EvidenceDetail): string {
  if (ev.metric) return `${ev.check || 'metrics'} · ${ev.metric}${ev.unit ? `（${ev.unit}）` : ''}`
  if (ev.check) return ev.check
  return ev.type || '证据'
}

function trendLabel(stats: MetricStats): string {
  if (stats.sustained_rise) return '持续上升'
  if (stats.trend === 'rising') return '上升'
  if (stats.trend === 'falling') return '下降'
  return '平稳'
}

function hasCurve(ev: EvidenceDetail): boolean {
  return (ev.series?.length || 0) >= 2
}

function curveDomain(ev: EvidenceDetail): { min: number; max: number } {
  const values = (ev.series || []).map((p) => p.value)
  const threshold = ev.stats?.threshold ?? ev.threshold ?? 0
  const isPercent = (ev.unit || '').includes('%') || (ev.metric || '').includes('util')
  let min = Math.min(...values)
  let max = Math.max(...values)
  if (isPercent) {
    min = 0
    max = 100
  } else {
    if (threshold > 0) max = Math.max(max, threshold * 1.1)
    const span = max - min || Math.abs(max) || 1
    min = Math.min(0, min - span * 0.05)
    max = max + span * 0.05
  }
  if (max <= min) max = min + 1
  return { min, max }
}

const chartTop = 10
const chartBottom = 130
const chartLeft = 44
const chartRight = 590

function toY(value: number, domain: { min: number; max: number }): number {
  const ratio = (value - domain.min) / (domain.max - domain.min)
  return chartBottom - Math.max(0, Math.min(1, ratio)) * (chartBottom - chartTop)
}

function curvePoints(ev: EvidenceDetail): string {
  const series = ev.series || []
  const domain = curveDomain(ev)
  const start = series[0]?.ts ?? 0
  const end = series[series.length - 1]?.ts ?? start
  const span = end - start || 1
  return series
    .map((p) => {
      const x = chartLeft + ((p.ts - start) / span) * (chartRight - chartLeft)
      return `${x.toFixed(1)},${toY(p.value, domain).toFixed(1)}`
    })
    .join(' ')
}

function thresholdLine(ev: EvidenceDetail): { y: number; value: number } | null {
  const threshold = ev.stats?.threshold ?? ev.threshold ?? 0
  if (!threshold) return null
  const domain = curveDomain(ev)
  if (threshold < domain.min || threshold > domain.max) return null
  return { y: toY(threshold, domain), value: threshold }
}

function peakPoint(ev: EvidenceDetail): { x: number; y: number } | null {
  const series = ev.series || []
  if (series.length < 2) return null
  const start = series[0].ts
  const end = series[series.length - 1].ts
  const span = end - start || 1
  const domain = curveDomain(ev)
  let peak = series[0]
  for (const p of series) {
    if (p.value > peak.value) peak = p
  }
  const x = chartLeft + ((peak.ts - start) / span) * (chartRight - chartLeft)
  return { x, y: toY(peak.value, domain) }
}

function yTicks(ev: EvidenceDetail): { value: number; y: number; label: string }[] {
  const domain = curveDomain(ev)
  const rows = [domain.max, (domain.max + domain.min) / 2, domain.min]
  return rows.map((value) => ({
    value,
    y: toY(value, domain),
    label: Math.abs(value) >= 100 ? value.toFixed(0) : value.toFixed(1)
  }))
}
</script>

<style scoped>
.detail-alert {
  margin-bottom: 12px;
}

.detail-section {
  margin-bottom: 20px;
}

.detail-section h4 {
  margin: 0 0 8px;
  font-size: 13px;
  color: var(--color-text-2);
}

.finding-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 6px;
}

.confidence {
  font-size: 12px;
  color: var(--color-text-3);
}

.finding-summary {
  margin: 0 0 6px;
  font-size: 15px;
}

.finding-detail {
  margin: 0 0 8px;
  font-size: 13px;
  line-height: 1.7;
  color: var(--color-text-2);
  white-space: pre-wrap;
}

.finding-uncertainty {
  font-size: 12px;
  color: var(--color-text-3);
  margin-bottom: 8px;
}

.affected-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}

.evidence-card,
.solution-card {
  border: 1px solid var(--color-border-2);
  border-radius: 4px;
  padding: 10px 12px;
  margin-bottom: 10px;
}

.evidence-head,
.solution-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 6px;
}

.evidence-id {
  font-size: 11px;
  color: var(--color-text-3);
  font-family: var(--font-family-mono, monospace);
}

.evidence-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-bottom: 8px;
}

.muted {
  font-size: 12px;
  color: var(--color-text-3);
}

.curve {
  width: 100%;
  height: 160px;
  display: block;
  margin-bottom: 8px;
}

.axis-label {
  font-size: 9px;
  fill: var(--color-text-3);
}

.threshold-label {
  font-size: 9px;
  fill: rgb(var(--red-6));
}

.stats-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 4px 12px;
  font-size: 12px;
  color: var(--color-text-2);
}

.context-block {
  margin-top: 8px;
  padding: 8px 10px;
  background: var(--color-fill-2);
  border-radius: 4px;
  font-size: 12px;
  line-height: 1.6;
  color: var(--color-text-2);
  word-break: break-word;
}

.solution-line {
  font-size: 12px;
  line-height: 1.6;
  color: var(--color-text-2);
  margin-bottom: 4px;
}

.solution-line .label {
  display: inline-block;
  min-width: 64px;
  color: var(--color-text-3);
  margin-right: 6px;
}

.solution-steps {
  margin: 0;
  padding-left: 18px;
}
</style>
