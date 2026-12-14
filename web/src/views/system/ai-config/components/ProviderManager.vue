<template>
  <a-row
    :gutter="16"
    class="equal-row"
  >
    <a-col
      :xs="24"
      :lg="14"
    >
      <a-card title="Provider 列表">
        <template #extra>
          <a-button
            size="small"
            :loading="loading"
            @click="loadProviders"
          >
            刷新
          </a-button>
        </template>
        <div class="filter-bar">
          <a-select
            v-model="typeFilter"
            size="small"
            placeholder="类型"
            style="width: 150px"
            allow-clear
          >
            <a-option value="a">A - HTTP API Key</a-option>
            <a-option value="b">B - OpenAI 兼容</a-option>
            <a-option value="c">C - 内部服务</a-option>
          </a-select>
          <a-select
            v-model="enabledFilter"
            size="small"
            placeholder="启用状态"
            style="width: 120px"
            allow-clear
          >
            <a-option value="enabled">启用</a-option>
            <a-option value="disabled">禁用</a-option>
          </a-select>
        </div>
        <a-table
          :columns="providerColumns"
          :data="filteredProviders"
          :loading="loading"
          row-key="id"
          :pagination="false"
          @row-click="onSelect"
        >
          <template #enabled="{ record }">
            <a-tag :color="record.enabled ? 'green' : 'gray'">
              {{ record.enabled ? '启用' : '禁用' }}
            </a-tag>
          </template>
          <template #health="{ record }">
            <a-tooltip :content="probeHealthOf(record).tip">
              <a-tag :color="probeHealthOf(record).color">
                {{ probeHealthOf(record).label }}
              </a-tag>
            </a-tooltip>
          </template>
          <template #hasApiKey="{ record }">
            <span v-if="record.has_api_key">已配置</span>
            <span
              v-else
              class="text-muted"
            >未配置</span>
          </template>
          <template #actions="{ record }">
            <a-button
              type="text"
              size="mini"
              :loading="testingId === record.id"
              @click="onTest(record.id)"
            >
              测试连接
            </a-button>
            <a-popconfirm
              content="确认删除该 Provider？"
              @ok="onDelete(record.id)"
            >
              <a-button
                type="text"
                status="danger"
                size="mini"
              >
                删除
              </a-button>
            </a-popconfirm>
          </template>
        </a-table>
        <div class="provider-hint">
          告警分析与 AI 助手都动态选择启用中的类型 B（平台直连模型）；页面启停或换模型无需重启。
        </div>
      </a-card>
    </a-col>
    <a-col
      :xs="24"
      :lg="10"
    >
      <a-card :title="form.id ? '编辑 Provider' : '新增 Provider'">
        <a-form
          :model="form"
          layout="vertical"
          size="small"
        >
          <a-form-item
            label="ID"
            required
          >
            <a-input
              v-model="form.id"
              :disabled="!!editingId"
              placeholder="ark"
            />
          </a-form-item>
          <a-form-item
            label="名称"
            required
          >
            <a-input
              v-model="form.name"
              placeholder="火山方舟"
            />
          </a-form-item>
          <a-form-item
            label="类型"
            required
          >
            <a-select
              v-model="form.type"
              :options="typeOptions"
            />
          </a-form-item>
          <a-form-item
            label="Base URL"
            required
          >
            <a-input
              v-model="form.base_url"
              placeholder="https://ark.cn-beijing.volces.com/api/v3"
            />
          </a-form-item>
          <a-form-item
            v-if="form.type === 'b'"
            label="模型 / Endpoint"
            required
          >
            <a-input
              v-model="form.model"
              placeholder="ep-xxxxxxxx（方舟推理接入点 ID）"
            />
            <div class="field-hint">
              类型 B 由平台直连 chat/completions；保存后立即生效
            </div>
          </a-form-item>
          <a-form-item label="API Key">
            <a-input-password
              v-model="form.api_key"
              placeholder="新增必填；编辑留空则保留原密钥"
            />
            <div
              v-if="editingId && formHasApiKey"
              class="field-hint"
            >
              当前已配置密钥（只显示掩码，不回显明文）
            </div>
          </a-form-item>
          <a-form-item label="超时 (ms)">
            <a-input-number
              v-model="form.timeout_ms"
              :min="1000"
              :step="1000"
              style="width: 100%"
            />
          </a-form-item>
          <a-form-item label="思考强度">
            <a-select
              v-model="form.reasoning_effort"
              allow-clear
              placeholder="默认（不发送）"
            >
              <a-option value="low">low</a-option>
              <a-option value="high">high</a-option>
              <a-option value="max">max</a-option>
            </a-select>
            <div class="field-hint">
              思考型模型降低强度可大幅缩短时延；不支持的模型留空
            </div>
          </a-form-item>
          <a-form-item
            v-if="form.type === 'b'"
            label="视觉能力"
          >
            <a-switch v-model="form.vision_enabled" />
            <div class="field-hint">
              仅视觉模型开启：开启后 AI 助手可向该模型发送图片（截图提问）
            </div>
          </a-form-item>
          <a-form-item
            v-if="form.type === 'b'"
            label="上下文窗口 (tokens)"
          >
            <a-input-number
              v-model="form.context_window_tokens"
              :min="0"
              :step="1024"
              style="width: 100%"
              placeholder="0 表示未配置，使用全局预算"
            />
            <div class="field-hint">
              填写模型上下文窗口（如 128000）；AI 助手按“窗口 - 输出上限”自动裁剪历史与证据
            </div>
          </a-form-item>
          <a-form-item
            v-if="form.type === 'b'"
            label="最大输出 (tokens)"
          >
            <a-input-number
              v-model="form.max_output_tokens"
              :min="0"
              :step="256"
              style="width: 100%"
              placeholder="0 表示使用全局默认（4096）"
            />
            <div class="field-hint">
              随请求发送 max_tokens；配置窗口时不超过窗口一半，0 表示使用全局默认
            </div>
          </a-form-item>
          <a-form-item label="自定义请求头 (headers)">
            <a-textarea
              v-model="form.headers_text"
              :auto-size="{ minRows: 2, maxRows: 6 }"
              placeholder='{"X-Team":"ops"}；留空表示无自定义头'
            />
            <div class="field-hint">
              JSON object，键值均须为字符串；随请求原样发送，不要放密钥等敏感值。编辑保留既有值，留空保存即清除
            </div>
          </a-form-item>
          <a-form-item label="启用">
            <a-switch v-model="form.enabled" />
          </a-form-item>
          <a-form-item label="描述">
            <a-textarea
              v-model="form.description"
              :auto-size="{ minRows: 2 }"
            />
          </a-form-item>
          <a-space>
            <a-button
              type="primary"
              :loading="saving"
              @click="onSave"
            >
              保存
            </a-button>
            <a-button @click="resetForm">
              重置
            </a-button>
          </a-space>
        </a-form>
      </a-card>
    </a-col>
  </a-row>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import {
  deleteProvider,
  listProviders,
  upsertProvider,
  type AIProvider, testProvider } from '@/api/ai'
import { headersToText, parseHeadersText } from './providerHeaders'
import { filterProviders, probeHealthOf, type EnabledFilter } from './providerHealth'

const providers = ref<AIProvider[]>([])
const typeFilter = ref('')
const enabledFilter = ref<EnabledFilter>('')

// 客户端筛选：provider 为个位数配置项无分页，前端过滤即可（契约 §8.1）。
const filteredProviders = computed(() => filterProviders(providers.value, typeFilter.value, enabledFilter.value))
const loading = ref(false)
const saving = ref(false)
const editingId = ref('')
const formHasApiKey = ref(false)

const providerColumns = [
  { title: 'ID', dataIndex: 'id', width: 140 },
  { title: '名称', dataIndex: 'name' },
  { title: '类型', dataIndex: 'type', width: 70 },
  { title: '模型', dataIndex: 'model', width: 150 },
  { title: '密钥', slotName: 'hasApiKey', width: 80 },
  { title: '状态', slotName: 'enabled', width: 80 },
  { title: '健康', slotName: 'health', width: 110 },
  { title: '操作', slotName: 'actions', width: 80 }
]

const typeOptions = [
  { label: 'A - HTTP API Key', value: 'a' },
  { label: 'B - OpenAI 兼容', value: 'b' },
  { label: 'C - 内部服务', value: 'c' }
]

const emptyForm = () => ({
  id: '',
  name: '',
  type: 'b',
  base_url: '',
  model: '',
  api_key: '',
  timeout_ms: 300000,
  reasoning_effort: '',
  vision_enabled: false,
  context_window_tokens: 0,
  max_output_tokens: 0,
  headers_text: '',
  enabled: true,
  description: ''
})

const form = reactive(emptyForm())

async function loadProviders() {
  loading.value = true
  try {
    providers.value = await listProviders()
  } catch {
    /* 错误已由拦截器提示。 */
  } finally {
    loading.value = false
  }
}

function onSelect(record: Record<string, unknown>) {
  const provider = record as unknown as AIProvider
  editingId.value = provider.id
  formHasApiKey.value = !!provider.has_api_key
  form.id = provider.id
  form.name = provider.name
  form.type = provider.type
  form.base_url = provider.base_url
  form.model = provider.model ?? ''
  form.api_key = ''
  form.timeout_ms = provider.timeout_ms ?? 300000
  form.reasoning_effort = provider.reasoning_effort ?? ''
  form.vision_enabled = provider.vision_enabled ?? false
  form.context_window_tokens = provider.context_window_tokens ?? 0
  form.max_output_tokens = provider.max_output_tokens ?? 0
  form.headers_text = headersToText(provider.headers)
  form.enabled = provider.enabled
  form.description = provider.description ?? ''
}

function resetForm() {
  editingId.value = ''
  formHasApiKey.value = false
  Object.assign(form, emptyForm())
}

async function onSave() {
  if (!form.id.trim() || !form.name.trim() || !form.base_url.trim()) {
    Message.warning('请填写 ID、名称与 Base URL')
    return
  }
  if (form.type === 'b' && !form.model.trim()) {
    Message.warning('类型 B 必须填写模型 / Endpoint')
    return
  }
  // headers 是全量 upsert 字段：省略即清空（契约 §upsert）。表单必须显式携带解析结果，
  // 否则编辑保存会静默丢失既有自定义头。
  const parsedHeaders = parseHeadersText(form.headers_text)
  if (!parsedHeaders.ok) {
    Message.warning(parsedHeaders.error || 'headers 格式非法')
    return
  }
  saving.value = true
  try {
    await upsertProvider({
      id: form.id.trim(),
      name: form.name.trim(),
      type: form.type,
      base_url: form.base_url.trim(),
      model: form.model.trim() || undefined,
      api_key: form.api_key.trim() || undefined,
      timeout_ms: form.timeout_ms,
      reasoning_effort: form.reasoning_effort || undefined,
      vision_enabled: form.vision_enabled,
      context_window_tokens: form.context_window_tokens || 0,
      max_output_tokens: form.max_output_tokens || 0,
      headers: parsedHeaders.headers,
      enabled: form.enabled,
      description: form.description.trim() || undefined
    })
    Message.success('保存成功')
    editingId.value = form.id.trim()
    await loadProviders()
  } catch {
    /* 错误已由拦截器提示。 */
  } finally {
    saving.value = false
  }
}

const testingId = ref('')

async function onTest(id: string) {
  testingId.value = id
  try {
    const res = await testProvider(id)
    if (res.ok) {
      Message.success(`连接正常（${res.latency_ms}ms）`)
    } else {
      Message.warning(`连接失败：${res.detail || 'provider 不可用'}`)
    }
    // 0106 起探测结果已持久化：刷新列表让健康列呈现最新状态。
    // 类型 a/c 探测返回错误走 catch，无有效探测发生，无需刷新。
    await loadProviders()
  } catch {
    /* 类型不支持/不存在等错误已由拦截器提示。 */
  } finally {
    testingId.value = ''
  }
}

async function onDelete(id: string) {
  try {
    await deleteProvider(id)
    Message.success('已删除')
    if (editingId.value === id) resetForm()
    await loadProviders()
  } catch {
    /* 错误已由拦截器提示。 */
  }
}

onMounted(loadProviders)
</script>

<style scoped>
.filter-bar {
  display: flex;
  gap: 8px;
  margin-bottom: 10px;
}

.provider-hint {
  margin-top: 10px;
  color: var(--color-text-3);
  font-size: 11px;
  line-height: 1.6;
}

.field-hint {
  margin-top: 4px;
  font-size: 12px;
  color: var(--color-text-3);
}

.text-muted {
  color: var(--color-text-3);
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

:deep(.arco-form-item-label-col) {
  padding-bottom: 3px;
}
</style>