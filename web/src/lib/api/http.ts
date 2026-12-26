export type Health = 'online' | 'offline' | 'unauthorized'

// UNAUTHORIZED_EVENT fires on window when the API rejects the login (the
// cookie expired or the token changed), so the page can show "Signed out".
export const UNAUTHORIZED_EVENT = 'gc:unauthorized'

// TIMEOUT_MS is how long a request may take before it counts as unanswered,
// so a hung server never leaves a control reading "Sending…" for good.
export const TIMEOUT_MS = 30_000
// SLOW_MS is for calls that start an agent CLI or wait on one.
export const SLOW_MS = 90_000
// LONG_MS is for calls that move a lot: a git worktree, an uploaded picture.
export const LONG_MS = 5 * 60_000

// ApiError is a request the server answered with a failure status.
export class ApiError extends Error {
  readonly status: number
  // code tells apart refusals that share a status (folder_gone, cli_missing).
  readonly code?: string

  constructor(status: number, message: string, code?: string) {
    super(message)
    this.status = status
    this.name = 'ApiError'
    if (code) this.code = code
  }
}

// errorCode reads the refusal's code from a failed response's body.
function errorCode(body: string): string | undefined {
  try {
    const code = (JSON.parse(body) as { code?: unknown } | null)?.code
    return typeof code === 'string' && code ? code : undefined
  } catch {
    return undefined
  }
}

// errorMessage turns a failed response's body into the message to show:
// the server answers {"error":"…"}, and the owner should read the reason,
// not the JSON around it. Any other body is kept whole for describeError.
export function errorMessage(body: string, status: string): string {
  if (!body) return status
  try {
    const parsed: unknown = JSON.parse(body)
    const reason = (parsed as { error?: unknown } | null)?.error
    if (typeof reason === 'string' && reason) return reason
  } catch {
    // Not JSON: an HTML page or plain text.
  }
  return body
}

// withDeadline runs fn with a signal that aborts after ms (reason: a
// TimeoutError) or when the caller's own signal does, whichever is first.
async function withDeadline<T>(
  outer: AbortSignal | null | undefined,
  ms: number,
  fn: (signal: AbortSignal) => Promise<T>,
): Promise<T> {
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(new DOMException('DSX did not answer in time', 'TimeoutError')), ms)
  const follow = () => controller.abort(outer?.reason)
  if (outer?.aborted) follow()
  else outer?.addEventListener('abort', follow, { once: true })
  try {
    return await fn(controller.signal)
  } finally {
    clearTimeout(timer)
    outer?.removeEventListener('abort', follow)
  }
}

function signedOut(): never {
  if (typeof window !== 'undefined') window.dispatchEvent(new Event(UNAUTHORIZED_EVENT))
  throw new Error('Signed out')
}

// requestRaw fetches path and hands back the response for the caller to
// read (a file, a status of its own), with the same login handling and
// deadline as the JSON calls. The deadline covers the headers only.
export async function requestRaw(path: string, init?: RequestInit, timeoutMs = TIMEOUT_MS): Promise<Response> {
  const res = await withDeadline(init?.signal, timeoutMs, (signal) =>
    fetch(path, { credentials: 'same-origin', ...init, signal }),
  )
  if (res.status === 401) signedOut()
  return res
}

export async function request<T>(path: string, init?: RequestInit, timeoutMs = TIMEOUT_MS): Promise<T> {
  const [status, statusText, text] = await withDeadline(init?.signal, timeoutMs, async (signal) => {
    const res = await fetch(path, { credentials: 'same-origin', ...init, signal })
    const text = await res.text().catch((err: unknown) => {
      // A body cut off by the deadline is a timeout, not an empty answer.
      if (signal.aborted) throw err
      return ''
    })
    return [res.status, res.statusText, text] as const
  })
  if (status === 401) signedOut()
  if (status < 200 || status > 299) {
    throw new ApiError(status, errorMessage(text, `${status} ${statusText}`), errorCode(text))
  }
  return (text ? JSON.parse(text) : undefined) as T
}

export { request as requestJSON }

export const json = (body: unknown): RequestInit => ({
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify(body),
})

export async function fetchHealth(): Promise<Health> {
  return withDeadline(undefined, TIMEOUT_MS, async (signal) => {
    try {
      const res = await fetch('/api/health', { credentials: 'same-origin', signal })
      if (res.status === 401) return 'unauthorized'
      if (!res.ok) return 'offline'
      const body = (await res.json()) as { status?: string }
      return body.status === 'ok' ? 'online' : 'offline'
    } catch {
      return 'offline'
    }
  })
}
