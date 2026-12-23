<template>
  <div class="evidence-chart">
    <svg
      class="evidence-chart__svg"
      viewBox="0 0 600 160"
      preserveAspectRatio="none"
      role="img"
      :aria-label="`${series.name} 趋势曲线`"
    >
      <line
        v-for="tick in yTicks"
        :key="`grid-${tick.value}`"
        :x1="34"
        :y1="tick.y"
        :x2="566"
        :y2="tick.y"
        stroke="var(--color-border-2)"
        stroke-width="0.6"
        stroke-dasharray="2 3"
      />
      <text
        v-for="tick in yTicks"
        :key="`label-${tick.value}`"
        x="2"
        :y="tick.y + 3"
        class="evidence-chart__axis"
      >
        {{ tick.label }}
      </text>
      <line
        v-if="thresholdLine"
        x1="34"
        :y1="thresholdLine.y"
        x2="566"
        :y2="thresholdLine.y"
        stroke="rgb(var(--red-6))"
        stroke-width="1"
        stroke-dasharray="5 4"
      />
      <text
        v-if="thresholdLine"
        x="566"
        :y="thresholdLine.y - 4"
        text-anchor="end"
        class="evidence-chart__threshold"
      >
        阈值 {{ series.operator || '>' }} {{ series.threshold }}
      </text>
      <polyline
        :points="polyline"
        fill="none"
        stroke="rgb(var(--arcoblue-6))"
        stroke-width="1.6"
        stroke-linejoin="round"
      />
      <circle
        v-if="peak"
        :cx="peak.x"
        :cy="peak.y"
        r="2.8"
        fill="rgb(var(--red-6))"
      />
      <text
        x="34"
        y="154"
        class="evidence-chart__axis"
      >
        {{ formatTs(firstTs) }}
      </text>
      <text
        x="566"
        y="154"
        text-anchor="end"
        class="evidence-chart__axis"
      >
        {{ formatTs(lastTs) }}
      </text>
    </svg>
    <div class="evidence-chart__meta">
      <span>首 → 末：{{ fmt(series.points[0]?.value) }} → {{ fmt(series.points[series.points.length - 1]?.value) }}</span>
      <span>峰值：{{ fmt(peakPoint?.value) }}</span>
      <span>点数：{{ series.points.length }}</span>
      <span v-if="series.unit">单位：{{ series.unit }}</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { evidenceChartDomain, type EvidenceChartSeries, type EvidenceChartPoint } from './evidenceChart'

const props = defineProps<{
  series: EvidenceChartSeries
}>()

const plotLeft = 34
const plotRight = 566
const plotTop = 10
const plotBottom = 140

const domain = computed(() => evidenceChartDomain(props.series))
const firstTs = computed(() => props.series.points[0]?.ts)
const lastTs = computed(() => props.series.points[props.series.points.length - 1]?.ts)

function toY(value: number): number {
  const ratio = (value - domain.value.min) / (domain.value.max - domain.value.min)
  return plotBottom - Math.max(0, Math.min(1, ratio)) * (plotBottom - plotTop)
}

function toX(ts: number): number {
  const first = props.series.points[0]?.ts ?? 0
  const last = props.series.points[props.series.points.length - 1]?.ts ?? first
  const span = last - first || 1
  return plotLeft + ((ts - first) / span) * (plotRight - plotLeft)
}

const polyline = computed(() =>
  props.series.points
    .map((point) => `${toX(point.ts).toFixed(1)},${toY(point.value).toFixed(1)}`)
    .join(' ')
)

const peakPoint = computed<EvidenceChartPoint | null>(() => {
  let best: EvidenceChartPoint | null = null
  for (const point of props.series.points) {
    if (!best || point.value > best.value) best = point
  }
  return best
})

const peak = computed(() => {
  const point = peakPoint.value
  if (!point) return null
  return { x: toX(point.ts), y: toY(point.value) }
})

const thresholdLine = computed(() => {
  const threshold = props.series.threshold
  if (threshold == null || !Number.isFinite(threshold)) return null
  if (threshold < domain.value.min || threshold > domain.value.max) return null
  return { y: toY(threshold) }
})

const yTicks = computed(() => {
  const { min, max } = domain.value
  return [max, (max + min) / 2, min].map((value) => ({
    value,
    y: toY(value),
    label: Math.abs(value) >= 100 ? value.toFixed(0) : value.toFixed(1),
  }))
})

function formatTs(ts?: number): string {
  if (!ts) return '-'
  return new Date(ts * 1000).toLocaleString()
}

function fmt(value?: number): string {
  if (value == null || Number.isNaN(value)) return '-'
  return Math.abs(value) >= 100 ? value.toFixed(1) : value.toFixed(2)
}
</script>

<style scoped>
.evidence-chart {
  margin: 6px 0 10px;
}

.evidence-chart__svg {
  width: 100%;
  height: 170px;
  display: block;
}

.evidence-chart__axis {
  font-size: 9px;
  fill: var(--color-text-3);
}

.evidence-chart__threshold {
  font-size: 9px;
  fill: rgb(var(--red-6));
}

.evidence-chart__meta {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 12px;
  font-size: 11px;
  color: var(--color-text-3);
}
</style>
