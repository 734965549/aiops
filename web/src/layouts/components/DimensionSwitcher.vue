<template>
  <div class="dimension-switcher">
    <a-select
      :model-value="store.businessLine"
      size="small"
      allow-clear
      allow-search
      class="dim-select"
      placeholder="业务线"
      @change="(v) => store.setBusinessLine(asString(v))"
    >
      <a-option
        v-for="line in store.options.business_lines"
        :key="line"
        :value="line"
      >
        {{ line }}
      </a-option>
      <a-option :value="DIMENSION_UNKNOWN">
        未知/未指定
      </a-option>
    </a-select>
    <a-select
      :model-value="store.environment"
      size="small"
      allow-clear
      allow-search
      class="dim-select"
      placeholder="环境"
      @change="(v) => store.setEnvironment(asString(v))"
    >
      <a-option
        v-for="env in store.options.environments"
        :key="env"
        :value="env"
      >
        {{ env }}
      </a-option>
      <a-option :value="DIMENSION_UNKNOWN">
        未知/未指定
      </a-option>
    </a-select>
    <a-select
      :model-value="store.cluster"
      size="small"
      allow-clear
      allow-search
      class="dim-select"
      placeholder="集群"
      @change="(v) => store.setCluster(asString(v))"
    >
      <a-option
        v-for="c in store.options.clusters"
        :key="c"
        :value="c"
      >
        {{ c }}
      </a-option>
      <a-option :value="DIMENSION_UNKNOWN">
        未知/未指定
      </a-option>
    </a-select>
    <a-tooltip
      v-if="store.hasActive"
      content="清除全部维度筛选"
    >
      <a-button
        type="text"
        size="small"
        class="dim-clear"
        @click="store.clearAll()"
      >
        清除
      </a-button>
    </a-tooltip>
  </div>
</template>

<script setup lang="ts">
import { onMounted } from 'vue'
import { DIMENSION_UNKNOWN, useDimensionContextStore } from '@/stores/dimensionContext'

// 顶栏全局维度切换器（adr-global-context-switcher）：视图收窄而非权限边界。
// 字典来自应用锚点 distinct 派生；'未知/未指定' 哨兵为静态选项（契约 §5.5.5a——接口不下发）。
const store = useDimensionContextStore()

function asString(value: unknown): string {
  return typeof value === 'string' ? value : ''
}

onMounted(() => {
  void store.loadOptions()
})
</script>

<style scoped>
.dimension-switcher {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-right: 8px;
}

.dim-select {
  width: 108px;
}

.dim-clear {
  padding: 0 4px;
  color: var(--color-text-3);
}
</style>
