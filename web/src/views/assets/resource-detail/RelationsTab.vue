<template>
  <div class="relations-tab">
    <a-table
      :data="rows"
      :loading="loading"
      :pagination="false"
      size="small"
    >
      <template #columns>
        <a-table-column title="方向" :width="90">
          <template #cell="{ record }">
            <a-tag
              size="small"
              :color="record.direction === 'upstream' ? 'blue' : 'purple'"
            >{{ record.direction === 'upstream' ? '上游' : '下游' }}</a-tag>
          </template>
        </a-table-column>
        <a-table-column title="对端资源">
          <template #cell="{ record }">
            <a-link @click="goResource(record.peerId)">{{ record.peerName }}</a-link>
          </template>
        </a-table-column>
        <a-table-column title="关系类型" data-index="relation_type" :width="130" />
      </template>
    </a-table>
    <div
      v-if="!loading && rows.length === 0"
      class="empty-hint"
    >
      <a-empty description="该资源暂无关联关系" />
    </div>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { listAssetResourceRelations } from '@/api/asset-topology'
import type { Resource } from '@/api/asset-resources'

const props = defineProps<{ resource: Resource }>()
const router = useRouter()

interface RelationRow {
  direction: 'upstream' | 'downstream'
  peerId: string
  peerName: string
  relation_type: string
}

const rows = ref<RelationRow[]>([])
const loading = ref(false)

function goResource(id: string) {
  if (!id || id === props.resource.id) return
  router.push({ path: `/assets/resources/${id}` })
}

async function load() {
  loading.value = true
  try {
    const res = await listAssetResourceRelations({ application_id: props.resource.application_id })
    const out: RelationRow[] = []
    for (const rel of res.items || []) {
      if (rel.source_resource_id === props.resource.id) {
        out.push({
          direction: 'downstream',
          peerId: rel.target_resource_id,
          peerName: rel.target_name || rel.target_resource_id,
          relation_type: rel.relation_type
        })
      } else if (rel.target_resource_id === props.resource.id) {
        out.push({
          direction: 'upstream',
          peerId: rel.source_resource_id,
          peerName: rel.source_name || rel.source_resource_id,
          relation_type: rel.relation_type
        })
      }
    }
    rows.value = out
  } catch {
    rows.value = []
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<style scoped>
.empty-hint {
  padding: 20px 0;
}
</style>
