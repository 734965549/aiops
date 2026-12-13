<template>
  <a-card
    title="数据库只读直连凭据"
    :bordered="false"
    class="assets-card"
  >
    <template #extra>
      <a-space>
        <a-input
          v-model="keyword"
          placeholder="实例 ID / 主机 / 用户名"
          style="width: 240px"
          allow-clear
          @press-enter="applyFilter"
          @clear="applyFilter"
        />
        <a-button @click="applyFilter">
          查询
        </a-button>
        <a-button
          type="primary"
          @click="openCreate"
        >
          登记凭据
        </a-button>
        <a-button @click="load">
          刷新
        </a-button>
      </a-space>
    </template>
    <a-alert
      class="db-credential-hint"
      type="info"
      :closable="false"
    >
      凭据用于证据完备性 P2-2 数据库只读直连采集。口令只写不回显（仅显示是否已登记）；
      建议使用仅持只读权限的专用账号。登记/更新后请执行连通测试验证。
    </a-alert>
    <a-table
      class="page-table"
      :columns="columns"
      :data="items"
      :loading="loading"
      row-key="credential_id"
      :pagination="pagination"
      :bordered="false"
      @page-change="onPageChange"
      @page-size-change="onPageSizeChange"
    >
      <template #host="{ record }">
        {{ record.host }}:{{ record.port }}
      </template>
      <template #dbuser="{ record }">
        {{ record.dbname }} / {{ record.username }}
      </template>
      <template #credential="{ record }">
        <a-tag
          v-if="record.has_credential"
          color="green"
          size="small"
        >
          已登记
        </a-tag>
        <a-tag
          v-else
          color="red"
          size="small"
        >
          缺失
        </a-tag>
      </template>
      <template #enabled="{ record }">
        <a-tag
          :color="record.enabled ? 'green' : 'gray'"
          size="small"
        >
          {{ record.enabled ? '启用' : '停用' }}
        </a-tag>
      </template>
      <template #verify="{ record }">
        <a-space size="mini">
          <a-tag
            v-if="record.last_verify_status"
            :color="probeStatusMeta(record.last_verify_status).color"
            size="small"
          >
            {{ probeStatusMeta(record.last_verify_status).label }}
          </a-tag>
          <span v-else>-</span>
        </a-space>
      </template>
      <template #collected="{ record }">
        <span v-if="record.last_collected_at">{{ formatTime(record.last_collected_at) }}</span>
        <span v-else>-</span>
      </template>
      <template #actions="{ record }">
        <a-space size="mini">
          <a-button
            type="text"
            size="small"
            :loading="testingId === record.credential_id"
            @click="testConnection(record)"
          >
            测试
          </a-button>
          <a-button
            type="text"
            size="small"
            @click="openEdit(record)"
          >
            编辑
          </a-button>
          <a-popconfirm
            content="确认删除该直连凭据？删除后该实例直连采集停止。"
            @ok="remove(record)"
          >
            <a-button
              type="text"
              size="small"
              status="danger"
              :loading="deletingId === record.credential_id"
            >
              删除
            </a-button>
          </a-popconfirm>
        </a-space>
      </template>
    </a-table>

    <a-modal
      v-model:visible="modalVisible"
      :title="modalIsEdit ? '编辑直连凭据' : '登记直连凭据'"
      :ok-loading="saving"
      width="560px"
      @before-ok="submit"
    >
      <a-form
        :model="form"
        layout="vertical"
      >
        <a-form-item
          label="接入账号"
          required
        >
          <a-select
            v-model="form.integration_account_id"
            placeholder="选择归属云账号"
            :loading="accountsLoading"
            allow-search
          >
            <a-option
              v-for="acc in accounts"
              :key="acc.account_id"
              :value="acc.account_id"
            >
              {{ acc.name }}（{{ acc.account_id }}）
            </a-option>
          </a-select>
        </a-form-item>
        <a-form-item
          label="实例 ID"
          required
        >
          <a-input
            v-model="form.instance_id"
            placeholder="RDS 实例 ID（与 CMDB 资源 instance 对齐）"
          />
        </a-form-item>
        <a-form-item label="CMDB 资源 ID（可选）">
          <a-input
            v-model="form.resource_id"
            placeholder="关联 CMDB 资源业务 ID"
          />
        </a-form-item>
        <a-form-item label="Region（可选）">
          <a-input
            v-model="form.region"
            placeholder="如 cn-north-4"
          />
        </a-form-item>
        <a-form-item
          label="主机地址"
          required
        >
          <a-input
            v-model="form.host"
            placeholder="实例内网地址或域名"
          />
        </a-form-item>
        <a-form-item
          label="端口"
          required
        >
          <a-input-number
            v-model="form.port"
            :min="1"
            :max="65535"
            style="width: 100%"
          />
        </a-form-item>
        <a-form-item
          label="数据库名"
          required
        >
          <a-input
            v-model="form.dbname"
            placeholder="如 postgres"
          />
        </a-form-item>
        <a-form-item
          label="用户名"
          required
        >
          <a-input
            v-model="form.username"
            placeholder="只读账号"
          />
        </a-form-item>
        <a-form-item
          :label="modalIsEdit ? '口令（留空保留原口令）' : '口令'"
          :required="!modalIsEdit"
        >
          <a-input-password
            v-model="form.password"
            :placeholder="modalIsEdit ? '不回显；输入新口令即更换' : '首次登记必填'"
            autocomplete="new-password"
          />
        </a-form-item>
        <a-form-item label="启用">
          <a-switch v-model="form.enabled" />
        </a-form-item>
        <a-form-item label="备注（可选）">
          <a-textarea
            v-model="form.note"
            :max-length="512"
            :auto-size="{ minRows: 2, maxRows: 4 }"
          />
        </a-form-item>
      </a-form>
    </a-modal>
  </a-card>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { listIntegrationAccounts, type IntegrationAccount } from '@/api/integration'
import { useDbDirectCredentials, probeStatusMeta } from '../composables/useDbDirectCredentials'

const {
  items, loading, keyword, pagination, columns,
  modalVisible, modalIsEdit, saving, form,
  testingId, deletingId,
  load, onPageChange, onPageSizeChange, applyFilter,
  openCreate, openEdit, submit, testConnection, remove
} = useDbDirectCredentials()
const accounts = ref<IntegrationAccount[]>([])
const accountsLoading = ref(false)

function formatTime(ts: number): string {
  if (!ts) return '-'
  return new Date(ts * 1000).toLocaleString()
}

async function loadAccounts() {
  accountsLoading.value = true
  try {
    const res = await listIntegrationAccounts({ page: 1, page_size: 100, enabled: true })
    accounts.value = res.items || []
  } finally {
    accountsLoading.value = false
  }
}

onMounted(() => {
  void load()
  void loadAccounts()
})
</script>

<style scoped>
.db-credential-hint {
  margin-bottom: 12px;
}
</style>
