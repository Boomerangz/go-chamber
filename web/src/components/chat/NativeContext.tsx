import { useRef, useState } from 'react'
import { Gauge, X } from 'lucide-react'
import type { NativeContext } from '../../lib/api'
import { useLayoutStore } from '../../stores/layout'
import { useSessionStore } from '../../stores/session'
import { icon } from '../icon'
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
  const close = () => {
    if (mobile) useSessionStore.getState().setPane('chat')
    else useLayoutStore.getState().toggleDock('context')
    requestAnimationFrame(() => document.querySelector<HTMLElement>('.native-context-gauge')?.focus())
  }
  return <section className="native-context-panel panel" aria-label="Context details">
    <header className="native-context-head">
      <h2>Context</h2>
      <button type="button" className="btn btn-ghost btn-icon" onClick={onClose ?? close} aria-label="Close context">
        <X {...icon(16)} />
      </button>
    </header>
    <div className="native-context-body">
      <dl>
        <div><dt>Model</dt><dd>{context?.model || session?.model || 'Default model'}</dd></div>
        {session?.createdAt && <div><dt>Started</dt><dd><time dateTime={session.createdAt}>{new Date(session.createdAt).toLocaleString()}</time></dd></div>}
      </dl>
      {session?.agent === 'native' && <GitContextSources key={session.id} sessionId={session.id} />}
      {context ? <ContextMetrics context={context} /> : <p>Context measurements appear after the next Native turn.</p>}
    </div>
  </section>
}

function ContextMetrics({ context }: { context: NativeContext }) {
  const { accounting, used, window } = context
  const pieces = [
    ['User messages', context.user],
    ['Agent messages', context.assistant],
    ['Tool output', context.tools],
    ['Prompt, tools and other context', context.other],
  ] as const
  const cost = accounting.costReports
    ? `$${accounting.costUsd.toFixed(4)}${accounting.costReports < accounting.requests ? ' reported' : ''}`
    : 'Unavailable'
  return <>
    <section aria-label="Context window">
      <h3>Context window</h3>
      <p>About <strong>{count(used)}</strong> of {count(window)} tokens{context.estimatedWindow && ' (estimated limit)'}</p>
      <meter aria-label="Estimated context used" min={0} max={window} value={Math.min(used, window)}
        data-level={level(used, window)} />
      {used > 0 && <div className="native-context-split" aria-hidden="true">
        {pieces.map(([label, value]) => <span key={label} style={{ flexGrow: value }} />)}
      </div>}
      <dl>
        {pieces.map(([label, value], index) => <div className="native-context-part" key={label}>
          <dt data-part={index}>{label}</dt><dd>{count(value)}</dd>
        </div>)}
        <div><dt>Messages in context</dt><dd>{count(context.messages)}</dd></div>
      </dl>
    </section>
    <section aria-label="Last model reply">
      <h3>Last model reply</h3>
      <dl>
        <div><dt>Input tokens</dt><dd>{count(accounting.last.input)}</dd></div>
        <div><dt>Cached input tokens</dt><dd>{count(accounting.last.cachedInput)}</dd></div>
        <div><dt>Output tokens</dt><dd>{count(accounting.last.output)}</dd></div>
        <div><dt>Reasoning tokens</dt><dd>{count(accounting.last.reasoning)}</dd></div>
      </dl>
    </section>
    <section aria-label="Recorded session usage">
      <h3>Recorded session usage</h3>
      <dl>
        <div><dt>Model requests</dt><dd>{count(accounting.requests)}</dd></div>
        <div><dt>Recorded context messages</dt><dd>{count(accounting.messages)}</dd></div>
        <div><dt>Total input tokens</dt><dd>{count(accounting.inputTokens)}</dd></div>
        <div><dt>Total output tokens</dt><dd>{count(accounting.outputTokens)}</dd></div>
        <div><dt>Cost</dt><dd>{cost}</dd></div>
      </dl>
    </section>
  </>
}
