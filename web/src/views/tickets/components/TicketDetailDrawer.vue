<template>
  <a-drawer
    :visible="visible"
    :width="620"
    title="工单详情"
    @cancel="close"
  >
    <a-spin
      v-if="loading"
      style="width: 100%"
    />
    <div v-else-if="ticket">
      <div class="head">
        <h3>{{ ticket.title }}</h3>
        <div class="tags">
          <a-tag :color="statusColor(ticket.status)">{{ statusLabel(ticket.status) }}</a-tag>
          <a-tag :color="priorityColor(ticket.priority)">{{ priorityLabel(ticket.priority) }}</a-tag>
          <a-tag>{{ categoryLabel(ticket.category) }}</a-tag>
        </div>
      </div>
      <p class="desc">{{ ticket.description || '（无描述）' }}</p>
      <a-descriptions
        :column="2"
        size="small"
        class="meta"
      >
        <a-descriptions-item label="创建人">{{ ticket.creator_name || ticket.creator_id }}</a-descriptions-item>
        <a-descriptions-item label="负责人">{{ ticket.assignee_name || ticket.assignee_id || '-' }}</a-descriptions-item>
        <a-descriptions-item label="创建时间">{{ formatTime(ticket.created_at) }}</a-descriptions-item>
        <a-descriptions-item label="解决时间">{{ ticket.resolved_at ? formatTime(ticket.resolved_at) : '-' }}</a-descriptions-item>
      </a-descriptions>

      <div class="actions">
        <a-button
          v-for="next in nextStatuses(ticket.status)"
          :key="next"
          size="small"
          @click="doTransition(next)"
        >
          {{ transitionLabel(next) }}
        </a-button>
        <a-button
          v-if="ticket.status !== 'closed'"
          size="small"
          @click="assignVisible = true"
        >
          指派
        </a-button>
        <a-button
          size="small"
          :loading="summaryLoading"
          @click="generateSummary"
        >
          AI 摘要
        </a-button>
        <a-button
          size="small"
          :loading="postmortemLoading"
          @click="generatePostmortem"
        >
          AI 复盘
        </a-button>
      </div>
      <a-alert
        v-if="summaryText"
        class="summary-box"
        type="info"
      >
        <div class="summary-text">{{ summaryText }}</div>
      </a-alert>
      <a-alert
        v-if="postmortemText"
        class="summary-box"
        type="success"
      >
        <div class="postmortem-head">
          <span class="postmortem-title">AI 处理复盘（草稿，未入库）</span>
          <a-button
            size="mini"
            type="outline"
            @click="saveAsKnowledgeDraft"
          >
            存为知识库草稿
          </a-button>
        </div>
        <!-- 复用 ai-assistant 的 markdownLite 安全渲染：先转义再套最小标签，不注入原始 HTML -->
        <div class="summary-text" v-html="markdownLite(postmortemText)" />
      </a-alert>

      <a-divider orientation="left">关联对象</a-divider>
      <div class="links">
        <a-tag
          v-for="link in ticket.links || []"
          :key="link.object_type + link.object_id"
          closable
          class="link-tag"
          @close="removeLink(link)"
        >
          {{ link.object_type }} / {{ link.object_id }}
        </a-tag>
        <span
          v-if="!(ticket.links || []).length"
          class="empty"
        >暂无关联</span>
      </div>
      <div class="link-add">
        <a-select
          v-model="linkForm.object_type"
          style="width: 130px"
        >
          <a-option value="alert">告警</a-option>
          <a-option value="resource">资源</a-option>
          <a-option value="execution">执行任务</a-option>
          <a-option value="change">变更</a-option>
          <a-option value="incident">事件</a-option>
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

      <a-divider orientation="left">参与人 / 关注人</a-divider>
      <div class="links">
        <a-tag
          v-for="p in ticket.participants || []"
          :key="p.user_id + p.role"
          class="link-tag"
        >
          {{ p.display_name || p.user_id }}（{{ p.role === 'watcher' ? '关注' : '参与' }}）
        </a-tag>
        <span
          v-if="!(ticket.participants || []).length"
          class="empty"
        >暂无</span>
      </div>

      <a-divider orientation="left">附件</a-divider>
      <ticket-attachments
        :ticket-id="ticket.ticket_id"
        :closed="ticket.status === 'closed'"
      />

      <a-divider orientation="left">评论</a-divider>
      <div class="comments">
        <div
          v-for="c in ticket.comments || []"
          :key="c.comment_id"
          class="comment"
        >
          <div class="comment-meta">
            <strong>{{ c.author_name || c.author_id }}</strong>
            <span>{{ formatTime(c.created_at) }}</span>
          </div>
          <div class="comment-body">{{ c.content }}</div>
        </div>
        <span
          v-if="!(ticket.comments || []).length"
          class="empty"
        >暂无评论</span>
      </div>
      <div class="comment-input">
        <a-textarea
          v-model="commentText"
          :rows="2"
          placeholder="补充处理进展、结论或复盘记录"
        />
        <a-button
          type="primary"
          size="small"
          :disabled="!commentText.trim()"
          @click="submitComment"
        >
          评论
        </a-button>
      </div>
    </div>

    <a-modal
      v-model:visible="assignVisible"
      title="指派负责人"
      @before-ok="submitAssign"
    >
      <a-form :model="assignForm" layout="vertical">
        <a-form-item label="负责人用户 ID" required>
          <a-input
            v-model="assignForm.assignee_id"
            placeholder="iam 用户业务 ID"
          />
        </a-form-item>
        <a-form-item label="显示名（可选）">
          <a-input v-model="assignForm.assignee_name" />
        </a-form-item>
      </a-form>
    </a-modal>
  </a-drawer>
</template>

<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { Message } from '@arco-design/web-vue'
import {
  getTicket, transitionTicket, assignTicket, addTicketComment,
  addTicketLink, removeTicketLink, generateTicketSummary, generateTicketPostmortem, type Ticket
} from '@/api/ticket'
import { markdownLite } from '@/views/ai-assistant/composables/answerPresentation'
import TicketAttachments from './TicketAttachments.vue'

const props = defineProps<{ visible: boolean; ticketId: string }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'changed'): void
}>()

const ticket = ref<Ticket | null>(null)
const loading = ref(false)
const commentText = ref('')
const assignVisible = ref(false)
const assignForm = reactive({ assignee_id: '', assignee_name: '' })
const linkForm = reactive({ object_type: 'alert', object_id: '' })
const summaryText = ref('')
const summaryLoading = ref(false)
const postmortemText = ref('')
const postmortemLoading = ref(false)
const router = useRouter()

// 批次 X3：复盘内容经 sessionStorage 一次性传递给知识库新建编辑器——
// 内容最长约 800 字，放 URL query 会超限；存草稿是人工策划入口，
// 知识库页打开后读取并立即清除，不持久驻留。
const KNOWLEDGE_PREFILL_KEY = 'aiops.knowledge_prefill'

async function generatePostmortem() {
  if (!ticket.value) return
  postmortemLoading.value = true
  try {
    const res = await generateTicketPostmortem(ticket.value.ticket_id)
    postmortemText.value = res.postmortem
  } catch {
    /* 拦截器已提示。 */
  } finally {
    postmortemLoading.value = false
  }
}

function saveAsKnowledgeDraft() {
  if (!ticket.value || !postmortemText.value) return
  sessionStorage.setItem(KNOWLEDGE_PREFILL_KEY, JSON.stringify({
    title: `工单复盘：${ticket.value.title}`,
    content_md: postmortemText.value,
    category: '工单复盘',
    tags: ['postmortem', ticket.value.category].filter(Boolean)
  }))
  router.push({ path: '/knowledge', query: { prefill: '1' } })
}

async function generateSummary() {
  if (!ticket.value) return
  summaryLoading.value = true
  try {
    const res = await generateTicketSummary(ticket.value.ticket_id)
    summaryText.value = res.summary
  } catch {
    /* 拦截器已提示。 */
  } finally {
    summaryLoading.value = false
  }
}

async function load() {
  if (!props.ticketId) return
  loading.value = true
  try {
    ticket.value = await getTicket(props.ticketId)
  } catch {
    /* 错误已由拦截器提示。 */
  } finally {
    loading.value = false
  }
}

watch(() => [props.visible, props.ticketId], ([visible]) => {
  summaryText.value = ''
  postmortemText.value = ''
  if (visible) load()
})

function close() {
  emit('update:visible', false)
}

function nextStatuses(status: string): string[] {
  const table: Record<string, string[]> = {
    open: ['in_progress', 'closed'],
    in_progress: ['resolved', 'open'],
    resolved: ['in_progress', 'closed'],
    closed: []
  }
  return table[status] || []
}

function transitionLabel(s: string) {
  return { in_progress: '开始处理', resolved: '标记解决', closed: '关闭', open: '退回未开始' }[s] || s
}

async function doTransition(target: string) {
  if (!ticket.value) return
  try {
    await transitionTicket(ticket.value.ticket_id, target)
    Message.success('状态已流转')
    await load()
    emit('changed')
  } catch {
    /* 拦截器已提示。 */
  }
}

async function submitAssign() {
  if (!ticket.value || !assignForm.assignee_id.trim()) {
    Message.warning('请填写负责人用户 ID')
    return false
  }
  try {
    await assignTicket(ticket.value.ticket_id, assignForm.assignee_id.trim(), assignForm.assignee_name)
    Message.success('已指派')
    await load()
    emit('changed')
    return true
  } catch {
    return false
  }
}

async function submitComment() {
  if (!ticket.value || !commentText.value.trim()) return
  try {
    await addTicketComment(ticket.value.ticket_id, commentText.value.trim())
    commentText.value = ''
    await load()
  } catch {
    /* 拦截器已提示。 */
  }
}

async function addLink() {
  if (!ticket.value || !linkForm.object_id.trim()) {
    Message.warning('请填写对象业务 ID')
    return
  }
  try {
    await addTicketLink(ticket.value.ticket_id, linkForm.object_type, linkForm.object_id.trim())
    linkForm.object_id = ''
    await load()
  } catch {
    /* 拦截器已提示。 */
  }
}

async function removeLink(link: { object_type: string; object_id: string }) {
  if (!ticket.value) return
  try {
    await removeTicketLink(ticket.value.ticket_id, link.object_type, link.object_id)
    await load()
  } catch {
    /* 拦截器已提示。 */
  }
}

function statusLabel(s: string) {
  return { open: '未开始', in_progress: '处理中', resolved: '已解决', closed: '已关闭' }[s] || s
}

function statusColor(s: string) {
  return { open: 'gray', in_progress: 'blue', resolved: 'green', closed: 'purple' }[s] || 'gray'
}

function categoryLabel(c: string) {
  return { general: '通用', alert: '告警', change: '变更', incident: '事件', problem: '问题' }[c] || c
}

function priorityLabel(p: string) {
  return { critical: '紧急', high: '高', medium: '中', low: '低' }[p] || p
}

function priorityColor(p: string) {
  return { critical: 'red', high: 'orange', medium: 'blue', low: 'gray' }[p] || 'gray'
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
.comments {
  max-height: 240px;
  overflow-y: auto;
}
.comment {
  padding: 6px 0;
  border-bottom: 1px solid var(--color-border-1);
}
.comment-meta {
  display: flex;
  justify-content: space-between;
  color: var(--color-text-3);
  font-size: 12px;
}
.comment-body {
  margin-top: 4px;
  white-space: pre-wrap;
}
.postmortem-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 6px;
}

.postmortem-title {
  font-weight: 600;
  font-size: 12px;
}

.summary-box {
  margin-bottom: 8px;
}
.summary-text {
  white-space: pre-wrap;
}
.comment-input {
  display: flex;
  gap: 8px;
  margin-top: 8px;
  align-items: flex-end;
}
</style>
