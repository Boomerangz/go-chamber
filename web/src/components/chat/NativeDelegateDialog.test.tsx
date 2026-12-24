import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '../../lib/api'
import { useCLIs } from '../../lib/clis'
import { useSessionStore } from '../../stores/session'
import NativeDelegateDialog from './NativeDelegateDialog'

describe('NativeDelegateDialog', () => {
  beforeEach(() => {
    HTMLDialogElement.prototype.showModal = vi.fn(function (this: HTMLDialogElement) {
      this.setAttribute('open', '')
    })
    HTMLDialogElement.prototype.close = vi.fn(function (this: HTMLDialogElement) {
      this.removeAttribute('open')
    })
    useCLIs.setState({
      clis: [
        { agent: 'claude', found: true },
        { agent: 'codex', found: true },
        { agent: 'opencode', found: true },
        { agent: 'antigravity', found: true },
      ],
    })
    useSessionStore.setState({
      models: {
        native: [{ id: 'openrouter:m1', name: 'M1' }],
        claude: [{ id: 'claude-sonnet-4', name: 'Sonnet 4' }],
      },
      modelsError: {},
      loadModels: vi.fn().mockResolvedValue(undefined),
      loadSessions: vi.fn().mockResolvedValue(undefined),
      selectSession: vi.fn().mockResolvedValue(undefined),
    })
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('shows Antigravity full access only within the parent ceiling and submits it', async () => {
    const delegateSpy = vi.spyOn(api, 'delegateNativeTask').mockResolvedValue({ id: 'child-1', agent: 'antigravity', cwd: '/w', status: 'running' } as api.Session)
    vi.spyOn(api, 'listFolders').mockResolvedValue({ path: '/', home: '/', folders: [] })
    const { rerender } = render(<NativeDelegateDialog session={{ id: 'root-1', agent: 'native', cwd: '/w', status: 'idle', permissionMode: 'safety-net' }} onClose={vi.fn()} />)
    fireEvent.change(screen.getByLabelText('Agent'), { target: { value: 'antigravity' } })
    expect(screen.queryByRole('option', { name: /Full access/ })).toBeNull()
    expect(screen.getByRole('option', { name: 'Safety Net (accept-edits)' })).toBeInTheDocument()
    rerender(<NativeDelegateDialog session={{ id: 'root-1', agent: 'native', cwd: '/w', status: 'idle', permissionMode: 'full-access' }} onClose={vi.fn()} />)
    expect(screen.getByRole('option', { name: 'Full access (full-access)' })).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Permissions'), { target: { value: 'full-access' } })
    fireEvent.change(screen.getByLabelText('Task'), { target: { value: 'Audit module' } })
    fireEvent.click(screen.getByRole('button', { name: 'Start subagent' }))
    await waitFor(() => expect(delegateSpy).toHaveBeenCalledWith('root-1', {
      agent: 'antigravity', task: 'Audit module', model: '', permissionMode: 'full-access', worktree: false,
    }))
  })

  it('does not submit a permission above a lowered parent ceiling', async () => {
    const delegateSpy = vi.spyOn(api, 'delegateNativeTask').mockResolvedValue({ id: 'child-1', agent: 'antigravity', cwd: '/w', status: 'running' } as api.Session)
    vi.spyOn(api, 'listFolders').mockResolvedValue({ path: '/', home: '/', folders: [] })
    const { rerender } = render(<NativeDelegateDialog session={{ id: 'root-1', agent: 'native', cwd: '/w', status: 'idle', permissionMode: 'full-access' }} onClose={vi.fn()} />)
    fireEvent.change(screen.getByLabelText('Agent'), { target: { value: 'antigravity' } })
    fireEvent.change(screen.getByLabelText('Permissions'), { target: { value: 'full-access' } })
    rerender(<NativeDelegateDialog session={{ id: 'root-1', agent: 'native', cwd: '/w', status: 'idle', permissionMode: 'safety-net' }} onClose={vi.fn()} />)
    fireEvent.change(screen.getByLabelText('Task'), { target: { value: 'Audit' } })
    fireEvent.click(screen.getByRole('button', { name: 'Start subagent' }))
    await waitFor(() => expect(delegateSpy).toHaveBeenCalledWith('root-1', expect.objectContaining({ permissionMode: '' })))
  })

  it('supports selecting an external agent and disables opencode outside full-access', async () => {
    const delegateSpy = vi.spyOn(api, 'delegateNativeTask').mockResolvedValue({
      id: 'child-1',
      agent: 'claude',
      cwd: '/w',
      status: 'running',
      parentId: 'root-1',
    } as api.Session)
    vi.spyOn(api, 'listFolders').mockResolvedValue({ path: '/', home: '/', folders: [] })

    const onClose = vi.fn()
    render(
      <NativeDelegateDialog
        session={{ id: 'root-1', agent: 'native', cwd: '/w', status: 'idle', permissionMode: 'auto' } as api.Session}
        onClose={onClose}
      />,
    )

    const opencodeOption = screen.getByRole('option', { name: /OpenCode/ }) as HTMLOptionElement
    expect(opencodeOption.disabled).toBe(true)

    fireEvent.change(screen.getByLabelText(/Agent/), { target: { value: 'claude' } })
    expect(screen.getByRole('option', { name: 'Agent default' })).toBeTruthy()
    fireEvent.change(screen.getByLabelText(/Task/), { target: { value: 'Audit module' } })
    fireEvent.click(screen.getByRole('button', { name: 'Start subagent' }))

    await waitFor(() => {
      expect(delegateSpy).toHaveBeenCalledWith('root-1', {
        agent: 'claude',
        task: 'Audit module',
        model: '',
        permissionMode: '',
        worktree: false,
      })
    })
  })
})
