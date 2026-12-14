<template>
  <div
    v-if="message"
    class="dimension-scope-note"
  >
    {{ message }}
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useDimensionContextStore } from '@/stores/dimensionContext'

// 维度适用范围诚实标注（adr-global-context-switcher 决策 3）：
// 激活的维度超出本区块支持范围时显式提示，禁止静默不筛也禁止伪造过滤。
const props = defineProps<{
  /** 本区块支持的维度集合；空数组表示完全不支持维度筛选 */
  supports: Array<'business_line' | 'environment' | 'cluster'>
  /** 部分适用场景的补充说明（如健康评分的事件输入不收窄） */
  partialNote?: string
}>()

const store = useDimensionContextStore()

const DIM_LABELS: Record<string, string> = {
  business_line: '业务线',
  environment: '环境',
  cluster: '集群'
}

const unsupported = computed(() => {
  const active: string[] = []
  if (store.businessLine) active.push('business_line')
  if (store.environment) active.push('environment')
  if (store.cluster) active.push('cluster')
  return active.filter((d) => !props.supports.includes(d as 'business_line' | 'environment' | 'cluster'))
})

const message = computed(() => {
  const parts: string[] = []
  if (unsupported.value.length > 0) {
    const labels = unsupported.value.map((d) => DIM_LABELS[d]).join('、')
    parts.push(`${labels}筛选不适用于本区块（该维度显示为未收窄数据）`)
  }
  if (props.partialNote && (store.businessLine || store.environment || store.cluster)) {
    parts.push(props.partialNote)
  }
  return parts.join('；')
})
</script>

<style scoped>
.dimension-scope-note {
  margin-bottom: 8px;
  padding: 4px 10px;
  font-size: 12px;
  line-height: 20px;
  color: var(--color-text-3);
  background: var(--color-fill-2);
  border-radius: 4px;
}
</style>
