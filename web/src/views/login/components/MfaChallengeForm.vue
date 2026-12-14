<template>
  <div class="mfa-challenge">
    <a-alert
      type="info"
      show-icon
      :closable="false"
      class="mfa-tip"
    >
      账号已启用二次校验。请输入认证器 6 位动态码，或一次性备份码（XXXX-XXXX-XXXX）。
    </a-alert>
    <a-form
      :model="formModel"
      layout="vertical"
      @submit="onSubmit"
    >
      <a-form-item
        field="code"
        label="验证码"
        :rules="[{ required: true, message: '请输入验证码' }]"
      >
        <a-input
          v-model="code"
          placeholder="6 位动态码或备份码"
          allow-clear
          autocomplete="one-time-code"
        />
      </a-form-item>
      <a-space direction="vertical" fill>
        <a-button
          type="primary"
          long
          :loading="loading"
          html-type="submit"
        >
          完成校验并登录
        </a-button>
        <a-button
          long
          type="text"
          @click="$emit('cancel')"
        >
          返回重新登录
        </a-button>
      </a-space>
    </a-form>
  </div>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'
import { Message } from '@arco-design/web-vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { isPublicApiError } from '@/api/identity'

// 批次 F6d：登录二次校验步骤（契约 §10.3）。失败统一提示不区分码型/原因（防探测口径与后端一致）。
const props = defineProps<{ mfaToken: string }>()
const emit = defineEmits<{ (e: 'success'): void; (e: 'cancel'): void }>()

const auth = useAuthStore()
const route = useRoute()
const router = useRouter()
const code = ref('')
const formModel = reactive({ code })
const loading = ref(false)

async function onSubmit() {
  if (!code.value.trim()) {
    Message.warning('请输入验证码')
    return
  }
  loading.value = true
  try {
    await auth.completeMFA(props.mfaToken, code.value.trim())
    Message.success('登录成功')
    emit('success')
    const redirect = typeof route.query.redirect === 'string' ? route.query.redirect : '/dashboard'
    router.replace(redirect || '/dashboard')
  } catch (err) {
    if (isPublicApiError(err) && err.status === 401) {
      Message.error('验证码无效或已过期，请重试')
    } else {
      Message.error(err instanceof Error ? err.message : '校验失败')
    }
  } finally {
    loading.value = false
  }
}
</script>

<style scoped>
.mfa-tip {
  margin-bottom: 16px;
}
</style>
