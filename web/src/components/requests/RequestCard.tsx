import { useLayoutStore } from '../../stores/layout'
import { useEffect, useRef, useState, type KeyboardEvent } from 'react'
import { respondAgentPage, saveNativePermissionRule, type AgentKind, type Question, type RequestAnswerInput, type SessionRequest } from '../../lib/api'
import { AgentPageFrame } from '../chat/AgentPageFrame'
import { describeError } from '../../stores/notices'
import { editDiff } from '../../lib/diff'
import { leavesSandbox } from './gist'
import { usePending } from '../../lib/pending'
import InlineDiff from '../chat/InlineDiff'
import { matches } from '../chat/useMedia'
import Markdown from '../markdown/Markdown'
import { notSent, shortcut } from './answer'
import { describeSuggestions, sessionGrantLabel } from './suggestions'
import { answerKey, useAnswerDraft } from '../../stores/answers'
import './RequestCard.css'

export interface RequestCardProps {
  // position is where this card stands among the open requests, shown when
  // there are several.
  position?: { index: number; count: number }
  request: SessionRequest
  // agent owns the session; Codex always supports approving for the session.
  agent?: AgentKind
  // onRespond resolves false (or throws) when the answer didn't go through.
  onRespond: (sessionId: string, requestId: string, answer: RequestAnswerInput) => void | Promise<unknown>
}

// Action names the control that sent the answer, so only it reads "…ing".
type Action = 'allow' | 'session' | 'deny' | 'submit' | 'decline'

// RequestCard renders a blocking agent request: a permission prompt, an
// AskUserQuestion dialog or an MCP elicitation form.
export default function RequestCard(props: RequestCardProps) {
  const [acting, setActing] = useState<Action | null>(null)
  const [error, setError] = useState<string | null>(null)
  // The card stays busy after a sent answer until request.resolved removes
  // it; usePending's ref guard also drops a same-tick double click.
  const [run] = usePending(
    async (action: Action, a: RequestAnswerInput) => {
      setActing(action)
      setError(null)
      let failure: string | null = null
      try {
        if ((await props.onRespond(props.request.sessionId, props.request.id, a)) === false) failure = notSent()
      } catch (err) {
        failure = notSent(err)
      }
      if (failure === null) return true
      setError(failure)
      setActing(null)
      return false
    },
    { holdOnSuccess: true },
  )
  const answer = async (action: Action, a: RequestAnswerInput) => {
    await run(action, a)
  }
  const inner = { ...props, acting, error, answer }
  if (props.request.kind === 'question') return <QuestionCard {...inner} />
  if (props.request.kind === 'elicitation') return <ElicitationCard {...inner} />
  if (props.request.kind === 'page') return <PageCard {...inner} />
  return <PermissionCard {...inner} />
}

interface CardProps extends RequestCardProps {
  acting: Action | null
  error: string | null
  answer: (action: Action, a: RequestAnswerInput) => Promise<void>
}

// busyProps marks the control that sent the answer and disables the rest.
function busyProps(acting: Action | null, self: Action) {
  if (acting === self) return { 'aria-busy': true as const }
  return { disabled: acting !== null }
}

function ErrorLine({ error }: { error: string | null }) {
  return error ? (
    <p className="error request-error" role="alert">
      {error}
    </p>
  ) : null
}

const CHOICE_INPUTS = new Set(['radio', 'checkbox', 'button', 'submit'])

// typing reports whether a key goes to a text control, not to shortcuts. An
// option's radio or checkbox takes no text, so shortcuts still answer there.
function typing(target: EventTarget): boolean {
  if (target instanceof HTMLInputElement) return !CHOICE_INPUTS.has(target.type)
  return target instanceof HTMLElement && target.closest('textarea, select, [contenteditable="true"]') !== null
}

// A card that took focus from a text field ignores its single-key
// shortcuts this long, so the next letter typed doesn't answer by accident.
const ARM_MS = 600

// useFocusOnArrival brings keyboard focus to a card when it arrives, so its
// key hints work: unless the owner is writing (a text field holds text) or
// another card already has focus. A touch screen has no keys to hint, and a
// focused card would only show a ring. It returns when shortcuts start to count.
function useFocusOnArrival(card: React.RefObject<HTMLElement | null>, target?: () => HTMLElement | null) {
  const armedAt = useRef(0)
  useEffect(() => {
    if (matches('(pointer: coarse)')) return
    const active = document.activeElement
    const field = active instanceof HTMLInputElement || active instanceof HTMLTextAreaElement
    if (field && active.value.trim()) return
    if (active instanceof HTMLElement && (active.isContentEditable || active.closest('.request'))) return
    const el = target?.() ?? card.current
    if (!el) return
    el.focus({ preventScroll: true })
    if (field) armedAt.current = Date.now() + ARM_MS
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only on arrival
  }, [])
  return () => Date.now() >= armedAt.current
}

// Position is where a card stands among several open requests.
function Position({ position }: { position?: { index: number; count: number } }) {
  if (!position || position.count < 2) return null
  return (
    <span className="request-pos">
      · {position.index} of {position.count}
    </span>
  )
}

// Permission bodies read as what they are: a command as code, an edit as a
// diff; the raw input stays one click away.
function PermissionBody({ toolName, input }: { toolName?: string; input: Record<string, unknown> }) {
  const raw = JSON.stringify(input, null, 2)
  const command = typeof input.command === 'string' ? input.command : null
  const description = typeof input.description === 'string' ? input.description : null
  const diff = toolName && EDIT_TOOLS.has(toolName.toLowerCase()) ? editDiff(input) : null
  const first = Array.isArray(input.files) ? (input.files[0] as { file?: unknown } | undefined)?.file : undefined
  const path = [input.file_path, input.notebook_path, input.path, first].find((p): p is string => typeof p === 'string')
  if (command === null && !diff) return <pre className="request-input">{raw}</pre>
  return (
    <>
      {command !== null ? (
        <>
          {description && <p className="request-desc">{description}</p>}
          {leavesSandbox(input) && <p className="request-unsandboxed">Runs outside the sandbox</p>}
          <pre className="request-command">
            <code>{command}</code>
          </pre>
        </>
      ) : (
        <>
          {path && <code className="request-path">{path}</code>}
          <InlineDiff lines={diff!} label={path ? `diff of ${path}` : 'diff'} />
        </>
      )}
      <details className="request-raw">
        <summary>Raw input</summary>
        <pre className="request-input">{raw}</pre>
      </details>
    </>
  )
}

// grantLines lists a grant of permissions one per line: "network: true",
// "fileSystem.write: /srv/data".
function grantLines(permissions: unknown, at = ''): string[] {
  if (permissions === null || permissions === undefined) return []
  if (Array.isArray(permissions)) {
    if (permissions.every((v) => v === null || typeof v !== 'object')) return permissions.length ? [`${at}: ${permissions.join(', ')}`] : []
    return permissions.flatMap((v, i) => grantLines(v, `${at}[${i}]`))
  }
  if (typeof permissions === 'object') {
    return Object.entries(permissions).flatMap(([k, v]) => grantLines(v, at ? `${at}.${k}` : k))
  }
  return [at ? `${at}: ${String(permissions)}` : String(permissions)]
}

// Every agent's file-changing tools, in lower case: Claude's, Codex's
// fileChange, Native's and OpenCode's edit / write / patch.
const EDIT_TOOLS = new Set(['edit', 'multiedit', 'write', 'notebookedit', 'filechange', 'patch', 'apply_patch'])

// repeatsCommand: the prompt is only "<agent> wants to run: <command>" and
// the command block under it shows the command anyway.
function repeatsCommand(prompt: string, input: unknown): boolean {
  const command = (input as { command?: unknown } | undefined)?.command
  if (typeof command !== 'string' || !command.trim()) return false
  const flat = (text: string) => text.replace(/\s+/g, ' ').trim()
  const said = flat(prompt)
  const cmd = flat(command)
  if (said === cmd) return true
  if (!said.endsWith(cmd)) return false
  return /^(\S+ )?wants to (run|execute)\s*:?\s*$/i.test(said.slice(0, said.length - cmd.length))
}

function suggestBashPattern(command: string): string {
  const trimmed = command.trim()
  if (!trimmed || /[;|&`><()\n\r]|\$\(/.test(trimmed)) return trimmed
  const parts = trimmed.split(/\s+/)
  if (parts.length <= 1) return trimmed
  if (parts.length >= 2 && !parts[1].startsWith('-') && !parts[1].includes('/')) {
    return parts.length === 2 ? `${parts[0]} ${parts[1]}` : `${parts[0]} ${parts[1]} *`
  }
  return `${parts[0]} *`
}

function PermissionCard({ request, agent, position, acting, error, answer }: CardProps) {
  // A half-filled answer survives the card leaving the screen.
  const [denying, setDenying] = useAnswerDraft(answerKey(request), 'denying', false)
  const [reason, setReason] = useAnswerDraft(answerKey(request), 'reason', '')
  const [patterning, setPatterning] = useState(false)
  const [patternValue, setPatternValue] = useState('')
  const [patternScope, setPatternScope] = useState<'personal' | 'project'>('personal')
  const [patternBusy, setPatternBusy] = useState(false)
  const [patternError, setPatternError] = useState<string | null>(null)
  const denyButton = useRef<HTMLButtonElement>(null)
  const card = useRef<HTMLDivElement>(null)
  const armed = useFocusOnArrival(card)
  const toolName = request.payload?.toolName
  // ExitPlanMode asks to leave plan mode; its plan reads better as text.
  const input = request.payload?.input as { plan?: unknown; command?: unknown } | undefined
  const bashCommand = agent === 'native' && toolName === 'bash' && typeof input?.command === 'string' ? input.command : null
  const plan = toolName === 'ExitPlanMode' && typeof input?.plan === 'string' ? input.plan : null
  const perSession = request.payload?.suggestions != null || agent === 'codex' || agent === 'native' || agent === 'antigravity'
  const grants = describeSuggestions(request.payload?.suggestions)
  const keys = useLayoutStore((s) => s.characterShortcuts)
  const allowing = acting === 'allow' || acting === 'session'
  const safetyNetReason = request.payload?.safetyNetReason?.trim() || null

  // The same keys as the tray: A allow, S allow for the session, D deny
  // (here it opens the reason, as the button does).
  const onKey = (e: KeyboardEvent<HTMLDivElement>) => {
    if (!keys || e.repeat || typing(e.target) || acting !== null || !armed()) return
    const key = shortcut(e)
    if (key === 'a') void answer('allow', { behavior: 'allow' })
    else if (key === 's' && perSession) void answer('session', { behavior: 'allow', allowForSession: true })
    else if (key === 'd') setDenying(true)
    else return
    e.preventDefault()
  }

  // What Allow would grant must be on the card: the agent's reason, and
  // for a grant of permissions each one asked for.
  const said = request.payload?.reason?.trim()
  const why = said && said !== request.prompt?.trim() && said !== safetyNetReason ? said : null
  const asked = grantLines(request.payload?.permissions)

  const openPatternForm = () => {
    if (!bashCommand) return
    setPatternValue(suggestBashPattern(bashCommand))
    setPatternError(null)
    setPatterning((v) => !v)
  }

  const savePatternAndAllow = async () => {
    const trimmed = patternValue.trim()
    if (!trimmed) return
    setPatternBusy(true)
    setPatternError(null)
    try {
      await saveNativePermissionRule(request.sessionId, {
        id: 0,
        scope: patternScope,
        tool: 'bash',
        resource: trimmed,
        literal: !/[*?]/.test(trimmed),
        effect: 'allow',
      })
      setPatterning(false)
      await answer('allow', { behavior: 'allow' })
    } catch (err) {
      setPatternError(describeError(err))
    } finally {
      setPatternBusy(false)
    }
  }

  return (
    <div ref={card} className="request permission" tabIndex={-1} onKeyDown={onKey}>
      <header className="request-title" role="heading" aria-level={3}>
        <span className="request-kw">Requires approval</span>{' '}
        <span>{request.title || toolName || 'Permission required'}</span>
        <Position position={position} />
      </header>
      {safetyNetReason && <p className="request-safety-badge" role="note">{safetyNetReason}</p>}
      {request.prompt && !repeatsCommand(request.prompt, request.payload?.input) && (
        <p className="request-prompt">{request.prompt}</p>
      )}
      {why && <p className="request-desc">{why}</p>}
      {toolName && <code className="request-tool">{toolName}</code>}
      {asked.length > 0 && (
        <pre className="request-input" aria-label="Permissions asked for" tabIndex={0}>
          {asked.join('\n')}
        </pre>
      )}
      {plan !== null ? (
        <div className="request-plan">
          <Markdown text={plan} />
        </div>
      ) : (
        request.payload?.input && <PermissionBody toolName={toolName} input={request.payload.input} />
      )}
      <div className="request-actions">
        <button
          className="btn btn-primary"
          aria-keyshortcuts={keys ? 'A' : undefined}
          {...busyProps(acting, 'allow')}
          onClick={() => void answer('allow', { behavior: 'allow' })}
        >
          {acting === 'allow' ? 'Allowing…' : 'Allow'}
          {keys && !allowing && <kbd aria-hidden="true">a</kbd>}
        </button>
        {perSession && (
          <button
            className="btn"
            aria-keyshortcuts={keys ? 'S' : undefined}
            aria-describedby={grants.length ? `${request.id}-grants` : undefined}
            {...busyProps(acting, 'session')}
            onClick={() => void answer('session', { behavior: 'allow', allowForSession: true })}
          >
            {acting === 'session' ? 'Allowing…' : sessionGrantLabel(grants, toolName)}
            {keys && !allowing && <kbd aria-hidden="true">s</kbd>}
          </button>
        )}
        {bashCommand && (
          <button
            type="button"
            className="btn"
            aria-expanded={patterning}
            disabled={acting !== null || patternBusy}
            onClick={openPatternForm}
          >
            Allow pattern…
          </button>
        )}
        <button
          ref={denyButton}
          className="btn btn-danger deny"
          aria-keyshortcuts={keys ? 'D' : undefined}
          aria-expanded={denying}
          disabled={acting !== null}
          onClick={() => setDenying((v) => !v)}
        >
          Deny {keys && <kbd aria-hidden="true">d</kbd>}
        </button>
      </div>
      {perSession && grants.length > 0 && (
        <p className="request-grants" id={`${request.id}-grants`}>
          {grants.join(' · ')}
        </p>
      )}
      {patterning && bashCommand && (
        <form
          className="pattern-form"
          aria-label="Allow bash pattern"
          onSubmit={(e) => {
            e.preventDefault()
            void savePatternAndAllow()
          }}
        >
          <input
            className="field"
            aria-label="Bash allow pattern"
            value={patternValue}
            disabled={patternBusy}
            onChange={(e) => setPatternValue(e.target.value)}
            required
          />
          <select
            className="field"
            aria-label="Rule scope"
            value={patternScope}
            disabled={patternBusy}
            onChange={(e) => setPatternScope(e.target.value as 'personal' | 'project')}
          >
            <option value="personal">Personal</option>
            <option value="project">Project</option>
          </select>
          <button type="submit" className="btn btn-primary" disabled={patternBusy || !patternValue.trim()}>
            {patternBusy ? 'Saving…' : 'Save & Allow'}
          </button>
          <button type="button" className="btn" disabled={patternBusy} onClick={() => setPatterning(false)}>
            Cancel
          </button>
        </form>
      )}
      {patternError && <ErrorLine error={patternError} />}
      {denying && (
        <form
          className="deny-form"
          onSubmit={(e) => {
            e.preventDefault()
            void answer('deny', { behavior: 'deny', message: reason })
          }}
        >
          <input
            className="field"
            aria-label="Deny reason"
            placeholder="Reason (optional)"
            autoFocus
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            onKeyDown={(e) => {
              if (e.key !== 'Escape') return
              e.preventDefault()
              e.stopPropagation()
              setDenying(false)
              setReason('')
              denyButton.current?.focus()
            }}
          />
          <button type="submit" className="btn btn-danger" {...busyProps(acting, 'deny')}>
            {acting === 'deny' ? 'Denying…' : 'Confirm deny'}
          </button>
        </form>
      )}
      <ErrorLine error={error} />
    </div>
  )
}

function QuestionCard({ request, position, acting, error, answer }: CardProps) {
  const questions = request.payload?.input?.questions ?? []
  const [selected, setSelected] = useAnswerDraft<Record<string, string[]>>(answerKey(request), 'selected', {})
  const [other, setOther] = useAnswerDraft<Record<string, string>>(answerKey(request), 'other', {})

  const toggle = (question: string, label: string, multi: boolean) => {
    setSelected((prev) => {
      const current = prev[question] ?? []
      if (multi) {
        return {
          ...prev,
          [question]: current.includes(label) ? current.filter((l) => l !== label) : [...current, label],
        }
      }
      return { ...prev, [question]: [label] }
    })
    // A single choice is either an option or typed text, never both.
    if (!multi) setOther((prev) => ({ ...prev, [question]: '' }))
  }

  const type = (question: string, text: string, multi: boolean) => {
    setOther((prev) => ({ ...prev, [question]: text }))
    if (!multi && text.trim()) setSelected((prev) => ({ ...prev, [question]: [] }))
  }

  const labelsFor = (q: Question): string[] => {
    const custom = other[q.question]?.trim()
    const picked = selected[q.question] ?? []
    // A single-choice question takes one answer: typed text wins over the radio.
    return q.multiSelect ? [...picked, ...(custom ? [custom] : [])] : custom ? [custom] : picked.slice(0, 1)
  }
  const answered = questions.filter((q) => labelsFor(q).length > 0).length
  const complete = answered === questions.length

  const submit = () => {
    if (!complete) return
    const answers: Record<string, string[]> = {}
    for (const q of questions) {
      const labels = labelsFor(q)
      if (labels.length > 0) answers[q.question] = labels
    }
    void answer('submit', { behavior: 'allow', answers })
  }

  const keys = useLayoutStore((s) => s.characterShortcuts)
  const form = useRef<HTMLFormElement>(null)
  const armed = useFocusOnArrival(form, () => form.current?.querySelector<HTMLElement>('.option input') ?? null)

  // 1–9 pick an option of the question that has focus (or the first one).
  const onKey = (e: KeyboardEvent<HTMLFormElement>) => {
    if (!keys || e.repeat || typing(e.target) || acting !== null || !armed() || e.altKey || e.ctrlKey || e.metaKey) return
    const n = Number(e.key)
    if (!Number.isInteger(n) || n < 1 || n > 9) return
    const fieldset = (e.target as HTMLElement).closest('fieldset.question') ?? form.current?.querySelector('fieldset.question')
    const index = fieldset ? [...(form.current?.querySelectorAll('fieldset.question') ?? [])].indexOf(fieldset) : -1
    const q = questions[index]
    const opt = q?.options?.[n - 1]
    if (!q || !opt) return
    e.preventDefault()
    toggle(q.question, opt.label, !!q.multiSelect)
    fieldset?.querySelectorAll<HTMLInputElement>('.option input')[n - 1]?.focus()
  }

  return (
    <form
      ref={form}
      className="request question"
      onKeyDown={onKey}
      onSubmit={(e) => {
        e.preventDefault()
        submit()
      }}
    >
      <header className="request-title" role="heading" aria-level={3}>
        <span className="request-kw">Requires answer</span>{' '}
        <span>{request.title || 'Question'}</span>
        <Position position={position} />
      </header>
      {request.prompt && <p className="request-prompt">{request.prompt}</p>}
      {questions.map((q: Question) => (
        <fieldset key={q.question} className="question">
          <legend>
            {q.header && <span className="question-header">{q.header}</span>}
            {q.question}
          </legend>
          {q.options?.map((opt, i) => (
            <label key={opt.label} className="option">
              <input
                type={q.multiSelect ? 'checkbox' : 'radio'}
                name={`${request.id}:${q.question}`}
                aria-keyshortcuts={keys && i < 9 ? String(i + 1) : undefined}
                checked={(selected[q.question] ?? []).includes(opt.label)}
                onChange={() => toggle(q.question, opt.label, !!q.multiSelect)}
              />
              <span className="option-label">
                {opt.label}
                {keys && i < 9 && <kbd aria-hidden="true">{i + 1}</kbd>}
              </span>
              {opt.description && <small>{opt.description}</small>}
              {opt.preview && <pre className="option-preview">{opt.preview}</pre>}
            </label>
          ))}
          {q.custom !== false && <label className="other">
            <input
              className="field"
              type="text"
              aria-label={`Other ${q.question}`}
              placeholder="Other…"
              value={other[q.question] ?? ''}
              onChange={(e) => type(q.question, e.target.value, !!q.multiSelect)}
            />
          </label>}
        </fieldset>
      ))}
      <div className="request-actions">
        <button
          type="submit"
          className="btn btn-primary submit-answer"
          {...(acting === 'submit' ? { 'aria-busy': true as const } : { disabled: acting !== null || !complete })}
        >
          {acting === 'submit' ? 'Sending…' : 'Submit'}
        </button>
        <button
          type="button"
          className="btn btn-ghost skip-answer"
          {...busyProps(acting, 'decline')}
          onClick={() => void answer('decline', { behavior: 'deny' })}
        >
          {acting === 'decline' ? 'Skipping…' : 'Skip'}
        </button>
        {!complete && (
          <span className="request-meta">
            {answered} of {questions.length} answered
          </span>
        )}
      </div>
      <ErrorLine error={error} />
    </form>
  )
}

interface SchemaChoice {
  const?: unknown
  title?: string
}

interface SchemaField {
  type?: string
  title?: string
  description?: string
  enum?: unknown[]
  enumNames?: string[]
  oneOf?: SchemaChoice[]
  anyOf?: SchemaChoice[]
  items?: SchemaField
  default?: unknown
}

interface ElicitationPayload {
  mode?: string
  url?: string
  message?: string
  requestedSchema?: { properties?: Record<string, SchemaField>; required?: string[] }
}

type FieldValue = string | boolean | string[]

// choicesOf lists a field's allowed values with the names the schema gives
// them: titled constants (oneOf / anyOf), or an enum with its enumNames.
function choicesOf(f: SchemaField | undefined): { value: string; label: string }[] | null {
  const titled = f?.oneOf ?? f?.anyOf
  if (Array.isArray(titled)) {
    const named = titled.filter((o) => o && o.const !== undefined).map((o) => ({ value: String(o.const), label: o.title || String(o.const) }))
    if (named.length) return named
  }
  if (Array.isArray(f?.enum)) return f.enum.map((v, i) => ({ value: String(v), label: f.enumNames?.[i] ?? String(v) }))
  return null
}

// drawn says whether the form can show a field as a control of its kind.
function drawn(f: SchemaField): boolean {
  if (f.type === 'array') return choicesOf(f.items) !== null
  return f.type === undefined || ['string', 'number', 'integer', 'boolean'].includes(f.type)
}

// ElicitationCard renders an MCP elicitation: a flat form schema (string,
// number, integer, boolean, one or several of a list, with the schema's
// defaults) whose values go back as content, or a page the server asks the
// owner to open. A form it cannot draw is shown as its schema, and said so.
function ElicitationCard({ request, acting, error, answer }: CardProps) {
  const payload = (request.payload ?? {}) as ElicitationPayload
  const all = Object.entries(payload.requestedSchema?.properties ?? {})
  const fields = all.filter(([, f]) => drawn(f))
  const required = new Set(payload.requestedSchema?.required ?? [])
  const [values, setValues] = useAnswerDraft<Record<string, FieldValue>>(answerKey(request), 'values', {})
  const set = (name: string, v: FieldValue) => setValues((prev) => ({ ...prev, [name]: v }))
  // An untouched field holds the schema's default.
  const valueOf = (name: string, f: SchemaField): FieldValue | undefined => {
    if (values[name] !== undefined) return values[name]
    const d = f.default
    if (Array.isArray(d)) return d.map(String)
    return typeof d === 'boolean' ? d : d === undefined || d === null ? undefined : String(d)
  }
  const page = payload.mode === 'url' && typeof payload.url === 'string' ? payload.url : null
  const web = page !== null && /^https?:\/\//i.test(page)
  const undrawn = page === null && payload.requestedSchema != null && (all.length === 0 || fields.length < all.length)

  const submit = () => {
    const content: Record<string, unknown> = {}
    for (const [name, f] of fields) {
      const v = valueOf(name, f)
      if (f.type === 'boolean') content[name] = !!v
      else if (f.type === 'array') {
        if (Array.isArray(v) && (v.length > 0 || required.has(name))) content[name] = v
      } else if (v !== undefined && v !== '') content[name] = f.type === 'number' || f.type === 'integer' ? Number(v) : v
    }
    void answer('submit', { behavior: 'allow', content })
  }

  return (
    <form
      className="request elicitation"
      onSubmit={(e) => {
        e.preventDefault()
        submit()
      }}
    >
      <header className="request-title" role="heading" aria-level={3}>
        <span className="request-kw">Requires input</span>{' '}
        <span>{request.title || 'Input requested'}</span>
      </header>
      {payload.message && payload.message !== request.title && <p className="request-prompt">{payload.message}</p>}
      {page !== null && (
        <p className="request-page">
          Open this page, finish there, then come back:{' '}
          {web ? (
            <a href={page} target="_blank" rel="noreferrer noopener">
              {page}
            </a>
          ) : (
            <code>{page}</code>
          )}
        </p>
      )}
      {undrawn && (
        <>
          <p className="request-prompt">{all.length === 0 ? 'This form' : 'Part of this form'} can’t be drawn here; this is what it asks for:</p>
          <pre className="request-input" aria-label="Requested form" tabIndex={0}>
            {JSON.stringify(payload.requestedSchema, null, 2)}
          </pre>
        </>
      )}
      {fields.map(([name, f]) => {
        const label = f.title || name
        const common = { id: `${request.id}:${name}`, 'aria-label': label, required: required.has(name) }
        const value = valueOf(name, f)
        const choices = choicesOf(f)
        if (f.type === 'array') {
          const picked = Array.isArray(value) ? value : []
          return (
            <fieldset key={name} className="field-row field-set" aria-label={label}>
              <legend>{label}</legend>
              {choicesOf(f.items)!.map((o) => (
                <label key={o.value} className="field-check">
                  <input
                    type="checkbox"
                    checked={picked.includes(o.value)}
                    onChange={(e) => set(name, e.target.checked ? [...picked, o.value] : picked.filter((p) => p !== o.value))}
                  />
                  {o.label}
                </label>
              ))}
              {f.description && <small>{f.description}</small>}
            </fieldset>
          )
        }
        return (
          <label key={name} className="field-row">
            <span>{label}</span>
            {f.type === 'boolean' ? (
              <input {...common} required={false} type="checkbox" checked={!!value} onChange={(e) => set(name, e.target.checked)} />
            ) : choices ? (
              <select {...common} className="field" value={String(value ?? '')} onChange={(e) => set(name, e.target.value)}>
                <option value="" />
                {choices.map((o) => (
                  <option key={o.value} value={o.value}>
                    {o.label}
                  </option>
                ))}
              </select>
            ) : (
              <input
                {...common}
                className="field"
                type={f.type === 'number' || f.type === 'integer' ? 'number' : 'text'}
                value={String(value ?? '')}
                onChange={(e) => set(name, e.target.value)}
              />
            )}
            {f.description && <small>{f.description}</small>}
          </label>
        )
      })}
      <div className="request-actions">
        <button type="submit" className="btn btn-primary" {...busyProps(acting, 'submit')}>
          {acting === 'submit' ? 'Sending…' : page !== null ? 'Done, continue' : 'Accept'}
        </button>
        <button
          type="button"
          className="btn btn-danger"
          {...busyProps(acting, 'decline')}
          onClick={() => void answer('decline', { behavior: 'deny' })}
        >
          {acting === 'decline' ? 'Declining…' : 'Decline'}
        </button>
      </div>
      <ErrorLine error={error} />
    </form>
  )
}

function PageCard({ request, position, acting, error, answer }: CardProps) {
  const [pageBusy, setPageBusy] = useState(false)
  const [pageError, setPageError] = useState<string | null>(null)
  const pageId = request.payload?.pageId
  const title = request.title || request.payload?.title || 'Interactive page'
  const body = request.payload?.body ?? ''

  const submitPage = async (payload: unknown) => {
    if (pageBusy || acting !== null) return
    setPageBusy(true)
    setPageError(null)
    try {
      if (pageId) {
        await respondAgentPage(request.sessionId, pageId, 'submit', payload)
      } else {
        await answer('submit', {
          behavior: 'allow',
          content: payload && typeof payload === 'object' && !Array.isArray(payload) ? (payload as Record<string, unknown>) : { value: payload },
        })
      }
    } catch (err) {
      setPageError(describeError(err))
    } finally {
      setPageBusy(false)
    }
  }

  const dismissPage = async () => {
    if (pageBusy || acting !== null) return
    setPageBusy(true)
    setPageError(null)
    try {
      if (pageId) {
        await respondAgentPage(request.sessionId, pageId, 'dismiss')
      } else {
        await answer('decline', { behavior: 'deny' })
      }
    } catch (err) {
      setPageError(describeError(err))
    } finally {
      setPageBusy(false)
    }
  }

  return (
    <div className="request agent-page" role="region" aria-label={title}>
      <header className="request-title" role="heading" aria-level={3}>
        <span className="request-kw">Interactive page</span>{' '}
        <span>{title}</span>
        <Position position={position} />
      </header>
      <AgentPageFrame
        title={title}
        body={body}
        interactive
        onSubmit={(payload) => void submitPage(payload)}
        onDismiss={() => void dismissPage()}
      />
      <div className="request-actions">
        <button
          type="button"
          className="btn btn-danger"
          disabled={pageBusy || acting !== null}
          onClick={() => void dismissPage()}
        >
          {pageBusy ? 'Working…' : 'Dismiss'}
        </button>
      </div>
      <ErrorLine error={pageError ?? error} />
    </div>
  )
}
