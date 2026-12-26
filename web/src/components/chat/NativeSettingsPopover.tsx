import { useEffect, useId, useRef, useState } from 'react'
import { RotateCcw, SlidersHorizontal, X } from 'lucide-react'
import * as api from '../../lib/api'
import { forgetCommands } from '../../lib/complete'
import { describeError, notify } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'
import { icon } from '../icon'
import { openSettingsAt } from '../shell/overlay'
import type { NativeSettingsTab } from '../shell/settingsCatalog'
import './NativeSettingsPopover.css'

const THRESHOLDS = [50, 55, 60, 65, 70, 75, 80, 85, 90, 95]
const GOAL_TURN_PRESETS = [5, 10, 20, 30, 50, 100, 200]

export default function NativeSettingsPopover({ session }: { session: api.Session }) {
  const [open, setOpen] = useState(false)
  const [view, setView] = useState<api.NativeSessionSettingsView | null>(null)
  const [loading, setLoading] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [skillQuery, setSkillQuery] = useState('')
  const [hasOverrides, setHasOverrides] = useState(false)
  const wrapRef = useRef<HTMLDivElement>(null)
  const btnRef = useRef<HTMLButtonElement>(null)
  const panelId = useId()

  const running = session.status === 'running'
  const canCompact = !running && !session.archivedAt && !session.folderGone

  // Load lightweight status on session change so the button shows the override dot.
  useEffect(() => {
    if (session.agent !== 'native') return
    const controller = new AbortController()
    void api.getSessionNativeSettings(session.id, controller.signal).then(
      (res) => {
        if (controller.signal.aborted) return
        setView(res)
        setHasOverrides(res.hasOverrides)
      },
      () => {
        // Silent background probe; explicit open shows any errors.
      },
    )
    return () => controller.abort()
  }, [session.id, session.agent, session.preset])

  // Refresh when opened so settings changed in the Settings dialog are reflected immediately.
  useEffect(() => {
    if (!open || session.agent !== 'native') return
    const controller = new AbortController()
    void getSettings(controller.signal)
    return () => controller.abort()
    // getSettings is recreated each render; only re-fetch when popover opens or session changes.
  }, [open, session.id, session.agent]) // eslint-disable-line react-hooks/exhaustive-deps

  const getSettings = async (signal?: AbortSignal) => {
    setLoading(true)
    setError('')
    try {
      const res = await api.getSessionNativeSettings(session.id, signal)
      if (signal?.aborted) return
      setView(res)
      setHasOverrides(res.hasOverrides)
    } catch (err) {
      if (!signal?.aborted) setError(describeError(err))
    } finally {
      if (!signal?.aborted) setLoading(false)
    }
  }

  useEffect(() => {
    if (!open) return
    const onDown = (event: MouseEvent) => {
      if (!wrapRef.current?.contains(event.target as Node)) setOpen(false)
    }
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      event.stopPropagation()
      setOpen(false)
      btnRef.current?.focus()
    }
    document.addEventListener('mousedown', onDown)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('mousedown', onDown)
      document.removeEventListener('keydown', onKey)
    }
  }, [open])

  if (session.agent !== 'native') return null

  const applyOverrides = async (next: api.NativeSessionOverrides, optimistic?: api.NativeSessionSettingsView) => {
    const prevView = view
    const prevHasOverrides = hasOverrides
    if (optimistic) {
      setView(optimistic)
      setHasOverrides(optimistic.hasOverrides)
    }
    setSaving(true)
    setError('')
    try {
      const updated = await api.saveSessionNativeSettings(session.id, next)
      setView(updated)
      setHasOverrides(updated.hasOverrides)
      forgetCommands(session.id)
    } catch (err) {
      if (optimistic) {
        setView(prevView)
        setHasOverrides(prevHasOverrides)
      }
      setError(describeError(err))
    } finally {
      setSaving(false)
    }
  }

  const resetAll = async () => {
    setSaving(true)
    setError('')
    try {
      const updated = await api.resetSessionNativeSettings(session.id)
      setView(updated)
      setHasOverrides(updated.hasOverrides)
      forgetCommands(session.id)
    } catch (err) {
      setError(describeError(err))
    } finally {
      setSaving(false)
    }
  }

  const updateCompaction = (patch: api.NativeCompactionOverride) => {
    if (!view) return
    const def = view.compaction.default
    const eff = { ...view.compaction.effective, ...patch }
    const compOv: api.NativeCompactionOverride = {}
    if (eff.enabled !== def.enabled) compOv.enabled = eff.enabled
    if (eff.thresholdPercent !== def.thresholdPercent) compOv.thresholdPercent = eff.thresholdPercent
    if (eff.clearToolOutputs !== def.clearToolOutputs) compOv.clearToolOutputs = eff.clearToolOutputs
    const hasComp = compOv.enabled !== undefined || compOv.thresholdPercent !== undefined || compOv.clearToolOutputs !== undefined
    const nextOverrides: api.NativeSessionOverrides = {
      ...view.overrides,
      compaction: hasComp ? compOv : undefined,
    }
    const nextHasOverrides = Boolean(
      nextOverrides.compaction ||
      nextOverrides.goalMaxAutoTurns !== undefined ||
      Object.keys(nextOverrides.skills ?? {}).length ||
      Object.keys(nextOverrides.mcp ?? {}).length ||
      Object.keys(nextOverrides.hooks ?? {}).length,
    )
    void applyOverrides(nextOverrides, {
      ...view,
      hasOverrides: nextHasOverrides,
      overrides: nextOverrides,
      compaction: {
        ...view.compaction,
        override: hasComp ? compOv : undefined,
        effective: eff,
      },
    })
  }

  const toggleMapItem = (
    bucket: 'skills' | 'mcp' | 'hooks',
    key: string,
    nextEnabled: boolean,
    defaultEnabled: boolean,
  ) => {
    if (!view) return
    const map = { ...(view.overrides[bucket] ?? {}) }
    const nextOvVal = nextEnabled === defaultEnabled ? undefined : nextEnabled
    if (nextOvVal === undefined) {
      delete map[key]
    } else {
      map[key] = nextOvVal
    }
    const nextOverrides: api.NativeSessionOverrides = {
      ...view.overrides,
      [bucket]: Object.keys(map).length ? map : undefined,
    }
    const nextHasOverrides = Boolean(
      nextOverrides.compaction ||
      nextOverrides.goalMaxAutoTurns !== undefined ||
      Object.keys(nextOverrides.skills ?? {}).length ||
      Object.keys(nextOverrides.mcp ?? {}).length ||
      Object.keys(nextOverrides.hooks ?? {}).length,
    )
    const optimistic: api.NativeSessionSettingsView = {
      ...view,
      hasOverrides: nextHasOverrides,
      overrides: nextOverrides,
      skills: bucket === 'skills'
        ? view.skills.map((s) => s.name === key ? { ...s, enabled: nextEnabled, sessionOverride: nextOvVal } : s)
        : view.skills,
      mcp: bucket === 'mcp'
        ? view.mcp.map((m) => m.name === key ? { ...m, enabled: nextEnabled, sessionOverride: nextOvVal } : m)
        : view.mcp,
      hooks: bucket === 'hooks'
        ? view.hooks.map((h) => h.key === key ? { ...h, enabled: nextEnabled, sessionOverride: nextOvVal } : h)
        : view.hooks,
    }
    void applyOverrides(nextOverrides, optimistic)
  }

  const updateGoalMaxTurns = (nextValue: number) => {
    if (!view || !Number.isInteger(nextValue) || nextValue < 1 || nextValue > 200) return
    const def = view.goalMaxAutoTurns?.default ?? 20
    const nextOvVal = nextValue === def ? undefined : nextValue
    const nextOverrides: api.NativeSessionOverrides = {
      ...view.overrides,
      goalMaxAutoTurns: nextOvVal,
    }
    const nextHasOverrides = Boolean(
      nextOverrides.compaction ||
      nextOverrides.goalMaxAutoTurns !== undefined ||
      Object.keys(nextOverrides.skills ?? {}).length ||
      Object.keys(nextOverrides.mcp ?? {}).length ||
      Object.keys(nextOverrides.hooks ?? {}).length,
    )
    void applyOverrides(nextOverrides, {
      ...view,
      hasOverrides: nextHasOverrides,
      overrides: nextOverrides,
      goalMaxAutoTurns: {
        default: def,
        override: nextOvVal,
        effective: nextValue,
      },
    })
  }

  const openNativeTab = (tab: NativeSettingsTab) => {
    setOpen(false)
    openSettingsAt({ page: 'native', tab })
  }

  const compactNow = () => {
    if (!canCompact) return
    setOpen(false)
    void useSessionStore.getState().send('/compact').catch((err: unknown) => {
      notify({ kind: 'error', title: 'Compaction failed', text: describeError(err) })
    })
  }

  const filteredSkills = (view?.skills ?? []).filter((sk) => {
    const q = skillQuery.trim().toLowerCase()
    if (!q) return true
    return sk.name.toLowerCase().includes(q) || (sk.description ?? '').toLowerCase().includes(q)
  })

  const enabledSkills = view?.skills.filter((s) => s.enabled).length ?? 0
  const enabledMCP = view?.mcp.filter((m) => m.enabled).length ?? 0
  const enabledHooks = view?.hooks.filter((h) => h.enabled).length ?? 0

  return (
    <span className="native-pop-wrap" ref={wrapRef}>
      <button
        ref={btnRef}
        type="button"
        className={`btn btn-ghost btn-xs native-pop-trigger${hasOverrides ? ' has-overrides' : ''}`}
        aria-label="Native session settings"
        aria-expanded={open}
        aria-controls={panelId}
        title={hasOverrides ? 'Native session settings (session overrides active)' : 'Native session settings'}
        onClick={() => setOpen((was) => !was)}
      >
        <SlidersHorizontal {...icon(13)} />
        <span>Native</span>
        {hasOverrides && <span className="native-override-dot" aria-label="Overrides active" />}
      </button>

      {open && (
        <div className="native-pop" id={panelId} role="dialog" aria-label="Native session settings">
          <header className="native-pop-head">
            <div>
              <strong>Native settings</strong>
              <span className="native-pop-sub">This session · next turn</span>
            </div>
            <div className="native-pop-head-actions">
              {hasOverrides && (
                <button
                  type="button"
                  className="btn btn-ghost btn-xs"
                  disabled={saving}
                  title="Reset session overrides to Personal/Project defaults"
                  onClick={() => void resetAll()}
                >
                  <RotateCcw {...icon(12)} />
                  Reset
                </button>
              )}
              <button
                type="button"
                className="btn btn-ghost btn-icon"
                aria-label="Close Native settings"
                onClick={() => setOpen(false)}
              >
                <X {...icon(14)} />
              </button>
            </div>
          </header>

          <div className="native-pop-body">
            {loading && !view && <p className="native-pop-empty" role="status">Loading…</p>}
            {error && <p className="native-pop-error" role="alert">{error}</p>}

            {view && (
              <>
                <section className="native-pop-section" aria-label="Session auto-compact">
                  <div className="native-pop-section-head">
                    <span>Auto-compact</span>
                    <button type="button" className="native-pop-link" onClick={() => openNativeTab('runtime')}>Configure</button>
                  </div>
                  <label className="native-pop-row">
                    <span>
                      Auto-compact
                      {view.compaction.override?.enabled !== undefined && <span className="native-pop-ov">custom</span>}
                    </span>
                    <input
                      type="checkbox"
                      className="settings-switch"
                      aria-label="Session auto-compact"
                      checked={view.compaction.effective.enabled}
                      disabled={saving}
                      onChange={(e) => updateCompaction({ enabled: e.target.checked })}
                    />
                  </label>
                  <label className="native-pop-row">
                    <span>
                      Threshold
                      {view.compaction.override?.thresholdPercent !== undefined && <span className="native-pop-ov">custom</span>}
                    </span>
                    <select
                      className="field field-sm native-pop-select"
                      aria-label="Session compaction threshold"
                      value={view.compaction.effective.thresholdPercent}
                      disabled={saving}
                      onChange={(e) => updateCompaction({ thresholdPercent: Number(e.target.value) })}
                    >
                      {!THRESHOLDS.includes(view.compaction.effective.thresholdPercent) && (
                        <option value={view.compaction.effective.thresholdPercent}>{view.compaction.effective.thresholdPercent}%</option>
                      )}
                      {THRESHOLDS.map((pct) => <option key={pct} value={pct}>{pct}%</option>)}
                    </select>
                  </label>
                  <label className="native-pop-row">
                    <span>
                      Clear tool outputs
                      {view.compaction.override?.clearToolOutputs !== undefined && <span className="native-pop-ov">custom</span>}
                    </span>
                    <input
                      type="checkbox"
                      className="settings-switch"
                      aria-label="Session clear old tool outputs"
                      checked={view.compaction.effective.clearToolOutputs}
                      disabled={saving}
                      onChange={(e) => updateCompaction({ clearToolOutputs: e.target.checked })}
                    />
                  </label>
                  <div className="native-pop-compact-row">
                    <button
                      type="button"
                      className="btn btn-xs"
                      disabled={!canCompact}
                      title={running ? 'Wait for the current turn to finish' : 'Summarize earlier context now (/compact)'}
                      onClick={compactNow}
                    >
                      Compact now
                    </button>
                  </div>
                </section>

                <section className="native-pop-section" aria-label="Session goal mode">
                  <div className="native-pop-section-head">
                    <span>Goal mode</span>
                    <button type="button" className="native-pop-link" onClick={() => openNativeTab('runtime')}>Configure</button>
                  </div>
                  <label className="native-pop-row">
                    <span>
                      Max continuations
                      {view.goalMaxAutoTurns?.override !== undefined && <span className="native-pop-ov">custom</span>}
                    </span>
                    <select
                      className="field field-sm native-pop-select"
                      aria-label="Session goal max continuations"
                      value={view.goalMaxAutoTurns?.effective ?? 20}
                      disabled={saving}
                      onChange={(e) => updateGoalMaxTurns(Number(e.target.value))}
                    >
                      {!GOAL_TURN_PRESETS.includes(view.goalMaxAutoTurns?.effective ?? 20) && (
                        <option value={view.goalMaxAutoTurns?.effective ?? 20}>{view.goalMaxAutoTurns?.effective ?? 20}</option>
                      )}
                      {GOAL_TURN_PRESETS.map((n) => <option key={n} value={n}>{n}</option>)}
                    </select>
                  </label>
                </section>

                <section className="native-pop-section" aria-label="Session skills">
                  <div className="native-pop-section-head">
                    <span>Skills ({enabledSkills}/{view.skills.length})</span>
                    <button type="button" className="native-pop-link" onClick={() => openNativeTab('skills')}>Configure</button>
                  </div>
                  {view.skills.length > 6 && (
                    <input
                      type="search"
                      className="field field-sm native-pop-search"
                      aria-label="Filter session skills"
                      placeholder="Filter skills…"
                      value={skillQuery}
                      onChange={(e) => setSkillQuery(e.target.value)}
                    />
                  )}
                  {view.skills.length === 0 ? (
                    <p className="native-pop-empty">No skills discovered.</p>
                  ) : (
                    <div className="native-pop-list">
                      {filteredSkills.map((sk) => (
                        <label className="native-pop-row" key={sk.name}>
                          <span className="native-pop-item-label" title={sk.description || sk.name}>
                            <code>/{sk.name}</code>
                            <span className="native-pop-tag">{sk.scope}</span>
                            {sk.sessionOverride !== undefined && <span className="native-pop-ov">custom</span>}
                          </span>
                          <input
                            type="checkbox"
                            className="settings-switch"
                            aria-label={`Skill ${sk.name}`}
                            checked={sk.enabled}
                            disabled={saving}
                            onChange={(e) => toggleMapItem('skills', sk.name, e.target.checked, sk.defaultEnabled)}
                          />
                        </label>
                      ))}
                    </div>
                  )}
                </section>

                <section className="native-pop-section" aria-label="Session MCP servers">
                  <div className="native-pop-section-head">
                    <span>MCP ({enabledMCP}/{view.mcp.length})</span>
                    <button type="button" className="native-pop-link" onClick={() => openNativeTab('mcp')}>Configure</button>
                  </div>
                  {view.mcp.length === 0 ? (
                    <p className="native-pop-empty">No MCP servers configured.</p>
                  ) : (
                    <div className="native-pop-list">
                      {view.mcp.map((srv) => (
                        <label className="native-pop-row" key={srv.name}>
                          <span className="native-pop-item-label" title={srv.address}>
                            <span>{srv.name}</span>
                            <span className="native-pop-tag">{srv.scope}</span>
                            {srv.sessionOverride !== undefined && <span className="native-pop-ov">custom</span>}
                          </span>
                          <input
                            type="checkbox"
                            className="settings-switch"
                            aria-label={`MCP server ${srv.name}`}
                            checked={srv.enabled}
                            disabled={saving}
                            onChange={(e) => toggleMapItem('mcp', srv.name, e.target.checked, srv.defaultEnabled)}
                          />
                        </label>
                      ))}
                    </div>
                  )}
                </section>

                <section className="native-pop-section" aria-label="Session hooks">
                  <div className="native-pop-section-head">
                    <span>Hooks ({enabledHooks}/{view.hooks.length})</span>
                    <button type="button" className="native-pop-link" onClick={() => openNativeTab('hooks')}>Configure</button>
                  </div>
                  {view.hooks.length === 0 ? (
                    <p className="native-pop-empty">No hooks configured.</p>
                  ) : (
                    <div className="native-pop-list">
                      {view.hooks.map((hook) => (
                        <label className="native-pop-row" key={hook.key}>
                          <span className="native-pop-item-label" title={hook.command}>
                            <span>{hook.name}</span>
                            <span className="native-pop-tag">{hook.event}</span>
                            <span className="native-pop-tag">{hook.source}</span>
                            {hook.sessionOverride !== undefined && <span className="native-pop-ov">custom</span>}
                          </span>
                          <input
                            type="checkbox"
                            className="settings-switch"
                            aria-label={`Hook ${hook.name}`}
                            checked={hook.enabled}
                            disabled={saving}
                            onChange={(e) => toggleMapItem('hooks', hook.key, e.target.checked, hook.defaultEnabled)}
                          />
                        </label>
                      ))}
                    </div>
                  )}
                </section>
              </>
            )}
          </div>
        </div>
      )}
    </span>
  )
}
