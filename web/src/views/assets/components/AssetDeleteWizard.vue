<template>
  <a-modal
    :visible="visible"
    :title="title"
    :width="640"
    unmount-on-close
    @cancel="close"
  >
    <a-spin
      :loading="loading"
      style="width: 100%"
    >
      <template v-if="error">
        <a-alert type="error">{{ error }}</a-alert>
      </template>

      <!-- 资源删除预检 -->
      <template v-else-if="resourcePrecheck">
        <template v-if="resourcePrecheck.deletable">
          <a-alert type="info">
            资源「{{ resourcePrecheck.resource_name }}」没有阻塞项，可以直接删除。
          </a-alert>
        </template>
        <template v-else>
          <a-alert type="warning">
            资源「{{ resourcePrecheck.resource_name }}」存在以下阻塞项，处理完成后才能删除。
          </a-alert>
          <div
            v-if="resourcePrecheck.relations.length > 0"
            class="delete-wizard-section"
          >
            <div class="delete-wizard-section-title">
              拓扑关系（{{ resourcePrecheck.relations.length }} 条）
            </div>
            <a-table
              class="page-table"
              :columns="relationColumns"
              :data="resourcePrecheck.relations"
              :pagination="false"
              size="small"
              row-key="relation_id"
            >
              <template #relation_type="{ record }">
                <a-tag size="small">{{ relationTypeText(record.relation_type) }}</a-tag>
              </template>
              <template #direction="{ record }">
                {{ record.direction === 'outgoing' ? '本资源 →' : '→ 本资源' }}
              </template>
              <template #origin="{ record }">
                <a-tag
                  size="small"
                  :color="record.origin === 'manual' ? 'blue' : 'gray'"
                >{{ record.origin === 'manual' ? '手工' : record.origin }}</a-tag>
              </template>
              <template #relation_actions="{ record }">
                <a-button
                  type="text"
                  size="mini"
                  status="danger"
                  :loading="deletingRelationId === record.relation_id"
                  @click="removeRelation(record.relation_id)"
                >
                  删除
                </a-button>
              </template>
            </a-table>
          </div>
          <div
            v-if="resourcePrecheck.match_rule_count > 0"
            class="delete-wizard-section"
          >
            <a-alert type="warning">
              还存在 {{ resourcePrecheck.match_rule_count }} 条匹配规则引用该资源，请先到「匹配规则」页签删除。
            </a-alert>
          </div>
        </template>
      </template>

      <!-- 应用删除预检 -->
      <template v-else-if="appPrecheck">
        <a-descriptions
          :column="2"
          size="small"
          bordered
        >
          <a-descriptions-item label="资源数">{{ appPrecheck.resource_count }}</a-descriptions-item>
          <a-descriptions-item label="拓扑关系数">{{ appPrecheck.relation_count }}</a-descriptions-item>
          <a-descriptions-item label="匹配规则数">{{ appPrecheck.match_rule_count }}</a-descriptions-item>
          <a-descriptions-item label="未关闭告警">{{ appPrecheck.open_alert_count }}</a-descriptions-item>
          <a-descriptions-item label="巡检策略引用">
            {{ appPrecheck.inspection_policy_count }}
          </a-descriptions-item>
        </a-descriptions>
        <template v-if="appPrecheck.cascade_required">
          <a-alert
            type="warning"
            style="margin-top: 12px"
          >
            级联删除不可恢复，将一并处理：
            <ul class="cascade-consequence-list">
              <li v-if="appPrecheck.resource_count > 0">删除 {{ appPrecheck.resource_count }} 个资源</li>
              <li v-if="appPrecheck.relation_count > 0">删除 {{ appPrecheck.relation_count }} 条拓扑关系</li>
              <li v-if="appPrecheck.match_rule_count > 0">删除 {{ appPrecheck.match_rule_count }} 条匹配规则</li>
              <li v-if="appPrecheck.open_alert_count > 0">
                解除 {{ appPrecheck.open_alert_count }} 条未关闭告警的应用关联（告警本身保留，只不再归属该应用）
              </li>
              <li v-if="appPrecheck.inspection_policy_count > 0">
                把该应用从 {{ appPrecheck.inspection_policy_count }} 个巡检策略的范围中移除（策略保留，scope 变空的策略不再选中任何应用）
              </li>
            </ul>
            确认请输入大写 DELETE。
          </a-alert>
          <a-input
            v-model="cascadeConfirmText"
            placeholder="输入 DELETE 确认级联删除"
            style="margin-top: 8px"
          />
        </template>
        <template v-else>
          <a-alert
            type="info"
            style="margin-top: 12px"
          >
            应用「{{ appPrecheck.application_name }}」没有阻塞项，可以直接删除。
          </a-alert>
        </template>
      </template>
    </a-spin>

    <template #footer>
      <a-space>
        <a-button @click="close">取消</a-button>
        <a-button
          v-if="resourcePrecheck && !resourcePrecheck.deletable && resourcePrecheck.relations.length > 0"
          :loading="busy"
          @click="removeAllRelations"
        >
          删除全部关系
        </a-button>
        <a-button
          v-if="showDirectDelete"
          type="primary"
          status="danger"
          :loading="busy"
          @click="doDelete"
        >
          确认删除
        </a-button>
        <a-button
          v-if="showCascadeDelete"
          type="primary"
          status="danger"
          :disabled="cascadeConfirmText !== 'DELETE'"
          :loading="busy"
          @click="doCascadeDelete"
        >
          级联删除应用
        </a-button>
      </a-space>
    </template>
  </a-modal>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Message } from '@arco-design/web-vue'
import { deleteApplication, cascadeDeleteApplication, getApplicationDeletionPrecheck, type ApplicationDeletionPrecheck } from '@/api/asset-applications'
import { deleteResource, getResourceDeletionPrecheck, type ResourceDeletionPrecheck } from '@/api/asset-resources'
import { deleteAssetResourceRelation } from '@/api/asset-topology'
import { useDimensionContextStore } from '@/stores/dimensionContext'

const props = defineProps<{
  visible: boolean
  targetType: 'resource' | 'application'
  targetId: string
  targetName: string
}>()

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'done'): void
}>()

const loading = ref(false)
const dimensionStore = useDimensionContextStore()

const busy = ref(false)
const error = ref('')
const resourcePrecheck = ref<ResourceDeletionPrecheck | null>(null)
const appPrecheck = ref<ApplicationDeletionPrecheck | null>(null)
const deletingRelationId = ref('')
const cascadeConfirmText = ref('')

const relationColumns = [
  { title: '类型', dataIndex: 'relation_type', slotName: 'relation_type', width: 90 },
  { title: '方向', dataIndex: 'direction', slotName: 'direction', width: 90 },
  { title: '对端资源', dataIndex: 'peer_resource_name', ellipsis: true },
  { title: '来源', dataIndex: 'origin', slotName: 'origin', width: 70 },
  { title: '操作', dataIndex: 'relation_actions', slotName: 'relation_actions', width: 70 }
]

const title = computed(() => (props.targetType === 'resource' ? `删除资源：${props.targetName}` : `删除应用：${props.targetName}`))

const showDirectDelete = computed(() => {
  if (resourcePrecheck.value?.deletable) return true
  return Boolean(appPrecheck.value?.deletable && !appPrecheck.value?.cascade_required)
})

const showCascadeDelete = computed(() => Boolean(appPrecheck.value?.deletable && appPrecheck.value?.cascade_required))

function relationTypeText(value: string) {
  switch (value) {
    case 'depends_on': return '依赖'
    case 'attached_to': return '挂载'
    case 'located_in': return '位于'
    case 'routes_to': return '路由'
    default: return value
  }
}

function close() {
  emit('update:visible', false)
}

async function loadPrecheck() {
  if (!props.targetId) return
  loading.value = true
  error.value = ''
  resourcePrecheck.value = null
  appPrecheck.value = null
  cascadeConfirmText.value = ''
  try {
    if (props.targetType === 'resource') {
      resourcePrecheck.value = await getResourceDeletionPrecheck(props.targetId)
    } else {
      appPrecheck.value = await getApplicationDeletionPrecheck(props.targetId)
    }
  } catch (e) {
    error.value = e instanceof Error ? e.message : '预检失败'
  } finally {
    loading.value = false
  }
}

async function removeRelation(relationId: string) {
  deletingRelationId.value = relationId
  try {
    await deleteAssetResourceRelation(relationId)
    Message.success('关系已删除')
    await loadPrecheck()
  } catch (e) {
    Message.error(e instanceof Error ? e.message : '删除关系失败')
  } finally {
    deletingRelationId.value = ''
  }
}

async function removeAllRelations() {
  const relations = resourcePrecheck.value?.relations ?? []
  if (relations.length === 0) return
  busy.value = true
  try {
    let failed = 0
    for (const rel of relations) {
      try {
        await deleteAssetResourceRelation(rel.relation_id)
      } catch {
        failed++
      }
    }
    if (failed > 0) {
      Message.warning(`${failed} 条关系删除失败，请检查后重试`)
    } else {
      Message.success('全部关系已删除')
    }
    await loadPrecheck()
  } finally {
    busy.value = false
  }
}

async function doDelete() {
  busy.value = true
  try {
    if (props.targetType === 'resource') {
      await deleteResource(props.targetId)
      Message.success('资源已删除')
    } else {
      await deleteApplication(props.targetId)
      Message.success('应用已删除')
      // 应用删除会改变维度字典（distinct 派生），同步刷新顶栏切换器候选
      await dimensionStore.loadOptions(true)
    }
    close()
    emit('done')
  } catch (e) {
    Message.error(e instanceof Error ? e.message : '删除失败')
    await loadPrecheck()
  } finally {
    busy.value = false
  }
}

async function doCascadeDelete() {
  busy.value = true
  try {
    const stats = await cascadeDeleteApplication(props.targetId, cascadeConfirmText.value)
    const parts = [
      `${stats.resources_deleted} 个资源`,
      `${stats.relations_deleted} 条关系`,
      `${stats.match_rules_deleted} 条规则`
    ]
    if (stats.alerts_detached > 0) parts.push(`${stats.alerts_detached} 条告警解除关联`)
    if (stats.policies_updated > 0) parts.push(`${stats.policies_updated} 个巡检策略移出范围`)
    Message.success(`级联删除完成：${parts.join('、')}`)
    await dimensionStore.loadOptions(true)
    close()
    emit('done')
  } catch (e) {
    Message.error(e instanceof Error ? e.message : '级联删除失败')
    await loadPrecheck()
  } finally {
    busy.value = false
  }
}

watch(
  () => [props.visible, props.targetId],
  ([visible]) => {
    if (visible) void loadPrecheck()
  },
  { immediate: true }
)
</script>

<style scoped>
.delete-wizard-section {
  margin-top: 12px;
}

.delete-wizard-section-title {
  margin-bottom: 6px;
  font-weight: 600;
}

.cascade-consequence-list {
  margin: 6px 0;
  padding-left: 18px;
}
</style>
