<template>
  <a-alert
    type="success"
    class="ai-result"
  >
    <div v-if="result.analysis_window"><strong>分析时段：</strong>{{ result.analysis_window.label }}<small v-if="result.analysis_window.note">（{{ result.analysis_window.note }}）</small></div>
    <div v-if="result.evidence_notes?.length"><strong>取证说明：</strong>{{ result.evidence_notes.join('；') }}</div>
    <div><strong>风险等级：</strong>{{ result.risk_level }}</div>
    <div><strong>摘要：</strong>{{ result.summary }}</div>
    <div v-if="result.recommendations?.length">
      <strong>建议：</strong>
      <ul>
        <li
          v-for="(r, i) in result.recommendations"
          :key="i"
        >
          {{ r }}
          <RecommendationSourceTag :item="result.recommendation_items?.[i]" />
        </li>
      </ul>
    </div>
    <template v-if="result.diagnosis">
      <DiagnosisSection
        :diagnosis="result.diagnosis"
        @open-evidence="openEvidence"
      />
      <AnswerEvidenceGaps
        :diagnosis="result.diagnosis"
        @open-evidence="openEvidence"
      />
      <RootCauseConfirmPanel
        v-if="alertId"
        :alert-id="alertId"
        :diagnosis="result.diagnosis"
      />
    </template>
    <div v-if="result.analysis" class="analysis-meta">
      <strong>生成与追踪：</strong>
      模型 {{ result.analysis.provider_id || '未记录' }}；Prompt {{ result.analysis.prompt_version || '未记录' }}；trace_id {{ result.analysis.trace_id || '未记录' }}
    </div>
    <div v-if="result.references?.length">
      <strong>证据来源：</strong>
      <ul>
        <li
          v-for="(r, i) in result.references"
          :key="i"
        >
          {{ r }}
        </li>
      </ul>
    </div>
    <EvidenceDrawer
      v-model:visible="evidenceDrawerVisible"
      v-model:evidence-id="evidenceDrawerId"
    />
  </a-alert>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import type { AnalyzeAlertResult } from '@/api/ai'
import RecommendationSourceTag from '@/components/RecommendationSourceTag.vue'
import DiagnosisSection from '@/components/DiagnosisSection.vue'
import AnswerEvidenceGaps from '@/components/AnswerEvidenceGaps.vue'
import EvidenceDrawer from '@/components/EvidenceDrawer.vue'
import RootCauseConfirmPanel from '@/components/RootCauseConfirmPanel.vue'

defineProps<{ result: AnalyzeAlertResult; alertId?: string }>()

// 证据抽屉：点击事实/根因/推断中的 ev-* 证据 ID 打开公共证据详情
// （ops/cloud-observability-contract.md §5.5 公共证据 API，非会话scoped）。
const evidenceDrawerVisible = ref(false)
const evidenceDrawerId = ref('')

function openEvidence(evidenceId: string) {
  if (!evidenceId) return
  evidenceDrawerId.value = evidenceId
  evidenceDrawerVisible.value = true
}
</script>

<style scoped lang="scss">
.ai-result {
  margin-top: 12px;
}

.analysis-meta {
  margin-top: 6px;
  color: var(--color-text-3);
  font-size: 12px;
  word-break: break-all;
}
</style>
