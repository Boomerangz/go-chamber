import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'
import * as api from '../../lib/api'
import { resetStore, useSessionStore } from '../../stores/session'
import PresetSelect from './PresetSelect'

afterEach(() => {
  vi.restoreAllMocks()
  resetStore()
})

const presets = {
  presets: [
    { id: 'default', name: 'Default', agent: 'native' as const, scope: 'builtin' as const, builtIn: true },
    { id: 'reviewer', name: 'Reviewer', agent: 'native' as const, scope: 'builtin' as const, builtIn: true },
    { id: 'custom', name: 'Custom', agent: 'native' as const, scope: 'personal' as const, builtIn: false },
  ],
}

it('loads presets for a Native session and switches them', async () => {
  const list = vi.spyOn(api, 'listAgentPresets').mockResolvedValue(presets)
  const session = { id: 's1', agent: 'native' as const, cwd: '/repo', status: 'idle' as const, preset: 'custom' }
  useSessionStore.setState({ sessions: [session], activeId: 's1' })
  const updated = { ...session, preset: 'reviewer' }
  const set = vi.spyOn(api, 'setSessionPreset').mockResolvedValue(updated)
  const user = userEvent.setup()
  render(<PresetSelect session={session} />)
  const select = await screen.findByRole('combobox', { name: 'Agent preset' })
  expect(list).toHaveBeenCalledWith({ session: 's1' }, expect.anything())
  await waitFor(() => expect(select).toHaveValue('custom'))
  expect(screen.getByRole('option', { name: 'Reviewer' })).toBeInTheDocument()
  await user.selectOptions(select, 'reviewer')
  await waitFor(() => expect(set).toHaveBeenCalledWith('s1', 'reviewer'))
  expect(useSessionStore.getState().sessions[0]!.preset).toBe('reviewer')
})

it('shows a missing preset as unavailable and renders nothing for other agents', async () => {
  vi.spyOn(api, 'listAgentPresets').mockResolvedValue(presets)
  const session = { id: 's2', agent: 'native' as const, cwd: '/repo', status: 'idle' as const, preset: 'deleted' }
  const { rerender } = render(<PresetSelect session={session} />)
  expect(await screen.findByRole('option', { name: 'deleted (unavailable)' })).toBeInTheDocument()
  rerender(<PresetSelect session={{ ...session, agent: 'claude' }} />)
  expect(screen.queryByRole('combobox', { name: 'Agent preset' })).toBeNull()
})


it('keeps the select usable while switching and when loading presets fails', async () => {
  vi.spyOn(api, 'listAgentPresets').mockResolvedValueOnce(presets)
  const session = { id: 's3', agent: 'native' as const, cwd: '/repo', status: 'idle' as const, preset: 'custom' }
  useSessionStore.setState({ sessions: [session], activeId: 's3' })
  let resolveSwitch: (value: api.Session) => void = () => {}
  const set = vi.spyOn(api, 'setSessionPreset').mockImplementationOnce(() => new Promise((resolve) => (resolveSwitch = resolve)))
  const user = userEvent.setup()
  render(<PresetSelect session={session} />)
  const select = await screen.findByRole('combobox', { name: 'Agent preset' })
  await waitFor(() => expect(select).toHaveValue('custom'))
  await user.selectOptions(select, 'reviewer')
  expect(select).toHaveAttribute('aria-busy', 'true')
  resolveSwitch({ ...session, preset: 'reviewer' })
  await waitFor(() => expect(set).toHaveBeenCalledWith('s3', 'reviewer'))
  await waitFor(() => expect(select).not.toHaveAttribute('aria-busy'))

  vi.spyOn(api, 'listAgentPresets').mockRejectedValueOnce(new Error('down'))
  render(<PresetSelect session={{ ...session, id: 's4' }} />)
  const failed = await screen.findAllByRole('combobox', { name: 'Agent preset' })
  expect(failed.length).toBeGreaterThan(0)
})


it('treats a stored default preset as the default option', async () => {
  vi.spyOn(api, 'listAgentPresets').mockResolvedValue(presets)
  const session = { id: 's5', agent: 'native' as const, cwd: '/repo', status: 'idle' as const, preset: 'default' }
  render(<PresetSelect session={session} />)
  const select = await screen.findByRole('combobox', { name: 'Agent preset' })
  await waitFor(() => expect(screen.getByRole('option', { name: 'Reviewer' })).toBeInTheDocument())
  expect(select).toHaveValue('')
  expect(screen.queryByRole('option', { name: /unavailable/ })).toBeNull()
})
