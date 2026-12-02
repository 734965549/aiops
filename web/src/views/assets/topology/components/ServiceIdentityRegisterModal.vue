<template>
  <a-modal
    v-model:visible="visible"
    title="登记服务身份"
    :ok-loading="loading"
    :ok-disabled="!canSubmit"
    :before-ok="beforeOk"
    @cancel="reset"
  >
    <a-alert type="info" class="identity-register-tip">
      登记会创建或更新 CMDB 应用、资源和观测别名，并立即基于已存证据生成依赖候选；依赖仍需人工确认。
    </a-alert>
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
import type { Application } from '@/api/asset'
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
</style>
