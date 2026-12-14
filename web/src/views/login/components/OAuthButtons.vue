<template>
  <div
    v-if="providers.length > 0"
    class="oauth-section"
  >
    <a-divider>或使用企业 SSO</a-divider>
    <a-space
      direction="vertical"
      fill
    >
      <a-button
        v-for="p in providers"
        :key="p.id"
        long
        :loading="loadingId === p.id"
        @click="$emit('login', p.id)"
      >
        {{ p.name }}
      </a-button>
    </a-space>
  </div>
</template>

<script setup lang="ts">
import type { IdentityProviderInfo } from '@/api/identity'

// 登录页 SSO 入口区块（F6d 卡片内容增加时按规模纪律抽出；行为不变）。
defineProps<{ providers: IdentityProviderInfo[]; loadingId: string }>()
defineEmits<{ (e: 'login', providerId: string): void }>()
</script>
