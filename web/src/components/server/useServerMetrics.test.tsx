import { act, renderHook } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { useServerMetrics } from './useServerMetrics'

afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals() })

function stalledFetch() {
  let signal: AbortSignal
  const fetch = vi.fn((_path: string, init: RequestInit) => {
    signal = init.signal!
    const body = () => new Promise<string>((_resolve, reject) => {
      signal.addEventListener('abort', () => reject(signal.reason), { once: true })
    })
    return Promise.resolve({ status: 200, text: body, json: body })
  })
  vi.stubGlobal('fetch', fetch)
  return { fetch, aborted: () => signal.aborted }
}

it('times out a stalled body and resumes polling', async () => {
  vi.useFakeTimers()
  const request = stalledFetch()
  const { result, unmount } = renderHook(() => useServerMetrics(true))
  await act(async () => { await vi.advanceTimersByTimeAsync(35000) })
  expect(result.current.error).toBe(true)
  expect(request.fetch.mock.calls.length).toBeGreaterThan(1)
  unmount()
})

it('aborts body consumption on unmount', async () => {
  vi.useFakeTimers()
  const request = stalledFetch()
  const { unmount } = renderHook(() => useServerMetrics(true))
  await act(async () => { await vi.advanceTimersByTimeAsync(0) })
  unmount()
  expect(request.aborted()).toBe(true)
})
