import { useEffect, useMemo, useRef } from 'react'

export const AGENT_PAGE_SANDBOX = 'allow-scripts allow-forms'
export const AGENT_PAGE_CSP = "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src data:;"

function makeNonce(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.getRandomValues === 'function') {
    const buf = new Uint8Array(16)
    crypto.getRandomValues(buf)
    return Array.from(buf, (b) => b.toString(16).padStart(2, '0')).join('')
  }
  return Math.random().toString(36).slice(2) + Date.now().toString(36)
}

export function buildAgentPageSrcDoc(body: string, nonce: string): string {
  const safeNonce = JSON.stringify(nonce)
  return `<!doctype html>
<html>
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="${AGENT_PAGE_CSP}">
<style>
  body { margin: 0; padding: 12px; font-family: system-ui, -apple-system, sans-serif; color: #111827; background: #ffffff; line-height: 1.45; }
  button, input, select, textarea { font: inherit; }
</style>
<script>
(function(){
  var NONCE = ${safeNonce};
  window.chamber = Object.freeze({
    submit: function(payload) {
      window.parent.postMessage({ type: 'agent-page:submit', nonce: NONCE, payload: payload === undefined ? {} : payload }, '*');
    },
    dismiss: function() {
      window.parent.postMessage({ type: 'agent-page:dismiss', nonce: NONCE }, '*');
    }
  });
  document.addEventListener('submit', function(e) {
    if (e.defaultPrevented) return;
    var form = e.target;
    if (!form || form.tagName !== 'FORM') return;
    e.preventDefault();
    var fd = new FormData(form);
    var out = {};
    fd.forEach(function(v, k) {
      if (Object.prototype.hasOwnProperty.call(out, k)) {
        out[k] = Array.isArray(out[k]) ? out[k].concat([v]) : [out[k], v];
      } else {
        out[k] = v;
      }
    });
    window.chamber.submit(out);
  });
})();
</script>
</head>
<body>${body}</body>
</html>`
}

export interface AgentPageFrameProps {
  title: string
  body: string
  interactive?: boolean
  onSubmit?: (payload: unknown) => void
  onDismiss?: () => void
}

export function AgentPageFrame({ title, body, interactive = false, onSubmit, onDismiss }: AgentPageFrameProps) {
  const iframeRef = useRef<HTMLIFrameElement>(null)
  const submitRef = useRef(onSubmit)
  const dismissRef = useRef(onDismiss)
  useEffect(() => {
    submitRef.current = onSubmit
    dismissRef.current = onDismiss
  }, [onSubmit, onDismiss])
  const nonce = useMemo(() => makeNonce(), [])
  const srcDoc = useMemo(() => buildAgentPageSrcDoc(body, nonce), [body, nonce])

  useEffect(() => {
    if (!interactive) return
    const onMessage = (ev: MessageEvent) => {
      if (ev.source !== iframeRef.current?.contentWindow) return
      const data = ev.data as { type?: string; nonce?: string; payload?: unknown } | null
      if (!data || data.nonce !== nonce) return
      if (data.type === 'agent-page:submit') {
        submitRef.current?.(data.payload)
      } else if (data.type === 'agent-page:dismiss') {
        dismissRef.current?.()
      }
    }
    window.addEventListener('message', onMessage)
    return () => window.removeEventListener('message', onMessage)
  }, [interactive, nonce])

  return (
    <iframe
      ref={iframeRef}
      title={title}
      className="agent-page-frame"
      sandbox={AGENT_PAGE_SANDBOX}
      srcDoc={srcDoc}
      style={{ width: '100%', minHeight: 220, border: '1px solid var(--rule, #d1d5db)', borderRadius: 6, background: '#fff' }}
    />
  )
}
