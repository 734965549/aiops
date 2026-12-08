<template>
  <a-card
    class="ai-focus-card"
    :bordered="false"
  >
    <template #title>
      <span class="focus-title">AI 今日重点风险</span>
      <a-tag
        v-if="result && result.cached"
        size="small"
        class="cache-tag"
      >缓存</a-tag>
    </template>
    <template #extra>
      <a-link
        :disabled="loading"
        @click="$emit('refresh')"
      >刷新</a-link>
    </template>

    <a-spin
      :loading="loading"
      style="width: 100%"
    >
      <template v-if="!result">
        <a-empty description="尚未生成风险分析" />
      </template>
      <template v-else-if="result.degraded">
        <a-alert type="warning">
          {{ degradedText }}
        </a-alert>
      </template>
      <a-empty
        v-else-if="result.items.length === 0"
        description="当前无突出风险，平台运行平稳"
      />
      <div
        v-for="(item, idx) in result.items"
        v-else
        :key="idx"
        class="focus-item"
      >
        <div class="focus-item-head">
          <a-tag
            size="small"
            :color="severityColor(item.severity)"
          >{{ severityText(item.severity) }}</a-tag>
          <span class="focus-item-title">{{ item.title }}</span>
          <a-link
            v-if="item.link"
            class="focus-item-link"
            @click="$emit('navigate', item.link)"
          >处理</a-link>
        </div>
        <div class="focus-item-body">
          <div class="focus-line">
            <span class="focus-label">依据</span>{{ item.rationale }}
          </div>
          <div class="focus-line">
            <span class="focus-label">建议</span>{{ item.suggested_action }}
          </div>
        </div>
      </div>
    </a-spin>
    <div
      v-if="result && !result.degraded"
      class="focus-footer"
    >
      生成于 {{ generatedAt }} · AI 建议性内容，不构成事实证据
    </div>
  </a-card>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { AIFocusResult } from '@/api/dashboard'

const props = defineProps<{
  result: AIFocusResult | null
  loading: boolean
}>()

defineEmits<{
  (e: 'navigate', path: string): void
  (e: 'refresh'): void
}>()

const degradedText = computed(() => {
  const reasonMap: Record<string, string> = {
    no_enabled_chat_model: '无可用 AI 模型，风险分析暂不可用',
    input_collection_failed: '平台数据采集失败，暂不可分析',
    model_call_failed: 'AI 模型调用失败，请稍后重试',
    output_parse_failed: 'AI 输出解析失败，请稍后重试',
    service_disabled: '风险分析服务未启用'
  }
  return reasonMap[props.result?.reason || ''] || '风险分析暂不可用'
})

const generatedAt = computed(() => {
  if (!props.result?.generated_at) return ''
  const d = new Date(props.result.generated_at)
  return Number.isNaN(d.getTime()) ? '' : d.toLocaleString()
})

function severityColor(severity: string) {
  if (severity === 'high') return 'red'
  if (severity === 'medium') return 'orange'
  return 'blue'
}

function severityText(severity: string) {
  if (severity === 'high') return '高'
  if (severity === 'medium') return '中'
  return '低'
}
</script>

<style scoped>
.focus-title {
  font-size: 14px;
}

.cache-tag {
  margin-left: 8px;
}

.focus-item {
  padding: 8px 0;
  border-bottom: 1px solid var(--color-border-1);
}

.focus-item:last-of-type {
  border-bottom: none;
}

.focus-item-head {
  display: flex;
  align-items: center;
  gap: 8px;
}

.focus-item-title {
  flex: 1;
  font-weight: 600;
  font-size: 13px;
}

.focus-item-body {
  margin-top: 6px;
  padding-left: 4px;
}

.focus-line {
  font-size: 12px;
  color: var(--color-text-2);
  line-height: 1.7;
}

.focus-label {
  display: inline-block;
  margin-right: 6px;
  color: var(--color-text-4);
}

.focus-footer {
  margin-top: 10px;
  font-size: 12px;
  color: var(--color-text-4);
}
</style>
