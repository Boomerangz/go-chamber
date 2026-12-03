import { useEffect, useRef, useState, type FormEvent } from 'react'
import { X } from 'lucide-react'
import * as api from '../../lib/api'
import { useIsRepo } from '../../lib/useIsRepo'
import { describeError } from '../../stores/notices'
import { SessionFiles } from '../../lib/files'
import { useSessionStore } from '../../stores/session'
import FolderField from '../folders/FolderField'
import Markdown from '../markdown/Markdown'
import { icon } from '../icon'
import './NativeMultiRun.css'

const variantLabel = (number: number) => `Variant ${String.fromCharCode(64 + number)}`
const maxRunsPerPrompt = 5
type DraftVariant = { prompt: string; choices: api.MultiRunChoice[] }

function runLabel({ model, attempt, effort }: Pick<api.MultiRunEntry, 'model' | 'attempt' | 'effort'>) {
  return model + (attempt ? ` #${attempt}` : '') + (effort ? ` · ${effort}` : '')
}

export default function NativeMultiRun({ folder, source, initialGroup, onClose }: {
  folder: string
  source?: string
  initialGroup?: string
  onClose: () => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [groups, setGroups] = useState<api.MultiRun[]>([])
  const [historyError, setHistoryError] = useState('')
  const [open, setOpen] = useState<string | null>(initialGroup ?? null)
  const [started, setStarted] = useState<api.MultiRun>()
  const [sourceForm, setSourceForm] = useState(source)
  const [checkingSource, setCheckingSource] = useState(!!source)
  const [sourceError, setSourceError] = useState('')
  const [imageCount, setImageCount] = useState(0)
  const selectSession = useSessionStore((s) => s.selectSession)
  const loadSessions = useSessionStore((s) => s.loadSessions)
  useEffect(() => {
    dialog.current?.showModal()
    let active = true
    api.listMultiRuns().then(
      (groups) => { if (active) setGroups((current) => [...current, ...groups.filter((group) => !current.some((entry) => entry.id === group.id))]) },
      (error: unknown) => { if (active) setHistoryError(describeError(error)) },
    )
    return () => { active = false }
  }, [])
  useEffect(() => {
    if (!source) return
    let active = true
    api.multiRunSource(source).then(
      ({ groupId, imageCount }) => {
        if (!active) return
        if (groupId) setOpen(groupId)
        setImageCount(imageCount ?? 0)
      },
      (error: unknown) => { if (active) setSourceError(describeError(error)) },
    ).finally(() => { if (active) setCheckingSource(false) })
    return () => { active = false }
  }, [source])
  const openMember = async (id: string) => {
    await loadSessions()
    onClose()
    await selectSession(id)
  }
  const onStarted = (group: api.MultiRun) => {
    setStarted(group)
    setGroups((list) => [group, ...list.filter((other) => other.id !== group.id)])
    setOpen(group.id)
  }
  return (
    <dialog ref={dialog} className="settings native-multi-run" aria-label="Multi-run" onCancel={onClose} onClose={onClose}>
      <header className="shortcut-head">
        <h2>Multi-run</h2>
        <button type="button" className="btn btn-ghost btn-icon" aria-label="Close" onClick={onClose}><X {...icon(16)} /></button>
      </header>
      <div className="settings-body">
        {open ? (
          <>
            <div><button type="button" className="btn btn-xs" onClick={() => { setSourceForm(undefined); setOpen(null) }}>New group</button></div>
            <RunComparison key={open} id={open} initial={started?.id === open ? started : undefined} openMember={(id) => void openMember(id)} />
          </>
        ) : checkingSource ? <p role="status">Opening comparison…</p>
          : sourceError && sourceForm ? <p role="alert">{sourceError}</p>
            : <RunForm initialFolder={folder} source={sourceForm} imageCount={sourceForm ? imageCount : 0} onStarted={onStarted} />}
        <section aria-label="Recent run groups">
          {historyError && <p role="alert">{historyError}</p>}
          {groups.length > 0 && <>
            <h3 className="section-title">Recent run groups</h3>
            <ul className="multi-run-history">
              {groups.map((group) => <li key={group.id}>
                <button type="button" className="btn btn-xs" aria-current={group.id === open || undefined} onClick={() => setOpen(group.id)}>{group.name}</button>
                <small title={group.cwd}>{group.cwd}</small>
              </li>)}
            </ul>
          </>}
        </section>
      </div>
    </dialog>
  )
}

function RunForm({ initialFolder, source, imageCount, onStarted }: {
  initialFolder: string
  source?: string
  imageCount: number
  onStarted: (group: api.MultiRun) => void
}) {
  const [name, setName] = useState('')
  const [cwd, setCwd] = useState(initialFolder)
  const [drafts, setDrafts] = useState<DraftVariant[]>([{ prompt: '', choices: [] }])
  const [activeVariant, setActiveVariant] = useState(0)
  const [search, setSearch] = useState('')
  const [separate, setSeparate] = useState(false)
  const [branch, setBranch] = useState('')
  const [autoFusionModel, setAutoFusionModel] = useState('')
  const [autoFusionEffort, setAutoFusionEffort] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const repo = useIsRepo(cwd)
  const isolate = separate && repo !== false
  const models = useSessionStore((s) => s.models.native)
  const loading = useSessionStore((s) => s.modelsStatus.native)
  const modelError = useSessionStore((s) => s.modelsError.native)
  const loadModels = useSessionStore((s) => s.loadModels)
  useEffect(() => { void loadModels('native') }, [loadModels])
  const draft = drafts[activeVariant]
  const totalRuns = drafts.reduce((total, entry) => total + entry.choices.length, 0)
  const runLimit = source ? maxRunsPerPrompt - 1 : maxRunsPerPrompt
  const canLaunch = source ? totalRuns > 0 : totalRuns >= 2 && drafts.every((entry) => entry.prompt.trim() && entry.choices.length > 0)
  const updateDraft = (update: (entry: DraftVariant) => DraftVariant) =>
    setDrafts((current) => current.map((entry, index) => index === activeVariant ? update(entry) : entry))
  const updateChoices = (update: (choices: api.MultiRunChoice[]) => api.MultiRunChoice[]) =>
    updateDraft((entry) => ({ ...entry, choices: update(entry.choices) }))
  const toggleModel = (id: string) => updateChoices((choices) => (
    choices.some((choice) => choice.model === id)
      ? choices.filter((choice) => choice.model !== id)
      : [...choices, { model: id }]
  ))
  const changeEffort = (index: number, effort: string) => updateChoices((choices) =>
    choices.map((choice, i) => i === index ? { ...choice, effort: effort || undefined } : choice))
  const addVariant = () => {
    setDrafts([...drafts, { prompt: '', choices: [] }])
    setActiveVariant(drafts.length)
  }
  const removeVariant = () => {
    setDrafts(drafts.filter((_, index) => index !== activeVariant))
    setActiveVariant(Math.min(activeVariant, drafts.length - 2))
  }
  const shown = (models ?? []).filter((model) => `${model.name} ${model.id}`.toLowerCase().includes(search.trim().toLowerCase()))
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (!canLaunch) return
    setError('')
    setPending(true)
    try {
      onStarted(source ? await api.askAnotherModel(source, {
        choices: draft.choices, isolate, branch: isolate ? branch.trim() : undefined,
      }) : await api.startMultiRun({
        name, cwd: cwd.trim(), isolate, branch: isolate ? branch.trim() : '',
        ...(drafts.length === 1 ? drafts[0] : { variants: drafts }),
        autoFusionModel: autoFusionModel || undefined,
        autoFusionEffort: autoFusionEffort || undefined,
      }))
    } catch (error) {
      setError(describeError(error))
    } finally {
      setPending(false)
    }
  }
  return (
    <form className="multi-run-form" onSubmit={(e) => void submit(e)}>
      <fieldset disabled={pending}>
        {source ? <p>Compare the first reply with fresh runs of the original prompt{imageCount > 0 ? ` and its ${imageCount === 1 ? 'image' : `${imageCount} images`}` : ''}.</p> : <>
        <label>Run group <input className="field" required value={name} maxLength={120} onChange={(e) => setName(e.target.value)} /></label>
        <div><span>Project folder</span><FolderField label="Project folder" placeholder="/path/to/project" value={cwd} onChange={setCwd} /></div>
        <div className="multi-run-variants" role="group" aria-label="Prompt variants">
          {drafts.length > 1 && drafts.map((_, index) => (
            <button type="button" className="btn btn-xs" key={index} aria-pressed={index === activeVariant}
              onClick={() => setActiveVariant(index)}>{variantLabel(index + 1)}</button>
          ))}
          <button type="button" className="btn btn-xs" disabled={drafts.length === 5} onClick={addVariant}>Add prompt variant</button>
          {drafts.length > 1 && <button type="button" className="btn btn-xs" onClick={removeVariant}>Remove {variantLabel(activeVariant + 1).toLowerCase()}</button>}
        </div>
        <label>Prompt <textarea className="field" required rows={4} value={draft.prompt}
          onChange={(e) => { const prompt = e.target.value; updateDraft((entry) => ({ ...entry, prompt })) }} /></label>
        </>}
        <div className="multi-run-model-search">
          <input className="field" type="search" aria-label="Search models" placeholder="Model or provider…" value={search} onChange={(e) => setSearch(e.target.value)} />
          <button type="button" className="btn btn-xs" onClick={() => void loadModels('native', undefined, true)}>Refresh models</button>
        </div>
        <div className="multi-run-models" role="group" aria-label="Models">
          {loading === 'loading' && <p role="status">Loading models…</p>}
          {modelError && <p role="alert">{modelError}</p>}
          {shown.map((model) => {
            const picked = draft.choices.some((choice) => choice.model === model.id)
            const unsupported = imageCount > 0 && model.images === false
            return <label className="settings-check" key={model.id}>
              <input type="checkbox" checked={picked} disabled={!picked && (unsupported || draft.choices.length >= runLimit)} onChange={() => toggleModel(model.id)} />
              <span>{model.name} <small>{model.id}{unsupported ? ' · text input only' : ''}</small></span>
            </label>
          })}
        </div>
        {draft.choices.length > 0 && <ul className="multi-run-choices" aria-label="Run settings">
          {draft.choices.map((choice, index) => {
            const model = models?.find((entry) => entry.id === choice.model)
            const label = model?.name ?? choice.model
            const repeats = draft.choices.filter((entry) => entry.model === choice.model).length
            const attempt = draft.choices.slice(0, index + 1).filter((entry) => entry.model === choice.model).length
            const caption = repeats > 1 ? `${label} #${attempt}` : label
            return <li key={`${choice.model}-${attempt}`}>
              <span>{caption}</span>
              <EffortField label={`Reasoning effort for ${caption}`} efforts={model?.efforts} value={choice.effort ?? ''}
                onChange={(value) => changeEffort(index, value)} />
              <button type="button" className="btn btn-xs" disabled={draft.choices.length >= runLimit}
                aria-label={`Repeat ${caption}`} onClick={() => updateChoices((choices) => [...choices, { ...choice }])}>Repeat</button>
              {repeats > 1 && <button type="button" className="btn btn-xs" aria-label={`Remove ${caption}`}
                onClick={() => updateChoices((choices) => choices.filter((_, i) => i !== index))}>Remove</button>}
            </li>
          })}
        </ul>}
        <p className="settings-label">{totalRuns} selected · up to {runLimit} {source ? 'additional runs' : 'runs per prompt'}</p>
        <label className="settings-check"><input type="checkbox" disabled={repo === false} checked={isolate} onChange={(e) => setSeparate(e.target.checked)} /> Separate worktrees</label>
        {repo === false && <p className="settings-label">Separate worktrees require a Git repository.</p>}
        {isolate && <label>Start from branch <input className="field" placeholder={source ? 'Original base or current HEAD' : 'Current HEAD'} value={branch} onChange={(e) => setBranch(e.target.value)} /></label>}
        {!source && <>
        <label>Automatic fusion model
          <select className="field" value={autoFusionModel} onChange={(e) => { setAutoFusionModel(e.target.value); setAutoFusionEffort('') }}>
            <option value="">Off</option>
            {models?.map((model) => <option key={model.id} value={model.id}>{model.name} · {model.id}</option>)}
          </select>
        </label>
        <EffortField label="Automatic fusion reasoning effort" efforts={models?.find((entry) => entry.id === autoFusionModel)?.efforts}
          value={autoFusionEffort} onChange={setAutoFusionEffort} />
        </>}
        {error && <p role="alert">{error}</p>}
        <div><button type="submit" className="btn btn-primary" disabled={!canLaunch || (!source && (!cwd.trim() || !name.trim()))}>
          {pending ? 'Launching…' : source ? (totalRuns < 2 ? 'Launch additional run' : `Launch ${totalRuns} additional runs`)
            : totalRuns < 2 ? 'Launch runs' : `Launch ${totalRuns} runs`}
        </button></div>
      </fieldset>
    </form>
  )
}

function EffortField({ label, efforts, value, onChange }: {
  label: string
  efforts?: string[]
  value: string
  onChange: (value: string) => void
}) {
  if (!efforts?.length && !value) return null
  return <label>{label}
    <select className="field" value={value} onChange={(e) => onChange(e.target.value)}>
      <option value="">Default</option>
      {value && !efforts?.includes(value) && <option disabled value={value}>{value} (unavailable)</option>}
      {efforts?.map((effort) => <option key={effort} value={effort}>{effort}</option>)}
    </select>
  </label>
}

function RunComparison({ id, initial, openMember }: { id: string; initial?: api.MultiRun; openMember: (id: string) => void }) {
  const [group, setGroup] = useState(initial)
  const [error, setError] = useState('')
  const [showFusion, setShowFusion] = useState(false)
  const [adding, setAdding] = useState<number | null>(null)
  const [keepChoice, setKeepChoice] = useState<{ id: string; title: string } | null>(null)
  const [memberError, setMemberError] = useState('')
  const [memberPending, setMemberPending] = useState(false)
  const [refreshIndex, setRefreshIndex] = useState(0)
  useEffect(() => {
    let active = true
    let next: ReturnType<typeof setTimeout>
    const refresh = async () => {
      try {
        const nextGroup = await api.getMultiRun(id)
        if (active) {
          setGroup(nextGroup)
          setError('')
        }
      } catch (err) {
        if (active) setError(describeError(err))
      } finally {
        if (active) next = setTimeout(() => void refresh(), 1800)
      }
    }
    void refresh()
    return () => { active = false; clearTimeout(next) }
  }, [id, refreshIndex])
  if (!group) return <p role={error ? 'alert' : 'status'}>{error || 'Loading run group…'}</p>
  const disabled = memberPending || !!group.updating
  const resolved = !!group.keptSessionId
  const mutate = async (action: () => Promise<void>) => {
    setMemberPending(true)
    setMemberError('')
    try {
      await action()
      setRefreshIndex((index) => index + 1)
      return true
    } catch (err) {
      setMemberError(describeError(err))
      return false
    } finally {
      setMemberPending(false)
    }
  }
  const memberActions = {
    disabled,
    resolved,
    change: (session: string, action: api.MultiRunMemberAction) => void mutate(() => api.changeMultiRunMember(id, session, action)),
    keep: group.base && [...group.runs, ...(group.fusions ?? [])].filter((run) => run.session).length > 1
      ? (id: string, title: string) => {
        setAdding(null)
        setShowFusion(false)
        setKeepChoice({ id, title })
      } : undefined,
  }
  const addModel = (variant: number) => resolved ? null : adding === variant
    ? <AddMemberForm disabled={disabled} hasImages={!!group.promptImages?.length} onCancel={() => setAdding(null)} onSubmit={async (choice) => {
      if (await mutate(() => api.addMultiRunMember(id, variant, choice))) setAdding(null)
    }} />
    : <div><button type="button" className="btn btn-xs" disabled={disabled}
      onClick={() => { setShowFusion(false); setAdding(variant) }}>Add a model</button></div>
  const sources = group.runs.flatMap((run) => run.ready && run.sessionId ? [{
    id: run.sessionId, label: run.variant ? `${variantLabel(run.variant)} · ${runLabel(run)}` : runLabel(run),
  }] : [])
  return (
    <section className="multi-run-comparison" aria-label="Compare runs">
      <div>
        <h3>{group.name}</h3>
        {group.prompt && <p className="multi-run-prompt">{group.prompt}</p>}
        {!!group.promptImages?.length && <p className="settings-label">
          {group.promptImages.length === 1 ? '1 image in the original prompt' : `${group.promptImages.length} images in the original prompt`}
        </p>}
      </div>
      {error && <p role="alert">{error}</p>}
      {memberError && <p role="alert">{memberError}</p>}
      {keepChoice && !resolved && <div className="multi-run-fusion-form multi-run-confirm" role="group" aria-label="Confirm keeping a result">
        <strong>Keep {keepChoice.title}?</strong>
        <p>Archive the other sessions and remove their unshared worktrees and branches. Snapshots preserve staged and working versions plus new files Git can track. Ignored local files are discarded with the removed worktree.</p>
        <div className="multi-run-fusion-actions">
          <button type="button" className="btn btn-primary" disabled={disabled} onClick={() => void mutate(async () => {
            await api.keepMultiRunMember(id, keepChoice.id)
            setKeepChoice(null)
          })}>Keep result and clean up</button>
          <button type="button" className="btn" disabled={memberPending} onClick={() => setKeepChoice(null)}>Cancel</button>
        </div>
      </div>}
      {group.keptSessionId && <KeepReport group={group} disabled={disabled}
        onRetry={(session) => void mutate(() => api.keepMultiRunMember(id, session))} />}
      {!resolved && (showFusion ? (
        <FusionForm id={id} sources={sources} onClose={() => setShowFusion(false)} onStarted={(fusion) => {
          setShowFusion(false)
          setGroup((current) => current && !current.fusions?.some((entry) => entry.id === fusion.id)
            ? { ...current, fusions: [...(current.fusions ?? []), fusion] } : current)
        }} />
      ) : sources.length >= 2 && <div><button type="button" className="btn btn-primary btn-xs" disabled={disabled}
        onClick={() => { setAdding(null); setKeepChoice(null); setShowFusion(true) }}>Run fusion</button></div>)}
      {!!group.fusions?.length && <section className="multi-run-fusions" aria-label="Fusion results">
        <h3 className="section-title">Fusion results</h3>
        <ul className="multi-run-results">
          {group.fusions.map((fusion) => <RunCard key={fusion.id} run={fusion}
            title={`${fusion.automatic ? 'Automatic fusion' : 'Fusion'} · ${runLabel(fusion)}`}
            mode={fusion.mode} openMember={openMember} memberActions={memberActions} />)}
        </ul>
      </section>}
      {group.prompts?.length ? group.prompts.map((prompt, index) => (
        <section key={index} className="multi-run-variant" aria-label={variantLabel(index + 1)}>
          <h3>{variantLabel(index + 1)}</h3>
          <p className="multi-run-prompt">{prompt}</p>
          {addModel(index + 1)}
          <RunCards runs={group.runs.filter((run) => run.variant === index + 1)} openMember={openMember} memberActions={memberActions} />
        </section>
      )) : <>
        {addModel(0)}
        <RunCards runs={group.runs} openMember={openMember} memberActions={memberActions} />
      </>}
    </section>
  )
}

type MemberActions = {
  disabled: boolean
  resolved: boolean
  change: (session: string, action: api.MultiRunMemberAction) => void
  keep?: (id: string, title: string) => void
}

const cleanupLabels = { removed: 'Worktree and branch removed', archived: 'Archived', shared: 'Shared worktree kept', gone: 'Session already removed', failed: 'Cleanup incomplete' }

function KeepReport({ group, disabled, onRetry }: { group: api.MultiRun; disabled: boolean; onRetry: (id: string) => void }) {
  const session = group.keptSessionId
  return (
    <section className="multi-run-variant" aria-label="Worktree cleanup">
      <p role="status">{group.keepStatus === 'running' ? 'Cleaning up other runs…' :
        group.keepStatus === 'complete' ? 'Result kept' : 'Cleanup incomplete'}</p>
      {group.keepStatus === 'partial' && session &&
        <div><button type="button" className="btn btn-xs" disabled={disabled} onClick={() => onRetry(session)}>Retry cleanup</button></div>}
      {!!group.cleanup?.length && <ul className="multi-run-cleanup">
        {group.cleanup.map((report) => <li key={report.sessionId}>
          <span>{report.title || report.sessionId} · {report.status ? cleanupLabels[report.status] : 'Waiting'}</span>
          {report.snapshotRef && <code>{report.snapshotRef}</code>}
          {report.error && <p className="multi-run-error">{report.error}</p>}
        </li>)}
      </ul>}
    </section>
  )
}

function AddMemberForm({ disabled, hasImages, onCancel, onSubmit }: {
  disabled: boolean
  hasImages: boolean
  onCancel: () => void
  onSubmit: (choice: api.MultiRunChoice) => Promise<void>
}) {
  const [model, setModel] = useState('')
  const [effort, setEffort] = useState('')
  const models = useSessionStore((s) => s.models.native)
  const modelError = useSessionStore((s) => s.modelsError.native)
  const loadModels = useSessionStore((s) => s.loadModels)
  useEffect(() => { void loadModels('native') }, [loadModels])
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (model) void onSubmit({ model, effort: effort || undefined })
  }
  return (
    <form className="multi-run-form multi-run-fusion-form" onSubmit={submit}>
      <fieldset disabled={disabled}>
        <label>Model to add <select className="field" required value={model} onChange={(e) => { setModel(e.target.value); setEffort('') }}>
          <option value="">Select a model</option>
          {models?.map((entry) => {
            const unsupported = hasImages && entry.images === false
            return <option key={entry.id} value={entry.id} disabled={unsupported}>
              {entry.name} · {entry.id}{unsupported ? ' · text input only' : ''}
            </option>
          })}
        </select></label>
        <EffortField label="Reasoning effort for the new run" efforts={models?.find((entry) => entry.id === model)?.efforts}
          value={effort} onChange={setEffort} />
        {modelError && <p role="alert">{modelError}</p>}
        <div className="multi-run-fusion-actions">
          <button type="submit" className="btn btn-primary" disabled={!model}>Add run</button>
          <button type="button" className="btn" onClick={onCancel}>Cancel</button>
        </div>
      </fieldset>
    </form>
  )
}

function RunCards({ runs, openMember, memberActions }: {
  runs: api.MultiRunEntry[]
  openMember: (id: string) => void
  memberActions: MemberActions
}) {
  return <ul className="multi-run-results">
    {runs.map((run) => <RunCard key={run.sessionId ?? `${run.model}-${run.attempt ?? 0}`} run={run}
      title={runLabel(run)} openMember={openMember} memberActions={memberActions} />)}
  </ul>
}

function FusionForm({ id, sources, onClose, onStarted }: {
  id: string
  sources: { id: string; label: string }[]
  onClose: () => void
  onStarted: (fusion: api.FusionEntry) => void
}) {
  const [model, setModel] = useState('')
  const [effort, setEffort] = useState('')
  const [picked, setPicked] = useState(() => sources.map((source) => source.id))
  const [instructions, setInstructions] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const models = useSessionStore((s) => s.models.native)
  const modelError = useSessionStore((s) => s.modelsError.native)
  const loadModels = useSessionStore((s) => s.loadModels)
  useEffect(() => { void loadModels('native') }, [loadModels])
  const selected = sources.filter((source) => picked.includes(source.id)).map((source) => source.id)
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (!model || selected.length < 2) return
    setPending(true)
    setError('')
    try {
      onStarted(await api.startFusion(id, { model, effort: effort || undefined, sources: selected, instructions }))
    } catch (error) {
      setError(describeError(error))
      setPending(false)
    }
  }
  return (
    <form className="multi-run-form multi-run-fusion-form" onSubmit={(e) => void submit(e)}>
      <fieldset disabled={pending}>
        <div className="multi-run-models" role="group" aria-label="Source runs">
          {sources.map((source) => <label className="settings-check" key={source.id}>
            <input type="checkbox" checked={picked.includes(source.id)} onChange={(e) => {
              const checked = e.target.checked
              setPicked((current) => checked ? [...current, source.id] : current.filter((entry) => entry !== source.id))
            }} />
            {source.label}
          </label>)}
          {sources.length < 2 && <p className="settings-label">Wait for at least two completed runs.</p>}
        </div>
        <label>Fusion model <select className="field" required value={model} onChange={(e) => { setModel(e.target.value); setEffort('') }}>
          <option value="">Select a model</option>
          {models?.map((entry) => <option key={entry.id} value={entry.id}>{entry.name} · {entry.id}</option>)}
        </select></label>
        <EffortField label="Fusion reasoning effort" efforts={models?.find((entry) => entry.id === model)?.efforts}
          value={effort} onChange={setEffort} />
        {modelError && <p role="alert">{modelError}</p>}
        <label>Fusion instructions <textarea className="field" value={instructions} maxLength={8000} rows={2}
          onChange={(e) => setInstructions(e.target.value)} /></label>
        {error && <p role="alert">{error}</p>}
        <div className="multi-run-fusion-actions">
          <button type="submit" className="btn btn-primary" disabled={!model || selected.length < 2}>{pending ? 'Starting…' : 'Start fusion'}</button>
          <button type="button" className="btn" onClick={onClose}>Cancel</button>
        </div>
      </fieldset>
    </form>
  )
}

function RunCard({ run, title, mode, openMember, memberActions }: {
  run: api.MultiRunEntry
  title: string
  mode?: api.FusionEntry['mode']
  openMember: (id: string) => void
  memberActions: MemberActions
}) {
  const { session } = run
  return (
    <li>
      <h4>{title}</h4>
      {mode && <p className="settings-label">{mode === 'code' ? 'Code fusion' : 'Answer fusion'}</p>}
      {session?.worktree && <p className="settings-label"><code>{session.worktree.branch}</code></p>}
      <p className="settings-label">
        {run.status === 'waiting' ? 'Waiting for all runs to finish' : run.status === 'launched' ? session?.status ?? 'starting' : run.status}
      </p>
      {run.error && <p className="multi-run-error">{run.error}</p>}
      {run.reply && <SessionFiles.Provider value={run.sessionId}><Markdown text={run.reply} /></SessionFiles.Provider>}
      {session?.worktree && !session.worktree.removed && <RunFiles id={session.id} />}
      {session && <div className="multi-run-member-actions">
        <button type="button" className="btn btn-xs" onClick={() => openMember(session.id)}>Open session</button>
        {!memberActions.resolved && <>
          {memberActions.keep && run.ready && session.worktree && !session.worktree.removed &&
            <button type="button" className="btn btn-xs" disabled={memberActions.disabled}
              onClick={() => memberActions.keep?.(session.id, title)}>Keep this result</button>}
          <button type="button" className="btn btn-xs" disabled={memberActions.disabled}
            onClick={() => memberActions.change(session.id, 'detach')}>Leave run group</button>
          <button type="button" className="btn btn-xs" disabled={memberActions.disabled}
            onClick={() => memberActions.change(session.id, 'archive')}>Archive session</button>
        </>}
      </div>}
    </li>
  )
}

function RunFiles({ id }: { id: string }) {
  const [files, setFiles] = useState<api.FileChange[]>()
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)
  const load = async () => {
    setLoading(true)
    setError('')
    try {
      setFiles((await api.getChanges(id)).files)
    } catch (err) {
      setError(describeError(err))
    } finally {
      setLoading(false)
    }
  }
  return (
    <div className="multi-run-files">
      <button type="button" className="btn btn-xs" disabled={loading} onClick={() => void load()}>{files ? 'Refresh changed files' : 'Show changed files'}</button>
      {error && <p role="alert">{error}</p>}
      {files?.length === 0 && <p className="settings-label">No changes</p>}
      {files && files.length > 0 && <ul aria-label="Changed files">{files.map((file) => (
        <li key={file.path}><code>{file.path}</code> <small>{file.status}</small></li>
      ))}</ul>}
    </div>
  )
}
