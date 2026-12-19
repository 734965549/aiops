<template>
  <a-divider orientation="left">
    资源同步配置
  </a-divider>
  <a-alert
    type="info"
    class="sync-config-alert"
  >
    配置将写入 extra_config；其中 `sync_mode`、`resource_group_name`、`resource_group_id`、`enterprise_project_id`、`region_projects` 参与同步判定，`max_resources`/`per_type_budget` 只做门控，未知 extra_config 仅保留不回填。
  </a-alert>
  <a-form-item label="同步模式">
    <a-select v-model="huaweiExtra.sync_mode">
      <a-option value="native">
        原生云资产同步（推荐）
      </a-option>
      <a-option value="ces">
        CES 资源分组同步
      </a-option>
      <a-option value="hybrid">
        混合同步
      </a-option>
    </a-select>
  </a-form-item>
  <a-alert
    v-if="huaweiExtra.sync_mode === 'native'"
    type="info"
    class="sync-config-alert"
  >
    原生模式逐类型调用云服务 API 全量发现（16 类），私网 IP/规格等详情首轮即有；需按服务授予只读权限，未授权类型记入批次 type_results 不阻塞其他类型；数量口径与 CES 控制台分组视图可能不同。
  </a-alert>
  <a-alert
    v-if="huaweiExtra.sync_mode === 'ces'"
    type="info"
    class="sync-config-alert"
  >
    CES 分组模式按指定 CES 资源分组同步，适合仅授予 CES 只读权限或需要分组口径对账的场景；资源详情较少（指标面不含私网 IP），私网 IP 需求请使用 native 或 hybrid。
  </a-alert>
  <a-alert
    v-if="huaweiExtra.sync_mode === 'hybrid'"
    type="warning"
    class="sync-config-alert"
  >
    混合同步会先按指定 CES 资源分组发现资源，再按权限补充已支持类型详情；增强失败只影响详情丰富度，不影响基础资源入库。
  </a-alert>
  <a-form-item label="资源组名称">
    <a-input
      v-model="huaweiExtra.resource_group_name"
      placeholder="留空 = 同步全部资源组"
    />
  </a-form-item>
  <a-form-item label="资源组 ID">
    <a-input
      v-model="huaweiExtra.resource_group_id"
      placeholder="可选；填写后优先于资源组名称"
    />
  </a-form-item>
  <a-form-item label="企业项目 ID">
    <a-input
      v-model="huaweiExtra.enterprise_project_id"
      placeholder="可选；如 all_granted_eps"
    />
  </a-form-item>
  <a-form-item label="单次同步上限">
    <a-input-number
      v-model="huaweiExtra.max_resources"
      :min="1"
      :max="20000"
      :precision="0"
      placeholder="默认 20000"
      style="width: 100%"
    />
  </a-form-item>
  <a-form-item
    v-if="huaweiExtra.sync_mode === 'native'"
    label="逐类型预算"
  >
    <a-input-number
      v-model="huaweiExtra.per_type_budget"
      :min="1"
      :max="20000"
      :precision="0"
      placeholder="默认 2000"
      style="width: 100%"
    />
  </a-form-item>
  <a-form-item label="Region Project 映射">
    <a-textarea
      v-model="regionProjectsText"
      placeholder="每行一条：region=cn-south-1,project_id=xxx[,resource_group_id=xxx[,resource_group_name=xxx]]；逗号与等号作为分隔符，值中可用 \, / \= 转义"
      :auto-size="{ minRows: 2, maxRows: 5 }"
    />
  </a-form-item>
  <a-divider orientation="left">
    LTS 日志接入（可选）
  </a-divider>
  <a-alert
    type="info"
    class="sync-config-alert"
  >
    配置日志组/日志流后，AK/SK 账号的日志查询走真实 LTS（2026-12-04 起）；留空则日志查询显式失败，不回退 fake。服务名用于校验查询的 service 是否指向该流。
  </a-alert>
  <a-form-item label="日志组 ID">
    <a-input
      v-model="huaweiExtra.lts_log_group_id"
      placeholder="lts_log_group_id；留空 = 不接入 LTS 日志"
    />
  </a-form-item>
  <a-form-item label="日志流 ID">
    <a-input
      v-model="huaweiExtra.lts_log_stream_id"
      placeholder="lts_log_stream_id；与日志组同时配置才生效"
    />
  </a-form-item>
  <a-form-item label="服务名">
    <a-input
      v-model="huaweiExtra.lts_service_name"
      placeholder="可选；该日志流对应的服务名，用于 service 匹配校验"
    />
  </a-form-item>
  <a-divider orientation="left">
    APM 链路与拓扑（可选）
  </a-divider>
  <a-alert
    type="info"
    class="sync-config-alert"
  >
    配置应用 ID 后 AK/SK 账号链路查询走真实 APM（2026-12-04 起）；拓扑还需环境 ID。数字 ID 从 APM 控制台获取；留空则对应查询显式失败。APM 不支持按服务名过滤链路。
  </a-alert>
  <a-form-item label="应用 ID">
    <a-input
      v-model="huaweiExtra.apm_business_id"
      placeholder="apm_business_id；APM 控制台应用数字 ID"
    />
  </a-form-item>
  <a-form-item label="环境 ID">
    <a-input
      v-model="huaweiExtra.apm_env_id"
      placeholder="apm_env_id；拓扑查询必填的环境数字 ID"
    />
  </a-form-item>
  <a-alert
    type="info"
    class="sync-config-alert"
  >
    多区域映射请按行维护 `region=...`；解析器会先按未转义逗号切分，再处理 `\,` / `\=`，因此值中的分隔符必须转义后才能保留。
  </a-alert>
  <a-alert
    v-if="showRegionProjectFallback"
    type="warning"
    class="sync-config-alert"
  >
    多区域未配置完整 region_projects 时，未配置区域会回落使用账号 Project ID：{{ missingRegionProjects.join(', ') }}；若未填资源组，则该区域会继续回落全局资源组配置。
  </a-alert>
</template>

<script setup lang="ts">
// 华为云 extra_config 表单区（CES 同步 + LTS 日志接入）。
// 抽离自 integrations/index.vue 控制文件规模；huaweiExtra 是父级 reactive 对象，
// 按引用共享直接突变，regionProjectsText 经 defineModel 双向绑定。
import { computed } from 'vue'
import type { HuaweiCloudSyncMode } from '@/api/integration'
import { parseRegionProjects, parseRegions } from '../composables/huaweiConfig'

export interface HuaweiExtraFormState {
  sync_mode: HuaweiCloudSyncMode
  resource_group_name: string
  resource_group_id: string
  enterprise_project_id: string
  max_resources: number
  per_type_budget: number
  lts_log_group_id: string
  lts_log_stream_id: string
  lts_service_name: string
  apm_business_id: string
  apm_env_id: string
}

const props = defineProps<{
  huaweiExtra: HuaweiExtraFormState
  regionsText: string
}>()

const regionProjectsText = defineModel<string>('regionProjectsText', { required: true })

const parsedRegionProjects = computed(() => parseRegionProjects(regionProjectsText.value).items)

const missingRegionProjects = computed(() => {
  const configured = new Set(parsedRegionProjects.value.map((item) => item.region.toLowerCase()))
  return parseRegions(props.regionsText).filter((region) => !configured.has(region.toLowerCase()))
})

const showRegionProjectFallback = computed(() => {
  return parseRegions(props.regionsText).length > 1 && missingRegionProjects.value.length > 0
})
</script>

<style scoped>
.sync-config-alert {
  margin-bottom: 12px;
}
</style>
