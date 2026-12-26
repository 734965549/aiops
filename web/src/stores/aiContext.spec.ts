// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useAIContextStore } from './aiContext'

describe('aiContext store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('keeps resource ids and drops credentials-like free text', () => {
    const store = useAIContextStore()
    store.setPageContext({
      page: 'assets',
      page_title: ' 资源 · ecs-1 ',
      application_id: ' app-1 ',
      resource_id: ' i-1 ',
      resource_type: 'ecs'
    })
    expect(store.current.application_id).toBe('app-1')
    expect(store.current.resource_id).toBe('i-1')
    expect(store.current.resource_type).toBe('ecs')
    expect(store.current.page_title).toBe('资源 · ecs-1')
    expect(store.hasResourceContext).toBe(true)
  })

  it('treats execution_id as resource-level context', () => {
    const store = useAIContextStore()
    store.setPageContext({ page: 'executions', page_title: '执行任务 · 重启服务', execution_id: ' task-1 ' })
    expect(store.current.execution_id).toBe('task-1')
    expect(store.hasResourceContext).toBe(true)
    expect(store.summary).toContain('执行任务 task-1')
    const payload = store.toRequestContext()
    expect(payload.execution_id).toBe('task-1')
  })

  it('clears resource context when switching pages', () => {
    const store = useAIContextStore()
    store.setPageContext({ page: 'alerts', alert_id: 'a-1', resource_id: 'r-1' })
    store.clearResourceContext('executions', '执行中心')
    expect(store.current.alert_id).toBeUndefined()
    expect(store.current.resource_id).toBeUndefined()
    expect(store.current.execution_id).toBeUndefined()
    expect(store.hasResourceContext).toBe(false)
    expect(store.summary).toBe('执行中心')
  })

  it('keeps resource context when re-entering the same page base', () => {
    const store = useAIContextStore()
    store.setPageContext({ page: 'assets', application_id: 'app-1' })
    store.setPageBase('assets', '资产管理')
    expect(store.current.application_id).toBe('app-1')
    expect(store.current.page_title).toBe('资产管理')
  })

  it('resets context when the page base changes', () => {
    const store = useAIContextStore()
    store.setPageContext({ page: 'assets', application_id: 'app-1', resource_id: 'i-1' })
    store.setPageBase('executions', '执行中心')
    expect(store.current.application_id).toBeUndefined()
    expect(store.current.resource_id).toBeUndefined()
    expect(store.current.page).toBe('executions')
  })

  it('keeps time window and metric query fields for AI context', () => {
    const store = useAIContextStore()
    store.setPageContext({
      page: 'observability',
      page_title: '观测查询',
      resource_id: 'rds-1',
      resource_type: 'SYS.RDS',
      from: 1798260600,
      to: 1798267800,
      namespace: ' SYS.RDS ',
      metric: ' rds001_cpu_util '
    })
    expect(store.current.from).toBe(1798260600)
    expect(store.current.to).toBe(1798267800)
    expect(store.current.namespace).toBe('SYS.RDS')
    expect(store.current.metric).toBe('rds001_cpu_util')
    const payload = store.toRequestContext()
    expect(payload.from).toBe(1798260600)
    expect(payload.to).toBe(1798267800)
    expect(payload.namespace).toBe('SYS.RDS')
    expect(payload.metric).toBe('rds001_cpu_util')

    store.setPageContext({ page: 'observability', from: 0, to: -1 })
    expect(store.current.from).toBeUndefined()
    expect(store.current.to).toBeUndefined()
  })

  it('opens metric analysis context with prefilled prompt and clears on page switch', () => {
    const store = useAIContextStore()
    const from = 1798264800
    const to = 1798272000
    const opened = store.openMetricAnalysis({
      page: 'observability',
      pageTitle: '观测查询',
      resourceId: 'res-1',
      resourceType: 'rds',
      namespace: 'SYS.RDS',
      metric: 'rds001_cpu_util',
      resourceName: 'aurora-test-gaussdb-02_gz',
      from,
      to
    })
    expect(opened).toBe(true)
    expect(store.current.page).toBe('observability')
    expect(store.current.resource_id).toBe('res-1')
    expect(store.current.resource_type).toBe('rds')
    expect(store.current.namespace).toBe('SYS.RDS')
    expect(store.current.metric).toBe('rds001_cpu_util')
    expect(store.current.from).toBe(from)
    expect(store.current.to).toBe(to)
    expect(store.overlayVisible).toBe(true)
    expect(store.overlaySessionPicker).toBe(false)
    expect(store.prefillPrompt).toContain('分析 aurora-test-gaussdb-02_gz 的 rds001_cpu_util 在')
    expect(store.prefillPrompt).toContain('的变化，找出异常和可能原因。')
    expect(store.toRequestContext()).toMatchObject({
      resource_id: 'res-1',
      resource_type: 'rds',
      namespace: 'SYS.RDS',
      metric: 'rds001_cpu_util',
      from,
      to
    })

    store.setPageBase('alerts', '告警中心')
    expect(store.current.from).toBeUndefined()
    expect(store.current.to).toBeUndefined()
    expect(store.current.namespace).toBeUndefined()
    expect(store.current.metric).toBeUndefined()
    expect(store.current.resource_id).toBeUndefined()
    expect(store.prefillPrompt).toBe('')
  })

  it('refuses metric analysis without resource identifier', () => {
    const store = useAIContextStore()
    const opened = store.openMetricAnalysis({
      page: 'observability',
      pageTitle: '观测查询',
      resourceId: '  ',
      namespace: 'SYS.RDS',
      metric: 'rds001_cpu_util',
      from: 1798264800,
      to: 1798272000
    })
    expect(opened).toBe(false)
    expect(store.overlayVisible).toBe(false)
    expect(store.prefillPrompt).toBe('')
    expect(store.current.metric).toBeUndefined()
  })

  it('enables the session picker only for an explicit overlay entry', () => {
    const store = useAIContextStore()
    store.openOverlay({ selectSession: true })
    expect(store.overlayVisible).toBe(true)
    expect(store.overlaySessionPicker).toBe(true)

    store.closeOverlay()
    store.toggleOverlay()
    expect(store.overlayVisible).toBe(true)
    expect(store.overlaySessionPicker).toBe(false)

    store.closeOverlay()
    store.openOverlay()
    expect(store.overlayVisible).toBe(true)
    expect(store.overlaySessionPicker).toBe(false)
  })
})