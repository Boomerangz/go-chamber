import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import * as api from '../../lib/api'
import NativeWebSettings from './NativeWebSettings'

describe('NativeWebSettings', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('loads, validates, and saves web settings', async () => {
    vi.spyOn(api, 'getNativeWebSettings').mockResolvedValue({
      enabled: false,
      fetchEnabled: false,
      provider: 'brave',
      timeoutSeconds: 15,
      fetchTimeoutSeconds: 20,
      maxResults: 5,
    })
    const saveSpy = vi.spyOn(api, 'saveNativeWebSettings').mockResolvedValue({
      enabled: true,
      fetchEnabled: true,
      provider: 'searxng',
      endpoint: 'http://localhost:8080',
      timeoutSeconds: 15,
      fetchTimeoutSeconds: 20,
      maxResults: 5,
    })

    render(<NativeWebSettings />)

    const saveBtn = await screen.findByRole('button', { name: 'Save web settings' })
    await waitFor(() => expect((saveBtn as HTMLButtonElement).disabled).toBe(false))

    fireEvent.click(screen.getByLabelText('Enable web_search'))
    // Brave without credentialEnv disables save.
    expect((saveBtn as HTMLButtonElement).disabled).toBe(true)

    fireEvent.change(screen.getByLabelText('Search provider'), { target: { value: 'searxng' } })
    fireEvent.change(screen.getByLabelText('Endpoint URL'), { target: { value: 'http://localhost:8080' } })
    fireEvent.click(screen.getByLabelText('Enable web_fetch'))
    expect((saveBtn as HTMLButtonElement).disabled).toBe(false)

    fireEvent.click(saveBtn)
    await screen.findByText('Web settings saved')
    expect(saveSpy).toHaveBeenCalledWith(expect.objectContaining({
      enabled: true,
      fetchEnabled: true,
      provider: 'searxng',
      endpoint: 'http://localhost:8080',
    }))
  })
})
