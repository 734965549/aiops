<template>
  <a-tooltip
    v-if="source"
    :content="source.tooltip"
    mini
  >
    <a-tag size="small" :color="source.color" class="recommendation-source-tag">
      {{ source.label }}
    </a-tag>
  </a-tooltip>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { RecommendationItem } from '@/api/ai'

const props = defineProps<{ item?: RecommendationItem }>()

const source = computed(() => {
  const item = props.item
  if (!item) return null
  const sourceID = item.source_id || 'unknown'
  switch (item.source_type) {
    case 'platform_rule':
      return { label: '平台规则', tooltip: `来源：平台诊断规则 ${sourceID}`, color: 'arcoblue' }
    case 'evidence':
      return { label: '证据', tooltip: `来源：本次证据 ${sourceID}`, color: 'green' }
    case 'knowledge_item':
      return { label: '知识', tooltip: `来源：知识条目 ${sourceID}`, color: 'purple' }
    case 'general_practice':
      return { label: '通用实践', tooltip: '来源：通用运维实践（未标注可核验证据或知识条目）', color: 'gray' }
    default:
      return null
  }
})
</script>

<style scoped>
.recommendation-source-tag {
  margin-left: 6px;
}
</style>
