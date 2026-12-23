// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from 'vitest'

const mocks = vi.hoisted(() => ({
  getTopologyWeaveSettings: vi.fn(),
  updateTopologyWeaveSettings: vi.fn()
}))

vi.mock('@/api/asset-topology', () => ({
  getTopologyWeaveSettings: mocks.getTopologyWeaveSettings,
  updateTopologyWeaveSettings: mocks.updateTopologyWeaveSettings
}))

import { useTopologyWeaveSettings } from './useTopologyWeaveSettings'

const enabledSettings = {
  weave_enabled: true,
  lifecycle_enabled: true,
  config_weave_enabled: true,
  config_lifecycle_enabled: true,
  weave_interval_seconds: 21600,
  lifecycle_interval_seconds: 3600,
  updated_by: ''
}

describe('useTopologyWeaveSettings', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mocks.getTopologyWeaveSettings.mockResolvedValue(enabledSettings)
    mocks.updateTopologyWeaveSettings.mockResolvedValue({
      ...enabledSettings,
      weave_enabled: false,
      updated_by: 'user-1',
      updated_at: '2026-12-22T12:00:00Z'
    })
  })

  it('loads current runtime switches', async () => {
    const data = useTopologyWeaveSettings()
    await data.load()

    expect(mocks.getTopologyWeaveSettings).toHaveBeenCalledTimes(1)
    expect(data.settings.value).toEqual(enabledSettings)
    expect(data.error.value).toBe('')
  })

  it('toggles weave off through the update API', async () => {
    const data = useTopologyWeaveSettings()
    await data.load()

    const ok = await data.setWeaveEnabled(false)

    expect(ok).toBe(true)
    expect(mocks.updateTopologyWeaveSettings).toHaveBeenCalledWith({ weave_enabled: false })
    expect(data.settings.value?.weave_enabled).toBe(false)
    expect(data.settings.value?.updated_by).toBe('user-1')
  })

  it('keeps previous state when update fails', async () => {
    const data = useTopologyWeaveSettings()
    await data.load()
    mocks.updateTopologyWeaveSettings.mockRejectedValueOnce(new Error('permission denied'))

    const ok = await data.setLifecycleEnabled(false)

    expect(ok).toBe(false)
    expect(data.settings.value?.lifecycle_enabled).toBe(true)
    expect(data.saving.value).toBe(false)
  })

  it('surfaces load failures without throwing', async () => {
    mocks.getTopologyWeaveSettings.mockRejectedValueOnce(new Error('unavailable'))
    const data = useTopologyWeaveSettings()

    await expect(data.load()).resolves.toBeUndefined()
    expect(data.settings.value).toBeNull()
    expect(data.error.value).toContain('自动织网设置加载失败')
  })
})
