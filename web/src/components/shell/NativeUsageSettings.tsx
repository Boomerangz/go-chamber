import { useEffect, useState } from 'react'
import { getNativeUsage, type NativeUsageReport, type NativeUsageTotals } from '../../lib/api'
import { describeError } from '../../stores/notices'

const count = new Intl.NumberFormat()
const usd = new Intl.NumberFormat(undefined, { style: 'currency', currency: 'USD', maximumFractionDigits: 6 })
const date = new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric', timeZone: 'UTC' })
const providerNames: Record<string, string> = { openrouter: 'OpenRouter', codex: 'Codex' }
const tokens = (value: NativeUsageTotals) => value.inputTokens + value.outputTokens
const shortDay = (day: string) => date.format(new Date(`${day}T00:00:00Z`))

function cost(value: NativeUsageTotals) {
  if (!value.costReports) return 'Not reported'
  if (value.costUsd > 0 && value.costUsd < 0.000001) return `<${usd.format(0.000001)}`
  return usd.format(value.costUsd)
}

export default function NativeUsageSettings() {
  const [expanded, setExpanded] = useState(false)
  return <section aria-label="Native usage history" className="native-usage">
    <h5 className="section-title">
      <button type="button" className="btn btn-xs" data-setting="usage" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>Native usage</button>
    </h5>
    {expanded && <UsageHistory />}
  </section>
}

function UsageHistory() {
  const [days, setDays] = useState(30)
  const [report, setReport] = useState<NativeUsageReport>()
  const [error, setError] = useState('')
  const [generation, setGeneration] = useState(0)
  useEffect(() => {
    const controller = new AbortController()
    getNativeUsage(days, controller.signal).then(
      (value) => { if (!controller.signal.aborted) setReport(value) },
      (err: unknown) => { if (!controller.signal.aborted) setError(describeError(err)) },
    )
    return () => controller.abort()
  }, [days, generation])

  const reload = () => {
    setError('')
    setReport(undefined)
    setGeneration((value) => value + 1)
  }
  return <>
    <div className="chat-defaults-actions">
      <label>Usage period <select className="field field-sm" value={days} onChange={(event) => {
        setError('')
        setReport(undefined)
        setDays(Number(event.target.value))
      }}>
        <option value={7}>Last 7 days</option><option value={30}>Last 30 days</option><option value={90}>Last 90 days</option>
      </select></label>
      <button type="button" className="btn btn-xs" disabled={!report && !error} onClick={reload}>Refresh</button>
    </div>
    {error ? <p role="alert">{error}</p> : report ? <UsageReport report={report} /> : <p role="status">Loading usage…</p>}
  </>
}

function UsageReport({ report }: { report: NativeUsageReport }) {
  const { total } = report
  if (!total.requests) return <p className="settings-label">No recorded Native usage in this period.</p>
  return <>
    <dl className="native-usage-totals">
      <div><dt>Input tokens</dt><dd>{count.format(total.inputTokens)}</dd>
        <dd className="settings-label">{count.format(total.cachedInput)} cached</dd></div>
      <div><dt>Output tokens</dt><dd>{count.format(total.outputTokens)}</dd>
        <dd className="settings-label">{count.format(total.reasoning)} reasoning</dd></div>
      <div><dt>Reported cost</dt><dd>{cost(total)}</dd>
        <dd className="settings-label">{count.format(total.costReports)} of {count.format(total.requests)} requests</dd></div>
    </dl>
    <UsageChart report={report} />
    <UsageTable title="Usage by provider" items={report.providers.map((row) => ({
      key: row.provider, label: providerNames[row.provider] ?? row.provider, row,
    }))} />
    <UsageTable title="Usage by model" items={report.models.map((row) => ({
      key: `${row.provider}:${row.model}`,
      label: row.model, secondary: providerNames[row.provider] ?? row.provider, row,
    }))} />
    <details>
      <summary>Daily totals</summary>
      <UsageTable title="Usage by day" items={[...report.daily].reverse().map((row) => ({
        key: row.day, label: shortDay(row.day), row,
      }))} />
    </details>
  </>
}

function UsageChart({ report }: { report: NativeUsageReport }) {
  const largest = Math.max(1, ...report.daily.map(tokens))
  return <figure className="native-usage-figure">
    <figcaption>Daily Native token usage</figcaption>
    <div role="img" aria-label={`Daily Native token usage from ${report.start} to ${report.end}`}
      className="native-usage-chart" style={{ gridTemplateColumns: `repeat(${report.daily.length}, minmax(0, 1fr))` }}>
      {report.daily.map((day) => <div key={day.day} className="native-usage-column"
        title={`${day.day} UTC · ${count.format(tokens(day))} tokens`}>
        <span className="native-usage-output" style={{ height: `${100 * day.outputTokens / largest}%` }} />
        <span className="native-usage-input" style={{ height: `${100 * day.inputTokens / largest}%` }} />
      </div>)}
    </div>
    <div className="native-usage-axis settings-label"><time dateTime={report.start}>{shortDay(report.start)}</time>
      <span>UTC</span><time dateTime={report.end}>{shortDay(report.end)}</time></div>
    <p className="native-usage-legend settings-label"><span>Input</span><span>Output</span></p>
  </figure>
}

function UsageTable({ title, items }: { title: string, items: {
  key: string, label: string, secondary?: string, row: NativeUsageTotals,
}[] }) {
  return <div className="native-usage-table-wrap">
    <table className="native-usage-table">
      <caption>{title}</caption>
      <thead><tr><th scope="col">Name</th><th scope="col">Tokens</th><th scope="col">Cost</th></tr></thead>
      <tbody>{items.map(({ key, label, secondary, row }) => <tr key={key}>
        <th scope="row">{label}{secondary && <small>{secondary}</small>}</th>
        <td>{count.format(tokens(row))}</td>
        <td>{cost(row)}{row.costReports > 0 && row.costReports < row.requests && <small>{row.costReports}/{row.requests} requests</small>}</td>
      </tr>)}</tbody>
    </table>
  </div>
}
