import { useEffect, useMemo, useState, type FormEvent } from 'react'
import {
  getCLIEnvSettings,
  saveCLIEnvSettings,
  type CLIAgentKind,
  type CLIEnvVarInput,
  type CLIEnvVarView,
} from '../../lib/api'
import { isAgentEnabled, useCLIs } from '../../lib/clis'
import { radioKey } from '../../lib/radio'
import { describeError } from '../../stores/notices'
import { modelCatalogKey, useSessionStore } from '../../stores/session'

const cliAgents: [CLIAgentKind, string][] = [
  ['claude', 'Claude'],
  ['codex', 'Codex'],
  ['antigravity', 'Antigravity'],
  ['opencode', 'OpenCode'],
]

const envNamePattern = /^[A-Za-z_][A-Za-z0-9_]{0,127}$/

interface DraftRow {
  id: number
  name: string
  value: string
  secret: boolean
  // True when loaded from server as an already-stored write-only secret.
  savedSecret: boolean
  // Original name on the server when savedSecret is true (renaming requires a new value).
  savedName: string
  // True when the user clicked Replace on a saved secret row.
  replacingSecret: boolean
}

let nextRowId = 1

function viewsToDraftRows(views: CLIEnvVarView[] | undefined): DraftRow[] {
  return (views ?? []).map((v) => ({
    id: nextRowId++,
    name: v.name,
    value: v.secret ? '' : (v.value ?? ''),
    secret: Boolean(v.secret),
    savedSecret: Boolean(v.secret && v.hasValue),
    savedName: v.secret && v.hasValue ? v.name : '',
    replacingSecret: false,
  }))
}

function toInputPayload(rows: DraftRow[]): CLIEnvVarInput[] {
  return rows.map((row) => {
    const trimmedName = row.name.trim()
    if (row.secret) {
      const keepExisting = row.savedSecret && !row.replacingSecret && trimmedName === row.savedName
      return keepExisting
        ? { name: trimmedName, secret: true }
        : { name: trimmedName, value: row.value, secret: true }
    }
    return { name: trimmedName, value: row.value, secret: false }
  })
}

function validateRows(agent: CLIAgentKind, rows: DraftRow[]): string {
  if (rows.length > 64) return 'At most 64 variables can be configured per agent.'
  const seen = new Set<string>()
  for (const row of rows) {
    const name = row.name.trim()
    if (!name) return 'Enter a variable name for every row.'
    if (!envNamePattern.test(name)) {
      return `Invalid variable name "${name}". Use letters, digits, and underscores (starting with a letter or underscore).`
    }
    if (seen.has(name)) return `Duplicate variable "${name}".`
    if (agent === 'opencode' && (name === 'OPENCODE_SERVER_USERNAME' || name === 'OPENCODE_SERVER_PASSWORD')) {
      return `${name} is managed internally by go-chamber.`
    }
    seen.add(name)
    if (row.secret) {
      const keepExisting = row.savedSecret && !row.replacingSecret && name === row.savedName
      if (!keepExisting && row.value.length === 0) {
        return `Enter a secret value for "${name}" or remove the variable.`
      }
    }
  }
  return ''
}

function rowsDirty(saved: CLIEnvVarView[] | undefined, draft: DraftRow[]): boolean {
  const base = saved ?? []
  if (base.length !== draft.length) return true
  for (let i = 0; i < base.length; i++) {
    const s = base[i]!
    const d = draft[i]!
    if (d.name.trim() !== s.name) return true
    if (Boolean(s.secret) !== d.secret) return true
    if (d.secret) {
      if (!d.savedSecret || d.replacingSecret) return true
    } else if (d.value !== (s.value ?? '')) {
      return true
    }
  }
  return false
}

export default function CLIAgentEnvSettings() {
  const clis = useCLIs((s) => s.clis)
  const loadModels = useSessionStore((s) => s.loadModels)
  const cachedModels = useSessionStore((s) => s.models)

  const [loaded, setLoaded] = useState(false)
  const [savedByAgent, setSavedByAgent] = useState<Record<CLIAgentKind, CLIEnvVarView[]>>({
    claude: [],
    codex: [],
    antigravity: [],
    opencode: [],
  })
  const [draftByAgent, setDraftByAgent] = useState<Record<CLIAgentKind, DraftRow[]>>({
    claude: [],
    codex: [],
    antigravity: [],
    opencode: [],
  })
  const [selected, setSelected] = useState<CLIAgentKind>('claude')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [reload, setReload] = useState(0)

  const visibleAgents = useMemo(() => {
    const filtered = cliAgents.filter(([id]) => isAgentEnabled(clis, id) || (savedByAgent[id]?.length ?? 0) > 0)
    return filtered.length > 0 ? filtered : cliAgents
  }, [clis, savedByAgent])

  useEffect(() => {
    if (!visibleAgents.some(([id]) => id === selected) && visibleAgents[0]) {
      setSelected(visibleAgents[0][0])
    }
  }, [selected, visibleAgents])

  useEffect(() => {
    const controller = new AbortController()
    void Promise.resolve(getCLIEnvSettings(controller.signal)).then(
      (res) => {
        if (controller.signal.aborted || !res?.agents) return
        const nextSaved: Record<CLIAgentKind, CLIEnvVarView[]> = {
          claude: res.agents.claude ?? [],
          codex: res.agents.codex ?? [],
          antigravity: res.agents.antigravity ?? [],
          opencode: res.agents.opencode ?? [],
        }
        setSavedByAgent(nextSaved)
        setDraftByAgent({
          claude: viewsToDraftRows(nextSaved.claude),
          codex: viewsToDraftRows(nextSaved.codex),
          antigravity: viewsToDraftRows(nextSaved.antigravity),
          opencode: viewsToDraftRows(nextSaved.opencode),
        })
        setLoaded(true)
      },
      (err: unknown) => {
        if (!controller.signal.aborted) setError(describeError(err))
      },
    )
    return () => controller.abort()
  }, [reload])

  const rows = draftByAgent[selected]
  const agentLabel = cliAgents.find(([id]) => id === selected)?.[1] ?? selected
  const validationError = loaded ? validateRows(selected, rows) : ''
  const dirty = loaded && rowsDirty(savedByAgent[selected], rows)

  const setRows = (updater: (cur: DraftRow[]) => DraftRow[]) => {
    setDraftByAgent((cur) => ({ ...cur, [selected]: updater(cur[selected]) }))
    setNotice('')
    setError('')
  }

  const addRow = () => {
    setRows((cur) => [
      ...cur,
      {
        id: nextRowId++,
        name: '',
        value: '',
        secret: false,
        savedSecret: false,
        savedName: '',
        replacingSecret: false,
      },
    ])
  }

  const updateRow = (id: number, patch: Partial<DraftRow>) => {
    setRows((cur) => cur.map((row) => (row.id === id ? { ...row, ...patch } : row)))
  }

  const removeRow = (id: number) => {
    setRows((cur) => cur.filter((row) => row.id !== id))
  }

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (!loaded || pending || !dirty || validationError) return
    setPending(true)
    setError('')
    setNotice('')
    try {
      const res = await saveCLIEnvSettings(selected, toInputPayload(rows))
      setSavedByAgent((cur) => ({ ...cur, [selected]: res.variables }))
      setDraftByAgent((cur) => ({ ...cur, [selected]: viewsToDraftRows(res.variables) }))
      setNotice(`${agentLabel} environment saved`)
      const catalogKey = modelCatalogKey(selected)
      if (cachedModels[catalogKey]) {
        void loadModels(selected, undefined, true)
      }
    } catch (err) {
      setError(describeError(err))
    } finally {
      setPending(false)
    }
  }

  return (
    <section aria-label="CLI environment variables" data-setting="cli-env" tabIndex={-1}>
      <h4 className="section-title">CLI environment variables</h4>
      <p className="settings-detail">
        Separate variables for each CLI agent on this server (for example <code>HTTPS_PROXY</code>, <code>ANTHROPIC_BASE_URL</code>, or provider keys). Plain values stay visible; secret values are write-only.
      </p>

      <div className="segmented" role="radiogroup" aria-label="CLI agent" onKeyDown={radioKey}>
        {visibleAgents.map(([id, label]) => {
          const count = draftByAgent[id].length
          const active = selected === id
          return (
            <button
              key={id}
              type="button"
              role="radio"
              aria-checked={active}
              tabIndex={active ? 0 : -1}
              onClick={() => {
                setSelected(id)
                setNotice('')
                setError('')
              }}
            >
              {count > 0 ? `${label} (${count})` : label}
            </button>
          )
        })}
      </div>

      {loaded ? (
        <form className="cli-env-form" onSubmit={(event) => void submit(event)}>
          {rows.length === 0 ? (
            <p className="settings-detail">{`No custom environment variables for ${agentLabel}.`}</p>
          ) : (
            <div className="cli-env-list">
              {rows.map((row) => {
                const lockedSecret = row.secret && row.savedSecret && !row.replacingSecret && row.name.trim() === row.savedName
                return (
                  <div key={row.id} className="cli-env-row">
                    <input
                      type="text"
                      className="field field-sm cli-env-name"
                      aria-label="Variable name"
                      placeholder="HTTPS_PROXY"
                      spellCheck={false}
                      autoComplete="off"
                      value={row.name}
                      disabled={pending}
                      onChange={(event) => updateRow(row.id, { name: event.target.value })}
                    />

                    {lockedSecret ? (
                      <div className="cli-env-secret-saved">
                        <span className="settings-detail">Saved secret · ••••••••</span>
                        <button
                          type="button"
                          className="btn btn-ghost btn-xs"
                          disabled={pending}
                          onClick={() => updateRow(row.id, { replacingSecret: true, value: '' })}
                        >
                          Replace
                        </button>
                      </div>
                    ) : (
                      <div className="cli-env-value-wrap">
                        <input
                          type={row.secret ? 'password' : 'text'}
                          className="field field-sm cli-env-value"
                          aria-label="Variable value"
                          placeholder={row.secret ? (row.savedSecret ? 'New secret value' : 'Secret value') : 'Value'}
                          spellCheck={false}
                          autoComplete={row.secret ? 'new-password' : 'off'}
                          value={row.value}
                          disabled={pending}
                          onChange={(event) => updateRow(row.id, { value: event.target.value })}
                        />
                        {row.secret && row.savedSecret && row.replacingSecret && row.name.trim() === row.savedName && (
                          <button
                            type="button"
                            className="btn btn-ghost btn-xs"
                            disabled={pending}
                            onClick={() => updateRow(row.id, { replacingSecret: false, value: '' })}
                          >
                            Keep current
                          </button>
                        )}
                      </div>
                    )}

                    <label className="settings-check cli-env-secret-toggle">
                      <input
                        type="checkbox"
                        checked={row.secret}
                        disabled={pending}
                        onChange={(event) => {
                          const nextSecret = event.target.checked
                          if (!nextSecret && row.savedSecret) {
                            updateRow(row.id, { secret: false, savedSecret: false, savedName: '', replacingSecret: false, value: '' })
                          } else {
                            updateRow(row.id, { secret: nextSecret, replacingSecret: row.savedSecret ? true : false })
                          }
                        }}
                      />
                      <span>Secret</span>
                    </label>

                    <button
                      type="button"
                      className="btn btn-ghost btn-xs"
                      aria-label={row.name.trim() ? `Remove ${row.name.trim()}` : 'Remove variable'}
                      disabled={pending}
                      onClick={() => removeRow(row.id)}
                    >
                      Remove
                    </button>
                  </div>
                )
              })}
            </div>
          )}

          {validationError && dirty && (
            <p className="settings-error" role="alert">{validationError}</p>
          )}

          <div className="cli-env-actions">
            <button type="button" className="btn btn-xs" disabled={pending} onClick={addRow}>
              Add variable
            </button>
            <button
              type="submit"
              className={dirty && !validationError ? 'btn btn-xs btn-primary' : 'btn btn-xs'}
              disabled={!dirty || pending || Boolean(validationError)}
            >
              {`Save ${agentLabel} environment`}
            </button>
            {notice && <span role="status" className="settings-saved">{notice}</span>}
          </div>
        </form>
      ) : (
        !error && <p className="settings-detail">Loading CLI environment settings…</p>
      )}

      {error && (
        <p className="settings-error" role="alert">
          {error}
          {!loaded && (
            <>
              {' '}
              <button
                type="button"
                className="btn btn-xs"
                onClick={() => {
                  setError('')
                  setReload((n) => n + 1)
                }}
              >
                Retry
              </button>
            </>
          )}
        </p>
      )}
    </section>
  )
}
