<template>
  <div class="rc-confirm-panel">
    <div class="rc-confirm-head">
      <strong>人工根因确认</strong>
      <a-button
        v-if="diagnosis"
        size="mini"
        type="outline"
        :loading="confirming"
        @click="openConfirm"
      >
        确认当前根因
      </a-button>
    </div>
    <div class="rc-confirm-hint">
      人工确认独立于诊断自动分类（undetermined/suspected/confirmed），不回写状态机；确认记录为快照语义。
    </div>
    <a-spin
      :loading="loading"
      class="rc-confirm-spin"
    >
      <div
        v-if="items.length === 0"
        class="rc-confirm-empty"
      >
        尚无人工确认记录
      </div>
      <ul v-else>
        <li
          v-for="item in items"
          :key="item.confirmation_id"
          class="rc-confirm-item"
        >
          <div class="rc-confirm-line">
            <a-tag
              :color="item.status === 'active' ? 'green' : 'gray'"
              size="small"
            >
              {{ item.status === 'active' ? '有效' : '已撤销' }}
            </a-tag>
            <span class="rc-confirm-code">{{ item.root_cause_code || '（无分类码）' }}</span>
            <span class="rc-confirm-meta">
              {{ item.confirmed_by_name || item.confirmed_by }} 确认于 {{ formatTime(item.confirmed_at) }}
            </span>
            <a-button
              v-if="item.status === 'active'"
              size="mini"
              status="danger"
              type="text"
              :loading="revokingId === item.confirmation_id"
              @click="onRevoke(item)"
            >
              撤销
            </a-button>
          </div>
          <div
            v-if="item.root_cause_statement"
            class="rc-confirm-statement"
          >
            {{ item.root_cause_statement }}
          </div>
          <div
            v-if="item.note"
            class="rc-confirm-note"
          >
            备注：{{ item.note }}
          </div>
        </li>
      </ul>
    </a-spin>

    <a-modal
      v-model:visible="confirmVisible"
      title="确认根因"
      :width="520"
      @ok="submitConfirm"
    >
      <a-form :model="form" layout="vertical">
        <a-form-item label="根因分类码">
          <a-input
            v-model="form.code"
            placeholder="默认取当前诊断分类码，可修改"
          />
        </a-form-item>
        <a-form-item label="根因陈述快照">
          <a-textarea
            v-model="form.statement"
            :auto-size="{ minRows: 2, maxRows: 5 }"
            placeholder="默认取当前诊断陈述，可修改"
          />
        </a-form-item>
        <a-form-item label="备注（可选，≤512 字符）">
          <a-textarea
            v-model="form.note"
            :auto-size="{ minRows: 2, maxRows: 4 }"
            :max-length="512"
            show-word-limit
          />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref, watch } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import {
  confirmRootCause,
  listRootCauseConfirmations,
  revokeRootCauseConfirmation,
  type RootCauseConfirmation,
} from '@/api/ai-root-cause'
import type { ChatRootCause } from '@/api/ai'

// 批次 W10c：根因人工确认面板（ops/ai-contract.md §10.25.0）。
// 快照语义——确认时把当前诊断根因内容复制进表单，人可修改后提交。
const props = defineProps<{
  alertId: string
  diagnosis?: { root_cause?: ChatRootCause } | null
}>()

const items = ref<RootCauseConfirmation[]>([])
const loading = ref(false)
const confirming = ref(false)
const revokingId = ref('')
const confirmVisible = ref(false)
const form = reactive({ code: '', statement: '', note: '' })

function formatTime(value: string) {
  if (!value) return ''
  return value.replace('T', ' ').slice(0, 19)
}

async function load() {
  if (!props.alertId) return
  loading.value = true
  try {
    const res = await listRootCauseConfirmations(props.alertId, true)
    items.value = res.items ?? []
  } catch {
    items.value = []
  } finally {
    loading.value = false
  }
}

function openConfirm() {
  const rc = props.diagnosis?.root_cause
  form.code = rc?.code ?? ''
  form.statement = rc?.statement ?? ''
  form.note = ''
  confirmVisible.value = true
}

async function submitConfirm() {
  if (!form.code.trim() && !form.statement.trim()) {
    Message.warning('根因分类码与陈述至少填写一项')
    return
  }
  confirming.value = true
  try {
    await confirmRootCause(props.alertId, {
      root_cause_code: form.code.trim(),
      root_cause_statement: form.statement.trim(),
      evidence_refs: props.diagnosis?.root_cause?.evidence_ids ?? [],
      note: form.note.trim(),
    })
    Message.success('根因已确认')
    confirmVisible.value = false
    await load()
  } catch {
    // request.ts 统一提示
  } finally {
    confirming.value = false
  }
}

async function onRevoke(item: RootCauseConfirmation) {
  revokingId.value = item.confirmation_id
  try {
    await revokeRootCauseConfirmation(item.confirmation_id)
    Message.success('已撤销')
    await load()
  } catch {
    // request.ts 统一提示
  } finally {
    revokingId.value = ''
  }
}

onMounted(load)
watch(() => props.alertId, load)
</script>

<style scoped lang="scss">
.rc-confirm-panel {
  margin-top: 12px;
  padding-top: 8px;
  border-top: 1px dashed var(--color-border-2);
}

.rc-confirm-head {
  display: flex;
  align-items: center;
  gap: 12px;
}

.rc-confirm-hint {
  margin-top: 4px;
  color: var(--color-text-3);
  font-size: 12px;
}

.rc-confirm-spin {
  display: block;
  margin-top: 6px;
}

.rc-confirm-empty {
  color: var(--color-text-3);
  font-size: 12px;
}

.rc-confirm-item {
  margin-top: 6px;
  list-style: none;
}

.rc-confirm-line {
  display: flex;
  align-items: center;
  gap: 8px;
}

.rc-confirm-code {
  font-weight: 500;
}

.rc-confirm-meta {
  color: var(--color-text-3);
  font-size: 12px;
}

.rc-confirm-statement {
  margin-top: 2px;
  font-size: 12px;
}

.rc-confirm-note {
  margin-top: 2px;
  color: var(--color-text-3);
  font-size: 12px;
}
</style>
