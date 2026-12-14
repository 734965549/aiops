import { createRouter, createWebHistory, type RouteRecordRaw } from 'vue-router'
import { useAuthStore } from '@/stores/auth'

const routes: RouteRecordRaw[] = [
  {
    path: '/login',
    name: 'login',
    component: () => import('@/views/login/index.vue'),
    meta: { public: true, title: '登录' }
  },
  {
    path: '/',
    component: () => import('@/layouts/BasicLayout.vue'),
    redirect: '/dashboard',
    children: [
      {
        path: 'dashboard',
        name: 'dashboard',
        component: () => import('@/views/dashboard/index.vue'),
        meta: { title: '运维总览', icon: 'Odometer' }
      },
      {
        path: 'ai-assistant',
        name: 'ai-assistant',
        component: () => import('@/views/ai-assistant/index.vue'),
        meta: { title: 'AI 运维助手', icon: 'ChatDotRound' }
      },
      {
        // 只读分享：仍需登录 + app:ai:chat，链接过期/撤销后服务端返回 404（契约 §10.18）。
        path: 'ai-assistant/shared/:token',
        name: 'ai-assistant-shared',
        component: () => import('@/views/ai-assistant/SharedSession.vue'),
        meta: { title: '共享会话（只读）' }
      },
      {
        path: 'alerts',
        name: 'alerts',
        component: () => import('@/views/alerts/index.vue'),
        meta: { title: '告警中心', icon: 'Bell' }
      },
      {
        path: 'assets',
        name: 'assets',
        component: () => import('@/views/assets/index.vue'),
        meta: { title: 'CMDB 资产', icon: 'Cpu' }
      },
      {
        path: 'assets/applications/:id',
        name: 'asset-application-detail',
        component: () => import('@/views/assets/application-detail/index.vue'),
        meta: { title: '应用详情', icon: 'Cpu' }
      },
      {
        path: 'assets/resources/:id',
        name: 'asset-resource-detail',
        component: () => import('@/views/assets/resource-detail/index.vue'),
        meta: { title: '资源详情', icon: 'Cpu' }
      },
      {
        path: 'assets/topology',
        name: 'asset-topology',
        component: () => import('@/views/assets/topology/index.vue'),
        meta: { title: 'CMDB 资源拓扑', icon: 'ShareAlt' }
      },
      {
        path: 'executions',
        name: 'executions',
        component: () => import('@/views/executions/index.vue'),
        meta: { title: '自动化执行', icon: 'Operation' }
      },
      {
        path: 'executions/resources',
        name: 'execution-resources',
        component: () => import('@/views/executions/resources.vue'),
        meta: { title: '执行资源', icon: 'Operation' }
      },
      {
        path: 'notifications',
        name: 'notifications',
        component: () => import('@/views/notifications/index.vue'),
        meta: { title: '通知中心', icon: 'Message' }
      },
      {
        path: 'runbooks',
        name: 'runbooks',
        component: () => import('@/views/runbooks/index.vue'),
        meta: { title: 'Runbook 预案', icon: 'Collection' }
      },
      {
        path: 'integrations',
        name: 'integrations',
        component: () => import('@/views/integrations/index.vue'),
        meta: { title: '云账号接入', icon: 'Cloud' }
      },
      {
        path: 'observability',
        name: 'observability',
        component: () => import('@/views/observability/index.vue'),
        meta: { title: '观测查询', icon: 'BarChart' }
      },
      {
        path: 'inspections',
        name: 'inspections',
        component: () => import('@/views/inspections/index.vue'),
        meta: { title: '智能巡检', icon: 'Robot' }
      },
      {
        path: 'ai-evidence-gaps',
        name: 'ai-evidence-gaps',
        component: () => import('@/views/ai-evidence-gaps/index.vue'),
        meta: { title: '证据缺口治理', icon: 'File' }
      },
      {
        path: 'tickets',
        name: 'tickets',
        component: () => import('@/views/tickets/index.vue'),
        meta: { title: '工单协同', icon: 'Tickets' }
      },
      {
        path: 'incidents',
        name: 'incidents',
        component: () => import('@/views/incidents/index.vue'),
        meta: { title: '事件管理', icon: 'Warning' }
      },
      {
        path: 'changes',
        name: 'changes',
        component: () => import('@/views/changes/index.vue'),
        meta: { title: '变更与发布', icon: 'Sync' }
      },
      {
        path: 'approvals',
        name: 'approvals',
        component: () => import('@/views/approvals/index.vue'),
        meta: { title: '审批中心', icon: 'Stamp' }
      },
      {
        path: 'knowledge',
        name: 'knowledge',
        component: () => import('@/views/knowledge/index.vue'),
        meta: { title: '知识库', icon: 'Notebook' }
      },
      {
        path: 'audits',
        name: 'audits',
        component: () => import('@/views/audits/index.vue'),
        meta: { title: '审计中心', icon: 'Document' }
      },
      {
        path: 'profile/security',
        name: 'profile-security',
        component: () => import('@/views/profile/security/index.vue'),
        meta: { title: '个人安全', icon: 'Lock' }
      },
      {
        // 系统设置改为页面内导航：侧栏只有「系统设置」一个入口，
        // 三个配置页仍是 /system/ai-config、/identity/* 的稳定 URL。
        path: 'system',
        name: 'system-settings',
        component: () => import('@/views/system/index.vue'),
        redirect: '/system/ai-config',
        meta: { title: '系统设置', icon: 'Settings', activeMenu: '/system' },
        children: [
          {
            path: 'ai-config',
            name: 'system-ai-config',
            component: () => import('@/views/system/ai-config/index.vue'),
            meta: { title: 'AI 配置', icon: 'Settings' }
          },
          {
            path: '/identity/access-control',
            name: 'identity-access-control',
            component: () => import('@/views/identity/access-control/index.vue'),
            meta: { title: '权限管理', icon: 'UserGroup' }
          },
          {
            path: '/identity/ldap-import',
            name: 'identity-ldap-import',
            component: () => import('@/views/identity/ldap-import/index.vue'),
            meta: { title: '域账号导入', icon: 'UserGroup' }
          }
        ]
      }
    ]
  },
  {
    path: '/:pathMatch(.*)*',
    name: 'not-found',
    component: () => import('@/views/error/404.vue'),
    meta: { public: true, title: '页面未找到' }
  }
]

const router = createRouter({
  history: createWebHistory(),
  routes
})

router.beforeEach(async (to, _from, next) => {
  const auth = useAuthStore()
  // 首次导航先用 /me 探测 cookie 会话（页面刷新后内存为空但 cookie 会话可能仍有效）。
  if (!auth.bootstrapped) {
    try {
      await auth.bootstrap()
    } catch {
      /* 探测失败按未登录处理。 */
    }
  }
  const authed = !!auth.user
  if (to.path === '/login' && authed) {
    const redirect = typeof to.query.redirect === 'string' ? to.query.redirect : ''
    next({ path: redirect && redirect.startsWith('/') ? redirect : '/dashboard' })
    return
  }
  if (to.meta.public) {
    next()
    return
  }
  if (authed) {
    next()
    return
  }
  next({ path: '/login', query: { redirect: to.fullPath } })
})

router.afterEach((to) => {
  const base = 'AI 运维平台'
  document.title = to.meta.title ? `${to.meta.title} - ${base}` : base
})

export default router
