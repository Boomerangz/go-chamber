import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '../../lib/api'
import { resetStore, useSessionStore } from '../../stores/session'
import { useOverlay } from '../shell/overlay'
import NativeSettingsPopover from './NativeSettingsPopover'

const nativeSession: api.Session = {
  id: 's1',
  agent: 'native',
  cwd: '/repo',
  title: 'Native chat',
  status: 'idle',
  createdAt: '2026-01-01T00:00:00Z',
  activeAt: '2026-01-01T00:00:00Z',
}

const initialView: api.NativeSessionSettingsView = {
  sessionId: 's1',
  project: '/repo',
  hasOverrides: false,
  overrides: {},
  compaction: {
    default: { enabled: true, thresholdPercent: 60, clearToolOutputs: true },
    effective: { enabled: true, thresholdPercent: 60, clearToolOutputs: true },
  },
  skills: [{ name: 'deploy', scope: 'project', source: 'agents', defaultEnabled: true, enabled: true }],
  mcp: [{ name: 'github', scope: 'personal', transport: 'remote', address: 'https://mcp.example.com', defaultEnabled: true, enabled: true }],
  hooks: [{ key: 'hook:lint', id: 'lint', name: 'Lint', event: 'tool.before', command: '/bin/true', source: 'personal', defaultEnabled: true, enabled: true }],
}

describe('NativeSettingsPopover', () => {
  beforeEach(() => {
    resetStore()
    useOverlay.setState({ overlay: null, settingsTarget: undefined })
  })
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('toggles per-session compaction, skills, MCP, hooks, triggers compact now, and deep-links to Settings', async () => {
    vi.spyOn(api, 'getSessionNativeSettings').mockResolvedValue(initialView)
    const saveSpy = vi.spyOn(api, 'saveSessionNativeSettings').mockImplementation(async (_id, ov) => ({
      ...initialView,
      hasOverrides: true,
      overrides: ov,
      compaction: {
        ...initialView.compaction,
        override: ov.compaction,
        effective: {
          enabled: ov.compaction?.enabled ?? true,
          thresholdPercent: ov.compaction?.thresholdPercent ?? 60,
          clearToolOutputs: ov.compaction?.clearToolOutputs ?? true,
        },
      },
      skills: [{ ...initialView.skills[0]!, sessionOverride: ov.skills?.deploy, enabled: ov.skills?.deploy ?? true }],
      mcp: [{ ...initialView.mcp[0]!, sessionOverride: ov.mcp?.github, enabled: ov.mcp?.github ?? true }],
      hooks: [{ ...initialView.hooks[0]!, sessionOverride: ov.hooks?.['hook:lint'], enabled: ov.hooks?.['hook:lint'] ?? true }],
    }))
    const resetSpy = vi.spyOn(api, 'resetSessionNativeSettings').mockResolvedValue(initialView)
    const sendSpy = vi.spyOn(useSessionStore.getState(), 'send').mockResolvedValue(true)

    render(<NativeSettingsPopover session={nativeSession} />)
    await userEvent.click(screen.getByRole('button', { name: 'Native session settings' }))
    expect(await screen.findByRole('dialog', { name: 'Native session settings' })).toBeVisible()

    // Toggle auto-compact off
    await userEvent.click(screen.getByRole('checkbox', { name: 'Session auto-compact' }))
    expect(saveSpy).toHaveBeenCalledWith('s1', expect.objectContaining({ compaction: { enabled: false } }))

    // Change goal max continuations for this session
    await userEvent.selectOptions(screen.getByLabelText('Session goal max continuations'), '50')
    expect(saveSpy).toHaveBeenCalledWith('s1', expect.objectContaining({ goalMaxAutoTurns: 50 }))

    // Toggle skill off
    await userEvent.click(screen.getByRole('checkbox', { name: 'Skill deploy' }))
    expect(saveSpy).toHaveBeenCalledWith('s1', expect.objectContaining({ skills: { deploy: false } }))

    // Toggle MCP off
    await userEvent.click(screen.getByRole('checkbox', { name: 'MCP server github' }))
    expect(saveSpy).toHaveBeenCalledWith('s1', expect.objectContaining({ mcp: { github: false } }))

    // Toggle hook off
    await userEvent.click(screen.getByRole('checkbox', { name: 'Hook Lint' }))
    expect(saveSpy).toHaveBeenCalledWith('s1', expect.objectContaining({ hooks: { 'hook:lint': false } }))

    // Reset all overrides
    await userEvent.click(screen.getByRole('button', { name: 'Reset' }))
    expect(resetSpy).toHaveBeenCalledWith('s1')

    // Compact now sends /compact
    await userEvent.click(screen.getByRole('button', { name: 'Compact now' }))
    expect(sendSpy).toHaveBeenCalledWith('/compact')

    // Deep-link Configure -> Settings Native Hooks tab
    await userEvent.click(screen.getByRole('button', { name: 'Native session settings' }))
    const configureButtons = await screen.findAllByRole('button', { name: 'Configure' })
    await userEvent.click(configureButtons[4]!)
    expect(useOverlay.getState()).toMatchObject({ overlay: 'settings', settingsTarget: { page: 'native', tab: 'hooks' } })
  })

  it('renders nothing for non-Native sessions', () => {
    const { container } = render(<NativeSettingsPopover session={{ ...nativeSession, agent: 'claude' }} />)
    expect(container.firstChild).toBeNull()
  })
})
