import { useCallback, useEffect, useRef, useState } from 'react'
import { RefreshCw } from 'lucide-react'
import { icon } from '../icon'
import { getTrajectory, type TrajectoryTurn } from '../../lib/api'

interface Props {
  sessionId: string
  sessionStatus?: string
}

export default function TrajectoryPanel({ sessionId, sessionStatus }: Props) {
  const [turns, setTurns] = useState<TrajectoryTurn[]>([])
  const [before, setBefore] = useState<number>(0)
  const [hasMore, setHasMore] = useState(false)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const genRef = useRef(0)
  const controllerRef = useRef<AbortController | null>(null)

  const loadLatest = useCallback(async () => {
    controllerRef.current?.abort()
    const controller = new AbortController()
    controllerRef.current = controller
    const gen = genRef.current
    setLoading(true)
    setError(null)
    try {
      const page = await getTrajectory(sessionId, undefined, 5, controller.signal)
      if (controller.signal.aborted || genRef.current !== gen) return
      setTurns(Array.isArray(page?.turns) ? page.turns : [])
      setBefore(page?.before ?? 0)
      setHasMore(Boolean(page?.hasMore))
    } catch (err) {
      if (controller.signal.aborted || genRef.current !== gen) return
      setError(err instanceof Error ? err.message : 'Failed to load trajectory')
    } finally {
      if (genRef.current === gen && !controller.signal.aborted) {
        setLoading(false)
      }
    }
  }, [sessionId])

  useEffect(() => {
    genRef.current += 1
    controllerRef.current?.abort()
    setTurns([])
    setBefore(0)
    setHasMore(false)
    setError(null)
  }, [sessionId])

  useEffect(() => {
    void loadLatest()
    return () => {
      controllerRef.current?.abort()
    }
  }, [loadLatest, sessionStatus])

  const loadOlder = async () => {
    if (!before || loading) return
    controllerRef.current?.abort()
    const controller = new AbortController()
    controllerRef.current = controller
    const gen = genRef.current
    setLoading(true)
    try {
      const page = await getTrajectory(sessionId, before, 5, controller.signal)
      if (controller.signal.aborted || genRef.current !== gen) return
      const incoming = Array.isArray(page?.turns) ? page.turns : []
      setTurns((prev) => {
        const seen = new Set(prev.map((t) => t.key))
        const fresh = incoming.filter((t) => !seen.has(t.key))
        return [...fresh, ...prev]
      })
      setBefore(page?.before ?? 0)
      setHasMore(Boolean(page?.hasMore))
    } catch (err) {
      if (controller.signal.aborted || genRef.current !== gen) return
      setError(err instanceof Error ? err.message : 'Failed to load older turns')
    } finally {
      if (genRef.current === gen && !controller.signal.aborted) {
        setLoading(false)
      }
    }
  }

  return (
    <section className="trajectory-panel" aria-label="Execution trajectory">
      <header style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', padding: '8px 10px', borderBottom: '1px solid var(--rule)' }}>
        <span>Trajectory ({turns.length} {turns.length === 1 ? 'turn' : 'turns'})</span>
        <button type="button" className="btn btn-ghost btn-icon" aria-label="Refresh trajectory" onClick={() => void loadLatest()}>
          <RefreshCw {...icon(14)} />
        </button>
      </header>
      <div style={{ flex: 1, overflow: 'auto', padding: '8px 10px' }}>
        {hasMore && (
          <button type="button" className="btn btn-ghost" disabled={loading} onClick={() => void loadOlder()} style={{ marginBottom: '8px' }}>
            Load older turns
          </button>
        )}
        {error && (
          <div role="alert" style={{ color: 'var(--bad)', marginBottom: '8px' }}>
            {error}{' '}
            <button type="button" className="btn btn-ghost" onClick={() => void loadLatest()}>
              Retry
            </button>
          </div>
        )}
        {loading && turns.length === 0 && !error && <div style={{ color: 'var(--ink-3)' }}>Loading trajectory…</div>}
        {!loading && turns.length === 0 && !error && <div style={{ color: 'var(--ink-3)' }}>No activity yet</div>}
        {turns.map((turn, idx) => (
          <div key={turn.key} style={{ borderBottom: '1px solid var(--rule)', paddingBottom: '8px', marginBottom: '8px', minWidth: 0 }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', gap: '8px', fontWeight: 500, minWidth: 0 }}>
              <span style={{ minWidth: 0, overflowWrap: 'anywhere' }}>
                Turn {idx + 1} · {turn.status}
              </span>
              <span style={{ color: 'var(--ink-3)', fontVariantNumeric: 'tabular-nums', flex: 'none' }}>
                {turn.durationMs != null ? `${turn.durationMs} ms` : '—'}
                {turn.usage?.reported && turn.usage?.totalTokens ? ` · ${turn.usage.totalTokens} tok` : ''}
              </span>
            </div>
            {(turn.records ?? []).map((rec) => (
              <details key={rec.id} style={{ marginTop: '4px', paddingLeft: '8px', minWidth: 0 }}>
                <summary style={{ cursor: 'pointer', display: 'flex', justifyContent: 'space-between', gap: '8px', minWidth: 0 }}>
                  <span style={{ minWidth: 0, overflowWrap: 'anywhere' }}>
                    <span className="mono">{rec.name || rec.kind}</span>
                    {rec.path && <span className="mono"> {rec.path}</span>}
                    {rec.exitCode != null && <span> [exit {rec.exitCode}]</span>}
                  </span>
                  <span style={{ color: 'var(--ink-3)', fontVariantNumeric: 'tabular-nums', flex: 'none' }}>
                    {rec.durationMs != null ? `${rec.durationMs} ms` : rec.waitedMs != null ? `${rec.waitedMs} ms wait` : '—'}
                  </span>
                </summary>
                <div style={{ padding: '6px', background: 'var(--paper-2)', marginTop: '4px', fontSize: '12px', minWidth: 0, overflow: 'hidden' }}>
                  {rec.ttftMs != null && <div>TTFT: {rec.ttftMs} ms</div>}
                  {rec.input && <pre className="mono" style={{ maxHeight: '160px', overflow: 'auto', margin: '4px 0 0', whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{rec.input}</pre>}
                  {rec.output && <pre className="mono" style={{ maxHeight: '200px', overflow: 'auto', margin: '4px 0 0', whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{rec.output}</pre>}
                  {rec.diff && <pre className="mono" style={{ maxHeight: '200px', overflow: 'auto', margin: '4px 0 0', whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{rec.diff}</pre>}
                </div>
              </details>
            ))}
          </div>
        ))}
      </div>
    </section>
  )
}
