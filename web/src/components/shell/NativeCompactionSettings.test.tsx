import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '../../lib/api'
import { resetStore, useSessionStore } from '../../stores/session'
import NativeCompactionSettings from './NativeCompactionSettings'

describe('NativeCompactionSettings', () => {
  beforeEach(() => {
    resetStore()
    useSessionStore.setState({ activeId: 's1' })
  })
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('loads personal/project compaction settings, saves personal changes, overrides project, and resets', async () => {
    const baseView: api.NativeCompactionView = {
      project: '/repo',
      defaults: { enabled: true, thresholdPercent: 60, clearToolOutputs: true },
      personal: { enabled: true, thresholdPercent: 60, clearToolOutputs: true },
      effective: { enabled: true, thresholdPercent: 60, clearToolOutputs: true },
    }
    vi.spyOn(api, 'getNativeCompaction').mockResolvedValue(baseView)
    const saveSpy = vi.spyOn(api, 'saveNativeCompaction')
      .mockResolvedValueOnce({
        ...baseView,
        personal: { enabled: true, thresholdPercent: 75, clearToolOutputs: false },
        effective: { enabled: true, thresholdPercent: 75, clearToolOutputs: false },
      })
      .mockResolvedValueOnce({
        ...baseView,
        personal: { enabled: true, thresholdPercent: 75, clearToolOutputs: false },
        projectOverride: { enabled: false, thresholdPercent: 75, clearToolOutputs: false },
        effective: { enabled: false, thresholdPercent: 75, clearToolOutputs: false },
      })
      .mockResolvedValueOnce({
        ...baseView,
        personal: { enabled: true, thresholdPercent: 75, clearToolOutputs: false },
        effective: { enabled: true, thresholdPercent: 75, clearToolOutputs: false },
      })

    render(<NativeCompactionSettings />)
    const threshold = await screen.findByLabelText('Compaction threshold percent')
    await waitFor(() => expect(threshold).toBeEnabled())
    expect(threshold).toHaveValue(60)

    await userEvent.clear(threshold)
    await userEvent.type(threshold, '75')
    await userEvent.click(screen.getByRole('checkbox', { name: 'Clear old tool outputs first' }))
    await userEvent.click(screen.getByRole('button', { name: 'Save compaction' }))

    expect(saveSpy).toHaveBeenNthCalledWith(1, 'personal', {
      enabled: true, thresholdPercent: 75, clearToolOutputs: false,
    }, { session: 's1' })
    expect(await screen.findByRole('status')).toHaveTextContent('Compaction saved')

    // Switch to project scope and disable auto-compact
    await userEvent.click(screen.getByRole('radio', { name: 'Project' }))
    await userEvent.click(screen.getByRole('checkbox', { name: 'Auto-compact context' }))
    await userEvent.click(screen.getByRole('button', { name: 'Save compaction' }))
    expect(saveSpy).toHaveBeenNthCalledWith(2, 'project', {
      enabled: false, thresholdPercent: 75, clearToolOutputs: false,
    }, { session: 's1' })

    // Reset project override
    await userEvent.click(await screen.findByRole('button', { name: 'Reset to personal' }))
    expect(saveSpy).toHaveBeenNthCalledWith(3, 'project', {}, { session: 's1' })
  })
})
