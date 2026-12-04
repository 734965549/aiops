<template>
  <div class="execution-resources">
    <a-card :bordered="false">
      <a-tabs v-model:active-key="activeTab">
        <a-tab-pane
          key="media"
          title="执行介体"
        >
          <MediaPanel v-if="activeTab === 'media'" />
        </a-tab-pane>
        <a-tab-pane
          key="agents"
          title="执行代理"
        >
          <AgentsPanel v-if="activeTab === 'agents'" />
        </a-tab-pane>
        <a-tab-pane
          key="specs"
          title="命令规格"
        >
          <SpecsPanel v-if="activeTab === 'specs'" />
        </a-tab-pane>
      </a-tabs>
    </a-card>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import MediaPanel from './components/MediaPanel.vue'
import AgentsPanel from './components/AgentsPanel.vue'
import SpecsPanel from './components/SpecsPanel.vue'

const activeTab = ref('media')
</script>

<style scoped>
.execution-resources {
  padding: 16px;
}
</style>
