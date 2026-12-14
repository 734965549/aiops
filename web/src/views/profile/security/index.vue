<template>
  <div class="security-page">
    <PageHeader
      title="个人安全"
      subtitle="二次校验（MFA）管理——开启动态码后，登录需要密码 + 认证器验证码双重校验"
    />

    <a-card class="section-card" :bordered="false">
      <div class="mfa-status-row">
        <div>
          <div class="mfa-status-title">
            TOTP 二次校验
            <a-tag :color="status.enabled ? 'green' : 'gray'" size="small">
              {{ status.enabled ? '已启用' : '未启用' }}
            </a-tag>
          </div>
          <div class="mfa-status-sub">
            <template v-if="status.enabled">
              启用时间 {{ enabledAtText }}；剩余备份码 {{ status.backup_codes_remaining }} 个
            </template>
            <template v-else>
              支持任意 RFC 6238 认证器（如 Microsoft/Google Authenticator、1Password）
            </template>
          </div>
        </div>
        <a-space>
          <a-button
            v-if="!status.enabled && flow.step === 'idle'"
            type="primary"
            :loading="operating"
            @click="onEnroll"
          >
            开启二次校验
          </a-button>
          <a-button
            v-if="status.enabled"
            status="warning"
            @click="disableVisible = true"
          >
            关闭二次校验
          </a-button>
          <a-button
            v-if="status.enabled"
            @click="regenerateVisible = true"
          >
            重发备份码
          </a-button>
        </a-space>
      </div>

      <!-- enrollment 步骤：扫码 + 秘密 + 验码 -->
      <div v-if="flow.step === 'enrolling'" class="enroll-panel">
        <a-divider />
        <a-alert type="info" show-icon :closable="false" class="enroll-tip">
          用认证器扫描下方二维码（或手动输入密钥），然后输入应用显示的 6 位动态码完成绑定。
        </a-alert>
        <div class="enroll-body">
          <canvas ref="qrCanvas" class="qr-canvas" />
          <div class="enroll-secret">
            <div class="secret-label">手动输入密钥</div>
            <div class="secret-value">
              <a-typography-text copyable code>{{ flow.secretBase32 }}</a-typography-text>
            </div>
            <a-input
              v-model="confirmCode"
              placeholder="输入 6 位动态码"
              maxlength="6"
              class="confirm-input"
            />
            <a-space>
              <a-button type="primary" :loading="operating" @click="onConfirm">
                验证并启用
              </a-button>
              <a-button @click="onCancelEnroll">取消</a-button>
            </a-space>
          </div>
        </div>
      </div>

      <!-- 一次性备份码展示 -->
      <div v-if="flow.step === 'codes_shown'" class="codes-panel">
        <a-divider />
        <a-alert type="warning" show-icon :closable="false" class="enroll-tip">
          备份码仅显示这一次——每个码只能使用一次，丢失设备时用于登录。请立即复制并离线保存。
        </a-alert>
        <pre class="backup-codes">{{ flow.shownBackupCodes.join('\n') }}</pre>
        <a-space>
          <a-button type="primary" @click="onCopyCodes">复制备份码</a-button>
          <a-button @click="onDismissCodes">我已妥善保存</a-button>
        </a-space>
      </div>
    </a-card>

    <!-- 关闭确认 -->
    <a-modal
      v-model:visible="disableVisible"
      title="关闭二次校验"
      :ok-loading="operating"
      @ok="onDisable"
    >
      <a-alert type="warning" show-icon :closable="false" style="margin-bottom: 12px">
        关闭后登录仅需密码，账号安全性降低。请输入当前动态码或备份码确认持有。
      </a-alert>
      <a-input v-model="disableCode" placeholder="6 位动态码或备份码" />
    </a-modal>

    <!-- 重发备份码 -->
    <a-modal
      v-model:visible="regenerateVisible"
      title="重发备份码"
      :ok-loading="operating"
      @ok="onRegenerate"
    >
      <a-alert type="info" show-icon :closable="false" style="margin-bottom: 12px">
        重发后旧备份码立即全部失效。请输入当前 6 位动态码确认。
      </a-alert>
      <a-input v-model="regenerateCode" placeholder="6 位动态码" maxlength="6" />
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref } from 'vue'
import { Message } from '@arco-design/web-vue'
import QRCode from 'qrcode'
import PageHeader from '@/components/PageHeader.vue'
import {
  confirmMFA,
  disableMFA,
  enrollMFA,
  fetchMFAStatus,
  regenerateMFABackupCodes,
  type MFAStatus
} from '@/api/identity'
import {
  beginEnroll,
  cancelEnroll,
  completeEnroll,
  formatBackupCodesForCopy,
  initialMfaFlow,
  type MfaFlowState
} from './composables/mfaEnrollmentFlow'

const status = reactive<MFAStatus>({ enabled: false, backup_codes_remaining: 0 })
const flow = ref<MfaFlowState>(initialMfaFlow())
const operating = ref(false)
const confirmCode = ref('')
const qrCanvas = ref<HTMLCanvasElement | null>(null)
const disableVisible = ref(false)
const disableCode = ref('')
const regenerateVisible = ref(false)
const regenerateCode = ref('')

const enabledAtText = computed(() =>
  status.enabled_at ? new Date(status.enabled_at * 1000).toLocaleString() : ''
)

async function loadStatus() {
  try {
    const view = await fetchMFAStatus()
    status.enabled = view.enabled
    status.enabled_at = view.enabled_at
    status.backup_codes_remaining = view.backup_codes_remaining
  } catch {
    // 状态读取失败不阻塞页面——按未启用展示并在操作时显式报错。
  }
}

async function onEnroll() {
  operating.value = true
  try {
    const out = await enrollMFA()
    flow.value = beginEnroll(flow.value, out.secret_base32, out.otpauth_url)
    await nextTick()
    if (qrCanvas.value) {
      await QRCode.toCanvas(qrCanvas.value, out.otpauth_url, { width: 180, margin: 1 })
    }
  } catch (err) {
    Message.error(err instanceof Error ? err.message : '发起 enrollment 失败')
  } finally {
    operating.value = false
  }
}

async function onConfirm() {
  if (!confirmCode.value.trim()) {
    Message.warning('请输入 6 位动态码')
    return
  }
  operating.value = true
  try {
    const out = await confirmMFA(confirmCode.value.trim())
    flow.value = completeEnroll(flow.value, out.backup_codes)
    confirmCode.value = ''
    await loadStatus()
    Message.success('二次校验已启用')
  } catch {
    Message.error('验证码无效，请确认认证器时间同步后重试')
  } finally {
    operating.value = false
  }
}

function onCancelEnroll() {
  flow.value = cancelEnroll()
  confirmCode.value = ''
}

async function onCopyCodes() {
  try {
    await navigator.clipboard.writeText(formatBackupCodesForCopy(flow.value.shownBackupCodes))
    Message.success('已复制')
  } catch {
    Message.warning('复制失败，请手动选择文本复制')
  }
}

function onDismissCodes() {
  flow.value = initialMfaFlow()
}

async function onDisable() {
  if (!disableCode.value.trim()) {
    Message.warning('请输入验证码')
    return
  }
  operating.value = true
  try {
    await disableMFA(disableCode.value.trim())
    disableVisible.value = false
    disableCode.value = ''
    await loadStatus()
    Message.success('二次校验已关闭')
  } catch {
    Message.error('验证码无效')
  } finally {
    operating.value = false
  }
}

async function onRegenerate() {
  if (!regenerateCode.value.trim()) {
    Message.warning('请输入 6 位动态码')
    return
  }
  operating.value = true
  try {
    const out = await regenerateMFABackupCodes(regenerateCode.value.trim())
    regenerateVisible.value = false
    regenerateCode.value = ''
    flow.value = completeEnroll(flow.value, out.backup_codes)
    await loadStatus()
    Message.success('备份码已重发')
  } catch {
    Message.error('验证码无效')
  } finally {
    operating.value = false
  }
}

onMounted(loadStatus)
</script>

<style scoped lang="scss">
.security-page {
  padding: 16px 20px;
}

.section-card {
  max-width: 860px;
}

.mfa-status-row {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 16px;
}

.mfa-status-title {
  font-size: 15px;
  font-weight: 600;
  display: flex;
  align-items: center;
  gap: 8px;
}

.mfa-status-sub {
  margin-top: 4px;
  color: var(--color-text-3);
  font-size: 13px;
}

.enroll-tip {
  margin-bottom: 12px;
}

.enroll-body {
  display: flex;
  gap: 24px;
  align-items: flex-start;
}

.qr-canvas {
  border: 1px solid var(--color-border-2);
  border-radius: 4px;
}

.enroll-secret {
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-width: 280px;
}

.secret-label {
  color: var(--color-text-3);
  font-size: 12px;
}

.confirm-input {
  max-width: 220px;
}

.backup-codes {
  font-family: monospace;
  font-size: 14px;
  line-height: 1.9;
  background: var(--color-fill-1);
  padding: 12px 16px;
  border-radius: 4px;
  user-select: all;
  margin-bottom: 12px;
}
</style>
