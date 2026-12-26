import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import type { ChatSessionContext } from '@/api/ai'

/**
 * 当前页面上下文：AI 助手（独立页与全局浮层）自动带入页面资源。
 * 只保存业务 ID 和标题，不保存凭据、告警内容或自由文本。
 */
export interface AIPageContext extends ChatSessionContext {
  page: string
  page_title: string
}

/** 指标趋势“分析这段”入口上下文（ops/ai-contract.md §10.8 步骤 10）。 */
export interface MetricAnalysisInput {
  page: string
  pageTitle: string
  resourceId: string
  resourceType?: string
  namespace?: string
  metric: string
  metricLabel?: string
  resourceName?: string
  from: number
  to: number
}

const NAMESPACE_BY_RESOURCE_TYPE: Record<string, string> = {
  ecs: 'SYS.ECS',
  rds: 'SYS.RDS',
  elb: 'SYS.ELB',
  evs: 'SYS.EVS',
  dcs: 'SYS.DCS',
  dms: 'SYS.DMS',
  obs: 'SYS.OBS',
  cce: 'SYS.CCE',
  cbr: 'SYS.CBR',
  sfs: 'SYS.SFS',
  vpc: 'SYS.VPC',
  eip: 'SYS.VPC',
  subnet: 'SYS.VPC',
  peering: 'SYS.VPC',
  bandwidth: 'SYS.VPC',
  nat: 'SYS.NAT',
  vpcep: 'SYS.VPCEP'
}

const RESOURCE_TYPE_BY_NAMESPACE: Record<string, string> = {
  'SYS.ECS': 'ecs',
  'AGT.ECS': 'ecs',
  'SYS.RDS': 'rds',
  'SYS.ELB': 'elb',
  'SYS.EVS': 'evs',
  'SYS.DCS': 'dcs',
  'SYS.DMS': 'dms',
  'SYS.OBS': 'obs',
  'SYS.CCE': 'cce',
  'SYS.CBR': 'cbr',
  'SYS.SFS': 'sfs',
  'SYS.VPC': 'vpc',
  'SYS.NAT': 'nat',
  'SYS.VPCEP': 'vpcep'
}

export function resourceTypeFromNamespace(namespace?: string): string | undefined {
  const raw = (namespace || '').trim()
  if (!raw) return undefined
  return RESOURCE_TYPE_BY_NAMESPACE[raw.toUpperCase()] || raw.toLowerCase()
}

export function namespaceFromResourceType(resourceType?: string): string | undefined {
  const raw = (resourceType || '').trim()
  if (!raw) return undefined
  return NAMESPACE_BY_RESOURCE_TYPE[raw.toLowerCase()]
}

/** 资源/应用指标档位（1h/6h/24h）换算为秒。 */
export function metricWindowSeconds(window?: string): number {
  switch ((window || '').trim().toLowerCase()) {
    case '1h':
      return 3600
    case '6h':
      return 6 * 3600
    case '24h':
      return 24 * 3600
    default:
      return 3600
  }
}

function pad2(value: number): string {
  return String(value).padStart(2, '0')
}

function localDateTime(date: Date): string {
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())} ${pad2(date.getHours())}:${pad2(date.getMinutes())}`
}

/** 趋势时段文本：同一天 YYYY-MM-DD HH:mm–HH:mm，跨天两端均带完整日期。 */
export function formatMetricAnalysisWindow(from: number, to: number): string {
  if (!Number.isFinite(from) || !Number.isFinite(to) || from <= 0 || to <= 0) return ''
  const start = new Date(from * 1000)
  const end = new Date(to * 1000)
  if (Number.isNaN(start.getTime()) || Number.isNaN(end.getTime())) return ''
  const sameDay =
    start.getFullYear() === end.getFullYear() &&
    start.getMonth() === end.getMonth() &&
    start.getDate() === end.getDate()
  if (sameDay) {
    return `${localDateTime(start)}–${pad2(end.getHours())}:${pad2(end.getMinutes())}`
  }
  return `${localDateTime(start)}–${localDateTime(end)}`
}

/** 预填问题：由用户确认后发送，不自动发送。 */
export function buildMetricAnalysisPrompt(
  input: Pick<MetricAnalysisInput, 'resourceName' | 'resourceId' | 'metric' | 'metricLabel' | 'from' | 'to'>
): string {
  const resource = (input.resourceName || input.resourceId || '该资源').trim()
  const metric = (input.metricLabel || input.metric || '该指标').trim()
  const span = formatMetricAnalysisWindow(input.from, input.to)
  return `分析 ${resource} 的 ${metric} 在 ${span} 的变化，找出异常和可能原因。`
}

export const useAIContextStore = defineStore('aiContext', () => {
  const current = ref<AIPageContext>({ page: '', page_title: '' })
  const overlayVisible = ref(false)
  const overlaySessionPicker = ref(false)
  // 趋势分析入口预填草稿：ChatPanel 消费后清空，切换页面/更新上下文也会清空。
  const prefillPrompt = ref('')

  const hasResourceContext = computed(
    () =>
      !!(
        current.value.alert_id ||
        current.value.application_id ||
        current.value.resource_id ||
        current.value.execution_id
      )
  )

  const summary = computed(() => {
    const parts: string[] = []
    if (current.value.page_title) parts.push(current.value.page_title)
    if (current.value.alert_id) parts.push(`告警 ${current.value.alert_id}`)
    if (current.value.application_id) parts.push(`应用 ${current.value.application_id}`)
    if (current.value.resource_id && !current.value.alert_id) parts.push(`资源 ${current.value.resource_id}`)
    if (current.value.execution_id) parts.push(`执行任务 ${current.value.execution_id}`)
    if (current.value.time_range) parts.push(`时间范围 ${current.value.time_range}`)
    return parts.length ? parts.join(' · ') : '未关联页面资源'
  })

  function setPageContext(context: Partial<AIPageContext>) {
    prefillPrompt.value = ''
    const next: AIPageContext = {
      page: (context.page ?? current.value.page ?? '').trim(),
      page_title: (context.page_title ?? '').trim(),
      alert_id: trimOrUndefined(context.alert_id),
      application_id: trimOrUndefined(context.application_id),
      resource_id: trimOrUndefined(context.resource_id),
      resource_type: trimOrUndefined(context.resource_type),
      execution_id: trimOrUndefined(context.execution_id),
      time_range: trimOrUndefined(context.time_range),
      from: positiveOrUndefined(context.from),
      to: positiveOrUndefined(context.to),
      namespace: trimOrUndefined(context.namespace),
      metric: trimOrUndefined(context.metric)
    }
    current.value = next
  }

  /** 路由切换时设置基础上下文；同一页面保留已登记的资源上下文。 */
  function setPageBase(page: string, pageTitle: string) {
    const normalized = (page || '').trim()
    if (!normalized) return
    if (normalized === current.value.page) {
      current.value = { ...current.value, page_title: pageTitle || current.value.page_title }
      return
    }
    prefillPrompt.value = ''
    current.value = { page: normalized, page_title: pageTitle || '' }
  }

  function clearResourceContext(page: string, pageTitle: string) {
    prefillPrompt.value = ''
    current.value = { page, page_title: pageTitle }
  }

  function setPrefillPrompt(value: string) {
    prefillPrompt.value = (value || '').trim()
  }

  function clearPrefillPrompt() {
    prefillPrompt.value = ''
  }

  function toRequestContext(): ChatSessionContext {
    const payload: ChatSessionContext = {}
    if (current.value.page) payload.page = current.value.page
    if (current.value.page_title) payload.page_title = current.value.page_title
    if (current.value.alert_id) payload.alert_id = current.value.alert_id
    if (current.value.application_id) payload.application_id = current.value.application_id
    if (current.value.resource_id) payload.resource_id = current.value.resource_id
    if (current.value.resource_type) payload.resource_type = current.value.resource_type
    if (current.value.execution_id) payload.execution_id = current.value.execution_id
    if (current.value.time_range) payload.time_range = current.value.time_range
    if (current.value.from) payload.from = current.value.from
    if (current.value.to) payload.to = current.value.to
    if (current.value.namespace) payload.namespace = current.value.namespace
    if (current.value.metric) payload.metric = current.value.metric
    return payload
  }

  function openOverlay(options?: { selectSession?: boolean }) {
    overlaySessionPicker.value = options?.selectSession ?? false
    overlayVisible.value = true
  }

  /** 写入趋势分析上下文、预填问题并打开 AI 助手（不自动发送）。 */
  function openMetricAnalysis(input: MetricAnalysisInput): boolean {
    const resourceId = (input.resourceId || '').trim()
    const metric = (input.metric || '').trim()
    const from = positiveOrUndefined(input.from)
    const to = positiveOrUndefined(input.to)
    if (!resourceId || !metric || !from || !to || from >= to) return false
    setPageContext({
      page: input.page,
      page_title: input.pageTitle,
      resource_id: resourceId,
      resource_type: trimOrUndefined(input.resourceType),
      namespace: trimOrUndefined(input.namespace),
      metric,
      from,
      to
    })
    prefillPrompt.value = buildMetricAnalysisPrompt({ ...input, resourceId, metric, from, to })
    openOverlay()
    return true
  }

  function closeOverlay() {
    overlayVisible.value = false
  }

  function toggleOverlay() {
    if (!overlayVisible.value) overlaySessionPicker.value = false
    overlayVisible.value = !overlayVisible.value
  }

  return {
    current,
    overlayVisible,
    overlaySessionPicker,
    prefillPrompt,
    hasResourceContext,
    summary,
    setPageContext,
    setPageBase,
    clearResourceContext,
    setPrefillPrompt,
    clearPrefillPrompt,
    toRequestContext,
    openOverlay,
    openMetricAnalysis,
    closeOverlay,
    toggleOverlay
  }
})

function trimOrUndefined(value?: string): string | undefined {
  const trimmed = (value ?? '').trim()
  return trimmed || undefined
}

function positiveOrUndefined(value?: number): number | undefined {
  return typeof value === 'number' && Number.isFinite(value) && value > 0 ? Math.floor(value) : undefined
}
