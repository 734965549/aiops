<template>
  <a-row
    :gutter="16"
    class="equal-row"
  >
    <a-col
      :xs="24"
      :lg="12"
    >
      <a-card title="调用参数">
        <a-alert
          type="info"
          :show-icon="true"
          class="console-alert"
        >
          联调工具专用：AI 助手与告警分析由服务端固定编排，用户无需手填工具编码。
        </a-alert>
        <a-form
          :model="form"
          layout="vertical"
          size="small"
        >
          <a-form-item
            label="Provider"
            required
          >
            <a-select
              v-model="form.provider_id"
              placeholder="选择 Provider"
              :options="providerOptions"
              allow-search
            />
          </a-form-item>
          <a-form-item
            label="工具编码"
            required
          >
            <a-select
              v-model="form.tool_code"
              placeholder="选择实授工具或手填编码"
              :options="toolOptions"
              allow-search
              allow-create
              @change="onToolChange"
            />
            <div
              v-if="selectedTool?.description"
              class="field-hint"
            >
              {{ selectedTool.description }}
            </div>
          </a-form-item>
          <a-form-item label="Resource">
            <a-input
              v-model="form.resource"
              placeholder="alarm"
            />
          </a-form-item>
          <a-form-item label="Action">
            <a-input
              v-model="form.action"
              placeholder="analyze"
            />
          </a-form-item>
          <a-form-item label="对象上下文（owner/dept/team/region 数据范围校验输入）">
            <a-input
              v-model="form.owner_id"
              placeholder="owner_id"
              class="object-field"
            />
            <a-input
              v-model="form.dept"
              placeholder="dept"
              class="object-field"
            />
            <a-input
              v-model="form.team"
              placeholder="team"
              class="object-field"
            />
            <a-input
              v-model="form.region"
              placeholder="region"
              class="object-field"
            />
          </a-form-item>
          <a-form-item label="对象标签 tags（逗号或空格分隔）">
            <a-input
              v-model="form.tags_text"
              placeholder="prod, web"
            />
          </a-form-item>
          <a-form-item label="Payload (JSON)">
            <a-textarea
              v-model="payloadText"
              :auto-size="{ minRows: 6, maxRows: 12 }"
              placeholder="{&quot;alarm_id&quot;:&quot;a-123&quot;}"
            />
          </a-form-item>
          <a-form-item v-if="confirmHint.text">
            <a-alert
              :type="confirmHint.type"
              :show-icon="true"
              class="confirm-hint"
            >
              {{ confirmHint.text }}
            </a-alert>
            <a-checkbox
              v-if="confirmHint.checkboxVisible"
              v-model="form.confirmed"
              class="confirm-checkbox"
            >
              已人工确认{{ confirmHint.checkboxRequired ? '（该工具必填）' : '' }}
            </a-checkbox>
          </a-form-item>
          <a-button
            type="primary"
            :loading="invoking"
            @click="onInvoke"
          >
            调用
          </a-button>
        </a-form>
      </a-card>
    </a-col>
    <a-col
      :xs="24"
      :lg="12"
    >
      <a-card title="调用结果">
        <pre
          v-if="result"
          class="result-json"
        >{{ formattedResult }}</pre>
        <a-empty
          v-else
          description="提交后将在此展示 allowed / reason / data"
        />
      </a-card>
    </a-col>
  </a-row>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import { invokeTool, listProviders, type AIProvider, type InvokeToolResult } from '@/api/ai'
import { fetchMyAIToolPermissions, type MyAIToolPermission } from '@/api/system'
import { confirmHintOf, parseTagsInput, toolOptionsOf } from './toolCatalog'

const providers = ref<AIProvider[]>([])
const invoking = ref(false)
const result = ref<InvokeToolResult | null>(null)
const payloadText = ref('{}')
const grantedTools = ref<MyAIToolPermission[]>([])

const form = reactive({
  provider_id: '',
  tool_code: '',
  resource: '',
  action: '',
  owner_id: '',
  dept: '',
  team: '',
  region: '',
  tags_text: '',
  confirmed: false
})

// 工具目录按当前用户角色实授渲染（验收 9.7.16）——目录外手填编码仍可调试，
// 但确认要求由后端裁决（勾选框常显保留确认能力）。
const toolOptions = computed(() => toolOptionsOf(grantedTools.value))
const selectedTool = computed(() =>
  grantedTools.value.find((tool) => tool.tool_code === form.tool_code.trim())
)
const confirmHint = computed(() => confirmHintOf(selectedTool.value))

function onToolChange() {
  // 切换工具时重置确认状态：不同工具确认规则不同，不沿用上次的勾选。
  form.confirmed = false
}

const providerOptions = computed(() =>
  providers.value.map((provider) => ({ label: `${provider.name} (${provider.id})`, value: provider.id }))
)

const formattedResult = computed(() => (result.value ? JSON.stringify(result.value, null, 2) : ''))

function parsePayload(): Record<string, unknown> | undefined {
  const text = payloadText.value.trim()
  if (!text) return undefined
  try {
    const parsed = JSON.parse(text)
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      return parsed as Record<string, unknown>
    }
    throw new Error('payload must be a JSON object')
  } catch {
    Message.error('Payload 必须是合法 JSON 对象')
    throw new Error('invalid payload')
  }
}

async function onInvoke() {
  if (!form.provider_id || !form.tool_code.trim()) {
    Message.warning('请选择 Provider 并填写工具编码')
    return
  }
  let payload: Record<string, unknown> | undefined
  try {
    payload = parsePayload()
  } catch {
    return
  }
  invoking.value = true
  result.value = null
  try {
    result.value = await invokeTool({
      provider_id: form.provider_id,
      tool_code: form.tool_code.trim(),
      resource: form.resource.trim() || undefined,
      action: form.action.trim() || undefined,
      owner_id: form.owner_id.trim() || undefined,
      dept: form.dept.trim() || undefined,
      team: form.team.trim() || undefined,
      region: form.region.trim() || undefined,
      tags: parseTagsInput(form.tags_text).length ? parseTagsInput(form.tags_text) : undefined,
      confirmed: form.confirmed,
      payload
    })
    if (result.value && !result.value.allowed) {
      Message.warning(result.value.reason || '工具调用被拒绝（allowed=false）')
    }
  } catch {
    /* 错误已由拦截器提示。 */
  } finally {
    invoking.value = false
  }
}

onMounted(async () => {
  try {
    providers.value = await listProviders()
  } catch {
    /* 错误已由拦截器提示。 */
  }
  try {
    const res = await fetchMyAIToolPermissions()
    grantedTools.value = res.items ?? []
  } catch {
    /* 目录加载失败不阻断手填调试；拦截器已提示。 */
  }
})
</script>

<style scoped>
.console-alert {
  margin-bottom: 10px;
  font-size: 12px;
}

.field-hint {
  margin-top: 4px;
  font-size: 12px;
  color: var(--color-text-3);
}

.object-field {
  margin-bottom: 6px;
}

.confirm-hint {
  margin-bottom: 6px;
}

.confirm-checkbox {
  display: flex;
  margin-top: 2px;
}

.result-json {
  margin: 0;
  padding: 12px;
  background: var(--color-fill-1);
  border-radius: var(--radius-sm);
  font-size: 12px;
  line-height: 1.5;
  overflow: auto;
}

.equal-row {
  flex: 1;
  min-height: 0;
}

.equal-row > .arco-col > .arco-card {
  min-height: 0;
}

:deep(.arco-card-body) {
  overflow: auto;
}

:deep(.arco-form-item) {
  margin-bottom: 10px;
}
</style>