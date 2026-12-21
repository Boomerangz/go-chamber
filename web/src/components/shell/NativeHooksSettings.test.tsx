import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '../../lib/api'
import { resetStore, useSessionStore } from '../../stores/session'
import NativeHooksSettings from './NativeHooksSettings'

describe('NativeHooksSettings', () => {
  beforeEach(() => {
    resetStore()
    useSessionStore.setState({ activeId: 's1' })
  })
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('creates, tests, toggles, and deletes standalone Native hooks', async () => {
    const savedHook: api.NativeHookEntry = {
      id: 'lint-guard',
      name: 'Lint Guard',
      scope: 'personal',
      event: 'tool.before',
      command: '/bin/true',
      args: [],
      timeoutSeconds: 10,
      tools: ['bash', 'mcp_*'],
      enabled: true,
    }
    vi.spyOn(api, 'listNativeHooks').mockResolvedValue({ project: '/repo', hooks: [] })
    const saveSpy = vi.spyOn(api, 'saveNativeHook')
      .mockResolvedValueOnce({ project: '/repo', hooks: [savedHook] })
      .mockResolvedValueOnce({ project: '/repo', hooks: [{ ...savedHook, enabled: false }] })
    const testSpy = vi.spyOn(api, 'testNativeHook').mockResolvedValue({
      ok: true,
      event: 'tool.before',
      exitCode: 0,
      durationMs: 12,
      decision: 'allow',
    })
    const delSpy = vi.spyOn(api, 'removeNativeHook').mockResolvedValue({ project: '/repo', hooks: [] })

    render(<NativeHooksSettings />)
    await screen.findByText('No standalone hooks configured yet.')

    await userEvent.click(screen.getByRole('button', { name: 'Add hook' }))
    await userEvent.type(screen.getByLabelText('Hook id'), 'lint-guard')
    await userEvent.type(screen.getByLabelText('Name'), 'Lint Guard')
    await userEvent.type(screen.getByLabelText('Command'), '/bin/true')
    await userEvent.type(screen.getByLabelText(/Tool filter/), 'bash, mcp_*')
    await userEvent.click(screen.getByRole('button', { name: 'Save hook' }))

    expect(saveSpy).toHaveBeenNthCalledWith(1, 'personal', {
      id: 'lint-guard',
      name: 'Lint Guard',
      event: 'tool.before',
      command: '/bin/true',
      args: [],
      timeoutSeconds: 10,
      tools: ['bash', 'mcp_*'],
      enabled: true,
    }, { session: 's1' })
    expect(await screen.findByText('Lint Guard')).toBeVisible()

    // Test hook
    await userEvent.click(screen.getByRole('button', { name: 'Test hook' }))
    expect(testSpy).toHaveBeenCalled()
    expect(await screen.findByText(/decision: allow/)).toBeVisible()

    // Toggle off
    await userEvent.click(screen.getByRole('checkbox', { name: 'Enable hook Lint Guard' }))
    expect(saveSpy).toHaveBeenNthCalledWith(2, 'personal', expect.objectContaining({ id: 'lint-guard', enabled: false }), { session: 's1' })

    // Delete
    await userEvent.click(screen.getByRole('button', { name: 'Delete' }))
    expect(delSpy).toHaveBeenCalledWith('personal', 'lint-guard', { session: 's1' })
  })
})
