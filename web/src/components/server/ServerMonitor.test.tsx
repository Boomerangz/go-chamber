import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { requestJSON } from '../../lib/api'
import { ServerPage, ServerSummary } from './ServerMonitor'
import { useServerMetrics, type ServerMetrics } from './useServerMetrics'

vi.mock('../../lib/api', () => ({ requestJSON: vi.fn() }))
const metrics: ServerMetrics = { sampledAt: '2026-01-01T00:00:00Z', cores: 4, cpuPercent: 25, memoryTotal: 8*1024**3, memoryUsed: 4*1024**3, load: [1,2,3], processesPartial: false, processes: [
  { pid: 1, name: 'cpu-worker', cpuPercent: 150, memoryBytes: 100 },
  { pid: 2, name: 'ram-worker', cpuPercent: null, memoryBytes: 200 },
] }
afterEach(() => { vi.useRealTimers(); vi.resetAllMocks() })
it('shows host metrics and sorts processes by CPU or RAM', () => {
  render(<ServerPage state={{ data: metrics, error: false }} />)
  expect(screen.getByText('25.0%')).toBeInTheDocument()
  expect(screen.getByText('4.0 / 8.0 GiB')).toBeInTheDocument()
  expect(screen.getByText('1.00 / 2.00 / 3.00')).toBeInTheDocument()
  expect(screen.getAllByRole('row')[1]).toHaveTextContent('cpu-worker')
  fireEvent.change(screen.getByLabelText('Sort processes'), { target: { value: 'memory' } })
  expect(screen.getAllByRole('row')[1]).toHaveTextContent('ram-worker')
})
it('does not show stale summary numbers on failure', () => {
 render(<ServerSummary state={{ data: metrics, error: true }} />)
 expect(screen.getByRole('button')).toHaveTextContent('Server unavailable')
 expect(screen.queryByText(/25/)).not.toBeInTheDocument()
})
it('shows warming up and partial process visibility', () => {
 render(<ServerPage state={{ data: { ...metrics, cpuPercent: null, processesPartial: true }, error: false }} />)
 expect(screen.getByText(/Warming up/)).toBeInTheDocument()
 expect(screen.getByText(/Some processes could not be read/)).toBeInTheDocument()
})
it('polls, handles failure, recovers and stops on unmount', async () => {
 vi.useFakeTimers()
 vi.mocked(requestJSON).mockResolvedValue(metrics)
 function Probe() { const state = useServerMetrics(true); return <ServerSummary state={state} /> }
 const view = render(<Probe />)
 await act(async () => { await vi.advanceTimersByTimeAsync(0) })
 expect(screen.getByRole('button')).toHaveTextContent('25%')
 vi.mocked(requestJSON).mockRejectedValueOnce(new Error('offline'))
 await act(async () => { await vi.advanceTimersByTimeAsync(5000) })
 expect(screen.getByRole('button')).toHaveTextContent('unavailable')
 await act(async () => { await vi.advanceTimersByTimeAsync(5000) })
 expect(screen.getByRole('button')).toHaveTextContent('25%')
 view.unmount()
 await vi.advanceTimersByTimeAsync(10000)
 expect(requestJSON).toHaveBeenCalledTimes(3)
})
it('does not collect while offline', async () => {
 function Probe() { useServerMetrics(false); return null }
 render(<Probe />)
 await waitFor(() => expect(requestJSON).not.toHaveBeenCalled())
})
