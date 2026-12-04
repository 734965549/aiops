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
        <a-checkbox
          v-model="autoRefresh"
          size="small"
        >自动刷新</a-checkbox>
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
import { listTaskLogs, type ExecutionLogEntry } from '@/api/execution-resources'

// 契约登记：日志接口非实时流，自动刷新为 3s 轮询语义。
const props = defineProps<{
  taskId: string
  stepId: string
  stepStatus?: string
}>()

const entries = ref<ExecutionLogEntry[]>([])
const loading = ref(false)
const autoRefresh = ref(false)
let timer: ReturnType<typeof setInterval> | null = null

async function load() {
  if (!props.taskId || !props.stepId) {
    return
  }
  loading.value = true
  try {
    const res = await listTaskLogs(props.taskId, props.stepId)
    entries.value = Array.isArray(res) ? res : []
  } catch (err) {
    Message.error('加载日志失败')
    entries.value = []
  } finally {
    loading.value = false
  }
}

function syncTimer() {
  if (timer) {
    clearInterval(timer)
    timer = null
  }
  if (autoRefresh.value) {
    timer = setInterval(load, 3000)
  }
}

watch(autoRefresh, syncTimer)
watch(() => [props.taskId, props.stepId], () => {
  entries.value = []
  load()
}, { immediate: true })

onBeforeUnmount(() => {
  if (timer) {
    clearInterval(timer)
    timer = null
  }
})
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
