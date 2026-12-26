import { useEffect, useRef, useState, type FormEvent } from 'react'
import * as api from '../../lib/api'
import { appendDraft, useDrafts } from '../../stores/drafts'
import { describeError } from '../../stores/notices'
import './DevPreviewPanel.css'

type ViewportPreset = 'desktop' | 'tablet' | 'mobile'

interface CapturedError {
  kind: string
  message: string
  source?: string
  status?: number
}

interface PickedElement {
  selector: string
  tag: string
  text: string
  rect: { x: number; y: number; width: number; height: number }
  styles: { color?: string; backgroundColor?: string; fontSize?: string; display?: string }
}

const VIEWPORT_WIDTHS: Record<ViewportPreset, string> = {
  desktop: '100%',
  tablet: '768px',
  mobile: '390px',
}

function renderSnapshotPng(info: { width: number; height: number; title: string; path: string; text: string }): Promise<Blob | null> {
  return new Promise((resolve) => {
    const canvas = document.createElement('canvas')
    canvas.width = Math.min(Math.max(info.width || 800, 320), 1200)
    canvas.height = Math.min(Math.max(info.height || 500, 240), 900)
    const ctx = canvas.getContext('2d')
    if (!ctx) {
      resolve(null)
      return
    }
    ctx.fillStyle = '#ffffff'
    ctx.fillRect(0, 0, canvas.width, canvas.height)
    ctx.fillStyle = '#111827'
    ctx.font = 'bold 16px sans-serif'
    ctx.fillText(`${info.title || 'Dev Preview'} (${info.path || '/'})`, 16, 28)
    ctx.strokeStyle = '#d1d5db'
    ctx.beginPath()
    ctx.moveTo(16, 40)
    ctx.lineTo(canvas.width - 16, 40)
    ctx.stroke()
    ctx.font = '13px monospace'
    const lines = (info.text || '(empty document)').split(/\r?\n/).slice(0, 32)
    lines.forEach((line, idx) => {
      ctx.fillText(line.slice(0, 120), 16, 64 + idx * 18)
    })
    canvas.toBlob((blob) => resolve(blob), 'image/png')
  })
}

export default function DevPreviewPanel({ sessionId }: { sessionId: string }) {
  const [target, setTarget] = useState<api.DevPreviewTarget | null>(null)
  const [portInput, setPortInput] = useState('5173')
  const [pathInput, setPathInput] = useState('/')
  const [viewport, setViewport] = useState<ViewportPreset>('desktop')
  const [picking, setPicking] = useState(false)
  const [reloadKey, setReloadKey] = useState(0)
  const [errors, setErrors] = useState<CapturedError[]>([])
  const [status, setStatus] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const iframeRef = useRef<HTMLIFrameElement>(null)
  const captureReqRef = useRef('')

  useEffect(() => {
    let active = true
    api.getDevPreview(sessionId).then(
      (res) => {
        if (!active) return
        setTarget(res.target)
        if (res.target) {
          setPortInput(String(res.target.port))
          setPathInput(res.target.path || '/')
        }
      },
      (err: unknown) => {
        if (active) setError(describeError(err))
      },
    )
    return () => {
      active = false
    }
  }, [sessionId])

  useEffect(() => {
    if (!target) return
    const isRecord = (v: unknown): v is Record<string, unknown> => Boolean(v) && typeof v === 'object'
    const isCapturedError = (v: unknown): v is CapturedError =>
      isRecord(v) && typeof v.kind === 'string' && typeof v.message === 'string'
    const isPickedElement = (v: unknown): v is PickedElement =>
      isRecord(v) &&
      typeof v.tag === 'string' &&
      (v.selector === undefined || typeof v.selector === 'string') &&
      (v.text === undefined || typeof v.text === 'string') &&
      (v.styles === undefined || isRecord(v.styles)) &&
      isRecord(v.rect) &&
      typeof v.rect.x === 'number' &&
      typeof v.rect.y === 'number' &&
      typeof v.rect.width === 'number' &&
      typeof v.rect.height === 'number'
    const isCapturedSnapshot = (
      v: unknown,
    ): v is { requestId?: string; width: number; height: number; title: string; path: string; text: string } =>
      isRecord(v) &&
      typeof v.width === 'number' &&
      typeof v.height === 'number' &&
      typeof v.title === 'string' &&
      typeof v.path === 'string' &&
      typeof v.text === 'string'

    const onMessage = (ev: MessageEvent) => {
      // Sandboxed iframe has opaque origin ("null"), so verify origin === "null", source window, and nonce.
      if (ev.origin !== 'null') return
      if (ev.source !== iframeRef.current?.contentWindow) return
      const data = isRecord(ev.data) ? ev.data : null
      if (!data || data.nonce !== target.nonce) return
      if (data.type === 'chamber-preview:error' && isCapturedError(data.payload)) {
        const entry = data.payload
        setErrors((prev) => [...prev.slice(-49), entry])
      } else if (data.type === 'chamber-preview:picked' && isPickedElement(data.payload)) {
        const el = data.payload
        setPicking(false)
        const lines = [
          `[Dev Preview element: ${el.selector || el.tag}]`,
          `Tag: <${el.tag}> · Rect: ${el.rect.width}x${el.rect.height} at (${el.rect.x}, ${el.rect.y})`,
        ]
        if (el.text) lines.push(`Text: ${JSON.stringify(el.text)}`)
        const styleParts = Object.entries(el.styles ?? {}).filter(([, v]) => Boolean(v)).map(([k, v]) => `${k}: ${v}`)
        if (styleParts.length) lines.push(`Styles: ${styleParts.join('; ')}`)
        appendDraft(sessionId, lines.join('\n'))
        setStatus(`Added ${el.selector || el.tag} to composer draft`)
      } else if (data.type === 'chamber-preview:captured' && isCapturedSnapshot(data.payload)) {
        const snap = data.payload
        if (!captureReqRef.current || snap.requestId !== captureReqRef.current) return
        captureReqRef.current = ''
        void (async () => {
          const blob = await renderSnapshotPng(snap)
          if (!blob) {
            setError('Could not render preview screenshot in this browser')
            return
          }
          const file = new File([blob], `preview-${target.port}.png`, { type: 'image/png' })
          try {
            const uploaded = await api.uploadImage(sessionId, file)
            useDrafts.getState().addImage(sessionId, { id: uploaded.id, name: file.name })
            setStatus(`Attached ${file.name} to composer draft`)
          } catch (err) {
            setError(describeError(err))
          }
        })()
      }
    }
    window.addEventListener('message', onMessage)
    return () => window.removeEventListener('message', onMessage)
  }, [sessionId, target])

  const connect = async (e: FormEvent) => {
    e.preventDefault()
    const port = Number(portInput.trim())
    if (!Number.isInteger(port) || port < 1 || port > 65535) {
      setError('Enter a valid loopback port (1-65535)')
      return
    }
    setBusy(true)
    setError('')
    setStatus('')
    setErrors([])
    setPicking(false)
    try {
      const res = await api.setDevPreview(sessionId, {
        host: '127.0.0.1',
        port,
        path: pathInput.trim() || '/',
        inspector: true,
      })
      setTarget(res.target)
      setReloadKey((k) => k + 1)
    } catch (err) {
      setError(describeError(err))
    } finally {
      setBusy(false)
    }
  }

  const disconnect = async () => {
    setBusy(true)
    setError('')
    try {
      await api.deleteDevPreview(sessionId)
      setTarget(null)
      setErrors([])
      setPicking(false)
      setStatus('')
    } catch (err) {
      setError(describeError(err))
    } finally {
      setBusy(false)
    }
  }

  const togglePick = () => {
    if (!target || !iframeRef.current?.contentWindow) return
    const next = !picking
    setPicking(next)
    iframeRef.current.contentWindow.postMessage(
      { type: 'chamber-preview:pick-mode', nonce: target.nonce, enabled: next },
      '*',
    )
  }

  const sendErrorsToDraft = () => {
    if (!errors.length || !target) return
    const lines = [
      `[Dev Preview errors from 127.0.0.1:${target.port}${target.path} (${errors.length})]`,
      ...errors.map((e, idx) => `${idx + 1}. [${e.kind}] ${e.message}${e.source ? ` (${e.source})` : ''}`),
    ]
    appendDraft(sessionId, lines.join('\n'))
    setStatus(`Added ${errors.length} preview error${errors.length === 1 ? '' : 's'} to composer draft`)
  }

  const captureScreenshot = () => {
    if (!target || !iframeRef.current?.contentWindow) return
    const reqId = String(Date.now())
    captureReqRef.current = reqId
    iframeRef.current.contentWindow.postMessage(
      { type: 'chamber-preview:capture', nonce: target.nonce, requestId: reqId },
      '*',
    )
  }

  return (
    <section className="preview-panel" aria-label="Dev-server preview">
      <form className="preview-toolbar" onSubmit={(e) => void connect(e)}>
        <label className="preview-field-label">
          <span>Port</span>
          <input
            className="field field-sm preview-port"
            aria-label="Dev server port"
            inputMode="numeric"
            value={portInput}
            disabled={busy}
            onChange={(e) => setPortInput(e.target.value)}
            placeholder="5173"
          />
        </label>
        <label className="preview-field-label preview-path-wrap">
          <span>Path</span>
          <input
            className="field field-sm preview-path"
            aria-label="Dev server path"
            value={pathInput}
            disabled={busy}
            onChange={(e) => setPathInput(e.target.value)}
            placeholder="/"
          />
        </label>
        <button type="submit" className="btn btn-xs btn-primary" disabled={busy}>
          {target ? 'Reload' : 'Connect'}
        </button>
        {target && (
          <button type="button" className="btn btn-xs" disabled={busy} onClick={() => void disconnect()}>
            Disconnect
          </button>
        )}
      </form>

      {target && (
        <div className="preview-controls" role="toolbar" aria-label="Preview controls">
          <div className="preview-viewports" role="group" aria-label="Viewport preset">
            {(['desktop', 'tablet', 'mobile'] as ViewportPreset[]).map((preset) => (
              <button
                key={preset}
                type="button"
                className="btn btn-xs"
                aria-pressed={viewport === preset}
                onClick={() => setViewport(preset)}
              >
                {preset[0]!.toUpperCase() + preset.slice(1)}
              </button>
            ))}
          </div>
          <button
            type="button"
            className="btn btn-xs"
            aria-pressed={picking}
            onClick={togglePick}
          >
            {picking ? 'Picking element…' : 'Pick element'}
          </button>
          <button
            type="button"
            className="btn btn-xs"
            disabled={errors.length === 0}
            onClick={sendErrorsToDraft}
          >
            Send console errors ({errors.length})
          </button>
          <button type="button" className="btn btn-xs" onClick={captureScreenshot}>
            Capture screenshot
          </button>
        </div>
      )}

      {error && <p role="alert" className="preview-notice">{error}</p>}
      {status && <p role="status" className="preview-notice">{status}</p>}

      <div className="preview-stage">
        {target ? (
          <iframe
            key={`${target.id}-${reloadKey}`}
            ref={iframeRef}
            title={`Dev preview 127.0.0.1:${target.port}${target.path}`}
            className="preview-frame"
            style={{ width: VIEWPORT_WIDTHS[viewport] }}
            src={target.proxyUrl}
            sandbox="allow-scripts allow-forms allow-popups allow-modals"
          />
        ) : (
          <p className="tray-empty">
            Connect to a local loopback dev server (127.0.0.1) to preview and send DOM elements or console errors to chat.
          </p>
        )}
      </div>
    </section>
  )
}
