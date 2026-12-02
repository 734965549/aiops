<template>
  <a-modal
    v-model:visible="visible"
    title="忽略服务身份"
    :ok-loading="loading"
    :before-ok="beforeOk"
  >
    <a-alert type="warning" class="identity-ignore-tip">
      忽略后该身份不再出现在待处理列表；后续观测仍会计数，且可以反悔后登记。
    </a-alert>
    <a-form :model="{ reason }" layout="vertical">
      <a-form-item label="服务身份">
        <a-input :model-value="identity?.identity_name || ''" disabled />
      </a-form-item>
      <a-form-item label="忽略原因（可选）">
        <a-textarea
          v-model="reason"
          :max-length="256"
          show-word-limit
          placeholder="例如：通用驱动名，非业务服务"
        />
      </a-form-item>
    </a-form>
  </a-modal>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import type { AssetServiceIdentityCandidate } from '@/api/asset-topology'

const props = defineProps<{
  identity: AssetServiceIdentityCandidate | null
  loading: boolean
  submit: (reason: string) => Promise<boolean>
}>()

const visible = defineModel<boolean>('visible', { default: false })
const reason = ref('')

watch(visible, (open) => {
  if (open) reason.value = ''
})

async function beforeOk() {
  if (!props.identity) return false
  return props.submit(reason.value.trim())
}
</script>

<style scoped>
.identity-ignore-tip {
  margin-bottom: 12px;
}
</style>
