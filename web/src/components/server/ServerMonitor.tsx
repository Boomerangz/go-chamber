import { useState } from 'react'
import type { State } from './useServerMetrics'
import { useLayoutStore } from '../../stores/layout'
import { useSessionStore } from '../../stores/session'
import { sessionTitle } from '../../lib/sessions'
import './server.css'

const percent = (value: number | null, digits = 1) => value === null ? '—' : `${value.toFixed(digits)}%`
const gib = (value: number) => (value / 1024 ** 3).toFixed(1)

export function ServerSummary({ state }: { state: State }) {
  const { data, error } = state
  return <button type="button" className="btn btn-ghost server-summary" title="Server CPU, RAM and 1-minute load average" onClick={() => useLayoutStore.getState().setMode('server')}>
    {error ? 'Server unavailable' : !data ? 'Server…' : <>
      <span>CPU {percent(data.cpuPercent, 0)}</span>
      <span>RAM {data.memoryTotal ? Math.round(100 * data.memoryUsed / data.memoryTotal) : '—'}%</span>
      <span className="server-summary-load">LA {data.load[0].toFixed(2)}</span>
    </>}
  </button>
}

export function ServerPage({ state }: { state: State }) {
  const sessions = useSessionStore((s) => s.sessions)
  const selectSession = useSessionStore((s) => s.selectSession)
  const [sort, setSort] = useState('cpu')
  const { data, error } = state
  const processes = [...(data?.processes ?? [])].sort((a, b) => sort === 'memory' ? b.memoryBytes - a.memoryBytes || a.pid - b.pid : (b.cpuPercent ?? -1) - (a.cpuPercent ?? -1) || a.pid - b.pid)
  const visible = processes.filter((process, index) => index < 20 || process.sessionIds?.length)
  return <main className="server-page" aria-label="Server monitoring">
    <h2>Server</h2>
    <p className="server-meta">Host machine · refreshes every 5 seconds while this page is visible</p>
    {error && <p role="alert">Server metrics unavailable. Retrying automatically.{data && ' Showing the last successful sample below.'}</p>}
    {!data ? <p>{error ? 'Waiting for the server…' : 'Loading server metrics…'}</p> : <>
      <p className="server-meta">Sampled at {new Date(data.sampledAt).toLocaleTimeString()}</p>
      <section className="server-metrics" aria-label="Host resources">
        <article><h3>CPU</h3><strong>{percent(data.cpuPercent)}</strong><p>{data.cores} logical CPUs · 100% = whole host</p>{data.cpuPercent === null && <p>Warming up — waiting for the next sample</p>}</article>
        <article><h3>RAM</h3><strong>{gib(data.memoryUsed)} / {gib(data.memoryTotal)} GiB</strong><p>Total minus available memory</p></article>
        <article><h3>Load average</h3><strong>{data.load.map((v) => v.toFixed(2)).join(' / ')}</strong><p>1 / 5 / 15 minutes · not a percentage</p></article>
      </section>
      <div className="server-process-heading"><h3>Top processes</h3><label>Sort processes <select className="field field-sm" aria-label="Sort processes" value={sort} onChange={(e) => setSort(e.target.value)}><option value="cpu">CPU</option><option value="memory">RAM</option></select></label></div>
      <p className="server-meta">{visible.length} of {data.processes.length} readable processes · CPU: 100% = one logical CPU · RAM: resident memory (RSS)</p>
      {data.processesPartial && <p role="status">Some processes could not be read (permissions, exited processes or collection timeout).</p>}
      <div className="server-table-scroll"><table className="server-processes"><thead><tr><th scope="col">Process</th><th scope="col">PID</th><th scope="col">Sessions</th><th scope="col">CPU</th><th scope="col">RAM (MiB)</th></tr></thead><tbody>
        {visible.map((p) => <tr key={p.pid}><td>{p.name}</td><td>{p.pid}</td><td>{p.sessionIds?.map((id) => {
          const session = sessions.find((s) => s.id === id)
          return <div key={id}><button type="button" className="act-link" onClick={() => {
            useLayoutStore.getState().setMode('agents')
            void selectSession(id)
          }}>{session ? sessionTitle(session) : id}</button></div>
        })}</td><td>{percent(p.cpuPercent)}</td><td>{(p.memoryBytes / 1024 ** 2).toFixed(1)}</td></tr>)}
      </tbody></table></div>
      {processes.length === 0 && <p>No readable processes.</p>}
      <p className="server-meta">— means a new process or an incomplete CPU sampling interval. Command arguments are not collected.</p>
    </>}
  </main>
}
