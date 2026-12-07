// 巡检策略表单的纯逻辑单元（契约 ops/cloud-observability-contract.md §6.1 +
// ops/notification-contract.md §4）：模板按通道类型过滤；通知关闭时清空绑定，
// 避免遗留不可达的 channel/template 配置。
import type { NotificationChannel, NotificationTemplate } from '@/api/notifications'

export interface PolicyFormState {
  name: string
  schedule: string
  checks: string[]
  enabled: boolean
  scope: {
    account_id: string
    provider: string
    environment: string
    // 批次 W1g：告警触发筛选（空=不限）。severity 为平台小写枚举多选，
    // regions 逗号/空白分隔输入在 payload 组装时拆分为数组。
    severities?: string[]
    regions?: string
  }
  notify_enabled: boolean
  notify_channel_id: string
  notify_template_id: string
}

export function filterTemplatesByChannel(
  templates: NotificationTemplate[],
  channels: NotificationChannel[],
  channelId: string
): NotificationTemplate[] {
  const enabled = templates.filter((tpl) => tpl.enabled)
  const selected = channels.find((ch) => ch.channel_id === channelId)
  if (!selected) return enabled
  return enabled.filter((tpl) => tpl.channel_type === selected.channel_type)
}

// 切换通道后若已选模板不再匹配新通道类型则返回空串（需清空），否则保留原值。
export function reconcileTemplateOnChannelChange(
  templates: NotificationTemplate[],
  channels: NotificationChannel[],
  channelId: string,
  templateId: string
): string {
  if (!templateId) return ''
  const matched = filterTemplatesByChannel(templates, channels, channelId)
  return matched.some((tpl) => tpl.template_id === templateId) ? templateId : ''
}

// 组装提交载荷：通知关闭时强制清空 channel/template 绑定（契约：关闭 = 不发送，
// 残留绑定会误导后续编辑者以为通知已配置）。
export function buildPolicyPayload(form: PolicyFormState) {
  return {
    name: form.name.trim(),
    schedule: form.schedule.trim(),
    scope: {
      account_id: form.scope.account_id,
      provider: form.scope.provider,
      environment: form.scope.environment,
      severities: [...(form.scope.severities || [])],
      regions: parseRegionInput(form.scope.regions)
    },
    checks: form.checks,
    enabled: form.enabled,
    notify_enabled: form.notify_enabled,
    notify_channel_id: form.notify_enabled ? form.notify_channel_id : '',
    notify_template_id: form.notify_enabled ? form.notify_template_id : ''
  }
}

// 表单校验：返回 null 表示通过，否则为提示文案。
export function validatePolicyForm(form: PolicyFormState): string | null {
  if (!form.name.trim() || !form.scope.account_id || !form.checks.length) {
    return '请填写名称、账号和检查项'
  }
  if (form.notify_enabled && !form.notify_channel_id) {
    return '开启通知后必须绑定通知通道'
  }
  return null
}

// 逗号/空白分隔输入拆分为去重 region 数组；空输入归一化为空数组（=不限）。
export function parseRegionInput(raw?: string): string[] {
  const parts = (raw || '')
    .split(/[\s,，;；]+/)
    .map((piece) => piece.trim())
    .filter(Boolean)
  return [...new Set(parts)]
}

// 编辑回填反向格式化：数组转逗号分隔串。
export function formatRegionInput(regions?: string[]): string {
  return (regions || []).join(', ')
}
