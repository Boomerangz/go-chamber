import { useEffect, useState, type FormEvent } from 'react'
import type { ScheduledTask, ScheduledTaskInput, TaskSchedule } from '../../lib/api'
import { sessionAgents } from '../../lib/session-start'
import { modelCatalogKey, useSessionStore } from '../../stores/session'
import FolderField from '../folders/FolderField'
import ScheduledCronPreview from './ScheduledCronPreview'

const weekdays = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']
type Destination = 'new' | 'existing' | 'worktree'

function localDateTime(date: Date): string {
  return new Date(date.getTime() - date.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
}

export default function ScheduledTaskForm({ task, pending, onSave, onCancel }: {
  task?: ScheduledTask
  pending: boolean
  onSave: (input: ScheduledTaskInput) => void
  onCancel: () => void
}) {
  const [input, setInput] = useState<ScheduledTaskInput>(() => task ? { ...task, cwd: task.targetSessionId ? '' : task.cwd } : {
    name: '', prompt: '', cwd: '', agent: '', model: '', effort: '', enabled: true, goal: false, tokenBudget: 0,
    schedule: { kind: 'once', timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC', days: [] },
  })
  const [at, setAt] = useState(() => localDateTime(task?.schedule.at ? new Date(task.schedule.at) : new Date(Date.now() + 3600_000)))
  const [times, setTimes] = useState(() => task?.schedule.times?.join(', ') ?? '09:00')
  const [destination, setDestination] = useState<Destination>(task?.targetSessionId ? 'existing' : task?.runInWorktree ? 'worktree' : 'new')
  const existing = destination === 'existing'
  const worktree = destination === 'worktree'
  const sessions = useSessionStore((s) => s.sessions)
  const targets = sessions.filter((session) => session.agent === 'native' && !session.archivedAt && !session.folderGone && !session.worktree?.removed)
  const target = targets.find((session) => session.id === input.targetSessionId)
  const cannotGoal = existing ? !!target?.parentId : !!input.agent && input.agent !== 'native'
  const loadModels = useSessionStore((s) => s.loadModels)
  const agent = existing ? '' : input.agent
  const catalogAgent = existing ? 'native' : agent
  const cwd = catalogAgent === 'opencode' ? input.cwd.trim() || undefined : undefined
  const models = useSessionStore((s) => catalogAgent ? s.models[modelCatalogKey(catalogAgent, cwd)] : undefined)
  const chosen = models?.find((model) => model.id === input.model)
  const schedule = input.schedule
  const days = schedule.days ?? []

  useEffect(() => { if (catalogAgent) void loadModels(catalogAgent, cwd) }, [catalogAgent, cwd, loadModels])

  const change = (patch: Partial<ScheduledTaskInput>) => setInput((value) => ({ ...value, ...patch }))
  const changeSchedule = (patch: Partial<TaskSchedule>) => setInput((value) => ({ ...value, schedule: { ...value.schedule, ...patch } }))
  const changeDestination = (next: Destination) => {
    if ((existing || next === 'existing') && input.agent !== 'native') change({ model: '', effort: '' })
    setDestination(next)
  }

  const submit = (event: FormEvent) => {
    event.preventDefault()
    const { kind, timezone } = schedule
    let submittedSchedule: TaskSchedule
    if (kind === 'once') {
      submittedSchedule = { kind, at: new Date(at).toISOString() }
    } else if (kind === 'cron') {
      submittedSchedule = { kind, timezone, cron: schedule.cron?.trim() }
    } else {
      submittedSchedule = {
        kind,
        timezone,
        times: times.split(',').map((entry) => entry.trim()).filter(Boolean),
        ...(kind === 'weekly' ? { days } : {}),
      }
    }
    onSave({
      name: input.name, prompt: input.prompt, cwd: existing ? '' : input.cwd, agent,
      model: input.model, effort: input.effort,
      targetSessionId: existing ? input.targetSessionId : undefined,
      runInWorktree: worktree,
      baseBranch: worktree ? input.baseBranch?.trim() : undefined,
      cleanupWorktree: worktree && input.cleanupWorktree,
      enabled: input.enabled, goal: input.goal && !cannotGoal, tokenBudget: input.tokenBudget, schedule: submittedSchedule,
    })
  }

  return <form className="scheduled-form" onSubmit={submit}>
    <fieldset disabled={pending}>
      <label className="settings-row"><span>Name</span><input className="field" required maxLength={80} value={input.name} onChange={(e) => change({ name: e.target.value })} /></label>
      <label className="settings-row"><span>Prompt</span><textarea className="field" required rows={3} value={input.prompt} onChange={(e) => change({ prompt: e.target.value })} /></label>
      <label className="settings-row"><span>Run in</span><select className="field" value={destination} onChange={(e) => changeDestination(e.target.value as Destination)}>
        <option value="new">New session</option>
        <option value="existing">Existing Native session</option>
        <option value="worktree">New worktree</option>
      </select></label>
      {existing && <label className="settings-row"><span>Existing session</span>
        <select className="field" required value={target?.id ?? ''} onChange={(event) => change({ targetSessionId: event.target.value })}>
          <option value="">{targets.length ? 'Choose a session' : 'No available Native sessions'}</option>
          {targets.map((session) => <option key={session.id} value={session.id}>{session.title || (session.chatWorkspace ? 'Untitled chat' : session.cwd)}{session.worktree ? ` · ${session.worktree.branch}` : ''}</option>)}
        </select>
      </label>}
      {!existing && <>
        <div className="settings-row"><span>Project folder</span><FolderField label="Project folder" placeholder={worktree ? 'Choose a Git repository' : 'Leave empty for a chat'} value={input.cwd} onChange={(cwd) => change({ cwd })} /></div>
        {worktree && <label className="settings-row"><span>Base branch</span><input className="field" placeholder="Current HEAD" value={input.baseBranch ?? ''} onChange={(e) => change({ baseBranch: e.target.value })} /></label>}
        {worktree && <label className="settings-row"><span>Clean up worktree after run</span><input type="checkbox" checked={input.cleanupWorktree ?? false} onChange={(e) => change({ cleanupWorktree: e.target.checked })} /></label>}
        <label className="settings-row"><span>Agent</span><select className="field" value={agent} onChange={(e) => {
          const next = e.target.value as ScheduledTaskInput['agent']
          change({ agent: next, model: '', effort: '', goal: input.goal && (!next || next === 'native') })
        }}>
          <option value="">Session defaults</option>
          {sessionAgents.map(([id, name]) => <option key={id} value={id}>{name}</option>)}
        </select></label>
      </>}
      {catalogAgent && <label className="settings-row"><span>Model</span><select className="field" value={input.model} onChange={(e) => change({ model: e.target.value, effort: '' })}>
        <option value="">{existing ? 'Session model' : 'Agent default'}</option>
        {input.model && !chosen && <option value={input.model}>{input.model}</option>}
        {models?.map((model) => <option key={model.id} value={model.id}>{model.name}</option>)}
      </select></label>}
      {!!(chosen?.efforts?.length || input.effort) && <label className="settings-row"><span>Reasoning effort</span><select className="field" value={input.effort} onChange={(e) => change({ effort: e.target.value })}>
        <option value="">Model default</option>
        {!!input.effort && !chosen?.efforts?.includes(input.effort) && <option value={input.effort}>{input.effort}</option>}
        {chosen?.efforts?.map((effort) => <option key={effort}>{effort}</option>)}
      </select></label>}
      <label className="settings-row"><span>Repeat</span><select className="field" value={schedule.kind} onChange={(e) => changeSchedule({ kind: e.target.value as TaskSchedule['kind'] })}>
        <option value="once">Once</option><option value="daily">Daily</option><option value="weekly">Weekly</option>
        <option value="cron">Cron</option>
      </select></label>
      {schedule.kind === 'once' ? <label className="settings-row"><span>Date and time</span><input className="field" type="datetime-local" required value={at} onChange={(e) => setAt(e.target.value)} /></label> : <>
        {schedule.kind === 'cron'
          ? <label className="settings-row"><span>Cron expression</span><input className="field" required maxLength={1024} placeholder="0 9 * * MON-FRI" value={schedule.cron ?? ''} onChange={(e) => changeSchedule({ cron: e.target.value })} /></label>
          : <label className="settings-row"><span>Times</span><input className="field" required placeholder="09:00, 17:30" value={times} onChange={(e) => setTimes(e.target.value)} /></label>}
        <label className="settings-row"><span>Time zone</span><input className="field" required value={schedule.timezone ?? ''} onChange={(e) => changeSchedule({ timezone: e.target.value })} /></label>
        {schedule.kind === 'cron' && <ScheduledCronPreview name={input.name} cwd={existing ? target?.cwd ?? '' : input.cwd} cron={schedule.cron ?? ''} timezone={schedule.timezone ?? ''} />}
      </>}
      {schedule.kind === 'weekly' && <div className="scheduled-actions" role="group" aria-label="Weekdays">
        {weekdays.map((name, day) => <label key={name} className="settings-check">
          <input type="checkbox" checked={days.includes(day)} onChange={(e) => changeSchedule({ days: e.target.checked ? [...days, day] : days.filter((id) => id !== day) })} />{name}
        </label>)}
      </div>}
      <label className="settings-check"><input type="checkbox" checked={input.enabled} onChange={(e) => change({ enabled: e.target.checked })} /> Enabled</label>
      <label className="settings-check"><input type="checkbox" checked={input.goal && !cannotGoal} disabled={cannotGoal} onChange={(e) => change({ goal: e.target.checked })} /> Run as goal</label>
      {input.goal && !cannotGoal && <label className="settings-row"><span>Goal token budget</span><input className="field" type="number" min={0} step={1} value={input.tokenBudget} onChange={(e) => change({ tokenBudget: Number(e.target.value) })} /></label>}
      <div className="scheduled-actions">
        <button type="submit" className="btn btn-primary" disabled={worktree && !input.cwd.trim()}>Save task</button>
        <button type="button" className="btn btn-ghost" onClick={onCancel}>Cancel</button>
      </div>
    </fieldset>
  </form>
}
