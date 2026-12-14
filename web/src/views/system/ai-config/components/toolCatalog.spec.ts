import { describe, expect, it } from 'vitest'
import { confirmHintOf, confirmRequirementOf, parseTagsInput, toolOptionsOf } from './toolCatalog'
import type { MyAIToolPermission } from '@/api/system'

function tool(partial: Partial<MyAIToolPermission>): MyAIToolPermission {
  return {
    id: 'tp1', tool_code: 'alarm.analyze', tool_name: 'alarm analysis',
    permission_mode: 'read_only', permits_unconfirmed_invoke: false,
    ...partial
  } as MyAIToolPermission
}

describe('confirmRequirementOf（对齐后端 matchTool 语义）', () => {
  it('deny is denied regardless of confirmation', () => {
    expect(confirmRequirementOf(tool({ permission_mode: 'deny' }))).toBe('denied')
  })

  it('require_confirm without exemption requires confirmation', () => {
    expect(confirmRequirementOf(tool({ permission_mode: 'require_confirm' }))).toBe('required')
  })

  it('require_confirm with permits_unconfirmed_invoke is exempted', () => {
    expect(confirmRequirementOf(tool({ permission_mode: 'require_confirm', permits_unconfirmed_invoke: true }))).toBe('exempted')
  })

  it('read_only and unknown modes need no confirmation', () => {
    expect(confirmRequirementOf(tool({ permission_mode: 'read_only' }))).toBe('none')
    expect(confirmRequirementOf(undefined)).toBe('none')
    expect(confirmRequirementOf(null)).toBe('none')
  })
})

describe('confirmHintOf 动态确认提示（契约 §8.2）', () => {
  it('require_confirm warns and marks checkbox required', () => {
    const hint = confirmHintOf(tool({ permission_mode: 'require_confirm' }))
    expect(hint.type).toBe('warning')
    expect(hint.checkboxRequired).toBe(true)
    expect(hint.checkboxVisible).toBe(true)
    expect(hint.text).toContain('必须勾选')
  })

  it('exempted informs optional confirmation', () => {
    const hint = confirmHintOf(tool({ permission_mode: 'require_confirm', permits_unconfirmed_invoke: true }))
    expect(hint.type).toBe('info')
    expect(hint.checkboxRequired).toBe(false)
    expect(hint.text).toContain('豁免')
  })

  it('deny hides checkbox and explains rejection', () => {
    const hint = confirmHintOf(tool({ permission_mode: 'deny' }))
    expect(hint.type).toBe('error')
    expect(hint.checkboxVisible).toBe(false)
    expect(hint.text).toContain('deny')
  })

  it('read_only shows no-requirement info without checkbox', () => {
    const hint = confirmHintOf(tool({ permission_mode: 'read_only' }))
    expect(hint.checkboxVisible).toBe(false)
    expect(hint.text).toContain('无需人工确认')
  })

  it('no tool selected keeps checkbox available for free-input require_confirm tools', () => {
    // 手填编码（目录外）场景：无法预知工具模式，勾选框必须保留可用，
    // 否则 require_confirm 类工具无法确认。
    const hint = confirmHintOf(undefined)
    expect(hint.checkboxVisible).toBe(true)
    expect(hint.text).toContain('后端裁决')
  })
})

describe('toolOptionsOf 角色实授目录', () => {
  it('renders mode labels in options including deny entries', () => {
    const options = toolOptionsOf([
      tool({ tool_code: 'alarm.analyze', permission_mode: 'read_only' }),
      tool({ tool_code: 'execution.runbook.execute', permission_mode: 'require_confirm' }),
      tool({ tool_code: 'secret.dump', permission_mode: 'deny' })
    ])
    expect(options.length).toBe(3)
    expect(options[0].label).toContain('只读')
    expect(options[1].label).toContain('需确认')
    // deny 条目如实呈现而非静默缺失。
    expect(options[2].label).toContain('拒绝')
    expect(options[2].value).toBe('secret.dump')
  })
})

describe('parseTagsInput', () => {
  it('splits on commas and whitespace, dedupes and drops empties', () => {
    expect(parseTagsInput('prod, web  db,,prod')).toEqual(['prod', 'web', 'db'])
  })

  it('empty input yields empty array', () => {
    expect(parseTagsInput('')).toEqual([])
    expect(parseTagsInput('  ,  ')).toEqual([])
  })
})
