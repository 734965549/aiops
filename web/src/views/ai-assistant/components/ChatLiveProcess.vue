<template>
  <div
    v-if="sending && ((liveTools?.length ?? 0) > 0 || !!liveThinking)"
    class="live-process"
  >
    <div
      v-if="liveTools?.length"
      class="live-tools"
    >
      <div
        v-for="(tool, index) in liveTools"
        :key="`${tool.tool_code}-${index}`"
        class="live-tool-row"
      >
        <span
          class="live-tool-dot"
          :class="`is-${tool.status || 'ok'}`"
        />
        <span class="live-tool-name">{{ toolLabel(tool.tool_code) }}</span>
        <span
          class="live-tool-status"
          :class="{ 'is-bad': !!tool.status && tool.status !== 'ok' }"
        >
          {{ toolStatusLabel(tool.status) }}
        </span>
        <span
          v-if="tool.status !== 'ok' && tool.reason"
          class="live-tool-reason"
        >
          {{ toolReasonLabel(tool.reason) }}
        </span>
      </div>
    </div>
    <div
      v-if="liveThinking"
      class="live-thinking"
    >
      <button
        type="button"
        class="live-thinking-head"
        @click="thinkingOpen = !thinkingOpen"
      >
        <span>思考过程{{ stage === 'generating' ? '（已折叠）' : '' }}</span>
        <span class="live-thinking-meta">{{ thinkingChars }} 字</span>
      </button>
      <div
        v-show="thinkingOpen"
        ref="thinkingBody"
        class="live-thinking-body"
      >
        {{ liveThinking }}
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
// 生成中实时过程（工具调用逐条状态 + 思考过程折叠面板），自 ChatPanel 抽取以控制文件规模。
import { computed, nextTick, ref, watch } from 'vue'
import type { ChatToolCall } from '@/api/ai'
import type { ChatStage } from '../composables/chatSessionState'
import { toolLabel, toolReasonLabel, toolStatusLabel } from '../toolReason'

const props = withDefaults(
  defineProps<{
    sending?: boolean
    stage?: ChatStage
    liveTools?: ChatToolCall[]
    liveThinking?: string
  }>(),
  { sending: false, stage: 'idle', liveTools: () => [], liveThinking: '' }
)

// 实时思考过程：思考阶段默认展开，进入回答生成阶段自动折叠；有新增量时自动滚到底部。
const thinkingOpen = ref(true)
const thinkingBody = ref<HTMLElement | null>(null)
const thinkingChars = computed(() => Array.from(props.liveThinking ?? '').length)

watch(
  () => props.stage,
  (value) => {
    if (value === 'generating') thinkingOpen.value = false
    else if (value === 'thinking' || value === 'querying_tools') thinkingOpen.value = true
  }
)

watch(
  () => props.liveThinking,
  async () => {
    if (!thinkingOpen.value) return
    await nextTick()
    const el = thinkingBody.value
    if (el) el.scrollTop = el.scrollHeight
  }
)
</script>

<style scoped>
.live-process {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 8px 10px;
  border: 1px solid rgba(81, 102, 63, 0.14);
  border-radius: var(--radius-sm);
  background: rgba(255, 255, 255, 0.6);
  font-size: 12px;
}

.live-tools {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.live-tool-row {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.live-tool-dot {
  flex: none;
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: #7d9c5c;
}

.live-tool-dot.is-skipped {
  background: #d4a017;
}

.live-tool-dot.is-denied,
.live-tool-dot.is-error {
  background: #b4483f;
}

.live-tool-name {
  color: var(--color-text-1);
  flex: none;
}

.live-tool-status {
  color: var(--color-text-3);
  flex: none;
}

.live-tool-status.is-bad {
  color: #b4483f;
}

.live-tool-reason {
  color: var(--color-text-3);
  font-size: 11px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.live-thinking {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.live-thinking-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  width: 100%;
  padding: 0;
  border: none;
  background: transparent;
  color: var(--color-text-2);
  font-size: 11px;
  cursor: pointer;
  text-align: left;
}

.live-thinking-meta {
  color: var(--color-text-3);
}

.live-thinking-body {
  max-height: 160px;
  overflow-y: auto;
  padding: 6px 8px;
  border-radius: 4px;
  background: rgba(81, 102, 63, 0.06);
  color: var(--color-text-2);
  font-size: 11px;
  line-height: 1.6;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
