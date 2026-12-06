<template>
  <div class="task-log-viewer">
    <div class="log-toolbar">
      <a-space>
        <a-tag
          v-if="stepStatus"
          size="small"
        >{{ stepStatus }}</a-tag>
        <span class="log-count">{{ entries.length }} 条</span>
        <a-button
          size="mini"
          :loading="loading"
          @click="load"
        >
          刷新
        </a-button>
        <a-tag
          v-if="streaming"
          size="small"
          color="green"
        >实时</a-tag>
        <a-checkbox
          v-model="liveEnabled"
          size="small"
        >实时流</a-checkbox>
      </a-space>
    </div>
    <a-empty
      v-if="!loading && entries.length === 0"
      description="暂无日志（agent 执行后才产生；模拟执行不写日志流）"
    />
    <div
      v-else
      class="log-stream"
    >
      <div
        v-for="entry in entries"
        :key="`${entry.sequence}-${entry.stream}`"
        class="log-line"
        :class="`stream-${entry.stream}`"
      >
        <span class="log-seq">#{{ entry.sequence }}</span>
        <span class="log-stream-tag">{{ entry.stream }}</span>
        <span class="log-content">{{ entry.content }}</span>
        <a-tag
          v-if="entry.redacted"
          size="small"
          color="orange"
        >已脱敏</a-tag>
        <a-tag
          v-if="entry.truncated"
          size="small"
          color="gray"
        >截断</a-tag>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { Message } from '@arco-design/web-vue'
import { listTaskLogs, streamTaskLogs, type ExecutionLogEntry } from '@/api/execution-resources'

// SSE 实时流（W2a）：默认开启实时订阅，服务端在任务终态排空后主动关闭；
// 关闭实时流时回退手动刷新（REST 轮询语义已由 SSE 替代，契约 §日志流）。
const props = defineProps<{
  taskId: string
  stepId: string
  stepStatus?: string
}>()

const entries = ref<ExecutionLogEntry[]>([])
const loading = ref(false)
const liveEnabled = ref(true)
const streaming = ref(false)
let controller: AbortController | null = null
let streamGeneration = 0

function appendEntry(entry: ExecutionLogEntry) {
  // sequence 去重：重开流时整段重放，避免重复行。
  if (entries.value.some((e) => e.sequence === entry.sequence && e.stream === entry.stream)) {
    return
  }
  entries.value = [...entries.value, entry].sort((a, b) => a.sequence - b.sequence)
}

function stopStream() {
  streamGeneration += 1
  streaming.value = false
  if (controller) {
    controller.abort()
    controller = null
  }
}

async function startStream() {
  stopStream()
  if (!props.taskId || !props.stepId || !liveEnabled.value) {
    return
  }
  const generation = streamGeneration
  const ctrl = new AbortController()
  controller = ctrl
  streaming.value = true
  try {
    await streamTaskLogs(props.taskId, props.stepId, {
      signal: ctrl.signal,
      onEntry: (entry) => {
        if (generation === streamGeneration) appendEntry(entry)
      }
    })
  } catch {
    if (generation === streamGeneration && !ctrl.signal.aborted) {
      Message.warning('实时日志流中断，可点击刷新手动加载')
    }
  } finally {
    if (generation === streamGeneration) {
      streaming.value = false
    }
  }
}

async function load() {
  if (!props.taskId || !props.stepId) {
    return
  }
  loading.value = true
  try {
    const res = await listTaskLogs(props.taskId, props.stepId)
    entries.value = Array.isArray(res) ? res : []
  } catch {
    Message.error('加载日志失败')
    entries.value = []
  } finally {
    loading.value = false
  }
}

watch(liveEnabled, (enabled) => {
  if (enabled) {
    startStream()
  } else {
    stopStream()
  }
})

watch(() => [props.taskId, props.stepId], () => {
  entries.value = []
  if (liveEnabled.value) {
    startStream()
  } else {
    load()
  }
}, { immediate: true })

onBeforeUnmount(stopStream)
</script>

<style scoped>
.task-log-viewer {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.log-toolbar {
  display: flex;
  justify-content: flex-end;
}
.log-count {
  color: var(--color-text-3);
  font-size: 12px;
}
.log-stream {
  max-height: 420px;
  overflow-y: auto;
  background: var(--color-fill-1);
  border-radius: 4px;
  padding: 8px;
  font-family: monospace;
  font-size: 12px;
}
.log-line {
  display: flex;
  gap: 8px;
  align-items: baseline;
  padding: 2px 0;
  word-break: break-all;
}
.log-seq {
  color: var(--color-text-3);
  flex-shrink: 0;
}
.log-stream-tag {
  color: var(--color-text-3);
  flex-shrink: 0;
  width: 52px;
}
.stream-stderr .log-stream-tag,
.stream-stderr .log-content {
  color: rgb(var(--red-6));
}
.log-content {
  flex: 1;
  white-space: pre-wrap;
}
</style>
