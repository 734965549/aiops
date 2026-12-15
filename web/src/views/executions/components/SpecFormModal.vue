<template>
  <a-modal
    v-model:visible="visible"
    :title="editing ? '编辑规格' : '新建规格'"
    :width="680"
    unmount-on-close
    @ok="onSave"
  >
    <a-form
      :model="form"
      layout="vertical"
    >
      <a-form-item
        v-if="!editing"
        label="规格 ID（留空自动生成 cmd_xxxxxxxx）"
      >
        <a-input
          v-model="form.command_spec_id"
          placeholder="^[a-z][a-z0-9_]{2,63}$"
        />
      </a-form-item>
      <a-form-item
        label="名称"
        required
      >
        <a-input
          v-model="form.name"
          maxlength="128"
        />
      </a-form-item>
      <a-form-item
        label="命令模板"
        required
      >
        <a-textarea
          v-model="form.command_template"
          :auto-size="{ minRows: 2, maxRows: 5 }"
          placeholder="df -h {mount_point}；{参数} 必须在参数 schema 中声明；静态文本禁止 ;&|$`<> 元字符"
        />
      </a-form-item>
      <a-form-item label="参数 schema（JSON object；properties 声明全部占位符）">
        <a-textarea
          v-model="argumentSchemaText"
          :auto-size="{ minRows: 3, maxRows: 8 }"
          placeholder='{"type":"object","properties":{"mount_point":{"type":"string","pattern":"^/[A-Za-z0-9_./-]*$"}},"required":["mount_point"]}'
        />
      </a-form-item>
      <a-form-item
        label="介体类型"
        required
      >
        <a-select
          v-model="form.medium_types"
          multiple
        >
          <a-option value="jumpbox">jumpbox</a-option>
          <a-option value="target_host">target_host</a-option>
          <a-option value="kubernetes_pod">kubernetes_pod</a-option>
          <a-option value="cloud_run_command">cloud_run_command</a-option>
          <a-option value="database_readonly">database_readonly</a-option>
        </a-select>
      </a-form-item>
      <a-form-item
        label="风险等级"
        required
      >
        <a-select v-model="form.risk_level">
          <a-option value="low">low</a-option>
          <a-option value="medium">medium</a-option>
          <a-option value="high">high</a-option>
          <a-option value="critical">critical</a-option>
        </a-select>
      </a-form-item>
      <a-form-item label="动作分类">
        <a-select v-model="form.action_type">
          <a-option value="diagnose">diagnose</a-option>
          <a-option value="remediate">remediate</a-option>
        </a-select>
      </a-form-item>
      <a-form-item
        label="超时（秒，1-86400）"
        required
      >
        <a-input-number
          v-model="form.timeout_seconds"
          :min="1"
          :max="86400"
        />
      </a-form-item>
      <a-form-item label="允许的退出码（逗号分隔，留空=仅 0 成功）">
        <a-input
          v-model="exitCodesText"
          placeholder="0, 1"
        />
      </a-form-item>
      <a-form-item label="输出脱敏正则（每行一条，必须可编译）">
        <a-textarea
          v-model="redactionText"
          :auto-size="{ minRows: 2, maxRows: 5 }"
          placeholder="(?i)password=.*"
        />
      </a-form-item>
      <a-form-item label="所需介体能力（逗号分隔）">
        <a-input
          v-model="requiredCapsText"
          placeholder="linux.command.readonly"
        />
      </a-form-item>
      <a-form-item label="描述">
        <a-textarea
          v-model="form.description"
          :auto-size="{ minRows: 2 }"
          maxlength="512"
        />
      </a-form-item>
    </a-form>
  </a-modal>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'
import { Message } from '@arco-design/web-vue'
import {
  createCommandSpec,
  updateCommandSpec,
  type CommandSpec
} from '@/api/execution-resources'

// 批次 L5b 受控脚本库表单弹窗（从 SpecsPanel 拆分——规模治理）。
// 客户端做 JSON/整数形态预检；模板/占位符/正则闭集由服务端 authoring 校验兜底，
// 错误文案经 request.ts 链路直接呈现。

const visible = ref(false)
const editing = ref<CommandSpec | null>(null)
const form = reactive({
  command_spec_id: '',
  name: '',
  action_type: 'diagnose',
  medium_types: [] as string[],
  risk_level: 'low',
  command_template: '',
  timeout_seconds: 30,
  description: ''
})
const argumentSchemaText = ref('')
const exitCodesText = ref('')
const redactionText = ref('')
const requiredCapsText = ref('')

const emit = defineEmits<{ (e: 'saved'): void }>()

function splitCsv(text: string): string[] {
  return text.split(/[,，]/).map((s) => s.trim()).filter(Boolean)
}

function splitLines(text: string): string[] {
  return text.split('\n').map((s) => s.trim()).filter(Boolean)
}

function parseExitCodes(text: string): number[] | null {
  const parts = splitCsv(text)
  const out: number[] = []
  for (const p of parts) {
    const n = Number(p)
    if (!Number.isInteger(n) || n < 0 || n > 255) return null
    out.push(n)
  }
  return out
}

function openCreate() {
  editing.value = null
  Object.assign(form, {
    command_spec_id: '', name: '', action_type: 'diagnose', medium_types: [],
    risk_level: 'low', command_template: '', timeout_seconds: 30, description: ''
  })
  argumentSchemaText.value = ''
  exitCodesText.value = ''
  redactionText.value = '(?i)password=.*\n(?i)token=.*'
  requiredCapsText.value = ''
  visible.value = true
}

function openEdit(record: CommandSpec) {
  editing.value = record
  Object.assign(form, {
    command_spec_id: record.command_spec_id, name: record.name,
    action_type: record.action_type || 'diagnose', medium_types: [...(record.medium_types || [])],
    risk_level: record.risk_level, command_template: record.command_template,
    timeout_seconds: record.timeout_seconds, description: record.description || ''
  })
  argumentSchemaText.value = record.argument_schema && Object.keys(record.argument_schema).length
    ? JSON.stringify(record.argument_schema, null, 2)
    : ''
  exitCodesText.value = (record.allowed_exit_codes || []).join(', ')
  const patterns = (record.output_redaction as { patterns?: unknown[] } | undefined)?.patterns
  redactionText.value = Array.isArray(patterns) ? patterns.join('\n') : ''
  requiredCapsText.value = (record.required_caps || []).join(', ')
  visible.value = true
}

function buildPayload():
  | {
      argument_schema?: Record<string, unknown>
      allowed_exit_codes?: number[]
      output_redaction?: Record<string, unknown>
      required_caps?: string[]
    }
  | null {
  let argumentSchema: Record<string, unknown> | undefined
  if (argumentSchemaText.value.trim()) {
    try {
      const parsed = JSON.parse(argumentSchemaText.value)
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
        Message.warning('参数 schema 必须是 JSON object')
        return null
      }
      argumentSchema = parsed as Record<string, unknown>
    } catch {
      Message.warning('参数 schema 不是合法 JSON')
      return null
    }
  }
  const exitCodes = parseExitCodes(exitCodesText.value)
  if (exitCodes === null) {
    Message.warning('退出码必须是 0-255 的整数')
    return null
  }
  const patterns = splitLines(redactionText.value)
  const outputRedaction = patterns.length ? { patterns } : undefined
  return {
    argument_schema: argumentSchema,
    allowed_exit_codes: exitCodes,
    output_redaction: outputRedaction,
    required_caps: splitCsv(requiredCapsText.value)
  }
}

async function onSave() {
  if (!form.name.trim()) {
    Message.warning('名称必填')
    return
  }
  if (!form.command_template.trim()) {
    Message.warning('命令模板必填')
    return
  }
  if (!editing.value && !form.medium_types.length) {
    Message.warning('介体类型必填')
    return
  }
  const extra = buildPayload()
  if (extra === null) return
  try {
    if (editing.value) {
      await updateCommandSpec(editing.value.command_spec_id, {
        name: form.name.trim(),
        action_type: form.action_type,
        medium_types: form.medium_types,
        risk_level: form.risk_level,
        command_template: form.command_template.trim(),
        timeout_seconds: form.timeout_seconds,
        description: form.description.trim(),
        ...extra
      })
      Message.success('已更新')
    } else {
      await createCommandSpec({
        command_spec_id: form.command_spec_id.trim() || undefined,
        name: form.name.trim(),
        action_type: form.action_type,
        medium_types: form.medium_types,
        risk_level: form.risk_level,
        command_template: form.command_template.trim(),
        timeout_seconds: form.timeout_seconds,
        description: form.description.trim(),
        ...extra
      })
      Message.success('已创建（默认禁用，须显式启用）')
    }
    visible.value = false
    emit('saved')
  } catch {
    // request.ts 已提示（含服务端闭集校验错误文案）
  }
}

defineExpose({ openCreate, openEdit })
</script>
