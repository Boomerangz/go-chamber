import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import * as api from '../../lib/api'
import { NativeTeamPanel } from './NativeTeamPanel'

describe('NativeTeamPanel', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('loads team board, expands tasks with warnings, and refreshes on revision bump', async () => {
    const spy = vi.spyOn(api, 'getTeamBoard').mockResolvedValueOnce({
      rootId: 's1',
      tasks: [
        {
          id: 'task-1',
          revision: 2,
          subject: 'Build API',
          status: 'in_progress',
          ownerId: 'c1',
          ownerName: 'Worker 1',
          updatedAt: '2026-12-18T00:00:00Z',
          blocked: false,
          ready: false,
        },
        {
          id: 'task-2',
          revision: 1,
          subject: 'Add tests',
          status: 'pending',
          blockedBy: ['task-1'],
          writeScopeWarnings: ['writeScope "a.go" overlaps with in-progress task-1'],
          updatedAt: '2026-12-18T00:00:00Z',
          blocked: true,
          ready: false,
        },
      ],
    }).mockResolvedValueOnce({
      rootId: 's1',
      tasks: [
        {
          id: 'task-1',
          revision: 3,
          subject: 'Build API',
          status: 'completed',
          ownerId: 'c1',
          ownerName: 'Worker 1',
          updatedAt: '2026-12-18T00:01:00Z',
          blocked: false,
          ready: false,
        },
      ],
    })

    const { rerender } = render(<NativeTeamPanel sessionId="s1" revision={0} />)
    const toggle = await screen.findByRole('button', { name: /Team board 0\/2 · 1 active/ })
    fireEvent.click(toggle)
    expect(screen.getByText('Build API')).toBeTruthy()
    expect(screen.getByText(/Worker 1/)).toBeTruthy()
    expect(screen.getByText(/blocked by task-1/)).toBeTruthy()
    expect(screen.getByText(/overlaps with in-progress task-1/)).toBeTruthy()

    rerender(<NativeTeamPanel sessionId="s1" revision={1} />)
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Team board 1/1' })).toBeTruthy()
    })
    expect(spy).toHaveBeenCalledTimes(2)
  })

  it('surfaces initial load errors even before a board snapshot exists', async () => {
    vi.spyOn(api, 'getTeamBoard').mockRejectedValueOnce(new Error('board unavailable'))
    render(<NativeTeamPanel sessionId="s-err" revision={0} />)
    expect(await screen.findByText('board unavailable')).toBeTruthy()
  })
})
