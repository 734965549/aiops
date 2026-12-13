<template>
  <div class="knowledge-page">
    <div class="page-header">
      <div>
        <h2>知识库</h2>
        <p class="page-desc">人工策划的运维知识文档；published 文档按上下文关键字注入 AI 回答</p>
      </div>
      <a-button type="primary" @click="openEditor()">新建文档</a-button>
    </div>

    <div class="filter-bar">
      <a-input-search
        v-model="filters.keyword"
        placeholder="搜索标题/摘要/正文"
        style="width: 280px"
        @search="load"
      />
      <a-select v-model="filters.status" placeholder="状态" allow-clear style="width: 140px" @change="load">
        <a-option value="draft">draft</a-option>
        <a-option value="published">published</a-option>
        <a-option value="archived">archived</a-option>
      </a-select>
      <a-input v-model="filters.tag" placeholder="标签" style="width: 140px" @press-enter="load" />
      <a-select v-model="filters.category" placeholder="分类" allow-clear style="width: 150px" @change="load">
        <a-option v-for="cat in categories" :key="cat.name" :value="cat.name">{{ cat.name }}</a-option>
      </a-select>
      <a-button @click="load">查询</a-button>
    </div>

    <a-table
      :data="items"
      :loading="loading"
      :pagination="{ total, current: page, pageSize: pageSize, showTotal: true }"
      @page-change="onPageChange"
    >
      <template #columns>
        <a-table-column title="标题" data-index="title" :width="240">
          <template #cell="{ record }">
            <a-link @click="openEditor(record)">{{ record.title }}</a-link>
          </template>
        </a-table-column>
        <a-table-column title="状态" :width="110">
          <template #cell="{ record }">
            <a-tag :color="statusColor(record.status)">{{ record.status }}</a-tag>
          </template>
        </a-table-column>
        <a-table-column title="分类" :width="110">
          <template #cell="{ record }">
            <a-tag v-if="record.category" size="small" color="arcoblue">{{ record.category }}</a-tag>
            <span v-else class="uncategorized">未分类</span>
          </template>
        </a-table-column>
        <a-table-column title="反馈" :width="130">
          <template #cell="{ record }">
            <template v-if="record.status === 'published'">
              <a-button size="mini" type="text" :disabled="feedbackSubmitting" @click="onFeedback(record, true)">
                有用 {{ record.useful_count || 0 }}
              </a-button>
              <a-button size="mini" type="text" :disabled="feedbackSubmitting" @click="onFeedback(record, false)">
                无用 {{ record.not_useful_count || 0 }}
              </a-button>
            </template>
            <span v-else class="uncategorized">—</span>
          </template>
        </a-table-column>
        <a-table-column title="版本" data-index="current_version" :width="70" />
        <a-table-column title="标签" :width="180">
          <template #cell="{ record }">
            <a-tag v-for="t in record.tags" :key="t" size="small" style="margin-right: 4px">{{ t }}</a-tag>
          </template>
        </a-table-column>
        <a-table-column title="更新时间" :width="170">
          <template #cell="{ record }">{{ formatTime(record.updated_at) }}</template>
        </a-table-column>
        <a-table-column title="操作" :width="240">
          <template #cell="{ record }">
            <a-space>
              <a-button size="mini" @click="openVersions(record)">版本</a-button>
              <a-button v-if="record.status === 'draft'" size="mini" type="outline" status="success" @click="onTransition(record, 'published')">发布</a-button>
              <a-button v-if="record.status === 'published'" size="mini" type="outline" @click="onTransition(record, 'archived')">归档</a-button>
              <a-button v-if="record.status !== 'draft'" size="mini" type="outline" @click="onTransition(record, 'draft')">撤回</a-button>
            </a-space>
          </template>
        </a-table-column>
      </template>
    </a-table>

    <a-drawer v-model:visible="editorVisible" :width="720" :title="editing ? '编辑文档' : '新建文档'" unmount-on-close>
      <a-form :model="form" layout="vertical">
        <a-form-item label="标题" required>
          <a-input v-model="form.title" placeholder="如：数据库连接池耗尽处置手册" />
        </a-form-item>
        <a-form-item label="摘要">
          <a-input v-model="form.summary" placeholder="一句话说明（注入 AI prompt 时使用）" />
        </a-form-item>
        <a-form-item label="分类">
          <a-select v-model="form.category" placeholder="选择或输入新分类" allow-clear allow-create filterable>
            <a-option v-for="cat in categories" :key="cat.name" :value="cat.name">{{ cat.name }}</a-option>
          </a-select>
          <template #help>未分类可留空；输入新分类名保存时自动创建</template>
        </a-form-item>
        <a-form-item label="正文（Markdown）">
          <a-textarea v-model="form.content_md" :auto-size="{ minRows: 12, maxRows: 24 }" placeholder="# 处置步骤" />
        </a-form-item>
        <a-form-item label="标签（逗号分隔）">
          <a-input v-model="form.tagsText" placeholder="rds,incident" />
        </a-form-item>
        <a-form-item label="关联实体">
          <div class="entity-editor">
            <div v-for="(row, idx) in form.entities" :key="idx" class="entity-row">
              <a-select v-model="row.type" style="width: 150px" placeholder="类型">
                <a-option v-for="t in entityTypes" :key="t" :value="t">{{ t }}</a-option>
              </a-select>
              <a-input v-model="row.id" placeholder="实体业务 ID（如 alert_id / application_id）" class="entity-id-input" />
              <a-button size="mini" status="danger" type="text" @click="removeEntityRow(idx)">移除</a-button>
            </div>
            <a-button size="mini" type="outline" @click="addEntityRow">添加实体</a-button>
          </div>
          <template #help>
            类型 ∈ alert/service/application/incident/ticket；ID 为对应模块业务标识（告警详情 URL、资产详情等可复制）。published 后按实体关联注入 AI 上下文。
          </template>
        </a-form-item>
        <a-form-item label="变更说明">
          <a-input v-model="form.change_summary" placeholder="本次修改内容（记入版本历史）" />
        </a-form-item>
      </a-form>
      <template #footer>
        <a-button @click="editorVisible = false">取消</a-button>
        <a-button type="primary" :loading="saving" @click="onSave">保存</a-button>
      </template>
    </a-drawer>

    <a-drawer v-model:visible="versionsVisible" :width="560" title="版本历史" unmount-on-close>
      <a-timeline v-if="versions.length">
        <a-timeline-item v-for="v in versions" :key="v.version_id">
          <div class="version-item">
            <div class="version-head">
              <b>v{{ v.version }}</b>
              <span class="version-time">{{ formatTime(v.created_at) }}</span>
            </div>
            <div class="version-summary">{{ v.change_summary || '（无变更说明）' }}</div>
            <div class="version-title">{{ v.title }}</div>
          </div>
        </a-timeline-item>
      </a-timeline>
      <a-empty v-else description="暂无版本记录" />
    </a-drawer>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import {
  createKnowledgeCategory,
  createKnowledgeDocument,
  listKnowledgeCategories,
  listKnowledgeDocuments,
  listKnowledgeVersions,
  submitKnowledgeFeedback,
  transitionKnowledgeDocument,
  updateKnowledgeDocument,
  type KnowledgeCategory,
  type KnowledgeDocument,
  type KnowledgeEntityRef,
  type KnowledgeStatus,
  type KnowledgeVersion
} from '@/api/knowledge'
import { getApiError } from '@/api/request'
import { KNOWLEDGE_ENTITY_TYPES, normalizeEntityRows, rowsFromDocument } from './entityEditor'

const items = ref<KnowledgeDocument[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = 20
const loading = ref(false)
const filters = reactive({ keyword: '', status: '', tag: '', category: '' })
const categories = ref<KnowledgeCategory[]>([])
const feedbackSubmitting = ref(false)

const editorVisible = ref(false)
const editing = ref<KnowledgeDocument | null>(null)
const saving = ref(false)
const form = reactive({ title: '', summary: '', content_md: '', category: '', tagsText: '', change_summary: '', entities: [] as KnowledgeEntityRef[] })

// 实体类型闭集与后端 domain 校验一致（ops/knowledge-contract.md §2.1）。
const entityTypes = KNOWLEDGE_ENTITY_TYPES

function addEntityRow() {
  form.entities.push({ type: 'alert', id: '' })
}

function removeEntityRow(idx: number) {
  form.entities.splice(idx, 1)
}

const versionsVisible = ref(false)
const versions = ref<KnowledgeVersion[]>([])

function statusColor(s: string) {
  if (s === 'published') return 'green'
  if (s === 'archived') return 'gray'
  return 'orange'
}

function formatTime(t?: string) {
  if (!t) return '—'
  const d = new Date(t)
  return Number.isNaN(d.getTime()) ? t : d.toLocaleString()
}

async function load() {
  loading.value = true
  try {
    const res = await listKnowledgeDocuments({
      page: page.value,
      page_size: pageSize,
      keyword: filters.keyword.trim() || undefined,
      status: filters.status || undefined,
      tag: filters.tag.trim() || undefined,
      category: filters.category || undefined
    })
    items.value = res.items || []
    total.value = res.total || 0
  } catch (err) {
    Message.error(`加载知识库失败：${getApiError(err)}`)
  } finally {
    loading.value = false
  }
}

function onPageChange(p: number) {
  page.value = p
  load()
}

function openEditor(record?: KnowledgeDocument) {
  editing.value = record || null
  form.title = record?.title || ''
  form.summary = record?.summary || ''
  form.content_md = record?.content_md || ''
  form.category = record?.category || ''
  form.tagsText = (record?.tags || []).join(',')
  form.change_summary = ''
  form.entities = rowsFromDocument(record?.entities)
  editorVisible.value = true
}

function parseTags(): string[] {
  return form.tagsText.split(',').map((t) => t.trim()).filter(Boolean)
}

async function onSave() {
  if (!form.title.trim()) {
    Message.warning('标题必填')
    return
  }
  saving.value = true
  try {
    // 批次 W8a：输入的新分类名先创建（已存在则跳过——服务端对重名返 409，
    // 但仅在列表外的新名才触发创建，正常路径不会冲突；并发创建冲突由后端校验兜底报错）。
    const categoryName = form.category.trim()
    if (categoryName && !categories.value.some((cat) => cat.name === categoryName)) {
      await createKnowledgeCategory({ name: categoryName })
      loadCategories()
    }
    const input = {
      title: form.title.trim(),
      summary: form.summary.trim(),
      content_md: form.content_md,
      category: categoryName,
      tags: parseTags(),
      entities: normalizeEntityRows(form.entities),
      change_summary: form.change_summary.trim()
    }
    if (editing.value) {
      await updateKnowledgeDocument(editing.value.document_id, input)
      Message.success('文档已更新（版本 +1）')
    } else {
      await createKnowledgeDocument(input)
      Message.success('文档已创建（draft）')
    }
    editorVisible.value = false
    load()
  } catch (err) {
    Message.error(`保存失败：${getApiError(err)}`)
  } finally {
    saving.value = false
  }
}

async function onTransition(record: KnowledgeDocument, target: KnowledgeStatus) {
  try {
    await transitionKnowledgeDocument(record.document_id, target)
    Message.success(`已迁移到 ${target}`)
    load()
  } catch (err) {
    Message.error(`状态迁移失败：${getApiError(err)}`)
  }
}

async function openVersions(record: KnowledgeDocument) {
  versionsVisible.value = true
  versions.value = []
  try {
    versions.value = await listKnowledgeVersions(record.document_id)
  } catch (err) {
    Message.error(`加载版本失败：${getApiError(err)}`)
  }
}

// 批次 W8a：有效性反馈——契约口径为群体计数无用户级去重，前端不做防重复伪装。
async function onFeedback(record: KnowledgeDocument, useful: boolean) {
  feedbackSubmitting.value = true
  try {
    await submitKnowledgeFeedback(record.document_id, useful)
    Message.success(useful ? '已记录"有用"反馈' : '已记录"无用"反馈')
    load()
  } catch (err) {
    Message.error(`反馈失败：${getApiError(err)}`)
  } finally {
    feedbackSubmitting.value = false
  }
}

async function loadCategories() {
  try {
    const res = await listKnowledgeCategories(true)
    categories.value = res.items || []
  } catch {
    categories.value = []
  }
}

// 批次 X3：工单详情「存为知识库草稿」经 sessionStorage 一次性传递预填——
// 读取后立即清除并打开新建编辑器，是否入库仍由人在编辑器中决定（人工策划原则）。
const KNOWLEDGE_PREFILL_KEY = 'aiops.knowledge_prefill'

function applyPrefill() {
  const raw = sessionStorage.getItem(KNOWLEDGE_PREFILL_KEY)
  if (!raw) return
  sessionStorage.removeItem(KNOWLEDGE_PREFILL_KEY)
  try {
    const prefill = JSON.parse(raw) as { title?: string; content_md?: string; category?: string; tags?: string[] }
    openEditor()
    form.title = prefill.title || ''
    form.content_md = prefill.content_md || ''
    form.category = prefill.category || ''
    form.tagsText = (prefill.tags || []).join(',')
  } catch {
    /* 预填损坏时静默忽略，正常进入知识库。 */
  }
}

onMounted(() => {
  load()
  loadCategories()
  applyPrefill()
})
</script>

<style scoped>
.knowledge-page { padding: 16px; }
.page-header { display: flex; justify-content: space-between; align-items: flex-start; margin-bottom: 16px; }
.page-header h2 { margin: 0 0 4px; }
.page-desc { color: var(--color-text-3); font-size: 13px; margin: 0; }
.filter-bar { display: flex; gap: 8px; margin-bottom: 12px; }
.version-item { padding-bottom: 4px; }
.version-head { display: flex; gap: 8px; align-items: center; }
.version-time { color: var(--color-text-3); font-size: 12px; }
.version-summary { color: var(--color-text-2); font-size: 13px; margin-top: 2px; }
.version-title { color: var(--color-text-3); font-size: 12px; margin-top: 2px; }
.uncategorized { color: var(--color-text-3); font-size: 12px; }

.entity-editor {
  width: 100%;
}
.entity-row {
  display: flex;
  gap: 8px;
  margin-bottom: 8px;
  align-items: center;
}
.entity-id-input {
  flex: 1;
}
</style>
