<template>
  <div class="attachments">
    <div class="attach-head">
      <span class="attach-title">
        附件（{{ items.length }}）
      </span>
      <a-upload
        v-if="!closed"
        :auto-upload="false"
        :show-file-list="false"
        @change="onFileChange"
      >
        <template #upload-button>
          <a-button
            size="small"
            :loading="uploading"
          >
            上传附件
          </a-button>
        </template>
      </a-upload>
    </div>
    <div
      v-if="featureDisabled"
      class="empty"
    >
      附件功能未启用（服务端未配置存储）
    </div>
    <div
      v-else-if="!items.length"
      class="empty"
    >
      暂无附件
    </div>
    <div
      v-for="a in items"
      :key="a.attachment_id"
      class="attach-row"
    >
      <span
        class="attach-name"
        :title="a.filename"
      >{{ a.filename }}</span>
      <span class="attach-meta">{{ formatSize(a.size_bytes) }} · {{ a.uploader_name || a.uploader_id }}</span>
      <a
        class="attach-action"
        :href="downloadUrl(a)"
        :download="a.filename"
      >下载</a>
      <a-button
        size="mini"
        type="text"
        status="danger"
        @click="onDelete(a)"
      >
        删除
      </a-button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import { Modal } from '@arco-design/web-vue'
import {
  listTicketAttachments, uploadTicketAttachment, deleteTicketAttachment,
  type TicketAttachment
} from '@/api/ticket'
import { getApiError } from '@/api/request'

// 批次 X4：工单附件区。上传大小/类型限制服务端强制（10MB、扩展名白名单），
// 前端只做轻量预检给出更早反馈；closed 工单隐藏上传入口但保留下载（契约口径）。
const props = defineProps<{ ticketId: string; closed: boolean }>()

const items = ref<TicketAttachment[]>([])
const uploading = ref(false)
const featureDisabled = ref(false)

async function load() {
  if (!props.ticketId) return
  try {
    const res = await listTicketAttachments(props.ticketId)
    items.value = res.items || []
    featureDisabled.value = false
  } catch {
    /* 列表失败不阻断详情其余区域——下载/上传端点错误在操作时提示。 */
    items.value = []
  }
}

function onFileChange(_fileList: unknown, file: { file?: File }) {
  const raw = file?.file
  if (!raw) return
  // 轻量预检（服务端为准）：10MB 上限。
  if (raw.size > 10 * 1024 * 1024) {
    Message.warning('附件超过 10MB 上限')
    return
  }
  doUpload(raw)
}

async function doUpload(file: File) {
  uploading.value = true
  try {
    await uploadTicketAttachment(props.ticketId, file)
    Message.success('附件已上传')
    await load()
  } catch (err) {
    const msg = getApiError(err)?.message || '未知错误'
    if (msg.includes('not configured')) {
      featureDisabled.value = true
      Message.warning('附件功能未启用（服务端未配置存储目录）')
    } else {
      Message.error(`上传失败：${msg}`)
    }
  } finally {
    uploading.value = false
  }
}

function downloadUrl(a: TicketAttachment) {
  return `/api/tickets/${props.ticketId}/attachments/${a.attachment_id}/download`
}

function onDelete(a: TicketAttachment) {
  Modal.confirm({
    title: '删除附件',
    content: `确认删除「${a.filename}」？文件删除后不可恢复。`,
    okText: '删除',
    okButtonProps: { status: 'danger' },
    onOk: async () => {
      try {
        await deleteTicketAttachment(props.ticketId, a.attachment_id)
        Message.success('附件已删除')
        await load()
      } catch (err) {
        Message.error(`删除失败：${getApiError(err)?.message || '未知错误'}`)
      }
    }
  })
}

function formatSize(bytes: number) {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`
}

watch(() => props.ticketId, () => {
  items.value = []
  featureDisabled.value = false
  load()
}, { immediate: true })
</script>

<style scoped>
.attach-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 6px;
}

.attach-title {
  font-size: 12px;
  color: var(--color-text-2);
}

.attach-row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 4px 0;
  font-size: 12px;
}

.attach-name {
  max-width: 200px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.attach-meta {
  color: var(--color-text-3);
  flex: 1;
}

.attach-action {
  font-size: 12px;
}

.empty {
  color: var(--color-text-3);
  font-size: 12px;
  padding: 4px 0;
}
</style>
