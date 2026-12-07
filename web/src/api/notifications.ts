import { http } from './request'
import type { PageResult } from './execution'

// Notification API（ops/notification-contract.md）。endpoint 凭据永不明文回显——
// 列表/详情只返回 endpoint_masked + has_endpoint。

export interface NotificationChannel {
  channel_id: string
  name: string
  channel_type: string
  endpoint_masked: string
  has_endpoint: boolean
  has_secret: boolean
  enabled: boolean
  timeout_seconds: number
  description: string
  created_at: string
  updated_at: string
}

export interface NotificationTemplate {
  template_id: string
  name: string
  channel_type: string
  title_template: string
  body_template: string
  enabled: boolean
  description: string
  created_at: string
  updated_at: string
}

export interface NotificationMessage {
  message_id: string
  channel_id: string
  template_id: string
  receiver: string
  title: string
  content: string
  status: string
  attempts: number
  last_error: string
  source_type: string
  source_id: string
  sent_at?: string
  created_at: string
}

export interface ChannelInput {
  name: string
  channel_type: string
  endpoint: string
  secret_ref?: string
  timeout_seconds?: number
  description?: string
}

export interface TemplateInput {
  name: string
  channel_type: string
  title_template: string
  body_template: string
  description?: string
}

export function listChannels(params?: { page?: number; page_size?: number; channel_type?: string; keyword?: string }) {
  return http<PageResult<NotificationChannel>>({ url: '/api/notifications/channels', method: 'get', params })
}

export function createChannel(input: ChannelInput) {
  return http<NotificationChannel>({ url: '/api/notifications/channels', method: 'post', data: input })
}

export function updateChannel(channelId: string, input: Partial<ChannelInput>) {
  return http<NotificationChannel>({ url: `/api/notifications/channels/${channelId}`, method: 'patch', data: input })
}

export function setChannelEnabled(channelId: string, enabled: boolean) {
  return http<NotificationChannel>({ url: `/api/notifications/channels/${channelId}/${enabled ? 'enable' : 'disable'}`, method: 'post' })
}

export function testChannel(channelId: string) {
  return http<NotificationMessage>({ url: `/api/notifications/channels/${channelId}/test`, method: 'post' })
}

export function listTemplates(params?: { page?: number; page_size?: number; channel_type?: string; keyword?: string }) {
  return http<PageResult<NotificationTemplate>>({ url: '/api/notifications/templates', method: 'get', params })
}

export function createTemplate(input: TemplateInput) {
  return http<NotificationTemplate>({ url: '/api/notifications/templates', method: 'post', data: input })
}

export function updateTemplate(templateId: string, input: Partial<TemplateInput>) {
  return http<NotificationTemplate>({ url: `/api/notifications/templates/${templateId}`, method: 'patch', data: input })
}

export function setTemplateEnabled(templateId: string, enabled: boolean) {
  return http<NotificationTemplate>({ url: `/api/notifications/templates/${templateId}/${enabled ? 'enable' : 'disable'}`, method: 'post' })
}

export function listMessages(params?: { page?: number; page_size?: number; channel_id?: string; status?: string; source_type?: string }) {
  return http<PageResult<NotificationMessage>>({ url: '/api/notifications/messages', method: 'get', params })
}

export function resendMessage(messageId: string) {
  return http<NotificationMessage>({ url: `/api/notifications/messages/${messageId}/resend`, method: 'post' })
}
