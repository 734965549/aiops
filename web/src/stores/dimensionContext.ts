import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { getDimensionOptions, type DimensionOptions } from '@/api/asset-applications'

/**
 * 全局维度上下文（docs/adr-global-context-switcher）：顶栏业务线/环境/集群切换器。
 * 语义是用户主动的视图收窄，不是权限边界——与 owner_team 数据范围正交叠加（先权限后筛选）。
 * 状态存 localStorage 个人偏好（不入服务端，分享链接不带维度）。
 */

export const DIMENSION_UNKNOWN = 'unknown'
export const DIMENSION_UNKNOWN_LABEL = '未知/未指定'

const STORAGE_KEY = 'aiops.dimension-context.v1'

interface PersistedShape {
  business_line?: string
  environment?: string
  cluster?: string
}

function readPersisted(): PersistedShape {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (!raw) return {}
    const parsed = JSON.parse(raw) as PersistedShape
    return typeof parsed === 'object' && parsed !== null ? parsed : {}
  } catch {
    return {}
  }
}

export interface DimensionFilterParams {
  business_line?: string
  environment?: string
  cluster?: string
}

export const useDimensionContextStore = defineStore('dimensionContext', () => {
  const persisted = readPersisted()
  const businessLine = ref((persisted.business_line || '').trim())
  const environment = ref((persisted.environment || '').trim())
  const cluster = ref((persisted.cluster || '').trim())

  const options = ref<DimensionOptions>({ business_lines: [], environments: [], clusters: [] })
  const optionsLoaded = ref(false)
  const optionsLoading = ref(false)

  // setter 内同步持久化（不经 watch）——写入确定性不依赖 Vue 异步刷新，
  // 测试与刷新恢复语义一致；隐私模式等写入失败不阻断视图语义。
  function persist() {
    const shape: PersistedShape = {}
    if (businessLine.value) shape.business_line = businessLine.value
    if (environment.value) shape.environment = environment.value
    if (cluster.value) shape.cluster = cluster.value
    try {
      localStorage.setItem(STORAGE_KEY, JSON.stringify(shape))
    } catch {
      // ignore
    }
  }

  /** 透传到列表/聚合 API 的维度查询参数：仅含非空维度，空维度不下发（语义与不带参数的今天完全一致）。 */
  const filterParams = computed<DimensionFilterParams>(() => {
    const params: DimensionFilterParams = {}
    if (businessLine.value) params.business_line = businessLine.value
    if (environment.value) params.environment = environment.value
    if (cluster.value) params.cluster = cluster.value
    return params
  })

  const hasActive = computed(() => !!(businessLine.value || environment.value || cluster.value))

  const activeSummary = computed(() => {
    const parts: string[] = []
    if (businessLine.value) parts.push(`业务线 ${displayValue(businessLine.value)}`)
    if (environment.value) parts.push(`环境 ${displayValue(environment.value)}`)
    if (cluster.value) parts.push(`集群 ${displayValue(cluster.value)}`)
    return parts.join(' · ')
  })

  function displayValue(value: string): string {
    return value === DIMENSION_UNKNOWN ? DIMENSION_UNKNOWN_LABEL : value
  }

  function setBusinessLine(value: string) {
    businessLine.value = (value || '').trim()
    persist()
  }

  function setEnvironment(value: string) {
    environment.value = (value || '').trim()
    persist()
  }

  function setCluster(value: string) {
    cluster.value = (value || '').trim()
    persist()
  }

  function clearAll() {
    businessLine.value = ''
    environment.value = ''
    cluster.value = ''
    persist()
  }

  /** 加载维度字典（应用锚点 distinct 派生）；失败保持空字典不阻断页面。 */
  async function loadOptions(force = false) {
    if (optionsLoading.value || (optionsLoaded.value && !force)) return
    optionsLoading.value = true
    try {
      const res = await getDimensionOptions()
      options.value = {
        business_lines: res?.business_lines || [],
        environments: res?.environments || [],
        clusters: res?.clusters || []
      }
      optionsLoaded.value = true
    } catch {
      // 字典失败降级为空候选：切换器仍可手工感知当前值，不阻断主流程
    } finally {
      optionsLoading.value = false
    }
  }

  return {
    businessLine,
    environment,
    cluster,
    options,
    optionsLoaded,
    filterParams,
    hasActive,
    activeSummary,
    displayValue,
    setBusinessLine,
    setEnvironment,
    setCluster,
    clearAll,
    loadOptions
  }
})
