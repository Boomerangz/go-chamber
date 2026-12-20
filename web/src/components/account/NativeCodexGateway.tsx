import { useId, useState } from 'react'
import {
  clearNativeCodexGateway,
  importNativeCodexGateway,
  saveNativeCodexGateway,
  type NativeCodexGatewayStatus,
  type NativeCredentialState,
} from '../../lib/api'
import { describeError } from '../../stores/notices'

interface Props {
  settings: NativeCodexGatewayStatus
  onUpdated: (state: NativeCredentialState) => void
}

export default function NativeCodexGateway({ settings, onUpdated }: Props) {
  const title = useId()
  const [editing, setEditing] = useState(false)
  const [baseUrl, setBaseUrl] = useState('')
  const [token, setToken] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const { baseUrl: savedUrl, importBaseUrl, unreadable } = settings

  const closeEdit = () => {
    setEditing(false)
    setToken('')
    setError('')
  }

  const run = async (change: () => Promise<NativeCredentialState>) => {
    setBusy(true)
    setError('')
    try {
      onUpdated(await change())
      closeEdit()
    } catch (err) {
      setError(describeError(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="native-codex-gateway" aria-labelledby={title}>
      <strong id={title}>Native Codex gateway</strong>
      <span className="account-hint" role="status">{unreadable ? 'Saved gateway settings could not be read.' : savedUrl ?? 'Direct connection'}</span>
      <span className="account-hint">Use only a trusted HTTPS gateway. It receives your Native Codex access token and model requests.</span>
      {editing ? (
        <form className="native-codex-gateway" onSubmit={(event) => {
          event.preventDefault()
          if (!busy && baseUrl.trim() && token.trim()) void run(() => saveNativeCodexGateway(baseUrl, token))
        }}>
          <label>
            Gateway base URL
            <input className="field field-sm" type="url" maxLength={2048} placeholder="https://gateway.example/v1" value={baseUrl} disabled={busy} onChange={(event) => setBaseUrl(event.target.value)} />
          </label>
          <label>
            X-Proxy-Token
            <input className="field field-sm" type="password" maxLength={4096} autoComplete="new-password" value={token} disabled={busy} onChange={(event) => setToken(event.target.value)} />
          </label>
          <div className="native-codex-gateway-actions">
            <button type="submit" className="btn btn-xs" disabled={busy || !baseUrl.trim() || !token.trim()}>Save gateway</button>
            <button type="button" className="btn btn-ghost btn-xs" disabled={busy} onClick={closeEdit}>Cancel</button>
          </div>
        </form>
      ) : (
        <>
          <div className="native-codex-gateway-actions">
            <button type="button" className="btn btn-ghost btn-xs" disabled={busy} onClick={() => {
              setBaseUrl(savedUrl ?? '')
              setError('')
              setEditing(true)
            }}>{savedUrl || unreadable ? 'Edit gateway' : 'Configure gateway'}</button>
            {(savedUrl || unreadable) && (
              <button type="button" className="btn btn-ghost btn-xs" disabled={busy} onClick={() => void run(clearNativeCodexGateway)}>Use direct connection</button>
            )}
          </div>
          {importBaseUrl && (
            <div className="native-codex-gateway">
              <span className="account-hint">Found in Codex config: <code>{importBaseUrl}</code></span>
              <div className="native-codex-gateway-actions">
                <button type="button" className="btn btn-ghost btn-xs" disabled={busy} onClick={() => void run(() => importNativeCodexGateway(importBaseUrl))}>Import from Codex config</button>
              </div>
            </div>
          )}
        </>
      )}
      {error && <span className="error" role="alert">{error}</span>}
    </section>
  )
}
