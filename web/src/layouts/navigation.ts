import {
  IconBarChart,
  IconBook,
  IconBranch,
  IconBulb,
  IconCloud,
  IconCommand,
  IconDashboard,
  IconDesktop,
  IconFile,
  IconNotification,
  IconRobot,
  IconSend,
  IconStorage,
  IconTool
} from '@arco-design/web-vue/es/icon'

export interface NavigationItem {
  path: string
  title: string
  icon: unknown
  /**
   * 批次 3 动态菜单：模块主读权限码。用户持有该权限码才显示菜单项；
   * 未声明的项始终显示。菜单过滤只是导航层——直接 URL 访问仍由
   * API/路由 RBAC 兜底（决策：路由不加固，403 体验不破坏）。
   */
  permission?: string
}

export interface NavigationGroup {
  title: string
  items: NavigationItem[]
}

export const navigationGroups: NavigationGroup[] = [
  {
    title: '工作台',
    items: [
      { path: '/dashboard', title: '运维总览', icon: IconDashboard, permission: 'app:dashboard:read' },
      { path: '/ai-assistant', title: 'AI 运维助手', icon: IconRobot, permission: 'app:ai:chat' }
    ]
  },
  {
    title: '运维处置',
    items: [
      { path: '/alerts', title: '告警中心', icon: IconNotification, permission: 'app:alerts:read' },
      { path: '/inspections', title: '智能巡检', icon: IconBulb, permission: 'app:inspections:read' },
      { path: '/executions', title: '自动化执行', icon: IconCommand, permission: 'app:executions:read' },
      { path: '/executions/resources', title: '执行资源', icon: IconDesktop, permission: 'app:executions:agents:manage' },
      { path: '/runbooks', title: 'Runbook 预案', icon: IconBook, permission: 'app:runbooks:read' },
      { path: '/tickets', title: '工单协同', icon: IconFile, permission: 'app:tickets:read' },
      { path: '/incidents', title: '事件管理', icon: IconFile, permission: 'app:incidents:read' },
      { path: '/changes', title: '变更与发布', icon: IconFile, permission: 'app:changes:read' },
      { path: '/approvals', title: '审批中心', icon: IconFile, permission: 'app:approvals:read' },
      { path: '/knowledge', title: '知识库', icon: IconFile, permission: 'app:knowledge:read' }
    ]
  },
  {
    title: '资源与观测',
    items: [
      { path: '/assets', title: 'CMDB 资产', icon: IconStorage, permission: 'app:assets:read' },
      { path: '/assets/topology', title: 'CMDB 拓扑', icon: IconBranch, permission: 'app:assets:read' },
      { path: '/observability', title: '观测查询', icon: IconBarChart, permission: 'app:observability:read' }
    ]
  },
  {
    title: '平台治理',
    items: [
      { path: '/ai-evidence-gaps', title: '证据缺口治理', icon: IconBulb, permission: 'app:ai:evidence-gaps:read' },
      { path: '/integrations', title: '云账号接入', icon: IconCloud, permission: 'app:integrations:read' },
      { path: '/notifications', title: '通知中心', icon: IconSend, permission: 'app:notifications:read' },
      { path: '/audits', title: '审计中心', icon: IconFile, permission: 'app:audits:read' },
      { path: '/system', title: '系统设置', icon: IconTool, permission: 'app:ai.providers:read' }
    ]
  }
]

export const navigationItems = navigationGroups.flatMap((group) => group.items)

/**
 * 按权限码过滤菜单组（批次 3）：无权限项隐藏，组内全部隐藏时整组不渲染。
 * hasPermission 为 undefined 时（测试/非鉴权上下文）返回原组——fail-open 导航层。
 */
export function filterNavigationGroups(
  groups: NavigationGroup[],
  hasPermission?: (code?: string) => boolean
): NavigationGroup[] {
  if (!hasPermission) return groups
  return groups
    .map((group) => ({
      ...group,
      items: group.items.filter((item) => hasPermission(item.permission))
    }))
    .filter((group) => group.items.length > 0)
}
