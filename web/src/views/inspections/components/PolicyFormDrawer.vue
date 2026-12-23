<template>
  <a-drawer
    :visible="visible"
    :title="editing ? '编辑巡检策略' : '新建巡检策略'"
    :width="520"
    @cancel="onClose"
  >
    <a-form
      :model="form"
      layout="vertical"
    >
      <a-form-item
        label="名称"
        required
      >
        <a-input v-model="form.name" />
      </a-form-item>
      <a-form-item
        label="接入账号"
        required
      >
        <a-select
          v-model="form.scope.account_id"
          allow-search
          placeholder="选择账号"
          :loading="accountsLoading"
        >
          <a-option
            v-for="acc in accountOptions"
            :key="acc.account_id"
            :value="acc.account_id"
          >
            {{ acc.name }} ({{ acc.provider }})
          </a-option>
        </a-select>
      </a-form-item>
      <a-form-item label="环境">
        <a-input
          v-model="form.scope.environment"
          placeholder="prod"
        />
      </a-form-item>
      <a-form-item label="告警级别筛选">
        <a-select
          v-model="form.scope.severities"
          multiple
          placeholder="不选=不限级别"
          allow-clear
        >
          <a-option value="p0">P0</a-option>
          <a-option value="p1">P1</a-option>
          <a-option value="p2">P2</a-option>
          <a-option value="p3">P3</a-option>
          <a-option value="info">Info</a-option>
        </a-select>
        <div class="field-hint">
          仅告警触发生效：勾选后只有命中级别的 firing 告警才自动触发本策略
        </div>
      </a-form-item>
      <a-form-item label="Region 筛选">
        <a-input
          v-model="form.scope.regions"
          placeholder="cn-north-4, cn-south-1（留空=不限）"
        />
        <div class="field-hint">
          仅告警触发生效，对齐告警 region 标签，逗号分隔；告警无 region 标签时不匹配
        </div>
      </a-form-item>
      <a-form-item label="检查项">
        <a-select
          v-model="form.checks"
          multiple
          placeholder="选择检查项"
        >
          <a-option value="metrics.cpu">
            metrics.cpu
          </a-option>
          <a-option value="metrics.memory">
            metrics.memory
          </a-option>
          <a-option value="metrics.disk">
            metrics.disk
          </a-option>
          <a-option value="metrics.cpu_trend">
            metrics.cpu_trend
          </a-option>
          <a-option value="metrics.memory_trend">
            metrics.memory_trend
          </a-option>
          <a-option value="metrics.disk_trend">
            metrics.disk_trend
          </a-option>
          <a-option value="traces.latency">
            traces.latency
          </a-option>
          <a-option value="traces.error_rate">
            traces.error_rate
          </a-option>
          <a-option value="logs.error_burst">
            logs.error_burst
          </a-option>
        </a-select>
      </a-form-item>
      <a-form-item label="Cron 调度">
        <a-input
          v-model="form.schedule"
          placeholder="*/15 * * * *"
        />
        <div class="field-hint">
          单实例默认定时调度已启用；留空仅手动触发。部署显式关闭 worker 时不会自动执行
        </div>
      </a-form-item>
      <a-form-item
        v-if="editing"
        label="启用"
      >
        <a-switch v-model="form.enabled" />
      </a-form-item>

      <a-divider orientation="left">
        建议通知
      </a-divider>
      <a-form-item label="生成建议时发送通知">
        <a-switch v-model="form.notify_enabled" />
        <div class="field-hint">
          默认关闭；开启后巡检 run 生成建议时按策略发送一封摘要，发送失败不阻断 run
        </div>
      </a-form-item>
      <template v-if="form.notify_enabled">
        <a-form-item
          label="通知通道"
          required
        >
          <a-select
            v-model="form.notify_channel_id"
            allow-search
            allow-clear
            placeholder="选择启用中的通知通道"
            :loading="channelsLoading"
            @change="onChannelChange"
          >
            <a-option
              v-for="ch in enabledChannels"
              :key="ch.channel_id"
              :value="ch.channel_id"
            >
              {{ ch.name }}（{{ ch.channel_type }}）
            </a-option>
          </a-select>
          <div
            v-if="!channelsLoading && enabledChannels.length === 0"
            class="field-hint"
          >
            暂无启用中的通道，请先在通知中心创建。
          </div>
        </a-form-item>
        <a-form-item label="通知模板">
          <a-select
            v-model="form.notify_template_id"
            allow-search
            allow-clear
            placeholder="留空使用默认内容格式"
            :loading="templatesLoading"
          >
            <a-option
              v-for="tpl in matchedTemplates"
              :key="tpl.template_id"
              :value="tpl.template_id"
            >
              {{ tpl.name }}（{{ tpl.channel_type }}）
            </a-option>
          </a-select>
          <div class="field-hint">
            按通道类型过滤；留空 = 默认内容格式
          </div>
        </a-form-item>
      </template>
    </a-form>
    <template #footer>
      <a-space>
        <a-button @click="onClose">
          取消
        </a-button>
        <a-button
          type="primary"
          :loading="submitting"
          @click="onSubmit"
        >
          {{ editing ? '保存' : '创建' }}
        </a-button>
      </a-space>
    </template>
  </a-drawer>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import { listIntegrationAccounts, type IntegrationAccount } from '@/api/integration'
import {
  createPolicy,
  updatePolicy,
  type InspectionPolicy
} from '@/api/inspection'
import { listChannels, listTemplates, type NotificationChannel, type NotificationTemplate } from '@/api/notifications'
import { getApiError } from '@/api/request'
import {
  buildPolicyPayload,
  filterTemplatesByChannel,
  reconcileTemplateOnChannelChange,
  validatePolicyForm
, formatRegionInput } from './policyFormLogic'

const props = defineProps<{
  visible: boolean
  editing: InspectionPolicy | null
}>()

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'saved'): void
}>()

const emptyForm = () => ({
  name: '',
  schedule: '*/15 * * * *',
  checks: ['metrics.cpu', 'metrics.memory', 'traces.error_rate'] as string[],
  enabled: true,
  scope: {
    account_id: '',
    provider: 'huawei_cloud',
    environment: 'prod' as string,
    severities: [] as string[],
    regions: ''
  },
  notify_enabled: false,
  notify_channel_id: '',
  notify_template_id: ''
})

const form = reactive(emptyForm())
const submitting = ref(false)
const accountsLoading = ref(false)
const accountOptions = ref<IntegrationAccount[]>([])
const channelsLoading = ref(false)
const templatesLoading = ref(false)
const channels = ref<NotificationChannel[]>([])
const templates = ref<NotificationTemplate[]>([])

const enabledChannels = computed(() => channels.value.filter((ch) => ch.enabled))

// 模板按通道类型过滤（契约：模板 channel_type 须与通道匹配，空 = 默认内容格式）。
const matchedTemplates = computed(() =>
  filterTemplatesByChannel(templates.value, channels.value, form.notify_channel_id)
)

function onChannelChange() {
  form.notify_template_id = reconcileTemplateOnChannelChange(
    templates.value,
    channels.value,
    form.notify_channel_id,
    form.notify_template_id
  )
}

async function loadAccounts() {
  accountsLoading.value = true
  try {
    const res = await listIntegrationAccounts({ page: 1, page_size: 100, enabled: true })
    accountOptions.value = res.items
  } catch {
    /* 错误已由拦截器提示。 */
  } finally {
    accountsLoading.value = false
  }
}

async function loadNotificationOptions() {
  channelsLoading.value = true
  templatesLoading.value = true
  try {
    const [chRes, tplRes] = await Promise.all([
      listChannels({ page: 1, page_size: 100 }),
      listTemplates({ page: 1, page_size: 100 })
    ])
    channels.value = chRes.items
    templates.value = tplRes.items
  } catch {
    /* 错误已由拦截器提示；通知可选项为空时用户仍可不开启通知。 */
  } finally {
    channelsLoading.value = false
    templatesLoading.value = false
  }
}

// 打开抽屉时初始化表单：编辑模式回填，创建模式重置默认值。
watch(
  () => props.visible,
  (visible) => {
    if (!visible) return
    Object.assign(form, emptyForm())
    if (props.editing) {
      const p = props.editing
      form.name = p.name
      form.schedule = p.schedule || ''
      form.checks = [...(p.checks || [])]
      form.enabled = p.enabled
      form.scope = {
        account_id: p.scope?.account_id || '',
        provider: p.scope?.provider || 'huawei_cloud',
        environment: p.scope?.environment || '',
        severities: [...(p.scope?.severities || [])],
        regions: formatRegionInput(p.scope?.regions)
      }
      form.notify_enabled = !!p.notify_enabled
      form.notify_channel_id = p.notify_channel_id || ''
      form.notify_template_id = p.notify_template_id || ''
    } else {
      form.scope.account_id = accountOptions.value[0]?.account_id || ''
    }
    if (!accountOptions.value.length) loadAccounts()
    loadNotificationOptions()
  }
)

function onClose() {
  emit('update:visible', false)
}

async function onSubmit() {
  const invalid = validatePolicyForm(form)
  if (invalid) {
    Message.warning(invalid)
    return
  }
  submitting.value = true
  try {
    const payload = buildPolicyPayload(form)
    if (props.editing) {
      await updatePolicy(props.editing.policy_id, payload)
      Message.success('策略已保存')
    } else {
      await createPolicy(payload)
      Message.success('策略已创建')
    }
    emit('update:visible', false)
    emit('saved')
  } catch (e) {
    Message.error(getApiError(e)?.message || (props.editing ? '保存策略失败' : '创建策略失败'))
  } finally {
    submitting.value = false
  }
}
</script>

<style scoped>
.field-hint {
  margin-top: 4px;
  color: var(--color-text-3);
  font-size: 12px;
  line-height: 1.5;
}
</style>
