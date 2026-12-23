import { ref } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import {
  getTopologyWeaveSettings,
  updateTopologyWeaveSettings,
  type TopologyWeaveSettings,
  type UpdateTopologyWeaveSettingsInput
} from '@/api/asset-topology'

// 运行时自动织网开关（2026-12-22）：读取生效值（部署配置 && 运行时选择），
// 局部更新单个开关；请求失败保持原状态并交由请求层展示错误。
export function useTopologyWeaveSettings() {
  const settings = ref<TopologyWeaveSettings | null>(null)
  const loading = ref(false)
  const saving = ref(false)
  const error = ref('')

  async function load() {
    loading.value = true
    error.value = ''
    try {
      settings.value = await getTopologyWeaveSettings()
    } catch {
      settings.value = null
      error.value = '自动织网设置加载失败，请检查权限或稍后重试。'
    } finally {
      loading.value = false
    }
  }

  async function update(patch: UpdateTopologyWeaveSettingsInput, successMessage: string) {
    if (saving.value) return false
    saving.value = true
    error.value = ''
    try {
      settings.value = await updateTopologyWeaveSettings(patch)
      Message.success(successMessage)
      return true
    } catch {
      return false
    } finally {
      saving.value = false
    }
  }

  async function setWeaveEnabled(enabled: boolean) {
    return update({ weave_enabled: enabled }, enabled ? '周期 AI 织网已开启' : '周期 AI 织网已关闭')
  }

  async function setLifecycleEnabled(enabled: boolean) {
    return update({ lifecycle_enabled: enabled }, enabled ? '织网边生命周期重验已开启' : '织网边生命周期重验已关闭')
  }

  return {
    settings,
    loading,
    saving,
    error,
    load,
    setWeaveEnabled,
    setLifecycleEnabled
  }
}
