// ToolConsole 工具目录与确认提示纯逻辑（验收 9.7.16）。
// 目录数据源：GET /api/identity/me/ai-tool-permissions（角色实授并集）——
// 替代固定目录/纯手填，权限边界在 UI 可见；deny 条目同样呈现并标注，
// 如实反映"显式拒绝"而非静默缺失（与后端同一权限解释，无第二套口径）。
import type { MyAIToolPermission } from '@/api/system'

export type ConfirmRequirement = 'required' | 'exempted' | 'none' | 'denied'

// 确认门槛推导（与 authorization_service.go matchTool 对齐）：
//   - deny：任何情况下拒绝，确认无意义；
//   - require_confirm 且无豁免：必须勾选确认；
//   - require_confirm 但 permits_unconfirmed_invoke：当前角色可豁免，确认可选；
//   - read_only：只读工具无需确认。
export function confirmRequirementOf(tool: Pick<MyAIToolPermission, 'permission_mode' | 'permits_unconfirmed_invoke'> | undefined | null): ConfirmRequirement {
  if (!tool) return 'none'
  if (tool.permission_mode === 'deny') return 'denied'
  if (tool.permission_mode === 'require_confirm') {
    return tool.permits_unconfirmed_invoke ? 'exempted' : 'required'
  }
  return 'none'
}

export interface ConfirmHint {
  text: string
  type: 'warning' | 'info' | 'error'
  checkboxVisible: boolean
  checkboxRequired: boolean
}

// 确认区动态呈现：submit 前用户必须知道该工具的确认规则（契约 §8.2），
// UI 勾选不是强制过关——后端 matchTool 才是裁决方。
export function confirmHintOf(tool: Pick<MyAIToolPermission, 'permission_mode' | 'permits_unconfirmed_invoke' | 'tool_code'> | undefined | null): ConfirmHint {
  const requirement = confirmRequirementOf(tool)
  switch (requirement) {
    case 'denied':
      return {
        text: `工具 ${tool?.tool_code || ''} 对当前角色为 deny：调用将被拒绝，勾选确认无效`,
        type: 'error',
        checkboxVisible: false,
        checkboxRequired: false
      }
    case 'required':
      return {
        text: '该工具为 require_confirm：必须勾选人工确认，否则调用被拒绝',
        type: 'warning',
        checkboxVisible: true,
        checkboxRequired: true
      }
    case 'exempted':
      return {
        text: '该工具为 require_confirm，但当前角色持有豁免（permits_unconfirmed_invoke）：不勾选也可调用',
        type: 'info',
        checkboxVisible: true,
        checkboxRequired: false
      }
    default: {
      if (!tool) {
        // 手填场景勾选框常显——无法预知工具模式，隐藏会让 require_confirm 工具无法确认。
        return {
          text: '目录外手填编码：确认要求由后端裁决，若是 require_confirm 类需勾选',
          type: 'info',
          checkboxVisible: true,
          checkboxRequired: false
        }
      }
      return {
        text: '只读工具无需人工确认',
        type: 'info',
        checkboxVisible: false,
        checkboxRequired: false
      }
    }
  }
}

export interface ToolOption {
  label: string
  value: string
  mode: string
  tool: MyAIToolPermission
}

export const TOOL_MODE_LABELS: Record<string, string> = {
  read_only: '只读',
  require_confirm: '需确认',
  deny: '拒绝'
}

// 目录选项：label 携带权限模式标签，让边界在选择时可见。
export function toolOptionsOf(tools: MyAIToolPermission[]): ToolOption[] {
  return tools.map((tool) => ({
    label: `${tool.tool_code}（${TOOL_MODE_LABELS[tool.permission_mode] || tool.permission_mode}）`,
    value: tool.tool_code,
    mode: tool.permission_mode,
    tool
  }))
}

// tags 输入解析：逗号/空白分隔，去重去空。
export function parseTagsInput(text: string): string[] {
  const seen = new Set<string>()
  for (const part of text.split(/[,\s]+/)) {
    const tag = part.trim()
    if (tag) seen.add(tag)
  }
  return Array.from(seen)
}
