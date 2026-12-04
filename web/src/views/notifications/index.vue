<template>
  <div class="notification-center">
    <a-card :bordered="false">
      <a-tabs v-model:active-key="activeTab">
        <a-tab-pane
          key="channels"
          title="通知通道"
        >
          <ChannelsPanel v-if="activeTab === 'channels'" />
        </a-tab-pane>
        <a-tab-pane
          key="templates"
          title="通知模板"
        >
          <TemplatesPanel v-if="activeTab === 'templates'" />
        </a-tab-pane>
        <a-tab-pane
          key="messages"
          title="发送记录"
        >
          <MessagesPanel v-if="activeTab === 'messages'" />
        </a-tab-pane>
      </a-tabs>
    </a-card>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import ChannelsPanel from './components/ChannelsPanel.vue'
import TemplatesPanel from './components/TemplatesPanel.vue'
import MessagesPanel from './components/MessagesPanel.vue'

const activeTab = ref('channels')
</script>

<style scoped>
.notification-center {
  padding: 16px;
}
</style>
