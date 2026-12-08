<template>
  <div class="topology-tab">
    <a-card :bordered="false" class="topology-card">
      <div class="topology-summary">
        <div class="stat">
          <span class="stat-value">{{ nodeCount }}</span>
          <span class="stat-label">资源节点</span>
        </div>
        <div class="stat">
          <span class="stat-value">{{ edgeCount }}</span>
          <span class="stat-label">依赖边</span>
        </div>
        <a-button
          type="primary"
          @click="goTopology"
        >
          打开完整拓扑视图
        </a-button>
      </div>
      <a-alert v-if="loadError" type="warning" class="topology-alert">
        拓扑摘要加载失败——可直接打开拓扑视图查看。
      </a-alert>
    </a-card>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { getAssetTopology } from '@/api/asset-topology'

const props = defineProps<{ applicationId: string }>()
const router = useRouter()

const nodeCount = ref<number | null>(null)
const edgeCount = ref<number | null>(null)
const loadError = ref(false)

function goTopology() {
  router.push({ path: '/assets/topology', query: { application_id: props.applicationId } })
}

async function load() {
  try {
    const res = await getAssetTopology({ application_id: props.applicationId })
    nodeCount.value = res.meta?.node_count ?? res.nodes?.length ?? 0
    edgeCount.value = res.meta?.edge_count ?? res.edges?.length ?? 0
  } catch {
    loadError.value = true
  }
}

onMounted(load)
</script>

<style scoped>
.topology-summary {
  display: flex;
  align-items: center;
  gap: 32px;
}

.stat {
  display: flex;
  flex-direction: column;
}

.stat-value {
  font-size: 24px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}

.stat-label {
  font-size: 12px;
  color: var(--color-text-3);
}

.topology-alert {
  margin-top: 10px;
}
</style>
