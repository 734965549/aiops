<template>
  <span>
    <template
      v-for="(seg, index) in segments"
      :key="index"
    >
      <a-link
        v-if="seg.evidenceId"
        class="evidence-ref-link"
        @click="emit('open', seg.evidenceId)"
      >{{ seg.text }}</a-link>
      <span v-else>{{ seg.text }}</span>
    </template>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'

// ev-<uuid> 证据 ID 识别：与后端 `"ev-" + uuid.NewString()` 生成口径一致。
// 自由文本中的证据引用（如「规则名（ev-xxx）」）据此拆段，证据 ID 渲染为可点击链接。
const EVIDENCE_ID_PATTERN = /ev-[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}/g

const props = defineProps<{
  text: string
}>()

const emit = defineEmits<{
  (e: 'open', evidenceId: string): void
}>()

interface Segment {
  text: string
  evidenceId?: string
}

const segments = computed<Segment[]>(() => {
  const text = props.text ?? ''
  const out: Segment[] = []
  let last = 0
  for (const match of text.matchAll(EVIDENCE_ID_PATTERN)) {
    const index = match.index ?? 0
    if (index > last) out.push({ text: text.slice(last, index) })
    out.push({ text: match[0], evidenceId: match[0] })
    last = index + match[0].length
  }
  if (last < text.length) out.push({ text: text.slice(last) })
  if (!out.length) out.push({ text })
  return out
})
</script>

<style scoped>
.evidence-ref-link {
  font-size: inherit;
  font-family: var(--font-family-mono, monospace);
}
</style>
