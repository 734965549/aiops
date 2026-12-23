<template>
  <a-popover
    trigger="click"
    position="br"
    :content-style="{ padding: 0 }"
    @popup-visible-change="onVisibleChange"
  >
    <a-button :loading="loading && !settings">
      <template #icon>
        <span
          class="weave-status-dot"
          :class="statusClass"
        />
      </template>
      自动织网 · {{ statusText }}
    </a-button>
    <template #content>
      <div class="weave-control-panel">
        <div class="weave-control-head">
          <strong>AI 自动织网</strong>
          <span>关闭后仅停止对应周期任务，手动触发与已有拓扑不受影响；修改立即生效并写入审计。</span>
        </div>
        <a-alert
          v-if="error"
          type="error"
          class="weave-control-alert"
        >
          {{ error }}
        </a-alert>
        <a-spin
          v-else-if="!settings"
          :loading="loading"
          class="weave-control-spin"
        />
        <div
          v-else
          class="weave-control-rows"
        >
          <div class="weave-control-row">
            <div class="weave-control-copy">
              <strong>周期 AI 织网</strong>
              <small>
                每 {{ formatInterval(settings.weave_interval_seconds) }} 自动推断资源关系；关闭后不产生模型调用。
                <template v-if="!settings.config_weave_enabled">（部署配置已关闭，前端不可开启）</template>
              </small>
            </div>
            <a-switch
              :model-value="settings.weave_enabled"
              :loading="saving"
              :disabled="!canWrite || !settings.config_weave_enabled"
              @change="(value) => onWeaveChange(Boolean(value))"
            />
          </div>
          <div class="weave-control-row">
            <div class="weave-control-copy">
              <strong>织网边生命周期重验</strong>
              <small>
                每 {{ formatInterval(settings.lifecycle_interval_seconds) }} 重验已编织边并升降档，无模型调用成本。
                <template v-if="!settings.config_lifecycle_enabled">（部署配置已关闭，前端不可开启）</template>
              </small>
            </div>
            <a-switch
              :model-value="settings.lifecycle_enabled"
              :loading="saving"
              :disabled="!canWrite || !settings.config_lifecycle_enabled"
              @change="(value) => onLifecycleChange(Boolean(value))"
            />
          </div>
          <div
            v-if="settings.updated_at"
            class="weave-control-meta"
          >
            最近修改：{{ settings.updated_by || '—' }} · {{ formatUpdatedAt(settings.updated_at) }}
          </div>
        </div>
      </div>
    </template>
  </a-popover>
</template>

<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { useAuthStore } from '@/stores/auth'
import { useTopologyWeaveSettings } from '../composables/useTopologyWeaveSettings'

const auth = useAuthStore()
const { settings, loading, saving, error, load, setWeaveEnabled, setLifecycleEnabled } = useTopologyWeaveSettings()

const canWrite = computed(() => auth.hasPermission('app:assets:write'))

const statusText = computed(() => {
  if (!settings.value) return error.value ? '状态未知' : '加载中'
  const { weave_enabled: weave, lifecycle_enabled: lifecycle } = settings.value
  if (weave && lifecycle) return '已开启'
  if (!weave && !lifecycle) return '已关闭'
  return '部分开启'
})

const statusClass = computed(() => {
  if (!settings.value) return error.value ? 'is-error' : 'is-loading'
  const { weave_enabled: weave, lifecycle_enabled: lifecycle } = settings.value
  if (weave && lifecycle) return 'is-on'
  if (!weave && !lifecycle) return 'is-off'
  return 'is-partial'
})

function formatInterval(seconds: number) {
  if (seconds > 0 && seconds % 3600 === 0) return `${seconds / 3600} 小时`
  if (seconds > 0 && seconds % 60 === 0) return `${seconds / 60} 分钟`
  return `${seconds} 秒`
}

function formatUpdatedAt(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString('zh-CN', { hour12: false })
}

function onVisibleChange(visible: boolean) {
  if (visible) void load()
}

async function onWeaveChange(enabled: boolean) {
  await setWeaveEnabled(enabled)
}

async function onLifecycleChange(enabled: boolean) {
  await setLifecycleEnabled(enabled)
}

onMounted(() => {
  void load()
})
</script>

<style scoped>
.weave-status-dot {
  display: inline-block;
  width: 7px;
  height: 7px;
  margin-right: 4px;
  border-radius: 50%;
  background: var(--aiops-text-3);
}

.weave-status-dot.is-on {
  background: #00b42a;
}

.weave-status-dot.is-off {
  background: #86909c;
}

.weave-status-dot.is-partial {
  background: #ff7d00;
}

.weave-status-dot.is-error {
  background: #f53f3f;
}

.weave-control-panel {
  width: 360px;
  max-width: calc(100vw - 32px);
  padding: 14px 16px;
}

.weave-control-head {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding-bottom: 10px;
  border-bottom: 1px solid var(--aiops-border-soft);
}

.weave-control-head strong {
  color: var(--aiops-text-1);
  font-size: 13px;
}

.weave-control-head span {
  color: var(--aiops-text-3);
  font-size: 11px;
  line-height: 1.55;
}

.weave-control-alert {
  margin-top: 10px;
}

.weave-control-spin {
  display: block;
  padding: 16px 0;
}

.weave-control-rows {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding-top: 12px;
}

.weave-control-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}

.weave-control-copy {
  display: flex;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
}

.weave-control-copy strong {
  color: var(--aiops-text-1);
  font-size: 12px;
  font-weight: 600;
}

.weave-control-copy small {
  color: var(--aiops-text-3);
  font-size: 11px;
  line-height: 1.5;
}

.weave-control-meta {
  padding-top: 8px;
  border-top: 1px solid var(--aiops-border-soft);
  color: var(--aiops-text-3);
  font-size: 11px;
}
</style>
