import { useEffect, useState } from 'react'
import { requestJSON } from '../../lib/api'

export interface ServerMetrics {
  sampledAt: string
  cores: number
  cpuPercent: number | null
  memoryTotal: number
  memoryUsed: number
  load: [number, number, number]
  processesPartial: boolean
  processes: { pid: number; name: string; cpuPercent: number | null; memoryBytes: number; sessionIds?: string[] }[]
}
export interface State { data: ServerMetrics | null; error: boolean }

export function useServerMetrics(enabled: boolean): State {
  const [state, setState] = useState<State>({ data: null, error: false })
  useEffect(() => {
    if (!enabled) return
    let stopped = false
    let timer: ReturnType<typeof setTimeout>
    const controller = new AbortController()
    async function poll() {
      if (document.visibilityState !== 'hidden') {
        try {
          const data = await requestJSON<ServerMetrics>('/api/server', { signal: controller.signal })
          if (!stopped) setState({ data, error: false })
        } catch {
          if (!stopped) setState((s) => ({ ...s, error: true }))
        }
      }
      if (!stopped) timer = setTimeout(() => void poll(), 5000)
    }
    void poll()
    return () => { stopped = true; clearTimeout(timer); controller.abort() }
  }, [enabled])
  return state
}
