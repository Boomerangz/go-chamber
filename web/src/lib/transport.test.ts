import { afterEach, expect, it, vi } from 'vitest'
import { onRTCChange, refreshRTCEnabled, rtcEnabled, setRTCEnabled } from './transport'

afterEach(() => {
  setRTCEnabled(false)
  vi.unstubAllGlobals()
  localStorage.clear()
})

it('starts disabled and ignores the old device preference', () => {
  localStorage.setItem('gc.terminal.rtc', 'on')
  expect(rtcEnabled()).toBe(false)
})

it('loads the server setting, notifies subscribers and stops after unsubscribe', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true, json: async () => ({ enabled: true }) }))
  const seen: boolean[] = []
  const stop = onRTCChange((on) => seen.push(on))
  await refreshRTCEnabled(new AbortController().signal)
  expect(rtcEnabled()).toBe(true)
  setRTCEnabled(true)
  setRTCEnabled(false)
  stop()
  setRTCEnabled(true)
  expect(seen).toEqual([true, false])
  expect(localStorage.getItem('gc.terminal.rtc')).toBeNull()
})

it('does not apply a server read that started before a newer save', async () => {
  let finish!: (response: unknown) => void
  vi.stubGlobal('fetch', vi.fn(() => new Promise((resolve) => { finish = resolve })))
  const refresh = refreshRTCEnabled(new AbortController().signal)
  setRTCEnabled(false)
  finish({ ok: true, json: async () => ({ enabled: true }) })
  await refresh
  expect(rtcEnabled()).toBe(false)
})

it('does not enable RTC when the server is unavailable or the read is cancelled', async () => {
  const controller = new AbortController()
  const fetcher = vi.fn()
    .mockRejectedValueOnce(new Error('offline'))
    .mockResolvedValueOnce({ ok: false })
    .mockResolvedValueOnce({ ok: true, json: async () => ({ enabled: true }) })
  vi.stubGlobal('fetch', fetcher)
  await refreshRTCEnabled(controller.signal)
  await refreshRTCEnabled(controller.signal)
  const refresh = refreshRTCEnabled(controller.signal)
  controller.abort()
  await refresh
  expect(rtcEnabled()).toBe(false)
})
