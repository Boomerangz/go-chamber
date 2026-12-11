import { restoreDialogFocus } from '../../lib/dialogFocus'
import WorkflowDetails from './WorkflowDetails'
import { Target, X } from 'lucide-react'
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { changeNativeGoal, type NativeGoalAction, type SessionGoal } from '../../lib/api'
import { describeError } from '../../stores/notices'
import { icon } from '../icon'
import { loadDefaultGoalBudget, parseGoalBudget, saveDefaultGoalBudget } from './goalDraft'
import './NativeGoal.css'

const goalLabels: Record<SessionGoal['status'], string> = {
  active: 'Active', paused: 'Paused', blocked: 'Blocked', budgetLimited: 'Budget reached',
  usageLimited: 'Usage limit reached', complete: 'Complete',
}
const digits = new Intl.NumberFormat('en-US')

export function BudgetField({ budget, onChange, label = 'Goal token budget' }: {
  budget: string
  onChange: (budget: string) => void
  label?: string
}) {
  return <label className="goal-budget">
    <span>{label}</span>
    <input className="field" type="text" inputMode="numeric" value={budget} placeholder="No limit" onChange={(e) => onChange(e.target.value)} />
  </label>
}

export function GoalDefaults() {
  const [budget, setBudget] = useState(loadDefaultGoalBudget)
  return <section aria-label="Native goals" data-setting="goal-budget">
    <h4 className="section-title">Native goals</h4>
    <BudgetField label="Default goal token budget" budget={budget} onChange={(value) => {
      setBudget(value)
      saveDefaultGoalBudget(value)
    }} />
    {parseGoalBudget(budget) === undefined && <p role="alert">Enter a whole number of tokens or leave the budget blank.</p>}
  </section>
}

export function GoalDraftField({ budget, onChange }: { budget: string; onChange: (budget: string) => void }) {
  return <section className="goal-strip goal-draft" aria-label="New session goal">
    <span>Send this message as a goal</span>
    <BudgetField budget={budget} onChange={onChange} />
    {parseGoalBudget(budget) === undefined && <p role="alert">Enter a whole number of tokens or leave the budget blank.</p>}
  </section>
}

export function GoalTarget({ armed, onToggle, disabled }: { armed: boolean; onToggle: () => void; disabled: boolean }) {
  return <button type="button" className="btn btn-ghost btn-icon goal-target"
    aria-label="Run as goal" title="Run as goal" aria-pressed={armed} disabled={disabled} onClick={onToggle}>
    <Target {...icon(16)} />
  </button>
}

export function GoalStrip({ compact, sessionId, goal, busy, archived }: {
  compact: boolean
  sessionId: string
  goal: SessionGoal
  busy: boolean
  archived: boolean
}) {
  const [setting, setSetting] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const settings = useRef<HTMLButtonElement>(null)
  const close = () => {
    setSetting(false)
    setError('')
    restoreDialogFocus(settings.current)
  }
  const act = async (action: NativeGoalAction) => {
    setError('')
    setPending(true)
    try {
      await changeNativeGoal(sessionId, action)
      return true
    } catch (err) {
      setError(describeError(err))
      return false
    } finally {
      setPending(false)
    }
  }
  const spent = goal.tokensUsed ?? 0
  const exhausted = !!goal.tokenBudget && spent >= goal.tokenBudget
  return <section className="goal-strip" data-goal={goal.status} aria-label="Session goal">
    <WorkflowDetails compact={compact} label={`Goal · ${goal.evaluating ? 'Evaluating…' : goalLabels[goal.status]}`}>
      <Target {...icon(16)} className="goal-status-icon" />
      <div className="goal-strip-copy">
        <strong aria-live="polite">{goal.evaluating ? 'Evaluating…' : goalLabels[goal.status]}</strong>
        <span className="goal-objective" title={goal.objective}>{goal.objective}</span>
        <span className="goal-usage">
          {digits.format(spent)}{goal.tokenBudget ? ` of ${digits.format(goal.tokenBudget)}` : ''} tokens
        </span>
        {goal.note && <span className="goal-note">{goal.note}</span>}
        {!setting && error && <p role="alert">{error}</p>}
      </div>
      <div className="goal-strip-actions">
        {!archived && goal.status === 'active' && <button type="button" className="btn btn-xs"
          disabled={pending} onClick={() => void act({ action: 'pause' })}>Pause goal</button>}
        {!archived && goal.status !== 'active' && goal.status !== 'complete' && <button type="button" className="btn btn-xs"
          disabled={busy || pending || exhausted} onClick={() => void act({ action: 'resume' })}>Resume goal</button>}
        <button type="button" className="btn btn-ghost btn-icon" ref={settings} aria-label="Goal settings" title="Goal settings"
          onClick={() => { setError(''); setSetting(true) }}><Target {...icon(16)} /></button>
      </div>
    </WorkflowDetails>
    {setting && <GoalSettings goal={goal} readOnly={archived || busy || goal.status === 'active'} pending={pending}
      error={error} onClose={close} onAction={act} />}
  </section>
}

function GoalSettings({ goal, readOnly, pending, error, onClose, onAction }: {
  goal: SessionGoal
  readOnly: boolean
  pending: boolean
  error: string
  onClose: () => void
  onAction: (action: NativeGoalAction) => Promise<boolean>
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [objective, setObjective] = useState(goal.objective)
  const [budget, setBudget] = useState(goal.tokenBudget ? String(goal.tokenBudget) : '')
  const tokens = parseGoalBudget(budget)
  const editable = !readOnly && goal.status !== 'complete'
  useEffect(() => { dialog.current?.showModal() }, [])
  const save = async (event: FormEvent) => {
    event.preventDefault()
    if (editable && objective.trim() && tokens !== undefined &&
      await onAction({ action: 'edit', objective: objective.trim(), tokenBudget: tokens })) onClose()
  }
  return <dialog className="settings goal-settings" ref={dialog} aria-label="Goal settings" onCancel={onClose} onClose={onClose}>
    <header className="shortcut-head">
      <h2>Goal settings</h2>
      <button type="button" className="btn btn-ghost btn-icon" onClick={onClose} aria-label="Close goal settings">
        <X {...icon(16)} />
      </button>
    </header>
    <form className="settings-body" onSubmit={(event) => void save(event)}>
      <fieldset disabled={pending || !editable}>
        <label>Objective <textarea className="field" rows={5} value={objective} maxLength={Math.max(5000, goal.objective.length)} onChange={(event) => setObjective(event.target.value)} /></label>
        <BudgetField budget={budget} onChange={setBudget} />
      </fieldset>
      {goal.note && <p className="goal-detail-note">{goal.note}</p>}
      {tokens === undefined && <p role="alert">Enter a whole number of tokens or leave the budget blank.</p>}
      {error && <p role="alert">{error}</p>}
      <div className="goal-settings-actions">
        {!readOnly && <button type="button" className="btn btn-danger" disabled={pending}
          onClick={() => void onAction({ action: 'clear' }).then((ok) => { if (ok) onClose() })}>Remove goal</button>}
        {editable && <button type="submit" className="btn btn-primary" disabled={pending || !objective.trim() || tokens === undefined}>Save changes</button>}
      </div>
    </form>
  </dialog>
}
