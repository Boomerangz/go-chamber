import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '../../lib/api'
import { resetStore, useSessionStore } from '../../stores/session'
import NativeMCPSettings from './NativeMCPSettings'

describe('NativeMCPSettings', () => {
  beforeEach(() => {
    resetStore()
    useSessionStore.setState({ activeId: 's1' })
  })
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('lists MCP servers expanded with switch toggles and inspects server tools', async () => {
    const server: api.NativeMCPServer = {
      name: 'github',
      scope: 'personal',
      enabled: true,
      url: 'https://mcp.example.com',
    }
    vi.spyOn(api, 'listNativeMCP').mockResolvedValue({ project: '/repo', servers: [server] })
    const saveSpy = vi.spyOn(api, 'saveNativeMCP').mockResolvedValue({ project: '/repo', servers: [{ ...server, enabled: false }] })
    const testSpy = vi.spyOn(api, 'testNativeMCP').mockResolvedValue({
      ok: true,
      serverName: 'github',
      durationMs: 42,
      tools: [{ name: 'mcp_github_list_issues', description: 'List repo issues' }],
    })

    render(<NativeMCPSettings />)
    expect(await screen.findByText('github')).toBeVisible()

    await userEvent.click(screen.getByRole('button', { name: 'Test & inspect tools' }))
    expect(testSpy).toHaveBeenCalledWith('s1', { scope: 'personal', name: 'github' })
    expect(await screen.findByText(/Connected · 1 tool/)).toBeVisible()
    expect(screen.getByText('mcp_github_list_issues')).toBeVisible()

    await userEvent.click(screen.getByRole('checkbox', { name: 'Enable github' }))
    expect(saveSpy).toHaveBeenCalledWith('s1', { ...server, enabled: false })
  })
})
