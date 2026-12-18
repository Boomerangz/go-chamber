import { useEffect, useState, type FormEvent } from 'react'
import { getRTCSettings, saveRTCSettings, type RTCSettings as Settings } from '../../lib/api'
import { setRTCEnabled } from '../../lib/transport'
import { describeError } from '../../stores/notices'

export default function RTCSettings() {
  const [draft, setDraft] = useState({ enabled: false, ice: '', interface: '' })
  const [loaded, setLoaded] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)

  function populate(settings: Settings) {
    setDraft({ enabled: settings.enabled, interface: settings.interface,
      ice: settings.iceServers.length ? JSON.stringify(settings.iceServers, null, 2) : '' })
  }

  useEffect(() => {
    const controller = new AbortController()
    void getRTCSettings(controller.signal).then((settings) => {
      if (controller.signal.aborted) return
      populate(settings)
      setLoaded(true)
    }, (err: unknown) => {
      if (!controller.signal.aborted) setError(describeError(err))
    })
    return () => controller.abort()
  }, [])

  function change(changes: Partial<typeof draft>) {
    setDraft((current) => ({ ...current, ...changes }))
    setSaved(false)
    setError('')
  }

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (!loaded || pending) return
    let iceServers: Settings['iceServers']
    try {
      const value: unknown = JSON.parse(draft.ice.trim() || '[]')
      if (!Array.isArray(value)) throw new Error()
      iceServers = value as Settings['iceServers']
    } catch {
      setError('ICE servers must be a JSON array.')
      return
    }
    setPending(true)
    setSaved(false)
    setError('')
    try {
      const settings = await saveRTCSettings({ enabled: draft.enabled, iceServers, interface: draft.interface })
      setRTCEnabled(settings.enabled)
      populate(settings)
      setSaved(true)
    } catch (err) {
      setError(describeError(err))
    } finally {
      setPending(false)
    }
  }

  return <section aria-label="Terminal WebRTC" data-setting="terminal-webrtc" tabIndex={-1}>
    <h4 className="section-title">WebRTC</h4>
    <p className="settings-detail">This server · When disabled, terminals use WebSocket.</p>
    <form className="chat-defaults-form rtc-settings-form" onSubmit={(event) => void submit(event)}>
      <label className="settings-check">
        <input type="checkbox" className="settings-switch" checked={draft.enabled} disabled={!loaded || pending}
          onChange={(event) => change({ enabled: event.target.checked })} />
        Enable WebRTC for terminals
      </label>
      <label className="rtc-settings-field">
        <span className="settings-label">ICE servers (JSON)</span>
        <textarea className="field" rows={5} spellCheck={false} autoComplete="off" value={draft.ice}
          placeholder={'[{"urls":["stun:stun.example.org:3478"]}]'} disabled={!loaded || pending}
          onChange={(event) => change({ ice: event.target.value })} />
      </label>
      <p className="settings-detail">Leave empty to use host candidates only. TURN entries require a username and credential.</p>
      <label className="rtc-settings-field">
        <span className="settings-label">Server network interface</span>
        <input className="field" autoComplete="off" value={draft.interface} disabled={!loaded || pending}
          onChange={(event) => change({ interface: event.target.value })} />
      </label>
      <p className="settings-detail">Leave empty to use OS routing. ICE server and interface changes apply to new connections.</p>
      <div className="chat-defaults-actions">
        <button type="submit" className="btn btn-xs btn-primary" disabled={!loaded || pending}>Save WebRTC settings</button>
        {saved && <span role="status" className="settings-saved">WebRTC settings saved</span>}
      </div>
      {error && <p role="alert">{error}</p>}
    </form>
  </section>
}
