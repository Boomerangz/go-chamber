import { useEffect, useRef, useState } from 'react'
import { Gauge, X } from 'lucide-react'
import { getSessionNativeSettings, type NativeCompactionConfig, type NativeContext } from '../../lib/api'
import { compactCount } from '../../lib/format'
import { useLayoutStore } from '../../stores/layout'
import { describeError, notify } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'
import { icon } from '../icon'
import { openSettingsAt } from '../shell/overlay'
import GitContextSources from './GitContextSources'
import { useMedia } from './useMedia'
import './NativeContext.css'

const digits = new Intl.NumberFormat('en-US')
const count = (value: number | undefined) => value === undefined ? '—' : digits.format(value)

function level(used: number, window: number) {
  const fraction = used / window
  return fraction >= 0.9 ? 'high' : fraction >= 0.75 ? 'medium' : 'low'
}

export function ContextGauge() {
  const context = useSessionStore((s) => s.chat.usage?.context)
  const [inspect, setInspect] = useState(false)
  const gauge = useRef<HTMLButtonElement>(null)
  const phone = useMedia('(max-width: 720px)')
  const text = context ? `${Math.round(context.used * 100 / context.window)}%` : ''
  const description = context
    ? `About ${count(context.used)} of ${count(context.window)} tokens`
    : 'Context details'
  const open = () => {
    if (phone) {
      useSessionStore.getState().setPane('context')
    } else {
      const layout = useLayoutStore.getState()
      if (layout.focus) {
        setInspect(true)
        return
      }
      if (layout.dock !== 'context') layout.toggleDock('context')
    }
    const panel = phone ? '.context-pane' : '.dock'
    requestAnimationFrame(() => document.querySelector<HTMLElement>(`${panel} .native-context-panel button`)?.focus())
  }
  return <><button ref={gauge} type="button" className="btn btn-ghost native-context-gauge" title={description}
    aria-label="Open context" aria-description={description} onClick={open} data-level={context && level(context.used, context.window)}>
    <Gauge {...icon(15)} />
    {text && <span>{text}</span>}
  </button>
    {inspect && <dialog className="settings focus-context" aria-label="Context" ref={node => { if (node && !node.open) node.showModal() }}
      onClose={() => { setInspect(false); gauge.current?.focus({ preventScroll: true }) }}>
      <ContextPanel onClose={event => event.currentTarget.closest('dialog')?.close()} />
    </dialog>}
  </>
}

export function ContextPanel({ mobile = false, onClose }: { mobile?: boolean; onClose?: React.MouseEventHandler<HTMLButtonElement> }) {
  const context = useSessionStore((s) => s.chat.usage?.context)
  const session = useSessionStore((s) => s.sessions.find((entry) => entry.id === s.activeId))
  const sessionId = session?.agent === 'native' ? session.id : null
  const [compactionState, setCompactionState] = useState<{ sessionId: string; config: NativeCompactionConfig } | null>(null)
  useEffect(() => {
    if (!sessionId) return
    const controller = new AbortController()
    void getSessionNativeSettings(sessionId, controller.signal).then(
      (res) => { if (!controller.signal.aborted) setCompactionState({ sessionId, config: res.compaction.effective }) },
      () => {},
    )
    return () => controller.abort()
  }, [sessionId])
  const compaction = compactionState?.sessionId === sessionId ? compactionState.config : null
  const close = () => {
    if (mobile) useSessionStore.getState().setPane('chat')
    else useLayoutStore.getState().toggleDock('context')
    requestAnimationFrame(() => document.querySelector<HTMLElement>('.native-context-gauge')?.focus())
  }
  const canCompact = Boolean(session && session.agent === 'native' && session.status !== 'running' && !session.archivedAt && !session.folderGone)
  const compactNow = () => {
    if (!canCompact) return
    void useSessionStore.getState().send('/compact').catch((err: unknown) => {
      notify({ kind: 'error', title: 'Compaction failed', text: describeError(err) })
    })
  }
  const modelId = context?.model || session?.model || 'Default model'
  return <section className="native-context-panel panel" aria-label="Context details">
    <header className="native-context-head">
      <h2>Context</h2>
      <button type="button" className="btn btn-ghost btn-icon" onClick={onClose ?? close} aria-label="Close context">
        <X {...icon(16)} />
      </button>
    </header>
    <div className="native-context-body">
      {context ? <ContextMetrics context={context} /> : <p className="native-context-empty">Context measurements appear after the next Native turn.</p>}
      {session?.agent === 'native' && (
        <section className="native-context-card" aria-label="Compaction">
          <div className="native-context-hero-top">
            <h3>Compaction</h3>
            {compaction && (
              <span className="native-context-msgs">
                {compaction.enabled ? `Auto at ${compaction.thresholdPercent}%` : 'Auto-compact off'}
              </span>
            )}
          </div>
          <div className="chat-defaults-actions">
            <button type="button" className="btn btn-xs" disabled={!canCompact} onClick={compactNow}>
              Compact now
            </button>
            <button type="button" className="btn btn-ghost btn-xs" onClick={() => openSettingsAt({ page: 'native', tab: 'runtime' })}>
              Settings
            </button>
          </div>
        </section>
      )}
      <section className="native-context-card" aria-label="Session info">
        <dl>
          <div>
            <dt>Model</dt>
            <dd className="native-context-mono" title={modelId}>{modelId}</dd>
          </div>
          {session?.createdAt && <div><dt>Started</dt><dd><time dateTime={session.createdAt}>{new Date(session.createdAt).toLocaleString()}</time></dd></div>}
        </dl>
      </section>
      {session?.agent === 'native' && <GitContextSources key={session.id} sessionId={session.id} />}
    </div>
  </section>
}

function ContextMetrics({ context }: { context: NativeContext }) {
  const { accounting, used, window } = context
  const pct = window > 0 ? Math.round((used * 100) / window) : 0
  const lvl = level(used, window)
  const pieces = [
    ['User', 'User messages', context.user],
    ['Agent', 'Agent messages', context.assistant],
    ['Tools', 'Tool output', context.tools],
    ['Prompt', 'Prompt, tools and other context', context.other],
  ] as const
  const cost = accounting.costReports
    ? `$${accounting.costUsd.toFixed(4)}${accounting.costReports < accounting.requests ? ' reported' : ''}`
    : 'Unavailable'
  return <>
    <section className="native-context-card native-context-hero" aria-label="Context window">
      <div className="native-context-hero-top">
        <h3>Context window</h3>
        <span className="native-context-msgs">{count(context.messages)} msgs</span>
      </div>
      <div className="native-context-hero-stat">
        <strong className="native-context-pct" data-level={lvl}>{pct}%</strong>
        <span className="native-context-of" title={`About ${count(used)} of ${count(window)} tokens`}>
          {compactCount(used)} / {compactCount(window)}{context.estimatedWindow && ' est.'}
        </span>
      </div>
      <meter aria-label="Estimated context used" min={0} max={window} value={Math.min(used, window)} data-level={lvl} />
      {used > 0 && <div className="native-context-split" aria-hidden="true">
        {pieces.map(([, full, value]) => <span key={full} style={{ flexGrow: value }} />)}
      </div>}
      <dl className="native-context-legend">
        {pieces.map(([short, full, value], index) => <div className="native-context-part" key={full} title={`${full}: ${count(value)} tokens`}>
          <dt data-part={index}>{short}</dt>
          <dd>{compactCount(value)}</dd>
        </div>)}
      </dl>
    </section>
    <section className="native-context-card" aria-label="Last model reply">
      <h3>Last model reply</h3>
      <dl>
        <div><dt>Input tokens</dt><dd>{count(accounting.last.input)}</dd></div>
        <div><dt>Cached input</dt><dd>{count(accounting.last.cachedInput)}</dd></div>
        <div><dt>Output tokens</dt><dd>{count(accounting.last.output)}</dd></div>
        <div><dt>Reasoning</dt><dd>{count(accounting.last.reasoning)}</dd></div>
      </dl>
    </section>
    <section className="native-context-card" aria-label="Recorded session usage">
      <h3>Recorded session usage</h3>
      <dl>
        <div><dt>Model requests</dt><dd>{count(accounting.requests)}</dd></div>
        <div><dt>Context messages</dt><dd>{count(accounting.messages)}</dd></div>
        <div><dt>Automatic clearings</dt><dd>{count(accounting.toolClearings)}</dd></div>
        <div><dt>Tool outputs cleared</dt><dd>{count(accounting.clearedToolOutputs)}</dd></div>
        <div><dt>Estimated tokens freed</dt><dd>{count(accounting.freedToolTokens)}</dd></div>
        <div><dt>Total input</dt><dd>{count(accounting.inputTokens)}</dd></div>
        <div><dt>Total output</dt><dd>{count(accounting.outputTokens)}</dd></div>
        <div><dt>Cost</dt><dd>{cost}</dd></div>
      </dl>
    </section>
  </>
}
