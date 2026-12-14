<template>
  <!-- 凭据材料字段组——按 provider+auth_type 动态切换（批次 12 从 index.vue 提取，
       职责内聚：所有"仅写入不回显"的凭据材料输入在此一处演化）。 -->
  <a-form-item
    v-if="authType === 'ak_sk'"
    :label="isBasicAuthSemantic ? '用户名' : 'Access Key'"
  >
    <a-input
      v-model="credential.access_key"
      :placeholder="isBasicAuthSemantic ? 'basic auth 用户名，仅写入，不回显' : '仅写入，不回显'"
    />
  </a-form-item>
  <a-form-item
    v-if="authType === 'ak_sk'"
    :label="isBasicAuthSemantic ? '密码' : 'Secret Key'"
  >
    <a-input-password
      v-model="credential.secret_key"
      :placeholder="isBasicAuthSemantic ? 'basic auth 密码，仅写入，不回显' : '仅写入，不回显'"
    />
  </a-form-item>
  <a-form-item
    v-if="authType === 'api_token'"
    label="API Token"
  >
    <a-input-password
      v-model="credential.api_token"
      placeholder="仅写入，不回显"
    />
  </a-form-item>
  <a-form-item
    v-if="authType === 'agency'"
    label="Agency Name"
    required
  >
    <a-input
      v-model="credential.agency_name"
      placeholder="华为云委托名，仅写入，不回显"
    />
  </a-form-item>
  <a-form-item
    v-if="authType === 'agency'"
    label="Domain Name"
    required
  >
    <a-input
      v-model="credential.domain_name"
      placeholder="华为云账号名（domain），仅写入，不回显"
    />
  </a-form-item>
  <template v-if="provider === 'postgresql' || provider === 'mysql'">
    <a-form-item
      label="Host"
      required
    >
      <a-input
        v-model="credential.host"
        placeholder="数据库主机，仅写入，不回显"
      />
    </a-form-item>
    <a-form-item label="Port">
      <a-input
        v-model="credential.port"
        :placeholder="provider === 'postgresql' ? '默认 5432' : '默认 3306'"
      />
    </a-form-item>
    <a-form-item
      label="Database"
      required
    >
      <a-input
        v-model="credential.database"
        placeholder="数据库名，仅写入，不回显"
      />
    </a-form-item>
    <a-form-item label="SSL 模式">
      <a-input
        v-model="credential.sslmode"
        :placeholder="provider === 'postgresql' ? 'prefer/require/disable（默认 prefer）' : 'preferred/true/skip-verify（默认 preferred）'"
      />
    </a-form-item>
  </template>
  <a-form-item
    v-if="authType === 'kubeconfig'"
    label="Kubeconfig"
    required
  >
    <a-textarea
      v-model="credential.kubeconfig"
      placeholder="kubeconfig YAML 全文，仅写入不回显；Vault 加密存储。v1 仅支持静态形态（client-cert/token/basic），exec-plugin 不支持"
      :auto-size="{ minRows: 4, maxRows: 10 }"
    />
  </a-form-item>
  <a-form-item
    v-if="needsBaseUrl"
    label="Base URL"
    required
  >
    <a-input
      v-model="credential.base_url"
      :placeholder="baseUrlPlaceholder"
    />
  </a-form-item>
  <a-form-item
    v-if="provider === 'loki'"
    label="Org ID（可选）"
  >
    <a-input
      v-model="credential.org_id"
      placeholder="多租户 Loki 的 X-Scope-OrgID，单租户留空"
    />
  </a-form-item>
  <a-form-item
    v-if="provider === 'elasticsearch' && authType === 'api_token'"
    label="API Key（可选）"
  >
    <a-input-password
      v-model="credential.api_key"
      placeholder="原生 ES ApiKey；填了优先于上方 Token 使用"
    />
  </a-form-item>
  <a-form-item
    v-if="provider === 'elasticsearch'"
    label="索引模式（可选）"
  >
    <a-input
      v-model="credential.index"
      placeholder="默认 logs-*；如 filebeat-* 或 app-logs-*"
    />
  </a-form-item>
</template>

<script setup lang="ts">
import { computed } from 'vue'

// credential 为父组件 reactive 对象——字段编辑经引用自然同步，
// 与 HuaweiExtraConfigForm 的 v-model 范式互补（此处字段多达 14 个，
// 逐字段 v-model 会产生纯噪声绑定）。
const props = defineProps<{
  provider: string
  authType: string
  needsBaseUrl: boolean
  baseUrlPlaceholder: string
  credential: Record<string, string>
}>()

// loki/ES/数据库的 ak_sk 是 username/password 语义而非云 AK/SK（契约 §4.1）。
const isBasicAuthSemantic = computed(() =>
  props.provider === 'loki' || props.provider === 'elasticsearch'
  || props.provider === 'postgresql' || props.provider === 'mysql' || props.provider === 'zabbix',
)
</script>
