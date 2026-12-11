let enabled = false
let revision = 0
const listeners = new Set<(on: boolean) => void>()

export function rtcEnabled(): boolean { return enabled }

export function setRTCEnabled(on: boolean): void {
  revision++
  if (enabled === on) return
  enabled = on
  for (const listener of listeners) listener(on)
}

export async function refreshRTCEnabled(signal: AbortSignal): Promise<void> {
  const started = revision
  try {
    const response = await fetch('/api/rtc/config', { credentials: 'same-origin', cache: 'no-store', signal })
    if (!response.ok) return
    const config = await response.json() as { enabled?: boolean }
    if (!signal.aborted && started === revision) setRTCEnabled(config.enabled === true)
  } catch { return }
}

export function onRTCChange(listener: (on: boolean) => void): () => void {
  listeners.add(listener)
  return () => listeners.delete(listener)
}
