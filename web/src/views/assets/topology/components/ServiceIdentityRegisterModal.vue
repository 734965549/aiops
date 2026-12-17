<template>
  <a-modal
    v-model:visible="visible"
    title="登记服务身份"
    :ok-loading="loading"
    :ok-button-props="{ disabled: !canSubmit }"
    @before-ok="beforeOk"
    @cancel="reset"
  >
    <a-alert type="info" class="identity-register-tip">
      登记会创建或更新 CMDB 应用、资源和观测别名，并立即基于已存证据生成依赖候选；依赖仍需人工确认。
      无独立证据（SigNoz service.name / 云资源名） corroborate 时，别名只写入未验证层，不参与日志证据采集。
    </a-alert>
    <a-alert
      v-if="verificationAlert"
      :type="verificationAlert.type"
      class="identity-register-tip"
    >
      {{ verificationAlert.text }}
    </a-alert>
    <div v-if="clientSubnets.length" class="identity-register-subnets">
      来源网段（脱敏）：
      <a-tag v-for="subnet in clientSubnets" :key="subnet" size="small">{{ subnet }}</a-tag>
    </div>
    <a-form :model="form" layout="vertical">
      <a-form-item label="服务身份">
        <a-input :model-value="identity?.identity_name || ''" disabled />
      </a-form-item>
      <a-form-item label="登记方式" required>
        <a-radio-group v-model="form.mode" type="button">
          <a-radio value="create">新建应用</a-radio>
          <a-radio value="existing">已有应用</a-radio>
        </a-radio-group>
      </a-form-item>
      <a-form-item v-if="form.mode === 'create'" label="新应用名称" required>
        <a-input v-model="form.application_name" placeholder="例如 usage-service" />
      </a-form-item>
      <a-form-item v-else label="选择已有应用" required>
        <a-select
          v-model="form.application_id"
          allow-search
          placeholder="选择业务应用"
          :options="applicationOptions"
        />
      </a-form-item>
      <a-form-item label="资源名称" required>
        <a-input v-model="form.resource_name" placeholder="默认使用服务身份名称" />
      </a-form-item>
      <a-form-item label="资源类型" required>
        <a-select
          v-model="form.resource_type"
          :options="resourceTypeOptions"
          placeholder="选择资源类型"
        />
      </a-form-item>
    </a-form>
  </a-modal>
</template>

<script setup lang="ts">
import { computed, reactive, watch } from 'vue'
import type { Application } from '@/api/asset-applications'
import type { AssetServiceIdentityCandidate, RegisterServiceIdentityInput } from '@/api/asset-topology'

const props = defineProps<{
  identity: AssetServiceIdentityCandidate | null
  applications: Application[]
  loading: boolean
  submit: (input: RegisterServiceIdentityInput) => Promise<boolean>
}>()

const visible = defineModel<boolean>('visible', { default: false })

const form = reactive({
  mode: 'create' as 'create' | 'existing',
  application_id: '',
  application_name: '',
  resource_name: '',
  resource_type: 'service'
})

const resourceTypeOptions = ['service', 'pod', 'host', 'deployment', 'worker'].map((value) => ({ label: value, value }))
const applicationOptions = computed(() => props.applications
  .filter((app) => !app.id.startsWith('cloud-'))
  .map((app) => ({ label: `${app.name}${app.environment ? ` · ${app.environment}` : ''}`, value: app.id })))

const canSubmit = computed(() => Boolean(
  props.identity && form.resource_name.trim() && form.resource_type &&
  (form.mode === 'create' ? form.application_name.trim() : form.application_id)
))

const clientSubnets = computed(() => props.identity?.client_subnets ?? [])

const verificationAlert = computed(() => {
  const snapshot = props.identity?.last_verification
  if (!snapshot) {
    return { type: 'warning' as const, text: '该身份尚未验证：登记后别名将写入未验证层，不参与日志证据采集，验证通过后可一键提升。' }
  }
  if (snapshot.matched) {
    const sources = (snapshot.all_sources && snapshot.all_sources.length ? snapshot.all_sources : [snapshot.source]).join('、')
    return { type: 'success' as const, text: `该身份已被独立证据验证（${sources}），登记后别名直接生效。` }
  }
  return { type: 'warning' as const, text: `最近验证未命中独立证据（${snapshot.warning || 'not_matched'}）：登记后别名只写入未验证层。` }
})

watch(visible, (open) => {
  if (open) reset()
})

function reset() {
  form.mode = 'create'
  form.application_id = ''
  form.application_name = props.identity?.identity_name || ''
  form.resource_name = props.identity?.identity_name || ''
  form.resource_type = 'service'
}

async function beforeOk() {
  if (!canSubmit.value) return false
  const input: RegisterServiceIdentityInput = {
    resource_name: form.resource_name.trim(),
    resource_type: form.resource_type
  }
  if (form.mode === 'create') input.application_name = form.application_name.trim()
  else input.application_id = form.application_id
  return props.submit(input)
}
</script>

<style scoped>
.identity-register-tip {
  margin-bottom: 12px;
}

.identity-register-subnets {
  margin-bottom: 12px;
  display: flex;
  align-items: center;
  gap: 4px;
  flex-wrap: wrap;
}
</style>
