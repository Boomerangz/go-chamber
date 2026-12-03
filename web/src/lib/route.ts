// Route is what the URL says is open: a session chat (/s/<id>) or a
// terminal (/t/<id>). Anything else opens the app as it was.
// /terminal is terminal mode before a shell is attached.
export type Route =
  | { kind: 'session'; id: string }
  | { kind: 'terminal'; id: string }
  | { kind: 'terminals' }
  | { kind: 'diagnostics' }
  | { kind: 'server' }
  | { kind: 'overview' }
  | { kind: 'issues' }
  | { kind: 'none' }

export function parseRoute(pathname: string): Route {
  if (/^\/server\/?$/.test(pathname)) return { kind: 'server' }
  if (/^\/diagnostics\/?$/.test(pathname)) return { kind: 'diagnostics' }
  if (/^\/terminal\/?$/.test(pathname)) return { kind: 'terminals' }
  if (/^\/overview\/?$/.test(pathname)) return { kind: 'overview' }
  if (/^\/issues\/?$/.test(pathname)) return { kind: 'issues' }
  const m = /^\/([st])\/([^/]+)\/?$/.exec(pathname)
  if (!m) return { kind: 'none' }
  try {
    const id = decodeURIComponent(m[2])
    return m[1] === 's' ? { kind: 'session', id } : { kind: 'terminal', id }
  } catch {
    return { kind: 'none' }
  }
}

export function routePath(mode: 'agents' | 'terminal' | 'diagnostics' | 'server', sessionId: string | null, terminalId: string | null, pane?: string): string {
  if (mode === 'server') return '/server'
  if (mode === 'diagnostics') return '/diagnostics'
  if (mode === 'terminal') return terminalId ? `/t/${encodeURIComponent(terminalId)}` : '/terminal'
  if (pane === 'overview') return '/overview'
  if (pane === 'issues') return '/issues'
  return sessionId ? `/s/${encodeURIComponent(sessionId)}` : '/'
}
