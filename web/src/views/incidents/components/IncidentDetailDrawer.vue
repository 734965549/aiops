<template>
  <a-drawer
    :visible="visible"
    :width="680"
    title="事件详情"
    @cancel="close"
  >
    <a-spin
      v-if="loading"
      style="width: 100%"
    />
    <div v-else-if="incident">
      <div class="head">
        <h3>{{ incident.title }}</h3>
        <div class="tags">
          <a-tag :color="statusColor(incident.status)">{{ statusLabel(incident.status) }}</a-tag>
          <a-tag :color="severityColor(incident.severity)">{{ incident.severity.toUpperCase() }}</a-tag>
        </div>
      </div>
      <p class="desc">{{ incident.summary || '（无摘要）' }}</p>
      <a-descriptions
        :column="2"
        size="small"
        class="meta"
      >
        <a-descriptions-item label="影响范围">{{ incident.impact_scope || '-' }}</a-descriptions-item>
        <a-descriptions-item label="负责人">{{ incident.commander_name || incident.commander_id || '-' }}</a-descriptions-item>
        <a-descriptions-item label="创建人">{{ incident.creator_name || incident.creator_id }}</a-descriptions-item>
        <a-descriptions-item label="创建时间">{{ formatTime(incident.created_at) }}</a-descriptions-item>
      </a-descriptions>

      <div
        v-if="incident.status !== 'postmortem'"
        class="actions"
      >
        <a-button
          v-for="next in nextStatuses(incident.status)"
          :key="next"
          size="small"
          @click="doTransition(next)"
        >
          {{ transitionLabel(next) }}
        </a-button>
        <a-button
          size="small"
          @click="rootCauseVisible = true"
        >
          记录根因
        </a-button>
        <a-button
          size="small"
          @click="resolutionVisible = true"
        >
          记录处置
        </a-button>
        <a-button
          v-if="incident.status === 'resolved'"
          size="small"
          type="primary"
          @click="postmortemVisible = true"
        >
          发布复盘
        </a-button>
      </div>

      <a-descriptions
        v-if="incident.root_cause || incident.resolution_summary"
        :column="1"
        size="small"
        class="meta"
      >
        <a-descriptions-item
          v-if="incident.root_cause"
          label="根因分析"
        >
          {{ incident.root_cause }}
        </a-descriptions-item>
        <a-descriptions-item
          v-if="incident.resolution_summary"
          label="处置过程"
        >
          {{ incident.resolution_summary }}
        </a-descriptions-item>
      </a-descriptions>

      <template v-if="incident.status === 'postmortem'">
        <a-divider orientation="left">复盘结论</a-divider>
        <p class="desc">{{ incident.postmortem_conclusion }}</p>
        <template v-if="incident.postmortem_action_items">
          <a-divider orientation="left">改进措施</a-divider>
          <p class="desc">{{ incident.postmortem_action_items }}</p>
        </template>
        <div class="actions">
          <a-button
            size="small"
            type="outline"
            :loading="draftLoading"
            @click="createKnowledgeDraft"
          >
            沉淀知识库草稿
          </a-button>
        </div>
      </template>

      <a-divider orientation="left">关联对象</a-divider>
      <div class="links">
        <a-tag
          v-for="link in incident.links || []"
          :key="link.object_type + link.object_id"
          closable
          class="link-tag"
          @close="removeLink(link)"
        >
          {{ link.object_type }} / {{ link.object_id }}
        </a-tag>
        <span
          v-if="!(incident.links || []).length"
          class="empty"
        >暂无关联</span>
      </div>
      <div
        v-if="incident.status !== 'postmortem'"
        class="link-add"
      >
        <a-select
          v-model="linkForm.object_type"
          style="width: 120px"
        >
          <a-option value="alert">告警</a-option>
          <a-option value="change">变更</a-option>
          <a-option value="execution">执行任务</a-option>
          <a-option value="ticket">工单</a-option>
        </a-select>
        <a-input
          v-model="linkForm.object_id"
          placeholder="对象业务 ID"
          style="width: 240px"
        />
        <a-button
          size="small"
          @click="addLink"
        >
          关联
        </a-button>
      </div>

      <a-divider orientation="left">时间线（事件 + 关联告警合并）</a-divider>
      <a-timeline class="timeline">
        <a-timeline-item
          v-for="(item, idx) in incident.timeline || []"
          :key="idx"
        >
          <div class="timeline-meta">
            <a-tag
              size="small"
              :color="item.source === 'incident' ? 'arcoblue' : 'orange'"
            >
              {{ item.source === 'incident' ? '事件' : '告警' }}
            </a-tag>
            <span class="timeline-type">{{ item.event_type }}</span>
            <span class="timeline-time">{{ formatTime(item.created_at) }}</span>
          </div>
          <div class="timeline-body">
            {{ item.message || item.event_type }}
            <span
              v-if="item.actor_name"
              class="timeline-actor"
            >— {{ item.actor_name }}</span>
          </div>
        </a-timeline-item>
      </a-timeline>
      <span
        v-if="!(incident.timeline || []).length"
        class="empty"
      >暂无时间线</span>
    </div>

    <a-modal
      v-model:visible="rootCauseVisible"
      title="记录根因分析"
      @before-ok="submitRootCause"
    >
      <a-textarea
        v-model="rootCauseText"
        :rows="5"
        placeholder="根因分析结论"
      />
    </a-modal>
    <a-modal
      v-model:visible="resolutionVisible"
      title="记录处置过程"
      @before-ok="submitResolution"
    >
      <a-textarea
        v-model="resolutionText"
        :rows="5"
        placeholder="处置过程与结果"
      />
    </a-modal>
    <a-modal
      v-model:visible="postmortemVisible"
      title="发布复盘"
      @before-ok="submitPostmortem"
    >
      <a-form :model="postmortemForm" layout="vertical">
        <a-form-item
          label="复盘结论"
          required
        >
          <a-textarea
            v-model="postmortemForm.conclusion"
            :rows="4"
            placeholder="事件结论、经验教训"
          />
        </a-form-item>
        <a-form-item label="改进措施">
          <a-textarea
            v-model="postmortemForm.action_items"
            :rows="3"
            placeholder="后续改进措施（每行一条）"
          />
        </a-form-item>
      </a-form>
    </a-modal>
  </a-drawer>
</template>

<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import { Message } from '@arco-design/web-vue'
import {
  getIncident, transitionIncident, recordIncidentRootCause, recordIncidentResolution,
  publishIncidentPostmortem, createIncidentKnowledgeDraft,
  addIncidentLink, removeIncidentLink, type Incident
} from '@/api/incident'

const props = defineProps<{ visible: boolean; incidentId: string }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'changed'): void
}>()

const incident = ref<Incident | null>(null)
const loading = ref(false)
const rootCauseVisible = ref(false)
const resolutionVisible = ref(false)
const postmortemVisible = ref(false)
const rootCauseText = ref('')
const resolutionText = ref('')
const draftLoading = ref(false)
const postmortemForm = reactive({ conclusion: '', action_items: '' })
const linkForm = reactive({ object_type: 'alert', object_id: '' })

async function load() {
  if (!props.incidentId) return
  loading.value = true
  try {
    incident.value = await getIncident(props.incidentId)
  } catch {
    /* 错误已由拦截器提示。 */
  } finally {
    loading.value = false
  }
}

watch(() => [props.visible, props.incidentId], ([visible]) => {
  if (visible) load()
})

function close() {
  emit('update:visible', false)
}

function nextStatuses(status: string): string[] {
  const table: Record<string, string[]> = {
    open: ['mitigating'],
    mitigating: ['resolved', 'open'],
    resolved: ['mitigating'],
    postmortem: []
  }
  return table[status] || []
}

function transitionLabel(s: string) {
  return { mitigating: '开始处置', resolved: '标记解决', open: '退回待处置' }[s] || s
}

async function doTransition(target: string) {
  if (!incident.value) return
  try {
    await transitionIncident(incident.value.incident_id, target)
    Message.success('状态已流转')
    await load()
    emit('changed')
  } catch {
    /* 拦截器已提示。 */
  }
}

async function submitRootCause() {
  if (!incident.value || !rootCauseText.value.trim()) {
    Message.warning('请填写根因内容')
    return false
  }
  try {
    await recordIncidentRootCause(incident.value.incident_id, rootCauseText.value.trim())
    rootCauseText.value = ''
    await load()
    return true
  } catch {
    return false
  }
}

async function submitResolution() {
  if (!incident.value || !resolutionText.value.trim()) {
    Message.warning('请填写处置内容')
    return false
  }
  try {
    await recordIncidentResolution(incident.value.incident_id, resolutionText.value.trim())
    resolutionText.value = ''
    await load()
    return true
  } catch {
    return false
  }
}

async function submitPostmortem() {
  if (!incident.value || !postmortemForm.conclusion.trim()) {
    Message.warning('请填写复盘结论')
    return false
  }
  try {
    await publishIncidentPostmortem(incident.value.incident_id, postmortemForm.conclusion.trim(), postmortemForm.action_items)
    Message.success('复盘已发布')
    await load()
    emit('changed')
    return true
  } catch {
    return false
  }
}

async function createKnowledgeDraft() {
  if (!incident.value) return
  draftLoading.value = true
  try {
    const res = await createIncidentKnowledgeDraft(incident.value.incident_id)
    Message.success('知识库草稿已创建：' + res.document_id)
    await load()
  } catch {
    /* 拦截器已提示。 */
  } finally {
    draftLoading.value = false
  }
}

async function addLink() {
  if (!incident.value || !linkForm.object_id.trim()) {
    Message.warning('请填写对象业务 ID')
    return
  }
  try {
    await addIncidentLink(incident.value.incident_id, linkForm.object_type, linkForm.object_id.trim())
    linkForm.object_id = ''
    await load()
  } catch {
    /* 拦截器已提示。 */
  }
}

async function removeLink(link: { object_type: string; object_id: string }) {
  if (!incident.value) return
  try {
    await removeIncidentLink(incident.value.incident_id, link.object_type, link.object_id)
    await load()
  } catch {
    /* 拦截器已提示。 */
  }
}

function statusLabel(s: string) {
  return { open: '待处置', mitigating: '处置中', resolved: '已解决', postmortem: '已复盘' }[s] || s
}

function statusColor(s: string) {
  return { open: 'red', mitigating: 'blue', resolved: 'green', postmortem: 'purple' }[s] || 'gray'
}

function severityColor(s: string) {
  return { p0: 'red', p1: 'orange', p2: 'gold', p3: 'blue', info: 'gray' }[s] || 'gray'
}

function formatTime(t: string) {
  return t ? new Date(t).toLocaleString() : '-'
}
</script>

<style scoped>
.head h3 {
  margin: 0 0 6px;
}
.tags {
  display: flex;
  gap: 6px;
  margin-bottom: 8px;
}
.desc {
  color: var(--color-text-2);
  white-space: pre-wrap;
}
.meta {
  margin-top: 8px;
}
.actions {
  display: flex;
  gap: 8px;
  margin: 12px 0;
  flex-wrap: wrap;
}
.links {
  display: flex;
  gap: 6px;
  flex-wrap: wrap;
}
.link-tag {
  margin-bottom: 4px;
}
.link-add {
  display: flex;
  gap: 6px;
  margin-top: 8px;
}
.empty {
  color: var(--color-text-3);
}
.timeline {
  margin-top: 8px;
}
.timeline-meta {
  display: flex;
  gap: 6px;
  align-items: center;
}
.timeline-type {
  font-size: 12px;
  color: var(--color-text-2);
}
.timeline-time {
  font-size: 12px;
  color: var(--color-text-3);
}
.timeline-body {
  margin-top: 2px;
  white-space: pre-wrap;
}
.timeline-actor {
  color: var(--color-text-3);
  font-size: 12px;
}
</style>
