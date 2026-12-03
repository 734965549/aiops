<template>
  <div class="quick-questions">
    <span class="quick-label">快捷问题</span>
    <a-button
      v-for="question in questions"
      :key="question"
      size="mini"
      type="outline"
      @click="emit('ask', question)"
    >
      {{ question }}
    </a-button>
  </div>
</template>

<script setup lang="ts">
defineProps<{
  questions: string[]
}>()

const emit = defineEmits<{
  (e: 'ask', question: string): void
}>()
</script>

<style scoped>
.quick-questions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}

.quick-label {
  color: var(--color-text-3);
  font-size: 11px;
}
</style>
