<template>
  <template v-if="diagnosis">
    <section class="answer-section diagnosis-root">
      <h4>诊断结论</h4>
      <p>
        <a-tag :color="rootCauseStatusColor(diagnosis.root_cause.status)">
          {{ rootCauseStatusLabel(diagnosis.root_cause.status) }}
        </a-tag>
        {{ diagnosis.root_cause.statement }}
      </p>
      <small v-if="diagnosis.root_cause.evidence_ids.length">
        证据：<template
          v-for="(id, index) in diagnosis.root_cause.evidence_ids"
          :key="id"
        ><a-link
          class="evidence-id-link"
          @click="openEvidence(id)"
        >{{ id }}</a-link><span v-if="index < diagnosis.root_cause.evidence_ids.length - 1">、</span></template>
      </small>
    </section>

    <section
      v-if="diagnosis.facts.length"
      class="answer-section"
    >
      <h4>已确认事实</h4>
      <ul>
        <li
          v-for="(fact, index) in diagnosis.facts"
          :key="`diagnosis-fact-${index}`"
        >
          {{ fact.statement }}
          <small v-if="fact.evidence_id" class="diagnosis-ref">
            <a-link
              class="evidence-id-link"
              @click="openEvidence(fact.evidence_id!)"
            >{{ fact.evidence_id }}</a-link>{{ fact.pointer || '' }}
          </small>
        </li>
      </ul>
    </section>

    <section class="answer-section">
      <h4>分析推断与置信度</h4>
      <ul v-if="diagnosis.inferences?.length">
        <li v-for="(item, index) in diagnosis.inferences" :key="`inference-${index}`">
          {{ item.statement }} <small>（置信度 {{ item.confidence }}）</small>
          <small v-for="anchor in item.evidence" :key="anchor.evidence_id + anchor.pointer" class="diagnosis-ref">
            <a-link class="evidence-id-link" @click="openEvidence(anchor.evidence_id)">{{ anchor.evidence_id }}</a-link>{{ anchor.pointer || '' }}
          </small>
        </li>
      </ul>
      <div v-else class="inference-empty">本轮没有可核验推断</div>
    </section>

    <section
      v-if="diagnosis.hypotheses.length"
      class="answer-section answer-uncertainty"
    >
      <h4>待验证假设</h4>
      <ul>
        <li
          v-for="hypothesis in diagnosis.hypotheses"
          :key="hypothesis.code"
        >
          {{ hypothesis.statement }}（缺少：{{ hypothesis.missing_evidence.join('、') || '待补证据' }}）
        </li>
      </ul>
    </section>
  </template>
</template>

<script setup lang="ts">
import type { ChatDiagnosis } from '@/api/ai'
import { rootCauseStatusColor, rootCauseStatusLabel } from './diagnosisPresentation'

// 诊断四分类展示（事实/推断/假设/根因），AI 助手 AnswerCard 与告警 AI 分析弹窗共用；
// 证据 ID 点击经 open-evidence 抛出，由使用方决定打开证据抽屉或其他交互。
defineProps<{
  diagnosis: ChatDiagnosis
}>()

const emit = defineEmits<{ (e: 'open-evidence', evidenceId: string): void }>()

function openEvidence(evidenceId: string) {
  if (!evidenceId) return
  emit('open-evidence', evidenceId)
}
</script>

<style scoped>
.answer-section h4 {
  margin: 0 0 4px;
  font-size: 12px;
  font-weight: 600;
  color: var(--color-text-2);
  letter-spacing: 0.02em;
}

.answer-section p {
  margin: 0;
  font-size: 13px;
  line-height: 1.65;
  color: var(--color-text-1);
  white-space: pre-wrap;
}

.answer-section ul {
  margin: 0;
  padding-left: 18px;
  font-size: 13px;
  line-height: 1.7;
  color: var(--color-text-1);
}

.answer-section {
  margin-bottom: 8px;
}

.answer-uncertainty {
  padding: 8px 10px;
  border-radius: var(--radius-sm);
  background: rgba(255, 196, 105, 0.12);
}

.answer-uncertainty h4 {
  color: #97661b;
}

.answer-uncertainty ul {
  color: #7d5a1f;
}

.diagnosis-ref {
  display: block;
  color: var(--color-text-3);
  font-size: 11px;
}

.evidence-id-link {
  font-size: 11px;
  font-family: var(--font-family-mono, monospace);
}

.inference-empty {
  color: var(--color-text-3);
  font-size: 12px;
}
</style>
