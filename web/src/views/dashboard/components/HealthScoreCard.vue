<template>
  <a-card
    class="health-score-card"
    :bordered="false"
  >
    <div class="score-main">
      <template v-if="scoreDegraded">
        <span class="score-value score-value--degraded">—</span>
        <div class="score-meta">
          <span class="score-label">健康评分</span>
          <a-tag color="orange" size="small">评分输入降级，暂不可评</a-tag>
        </div>
      </template>
      <template v-else>
        <span
          class="score-value"
          :class="`score-value--${level}`"
        >{{ score }}</span>
        <div class="score-meta">
          <span class="score-label">健康评分</span>
          <a-tag
            :color="levelColor"
            size="small"
          >{{ levelText }}</a-tag>
        </div>
      </template>
    </div>
    <div class="score-hint">
      确定性规则：活跃告警与开放事件按级别扣分（口径见契约）
    </div>
  </a-card>
</template>

<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{
  score: number
  scoreDegraded: boolean
}>()

const level = computed(() => {
  if (props.score >= 90) return 'good'
  if (props.score >= 70) return 'fair'
  return 'poor'
})

const levelText = computed(() => ({ good: '健康', fair: '关注', poor: '风险' }[level.value]))
const levelColor = computed(() => ({ good: 'green', fair: 'orange', poor: 'red' }[level.value]))
</script>

<style scoped>
.health-score-card {
  height: 100%;
}

.score-main {
  display: flex;
  align-items: center;
  gap: 14px;
}

.score-value {
  font-size: 40px;
  font-weight: 700;
  line-height: 1;
  font-variant-numeric: tabular-nums;
}

.score-value--good {
  color: rgb(var(--green-6));
}

.score-value--fair {
  color: rgb(var(--orange-6));
}

.score-value--poor {
  color: rgb(var(--red-6));
}

.score-value--degraded {
  color: var(--color-text-4);
}

.score-meta {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.score-label {
  font-size: 13px;
  color: var(--color-text-3);
}

.score-hint {
  margin-top: 10px;
  font-size: 12px;
  color: var(--color-text-4);
}
</style>
