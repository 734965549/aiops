<template>
  <div class="page-shell page-shell--flow dashboard">
    <PageHeader
      eyebrow="OPERATIONS OVERVIEW"
      title="运维总览"
      description="聚合告警、执行、资产与平台状态，优先处理当前待办。"
    >
      <template #actions>
        <a-tag :color="readiness?.status === 'ready' ? 'green' : 'orange'">
          {{ readiness?.status === 'ready' ? '平台就绪' : '待确认就绪状态' }}
        </a-tag>
        <a-button
          :loading="loading"
          @click="loadAll"
        >
          <template #icon>
            <IconRefresh />
          </template>
          刷新数据
        </a-button>
      </template>
    </PageHeader>

    <DimensionScopeNote :supports="['business_line', 'environment']" />
    <MetricCards
      class="dashboard-metrics"
      :summary="summary"
      :readiness="readiness"
      @navigate="go"
    />

    <a-row
      :gutter="16"
      class="dashboard-row equal-row"
    >
      <a-col
        :xs="24"
        :xl="14"
      >
        <DimensionScopeNote :supports="[]" />
        <RunbookRecommendations
          :executions="recentExecutions"
          :loading-executions="loadingExecutions"
          :loading-recommendations="loadingRecommendations"
          :total-count="runbookTotalCount"
          :enabled-count="runbookEnabledCount"
          :recommendations="runbookRecommendations"
          @navigate="go"
          @open-execution="onExecutionOpen"
        />
      </a-col>
      <a-col
        :xs="24"
        :xl="10"
      >
        <DimensionScopeNote :supports="['environment']" />
        <RecentExecutions
          :executions="recentExecutions"
          :loading="loadingExecutions"
          @navigate="go"
          @open-execution="onExecutionOpen"
        />
      </a-col>
    </a-row>

    <a-row
      :gutter="16"
      class="dashboard-row equal-row"
    >
      <a-col
        :xs="24"
        :xl="8"
      >
        <DimensionScopeNote
          :supports="['business_line', 'environment']"
          partial-note="评分的事件扣分项无维度锚点不收窄，评分反映告警输入的收窄口径"
        />
        <HealthScoreCard
          v-if="summary"
          :score="summary.health_score"
          :score-degraded="summary.score_degraded"
        />
      </a-col>
      <a-col
        :xs="24"
        :xl="16"
      >
        <DimensionScopeNote
          :supports="['business_line', 'environment', 'cluster']"
          partial-note="近期事件无维度锚点不受筛选影响；近期变更按三维快照收窄"
        />
        <RecentEventsCard
          v-if="summary"
          :changes="summary.recent_changes || []"
          :incidents="summary.recent_incidents || []"
          :changes-degraded="(summary.degraded || []).includes('changes')"
          :incidents-degraded="(summary.degraded || []).includes('incidents')"
          @navigate="go"
        />
      </a-col>
    </a-row>

    <a-row
      :gutter="16"
      class="dashboard-row equal-row"
    >
      <a-col :xs="24">
        <DimensionScopeNote :supports="['business_line', 'environment']" />
        <ResourceTrendsCard
          :resources="resourceTrends"
          :loading="loadingTrends"
          @navigate="go"
        />
      </a-col>
    </a-row>

    <a-row
      :gutter="16"
      class="dashboard-row equal-row"
    >
      <a-col :xs="24">
        <DimensionScopeNote
          :supports="['business_line', 'environment']"
          partial-note="AI 输入中事件/Runbook 事实无维度锚点不收窄"
        />
        <AIFocusCard
          :result="aiFocus"
          :loading="loadingFocus"
          @navigate="go"
          @refresh="loadAIFocus"
        />
      </a-col>
    </a-row>

    <ReadinessPanel
      class="dashboard-readiness"
      :version="version"
      :readiness="readiness"
      :loading="loadingHealth"
    />
  </div>
</template>

<script setup lang="ts">
import { defineAsyncComponent, onMounted, watch } from 'vue'
import { useRouter } from 'vue-router'
import { IconRefresh } from '@arco-design/web-vue/es/icon'
import type { ExecutionTask } from '@/api/execution'
import PageHeader from '@/components/PageHeader.vue'
import DimensionScopeNote from '@/components/DimensionScopeNote.vue'
import { useDimensionContextStore } from '@/stores/dimensionContext'
import { useDashboardData } from './composables/useDashboardData'

const MetricCards = defineAsyncComponent(() => import('./components/MetricCards.vue'))
const RecentExecutions = defineAsyncComponent(() => import('./components/RecentExecutions.vue'))
const RunbookRecommendations = defineAsyncComponent(() => import('./components/RunbookRecommendations.vue'))
const ReadinessPanel = defineAsyncComponent(() => import('./components/ReadinessPanel.vue'))
const HealthScoreCard = defineAsyncComponent(() => import('./components/HealthScoreCard.vue'))
const RecentEventsCard = defineAsyncComponent(() => import('./components/RecentEventsCard.vue'))
const AIFocusCard = defineAsyncComponent(() => import('./components/AIFocusCard.vue'))
const ResourceTrendsCard = defineAsyncComponent(() => import('./components/ResourceTrendsCard.vue'))

const router = useRouter()
const {
  loading,
  loadingExecutions,
  loadingRecommendations,
  loadingHealth,
  summary,
  recentExecutions,
  runbookTotalCount,
  runbookEnabledCount,
  runbookRecommendations,
  version,
  readiness,
  aiFocus,
  loadingFocus,
  resourceTrends,
  loadingTrends,
  loadAll,
  loadAIFocus,
  loadResourceTrends
} = useDashboardData()

function go(path: string) {
  if (path) router.push(path)
}

function onExecutionOpen(task: ExecutionTask) {
  router.push({ path: '/executions', query: { task_id: task.id } })
}

// 维度切换即重载（视图收窄语义；各卡片诚实标注各自维度适用范围）。
const dimensions = useDimensionContextStore()
watch(
  () => dimensions.filterParams,
  () => {
    void loadAll()
    void loadAIFocus()
    void loadResourceTrends()
  },
  { deep: true }
)

onMounted(loadAll)
</script>

<style scoped>
.dashboard {
  padding-right: 2px;
}

.dashboard-metrics {
  flex-shrink: 0;
}

.dashboard-row,
.dashboard-readiness {
  flex-shrink: 0;
  margin-top: 16px;
}

@media (max-width: 1199px) {
  .dashboard-row > .arco-col + .arco-col {
    margin-top: 16px;
  }
}
</style>
