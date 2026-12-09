import { describe, expect, it } from 'vitest'
import { filterNavigationGroups, navigationGroups } from './navigation'

/** 批次 3 动态菜单：filterNavigationGroups 纯函数行为断言。 */
describe('filterNavigationGroups', () => {
  it('无 hasPermission 时返回原组（fail-open 导航层）', () => {
    expect(filterNavigationGroups(navigationGroups)).toBe(navigationGroups)
  })

  it('权限全集时菜单与静态定义一致', () => {
    const result = filterNavigationGroups(navigationGroups, () => true)
    expect(result.length).toBe(navigationGroups.length)
    for (const group of result) {
      const origin = navigationGroups.find((g) => g.title === group.title)
      expect(group.items.length).toBe(origin?.items.length)
    }
  })

  it('viewer 仅持有部分权限时隐藏无权限项', () => {
    const viewerPerms = new Set(['app:dashboard:read', 'app:alerts:read', 'app:assets:read'])
    const result = filterNavigationGroups(navigationGroups, (code) => !code || viewerPerms.has(code))
    const allItems = result.flatMap((g) => g.items)
    expect(allItems.some((i) => i.path === '/dashboard')).toBe(true)
    expect(allItems.some((i) => i.path === '/alerts')).toBe(true)
    // viewer 无系统设置/审计权限
    expect(allItems.some((i) => i.path === '/system')).toBe(false)
    expect(allItems.some((i) => i.path === '/audits')).toBe(false)
  })

  it('组内全部隐藏时整组不渲染', () => {
    const result = filterNavigationGroups(navigationGroups, (code) => code === undefined)
    // 无任何权限码：所有声明了权限的项被隐藏，未声明权限的项（如有）保留
    for (const group of result) {
      expect(group.items.length).toBeGreaterThan(0)
    }
  })

  it('AI 助手映射 app:ai:chat 而非 read 权限', () => {
    const aiItem = navigationGroups.flatMap((g) => g.items).find((i) => i.path === '/ai-assistant')
    expect(aiItem?.permission).toBe('app:ai:chat')
  })

  it('执行资源页映射 manage 权限（agent 管理面）', () => {
    const item = navigationGroups.flatMap((g) => g.items).find((i) => i.path === '/executions/resources')
    expect(item?.permission).toBe('app:executions:agents:manage')
  })
})
