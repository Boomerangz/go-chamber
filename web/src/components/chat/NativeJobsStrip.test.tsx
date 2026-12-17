import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import * as api from '../../lib/api'
import { NativeJobsStrip } from './NativeJobsStrip'

describe('NativeJobsStrip', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('renders running jobs and cancels on click', async () => {
    const spy = vi.spyOn(api, 'cancelNativeJob').mockResolvedValue({
      id: 'bash-1',
      kind: 'bash',
      label: 'sleep 10',
      status: 'stopping',
      startedAt: '2026-01-01T00:00:00Z',
    })

    render(
      <NativeJobsStrip
        sessionId="s1"
        jobs={[{ id: 'bash-1', kind: 'bash', label: 'sleep 10', status: 'running', startedAt: '2026-01-01T00:00:00Z', outputBytes: 42 }]}
      />,
    )

    expect(screen.getByText('sleep 10')).toBeTruthy()
    expect(screen.getByText('42 B')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(spy).toHaveBeenCalledWith('s1', 'bash-1')
  })
})
