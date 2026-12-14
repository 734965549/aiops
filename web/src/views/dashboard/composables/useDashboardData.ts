import { ref } from 'vue'
import { fetchDashboardSummary, fetchDashboardAIFocus, fetchResourceTrends, type AIFocusResult, type DashboardSummary, type ResourceTrend } from '@/api/dashboard'
import { useDimensionContextStore } from '@/stores/dimensionContext'
import { listRunbookRecommendations, type RunbookRecommendation } from '@/api/runbook'
import { fetchReadiness, fetchVersion, type ReadinessInfo, type VersionInfo } from '@/api/system'
import type { ExecutionTask } from '@/api/execution'
import { assembleRecommendationGroups, selectRecommendationTargets, type RecommendationGroup } from './recommendationLogic'

export type { RecommendationGroup }

export function useDashboardData() {
  // 全局维度筛选（adr-global-context-switcher）：Dashboard 全部聚合端点透传维度参数。
  const dimensions = useDimensionContextStore()
  const loading = ref(false)
  const loadingExecutions = ref(false)
  const loadingRecommendations = ref(false)
  const loadingHealth = ref(false)

  const summary = ref<DashboardSummary | null>(null)
  const recentExecutions = ref<ExecutionTask[]>([])
  const runbookTotalCount = ref<number | null>(null)
  const runbookEnabledCount = ref<number | null>(null)
  const runbookRecommendations = ref<RecommendationGroup[]>([])
  const version = ref<VersionInfo | null>(null)
  const readiness = ref<ReadinessInfo | null>(null)
  const aiFocus = ref<AIFocusResult | null>(null)
  const loadingFocus = ref(false)
  const resourceTrends = ref<ResourceTrend[]>([])
  const loadingTrends = ref(false)

  async function loadRunbookRecommendations(data: DashboardSummary) {
    loadingRecommendations.value = true
    try {
      const targets = selectRecommendationTargets(data)
      // 逐告警并发拉取；单条失败按 null 记录，组装时跳过但不影响其他告警。
      const results = await Promise.all(
        targets.map(async (alert) => {
          try {
            const rec = await listRunbookRecommendations(alert.id)
            return rec.items
          } catch {
            return null
          }
        })
      )
      runbookRecommendations.value = assembleRecommendationGroups(targets, results)
    } catch {
      runbookRecommendations.value = []
    } finally {
      loadingRecommendations.value = false
    }
  }

  async function loadSummary() {
    loadingExecutions.value = true
    try {
      const data = await fetchDashboardSummary(dimensions.filterParams)
      summary.value = data
      recentExecutions.value = data.executions.recent ?? []
      runbookTotalCount.value = data.runbooks.total
      runbookEnabledCount.value = data.runbooks.enabled
      await loadRunbookRecommendations(data)
    } catch {
      summary.value = null
      recentExecutions.value = []
      runbookTotalCount.value = null
      runbookEnabledCount.value = null
      runbookRecommendations.value = []
    } finally {
      loadingExecutions.value = false
    }
  }

  async function loadHealth() {
    loadingHealth.value = true
    try {
      const [ver, ready] = await Promise.all([fetchVersion(), fetchReadiness()])
      version.value = ver
      readiness.value = ready
    } catch {
      version.value = null
      readiness.value = null
    } finally {
      loadingHealth.value = false
    }
  }

  async function loadAIFocus() {
    loadingFocus.value = true
    try {
      aiFocus.value = await fetchDashboardAIFocus(dimensions.filterParams)
    } catch {
      aiFocus.value = null
    } finally {
      loadingFocus.value = false
    }
  }

  async function loadResourceTrends() {
    loadingTrends.value = true
    try {
      const res = await fetchResourceTrends(dimensions.filterParams)
      resourceTrends.value = res.resources || []
    } catch {
      resourceTrends.value = []
    } finally {
      loadingTrends.value = false
    }
  }

  async function loadAll() {
    loading.value = true
    try {
      await Promise.all([loadSummary(), loadHealth()])
    } finally {
      loading.value = false
    }
    void loadAIFocus()
    void loadResourceTrends()
  }

  return {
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
  }
}
