<template>
  <div class="logs-tab">
    <div class="logs-toolbar">
      <a-radio-group
        v-model="window"
        type="button"
        size="small"
        @change="load"
      >
        <a-radio value="1h">1 小时</a-radio>
        <a-radio value="6h">6 小时</a-radio>
        <a-radio value="24h">24 小时</a-radio>
      </a-radio-group>
      <a-input-search
        v-model="keyword"
        class="logs-search"
        size="small"
        placeholder="关键词过滤"
        @search="load"
        @press-enter="load"
      />
      <a-button
        size="small"
        :loading="loading"
        @click="load"
      >
        刷新
      </a-button>
    </div>

    <a-spin
      :loading="loading"
      style="width: 100%"
    >
      <a-alert
        v-if="result?.degraded"
        type="warning"
        class="logs-alert"
      >
        {{ degradedText }}
      </a-alert>
      <template v-else>
        <a-alert
          v-if="result?.truncated_services"
          type="info"
          class="logs-alert"
        >
          应用观测服务名超过 3 个，仅查询前 3 个（口径见契约）。
        </a-alert>
        <a-alert
          v-if="result?.service_errors?.length"
          type="warning"
          class="logs-alert"
        >
          部分服务日志查询失败：{{ result.service_errors.map((e) => e.service).join('、') }}
        </a-alert>

        <div
          v-if="result && result.entries.length"
          class="log-list"
        >
          <div
            v-for="(entry, idx) in result.entries"
            :key="idx"
            class="log-row"
          >
            <span class="log-time">{{ formatTime(entry.timestamp) }}</span>
            <a-tag
              size="small"
              :color="levelColor(entry.level)"
              class="log-level"
            >{{ entry.level || '—' }}</a-tag>
            <span class="log-service">{{ entry.service }}</span>
            <span class="log-message">{{ entry.message }}</span>
          </div>
        </div>
        <a-empty
          v-else-if="!loading"
          description="窗口内暂无日志"
        />
      </template>
    </a-spin>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import type { ServiceLogsData } from '@/api/asset-resources'

// 批次 K6 提取共享面板：资源级/应用级日志 tab 数据形态与交互完全一致，
// 仅取数通道不同——以 loader 注入，避免两份 95% 重复实现漂移。
const props = defineProps<{
  loader: (params: { window: string; keyword?: string; limit?: number }) => Promise<ServiceLogsData>
}>()

const result = ref<ServiceLogsData | null>(null)
const loading = ref(false)
const window = ref('1h')
const keyword = ref('')

const degradedText = computed(() => {
  const map: Record<string, string> = {
    no_service_name: '未配置已验证的观测服务名（service.name），无法定位日志',
    no_logs_capable_account: '平台无启用且声明日志能力的观测账号',
    ambiguous_logs_account: '存在多个日志能力账号，按不猜测原则不做自动选择——请联系管理员明确接入口径',
    no_application: '资源归属应用缺失，无法解析日志'
  }
  return map[result.value?.reason || ''] || '日志暂不可查询'
})

function levelColor(level: string) {
  const lv = (level || '').toLowerCase()
  if (lv === 'error' || lv === 'fatal') return 'red'
  if (lv === 'warn' || lv === 'warning') return 'orange'
  if (lv === 'info') return 'arcoblue'
  return 'gray'
}

function formatTime(ts: number) {
  if (!ts) return '—'
  // 观测条目时间戳为秒级 Unix；兼容毫秒级输入。
  const ms = ts > 1e12 ? ts : ts * 1000
  return new Date(ms).toLocaleString()
}

async function load() {
  loading.value = true
  try {
    result.value = await props.loader({
      window: window.value,
      keyword: keyword.value || undefined,
      limit: 100
    })
  } catch {
    result.value = null
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<style scoped>
.logs-toolbar {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 12px;
}

.logs-search {
  flex: 1;
  max-width: 320px;
}

.logs-alert {
  margin-bottom: 10px;
}

.log-list {
  border: 1px solid var(--color-border-2);
  border-radius: 4px;
  max-height: 480px;
  overflow-y: auto;
}

.log-row {
  display: flex;
  align-items: baseline;
  gap: 8px;
  padding: 5px 10px;
  border-bottom: 1px solid var(--color-border-1);
  font-size: 12px;
}

.log-row:last-child {
  border-bottom: none;
}

.log-time {
  color: var(--color-text-4);
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}

.log-level {
  flex-shrink: 0;
}

.log-service {
  color: var(--color-text-3);
  white-space: nowrap;
  max-width: 160px;
  overflow: hidden;
  text-overflow: ellipsis;
}

.log-message {
  flex: 1;
  word-break: break-all;
  color: var(--color-text-1);
}
</style>
