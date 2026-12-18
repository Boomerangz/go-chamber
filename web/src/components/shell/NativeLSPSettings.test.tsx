import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import * as api from '../../lib/api'
import { useSessionStore } from '../../stores/session'
import NativeLSPSettings from './NativeLSPSettings'

describe('NativeLSPSettings', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('lists, creates, and deletes LSP servers', async () => {
    useSessionStore.setState({ activeId: 's1' })
    vi.spyOn(api, 'listNativeLSP').mockResolvedValueOnce({ project: '/proj', servers: [] })
    const saveSpy = vi.spyOn(api, 'saveNativeLSP').mockResolvedValueOnce({
      project: '/proj',
      servers: [{ name: 'gopls', scope: 'personal', enabled: true, command: 'gopls', args: ['serve'], extensions: { '.go': 'go' } }],
    })
    const delSpy = vi.spyOn(api, 'removeNativeLSP').mockResolvedValueOnce({ project: '/proj', servers: [] })

    render(<NativeLSPSettings />)
    expect(await screen.findByText(/No language servers configured/)).toBeTruthy()

    fireEvent.click(screen.getByRole('button', { name: 'Add LSP server' }))
    fireEvent.change(screen.getByLabelText('LSP server name'), { target: { value: 'gopls' } })
    fireEvent.change(screen.getByLabelText('Command'), { target: { value: 'gopls' } })
    fireEvent.change(screen.getByLabelText(/Arguments/), { target: { value: 'serve' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save LSP server' }))

    await waitFor(() => {
      expect(saveSpy).toHaveBeenCalledWith(
        'personal',
        { name: 'gopls', enabled: true, command: 'gopls', args: ['serve'], extensions: { '.go': 'go' }, env: undefined },
        's1',
      )
    })
    expect(await screen.findByText('gopls', { selector: 'strong' })).toBeTruthy()

    fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
    await waitFor(() => {
      expect(delSpy).toHaveBeenCalledWith('personal', 'gopls', 's1')
    })
  })

  it('locks name/scope during edit and validates malformed or duplicate pairs', async () => {
    useSessionStore.setState({ activeId: 's1' })
    vi.spyOn(api, 'listNativeLSP').mockResolvedValueOnce({
      project: '/proj',
      servers: [{ name: 'gopls', scope: 'project', enabled: true, command: 'gopls', extensions: { '.go': 'go' } }],
    })
    const saveSpy = vi.spyOn(api, 'saveNativeLSP')

    render(<NativeLSPSettings />)
    fireEvent.click(await screen.findByRole('button', { name: 'Edit' }))

    expect((screen.getByLabelText('LSP server name') as HTMLInputElement).disabled).toBe(true)
    expect((screen.getByLabelText('LSP scope') as HTMLSelectElement).disabled).toBe(true)

    // Malformed extension line without '='
    fireEvent.change(screen.getByLabelText(/Extensions/), { target: { value: '.go' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save LSP server' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(/expected KEY=VALUE/)
    expect(saveSpy).not.toHaveBeenCalled()

    // Duplicate extension key
    fireEvent.change(screen.getByLabelText(/Extensions/), { target: { value: '.go=go\n.go=golang' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save LSP server' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(/duplicate key/)
    expect(saveSpy).not.toHaveBeenCalled()
  })
})
