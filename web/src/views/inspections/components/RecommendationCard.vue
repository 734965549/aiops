<template>
  <div class="solution-card">
    <div class="solution-head">
      <strong>{{ rec.title }}</strong>
      <a-tag
        size="small"
        :color="rec.status === 'dismissed' ? 'gray' : 'orange'"
      >
        {{ recStatusText(rec) }}
      </a-tag>
    </div>
    <div
      v-if="rec.reason"
      class="solution-line"
    >
      <span class="label">依据</span>{{ rec.reason }}
    </div>
    <div
      v-if="rec.suggested_action"
      class="solution-line"
    >
      <span class="label">动作</span>{{ rec.suggested_action }}
    </div>
    <div
      v-if="rec.steps?.length"
      class="solution-line"
    >
      <span class="label">步骤</span>
      <ol class="solution-steps">
        <li
          v-for="(step, i) in rec.steps"
          :key="i"
        >
          {{ step }}
        </li>
      </ol>
    </div>
    <div
      v-if="rec.impact"
      class="solution-line"
    >
      <span class="label">风险与影响</span>{{ rec.impact }}
    </div>
    <div
      v-if="rec.verification"
      class="solution-line"
    >
      <span class="label">验证方式</span>{{ rec.verification }}
    </div>
    <div
      v-if="rec.rollback"
      class="solution-line"
    >
      <span class="label">回滚方案</span>{{ rec.rollback }}
    </div>
    <div
      v-if="rec.expected_effect"
      class="solution-line"
    >
      <span class="label">预期效果</span>{{ rec.expected_effect }}
    </div>

    <div class="solution-links">
      <div class="link-row">
        <span class="label">关联预案</span>
        <a-select
          v-model="linkDraft.runbook_template_id"
          size="small"
          allow-search
          allow-clear
          placeholder="选择 Runbook 模板"
          :options="runbookOptions"
          style="width: 200px"
        />
        <span class="label">知识库</span>
        <a-select
          v-model="linkDraft.knowledge_document_id"
          size="small"
          allow-search
          allow-clear
          placeholder="选择知识库文档"
          :options="knowledgeOptions"
          style="width: 200px"
        />
        <a-button
          size="mini"
          :loading="linkSaving"
          @click="saveLinks"
        >
          保存关联
        </a-button>
      </div>
      <div
        v-if="rec.runbook_template_id || rec.knowledge_document_id"
        class="link-summary muted"
      >
        <span v-if="rec.runbook_template_id">已关联预案：{{ rec.runbook_template_id }}</span>
        <span v-if="rec.knowledge_document_id">已关联知识：{{ rec.knowledge_document_id }}</span>
      </div>
      <div class="effect-row">
        <span class="label">效果验证</span>
        <a-tag
          v-if="rec.effect_status"
          size="small"
          :color="effectColor(rec.effect_status)"
        >
          {{ effectLabel(rec.effect_status) }}
        </a-tag>
        <template v-if="canRecordEffect">
          <a-select
            v-model="effectDraft.status"
            size="small"
            style="width: 110px"
          >
            <a-option value="effective">
              有效
            </a-option>
            <a-option value="ineffective">
              无效
            </a-option>
            <a-option value="inconclusive">
              待观察
            </a-option>
          </a-select>
          <a-input
            v-model="effectDraft.note"
            size="small"
            placeholder="验证备注（可选）"
            :max-length="1000"
            style="width: 240px"
          />
          <a-button
            size="mini"
            :loading="effectSaving"
            @click="saveEffect"
          >
            记录效果
          </a-button>
        </template>
        <span
          v-else-if="!rec.effect_status"
          class="muted"
        >采纳或转执行后可回写效果</span>
      </div>
      <div
        v-if="rec.effect_note"
        class="effect-note muted"
      >
        备注：{{ rec.effect_note }}
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import { submitRecommendationEffect, updateRecommendationLinks, type Recommendation } from '@/api/inspection'
import { getApiError } from '@/api/request'

const props = defineProps<{
  rec: Recommendation
  runbookOptions: { label: string; value: string }[]
  knowledgeOptions: { label: string; value: string }[]
}>()

const emit = defineEmits<{ (e: 'saved'): void }>()

const linkDraft = reactive({ runbook_template_id: '', knowledge_document_id: '' })
const effectDraft = reactive<{ status: 'effective' | 'ineffective' | 'inconclusive'; note: string }>({
  status: 'effective',
  note: '',
})
const linkSaving = ref(false)
const effectSaving = ref(false)

watch(
  () => [props.rec.runbook_template_id, props.rec.knowledge_document_id] as const,
  ([runbookID, docID]) => {
    linkDraft.runbook_template_id = runbookID || ''
    linkDraft.knowledge_document_id = docID || ''
  },
  { immediate: true }
)

watch(
  () => [props.rec.effect_status, props.rec.effect_note] as const,
  ([status, note]) => {
    effectDraft.status = normalizeEffectStatus(status)
    effectDraft.note = note || ''
  },
  { immediate: true }
)

const canRecordEffect = computed(() => props.rec.status === 'accepted' || props.rec.status === 'execution_created')

async function saveLinks() {
  linkSaving.value = true
  try {
    await updateRecommendationLinks(props.rec.recommendation_id, {
      runbook_template_id: linkDraft.runbook_template_id || '',
      knowledge_document_id: linkDraft.knowledge_document_id || '',
    })
    Message.success('已保存关联')
    emit('saved')
  } catch (err) {
    Message.error(getApiError(err)?.message || '保存关联失败')
  } finally {
    linkSaving.value = false
  }
}

async function saveEffect() {
  effectSaving.value = true
  try {
    await submitRecommendationEffect(props.rec.recommendation_id, {
      status: effectDraft.status,
      note: effectDraft.note || '',
    })
    Message.success('已记录效果验证')
    emit('saved')
  } catch (err) {
    Message.error(getApiError(err)?.message || '记录效果失败')
  } finally {
    effectSaving.value = false
  }
}

function normalizeEffectStatus(status?: string): 'effective' | 'ineffective' | 'inconclusive' {
  if (status === 'effective' || status === 'ineffective' || status === 'inconclusive') return status
  return 'effective'
}

function recStatusText(rec: Recommendation): string {
  if (rec.status === 'execution_created') {
    if (rec.execution_status === 'success') return '执行成功'
    if (rec.execution_status === 'failed') return '执行失败'
    return '已转执行'
  }
  if (rec.status === 'dismissed') return '已忽略'
  if (rec.status === 'accepted') return '已采纳'
  return '待处理'
}

function effectLabel(status?: string): string {
  if (status === 'effective') return '有效'
  if (status === 'ineffective') return '无效'
  if (status === 'inconclusive') return '待观察'
  return status || ''
}

function effectColor(status?: string): string {
  if (status === 'effective') return 'green'
  if (status === 'ineffective') return 'red'
  return 'gray'
}
</script>

<style scoped>
.solution-card {
  border: 1px solid var(--color-border-2);
  border-radius: 4px;
  padding: 10px 12px;
  margin-bottom: 10px;
}

.solution-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 6px;
}

.solution-line {
  font-size: 12px;
  line-height: 1.6;
  color: var(--color-text-2);
  margin-bottom: 4px;
}

.solution-line .label {
  display: inline-block;
  min-width: 64px;
  color: var(--color-text-3);
  margin-right: 6px;
}

.solution-steps {
  margin: 0;
  padding-left: 18px;
}

.muted {
  font-size: 12px;
  color: var(--color-text-3);
}

.solution-links {
  margin-top: 8px;
  padding-top: 8px;
  border-top: 1px dashed var(--color-border-2);
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.link-row,
.effect-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--color-text-2);
}

.link-summary,
.effect-note {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
}
</style>
