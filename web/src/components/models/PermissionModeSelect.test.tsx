import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '../../lib/api'
import { resetStore } from '../../stores/session'
import PermissionModeSelect from './PermissionModeSelect'
import { useNotices } from '../../stores/notices'

vi.mock('../../lib/api', () => ({ setPermissionMode: vi.fn() }))

beforeEach(() => {
  vi.clearAllMocks()
  vi.stubGlobal('WebSocket', undefined)
  resetStore()
  vi.mocked(api.setPermissionMode).mockImplementation(async (id, mode) => ({ id, agent: 'claude', cwd: '/p', status: 'idle', permissionMode: mode }))
})

describe('PermissionModeSelect', () => {
  it('offers the Claude modes and switches the session', async () => {
    render(<PermissionModeSelect session={{ id: 's', agent: 'claude', cwd: '/p', status: 'idle', permissionMode: 'plan' }} />)
    const select = screen.getByLabelText('Permission mode')
    expect(select).toHaveValue('plan')
    expect(screen.getAllByRole('option').map((o) => o.getAttribute('value'))).toEqual(['', 'plan', 'default', 'acceptEdits', 'bypassPermissions'])
    await userEvent.selectOptions(select, 'acceptEdits')
    expect(api.setPermissionMode).toHaveBeenCalledWith('s', 'acceptEdits')
  })

  it('names its default plainly and says where it comes from, the word "Autonomy" only where settings stack', () => {
    render(<PermissionModeSelect session={{ id: 's', agent: 'claude', cwd: '/p', status: 'idle' }} />)
    const select = screen.getByLabelText('Permission mode')
    expect(select.querySelector('option[value=""]')).toHaveTextContent(/^Default mode$/)
    expect(select).toHaveAttribute('title', 'Permission mode · default: as the Claude config sets it')
    expect(screen.getByText('Autonomy')).toHaveClass('tool-label')
  })

  it('offers the Codex presets', () => {
    render(<PermissionModeSelect session={{ id: 's', agent: 'codex', cwd: '/p', status: 'idle' }} />)
    expect(screen.getByLabelText('Permission mode')).toHaveValue('')
    expect(screen.getAllByRole('option').map((o) => o.getAttribute('value'))).toEqual(['', 'read-only', 'auto', 'full-access'])
  })

  it('offers Antigravity full access separately from auto and confirms before switching', async () => {
    render(<PermissionModeSelect session={{ id: 's', agent: 'antigravity', cwd: '/p', status: 'idle', permissionMode: 'auto' }} />)
    const select = screen.getByLabelText('Permission mode')
    expect(screen.getAllByRole('option').map((o) => o.getAttribute('value'))).toEqual(['', 'plan', 'default', 'accept-edits', 'auto', 'full-access'])
    expect(select).not.toHaveClass('mode-danger')
    await userEvent.selectOptions(select, 'full-access')
    expect(api.setPermissionMode).not.toHaveBeenCalled()
    expect(select).toHaveValue('auto')
    expect(screen.getByRole('group', { name: 'Confirm Full access' })).toHaveTextContent(/won't ask/)
    await userEvent.click(screen.getByRole('button', { name: 'Switch' }))
    expect(api.setPermissionMode).toHaveBeenCalledWith('s', 'full-access')
  })

  it('marks an Antigravity full-access session as dangerous', () => {
    render(<PermissionModeSelect session={{ id: 's', agent: 'antigravity', cwd: '/p', status: 'idle', permissionMode: 'full-access' }} />)
    expect(screen.getByLabelText('Permission mode')).toHaveValue('full-access')
    expect(screen.getByLabelText('Permission mode')).toHaveClass('mode-danger')
  })

  it('locks Antigravity full access during a turn and unlocks it when stopped', async () => {
    const session = { id: 's', agent: 'antigravity', cwd: '/p', status: 'running', permissionMode: 'full-access' } as const
    const { rerender } = render(<PermissionModeSelect session={session} />)
    const select = screen.getByLabelText('Permission mode')
    expect(select).toBeDisabled()
    expect(select).toHaveAttribute('title', expect.stringMatching(/stop.*turn/i))
    expect(select).toHaveValue('full-access')
    rerender(<PermissionModeSelect session={{ ...session, status: 'idle' }} />)
    expect(select).toBeEnabled()
    await userEvent.selectOptions(select, 'auto')
    expect(api.setPermissionMode).toHaveBeenCalledWith('s', 'auto')
  })

  it('locks Antigravity full access while background tasks remain after the turn', () => {
    const session = { id: 's', agent: 'antigravity', cwd: '/p', status: 'idle', permissionMode: 'full-access', backgroundTasks: 1 } as const
    const { rerender } = render(<PermissionModeSelect session={session} />)
    const select = screen.getByLabelText('Permission mode')
    expect(select).toBeDisabled()
    expect(select).toHaveAttribute('title', expect.stringMatching(/background tasks/i))
    rerender(<PermissionModeSelect session={{ ...session, backgroundTasks: 0 }} />)
    expect(select).toBeEnabled()
  })

  it('keeps Antigravity full access visible until the server confirms a downgrade', async () => {
    let reject: (reason: Error) => void = () => {}
    vi.mocked(api.setPermissionMode).mockImplementationOnce(() => new Promise((_, fail) => { reject = fail }))
    render(<PermissionModeSelect session={{ id: 's', agent: 'antigravity', cwd: '/p', status: 'idle', permissionMode: 'full-access' }} />)
    const select = screen.getByLabelText('Permission mode')
    await userEvent.selectOptions(select, 'auto')
    expect(select).toHaveValue('full-access')
    expect(select).toHaveClass('mode-danger')
    expect(select).toHaveAttribute('aria-busy', 'true')
    reject(new Error('session is running: stop its turn first'))
    await vi.waitFor(() => expect(select).not.toHaveAttribute('aria-busy'))
    expect(select).toHaveValue('full-access')
  })

  it('restores full access and reports the server error if the turn starts before a downgrade', async () => {
    vi.mocked(api.setPermissionMode).mockRejectedValueOnce(new Error('session is running: stop its turn first'))
    render(<PermissionModeSelect session={{ id: 's', agent: 'antigravity', cwd: '/p', status: 'idle', permissionMode: 'full-access' }} />)
    const select = screen.getByLabelText('Permission mode')
    await userEvent.selectOptions(select, 'auto')
    await vi.waitFor(() => expect(select).toHaveValue('full-access'))
    expect(useNotices.getState().notices).toEqual(expect.arrayContaining([
      expect.objectContaining({ title: "Couldn't change the permission mode", text: 'session is running: stop its turn first' }),
    ]))
  })

  it('does not lock other running permission modes or agents', () => {
    const { rerender } = render(<PermissionModeSelect session={{ id: 's', agent: 'antigravity', cwd: '/p', status: 'running', permissionMode: 'auto' }} />)
    expect(screen.getByLabelText('Permission mode')).toBeEnabled()
    rerender(<PermissionModeSelect session={{ id: 's', agent: 'codex', cwd: '/p', status: 'running', permissionMode: 'full-access' }} />)
    expect(screen.getByLabelText('Permission mode')).toBeEnabled()
  })

  it('offers Safety Net among Native presets', async () => {
    render(<PermissionModeSelect session={{ id: 's', agent: 'native', cwd: '/p', status: 'idle', permissionMode: 'auto' }} />)
    const select = screen.getByLabelText('Permission mode')
    expect(screen.getAllByRole('option').map((o) => o.getAttribute('value'))).toEqual(['', 'read-only', 'auto', 'safety-net', 'full-access'])
    await userEvent.selectOptions(select, 'safety-net')
    expect(api.setPermissionMode).toHaveBeenCalledWith('s', 'safety-net')
  })

  it('shows the new mode at once while it saves and goes back if it fails', async () => {
    let finish: (ok: boolean) => void = () => {}
    vi.mocked(api.setPermissionMode).mockImplementation(
      (id, mode) =>
        new Promise((resolve, reject) => {
          finish = (ok) => (ok ? resolve({ id, agent: 'claude', cwd: '/p', status: 'idle', permissionMode: mode }) : reject(new Error('no')))
        }),
    )
    render(<PermissionModeSelect session={{ id: 's', agent: 'claude', cwd: '/p', status: 'idle', permissionMode: 'plan' }} />)
    const select = screen.getByLabelText('Permission mode')
    await userEvent.selectOptions(select, 'acceptEdits')
    expect(select).toHaveValue('acceptEdits')
    expect(select).toHaveAttribute('aria-busy', 'true')
    expect(document.querySelector('.reviewer .busy-mark')).not.toBeNull()
    finish(false)
    await vi.waitFor(() => expect(select).toHaveValue('plan'))
    expect(select).not.toHaveAttribute('aria-busy')
    expect(document.querySelector('.reviewer .busy-mark')).toBeNull()
  })

  it('asks before switching to a mode that never asks', async () => {
    render(<PermissionModeSelect session={{ id: 's', agent: 'claude', cwd: '/p', status: 'idle', permissionMode: 'default' }} />)
    const select = screen.getByLabelText('Permission mode')
    await userEvent.selectOptions(select, 'bypassPermissions')
    expect(api.setPermissionMode).not.toHaveBeenCalled()
    expect(select).toHaveValue('default')
    const confirm = screen.getByRole('group', { name: 'Confirm Full access' })
    expect(confirm).toHaveTextContent(/won't ask/)
    // Claude takes this mode only at start: say why it will show detached.
    expect(confirm).toHaveTextContent(/restarts/)
    expect(screen.getByRole('button', { name: 'Cancel' })).toHaveFocus()
    await userEvent.click(screen.getByRole('button', { name: 'Switch' }))
    expect(api.setPermissionMode).toHaveBeenCalledWith('s', 'bypassPermissions')
    expect(screen.queryByRole('group', { name: /confirm/ })).toBeNull()
  })

  it('stays in the asking mode when the switch is cancelled', async () => {
    render(<PermissionModeSelect session={{ id: 's', agent: 'codex', cwd: '/p', status: 'idle', permissionMode: 'auto' }} />)
    await userEvent.selectOptions(screen.getByLabelText('Permission mode'), 'full-access')
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('group', { name: /confirm/ })).toBeNull()
    // Focus goes back where the question came from, not to the page.
    expect(screen.getByLabelText('Permission mode')).toHaveFocus()
    await userEvent.selectOptions(screen.getByLabelText('Permission mode'), 'full-access')
    await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(screen.getByLabelText('Permission mode')).toHaveFocus()
    expect(api.setPermissionMode).not.toHaveBeenCalled()
    expect(screen.getByLabelText('Permission mode')).toHaveValue('auto')
  })

  it('reads the modes that never ask as dangerous', () => {
    const { rerender } = render(<PermissionModeSelect session={{ id: 's', agent: 'claude', cwd: '/p', status: 'idle', permissionMode: 'bypassPermissions' }} />)
    const select = screen.getByLabelText('Permission mode')
    expect(select).toHaveClass('mode-danger')
    expect(select.getAttribute('title')).toMatch(/won't ask/)
    rerender(<PermissionModeSelect session={{ id: 's', agent: 'codex', cwd: '/p', status: 'idle', permissionMode: 'full-access' }} />)
    expect(select).toHaveClass('mode-danger')
    rerender(<PermissionModeSelect session={{ id: 's', agent: 'codex', cwd: '/p', status: 'idle', permissionMode: 'auto' }} />)
    expect(select).not.toHaveClass('mode-danger')
    expect(select.getAttribute('title')).not.toMatch(/won't ask/)
  })
})
