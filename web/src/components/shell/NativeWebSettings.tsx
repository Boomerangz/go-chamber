import { useEffect, useId, useState, type FormEvent } from 'react'
import { getNativeWebSettings, saveNativeWebSettings, type NativeWebSettings as NativeWebSettingsValue } from '../../lib/api'
import { describeError } from '../../stores/notices'

const defaultWebSettings: NativeWebSettingsValue = {
  enabled: false,
  fetchEnabled: false,
  provider: 'brave',
  endpoint: '',
  credentialEnv: '',
  timeoutSeconds: 15,
  fetchTimeoutSeconds: 20,
  maxResults: 5,
}

export default function NativeWebSettings() {
  const hint = useId()
  const [loaded, setLoaded] = useState(false)
  const [draft, setDraft] = useState<NativeWebSettingsValue>(defaultWebSettings)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const [confirmed, setConfirmed] = useState(false)

  useEffect(() => {
    const controller = new AbortController()
    void getNativeWebSettings(controller.signal).then((settings) => {
      if (controller.signal.aborted) return
      setDraft({ ...defaultWebSettings, ...settings, endpoint: settings.endpoint ?? '', credentialEnv: settings.credentialEnv ?? '' })
      setLoaded(true)
    }, (err: unknown) => {
      if (!controller.signal.aborted) setError(describeError(err))
    })
    return () => controller.abort()
  }, [])

  const update = (patch: Partial<NativeWebSettingsValue>) => {
    setDraft((cur) => ({ ...cur, ...patch }))
    setError('')
    setConfirmed(false)
  }

  const valid =
    Number.isInteger(draft.timeoutSeconds) && draft.timeoutSeconds >= 5 && draft.timeoutSeconds <= 30 &&
    Number.isInteger(draft.fetchTimeoutSeconds) && draft.fetchTimeoutSeconds >= 5 && draft.fetchTimeoutSeconds <= 60 &&
    Number.isInteger(draft.maxResults) && draft.maxResults >= 1 && draft.maxResults <= 10 &&
    (!draft.enabled || draft.provider !== 'searxng' || Boolean(draft.endpoint?.trim())) &&
    (!draft.enabled || draft.provider === 'searxng' || Boolean(draft.credentialEnv?.trim()))

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (!loaded || pending || !valid) return
    setPending(true)
    setError('')
    try {
      const saved = await saveNativeWebSettings({
        ...draft,
        endpoint: draft.endpoint?.trim() || undefined,
        credentialEnv: draft.credentialEnv?.trim() || undefined,
      })
      setDraft({ ...defaultWebSettings, ...saved, endpoint: saved.endpoint ?? '', credentialEnv: saved.credentialEnv ?? '' })
      setConfirmed(true)
    } catch (err) {
      setError(describeError(err))
    } finally {
      setPending(false)
    }
  }

  return (
    <section aria-label="Native web access" data-setting="web" tabIndex={-1}>
      <h3 className="settings-group-title">Native web access</h3>
      <form className="chat-defaults-form" onSubmit={(event) => void submit(event)}>
        <label className="settings-row">
          <span className="settings-label">Enable web_search</span>
          <input type="checkbox" checked={draft.enabled} disabled={!loaded || pending}
            onChange={(event) => update({ enabled: event.target.checked })} />
        </label>
        <label className="settings-row">
          <span className="settings-label">Enable web_fetch</span>
          <input type="checkbox" checked={draft.fetchEnabled} disabled={!loaded || pending}
            onChange={(event) => update({ fetchEnabled: event.target.checked })} />
        </label>
        <label className="settings-row">
          <span className="settings-label">Search provider</span>
          <select className="field field-sm" value={draft.provider} disabled={!loaded || pending}
            onChange={(event) => update({ provider: event.target.value as NativeWebSettingsValue['provider'] })}>
            <option value="brave">Brave</option>
            <option value="tavily">Tavily</option>
            <option value="searxng">SearXNG</option>
          </select>
        </label>
        <label className="settings-row">
          <span className="settings-label">Endpoint URL</span>
          <input className="field field-sm" type="url" placeholder={draft.provider === 'searxng' ? 'https://searx.example.com' : 'Optional override'}
            value={draft.endpoint ?? ''} disabled={!loaded || pending}
            onChange={(event) => update({ endpoint: event.target.value })} />
        </label>
        <label className="settings-row">
          <span className="settings-label">Credential env var</span>
          <input className="field field-sm" type="text" placeholder={draft.provider === 'searxng' ? 'Not required for SearXNG' : 'BRAVE_API_KEY'}
            value={draft.credentialEnv ?? ''} disabled={!loaded || pending}
            onChange={(event) => update({ credentialEnv: event.target.value })} />
        </label>
        <label className="settings-row">
          <span className="settings-label">Search timeout (s)</span>
          <input className="field field-sm" type="number" min={5} max={30} step={1}
            value={draft.timeoutSeconds} disabled={!loaded || pending}
            onChange={(event) => update({ timeoutSeconds: Number(event.target.value) })} />
        </label>
        <label className="settings-row">
          <span className="settings-label">Fetch timeout (s)</span>
          <input className="field field-sm" type="number" min={5} max={60} step={1}
            value={draft.fetchTimeoutSeconds} disabled={!loaded || pending}
            onChange={(event) => update({ fetchTimeoutSeconds: Number(event.target.value) })} />
        </label>
        <label className="settings-row">
          <span className="settings-label">Max search results</span>
          <input className="field field-sm" type="number" min={1} max={10} step={1}
            value={draft.maxResults} disabled={!loaded || pending}
            onChange={(event) => update({ maxResults: Number(event.target.value) })} />
        </label>
        <p id={hint}>Credentials are read from environment variables at call time and never returned to the browser. Changes apply to Native from the next step or turn.</p>
        <div className="chat-defaults-actions">
          <button type="submit" className="btn btn-xs" disabled={!loaded || pending || !valid}>Save web settings</button>
          {confirmed && <span role="status">Web settings saved</span>}
        </div>
        {error && <p role="alert">{error}</p>}
      </form>
    </section>
  )
}
