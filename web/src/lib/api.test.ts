import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  createSession,
  forkSession,
  fetchEvents,
  fetchHistoryPage,
  fetchHealth,
  getAccount,
  getQuotas,
  getSession,
  interrupt,
  listRequests,
  listSessions,
  refreshQuota,
  respondRequest,
  sendMessage,
  startLogin,
  steer,
  stopTask,
  setApprovalReviewer,
  listFolders,
  searchMessages,
  listModels,
  setModel,
  UNAUTHORIZED_EVENT,
  ApiError,
  errorMessage,
  createWorktreeSession,
  requestRaw,
  getNativeWebSettings,
  saveNativeWebSettings,
  saveNativeCodexGateway,
  importNativeCodexGateway,
  clearNativeCodexGateway,
  listNativeSkills,
  TIMEOUT_MS,
  getUnmerged,
  markSeen,
  setSessionPreset,
  getToolSets,
  listAgentPresets,
  saveAgentPreset,
  removeAgentPreset,
  listNativeLSP,
  saveNativeLSP,
  removeNativeLSP,
} from './api'
import { describeError } from '../stores/notices'

afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

function stubFetch(impl: (url: string, init?: RequestInit) => Promise<Response>) {
  const fn = vi.fn(impl)
  vi.stubGlobal('fetch', fn)
  return fn
}

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

it('sends the Native Codex gateway token only for manual saves', async () => {
  const baseUrl = 'https://gateway.example/v1'
  const state = { codexGateway: { baseUrl } }
  const fetch = stubFetch(async () => json(state))
  const path = '/api/settings/native/credentials/codex/gateway'
  expect(await saveNativeCodexGateway(baseUrl, 'new-token')).toEqual(state)
  expect(await importNativeCodexGateway(baseUrl)).toEqual(state)
  await clearNativeCodexGateway()
  expect(fetch.mock.calls.map(([url, init]) => ({ url, method: init?.method, body: init?.body && JSON.parse(String(init.body)) }))).toEqual([
    { url: path, method: 'PUT', body: { baseUrl, token: 'new-token' } },
    { url: `${path}/import`, method: 'POST', body: { baseUrl } },
    { url: path, method: 'DELETE', body: undefined },
  ])
})

it('fetches the tail and older history with an exclusive cursor', async () => {
  const page = { events: [], before: 50, hasMore: true, lastSeq: 100 }
  const fetch = stubFetch(async () => json(page))
  expect(await fetchHistoryPage('a b')).toEqual(page)
  expect(fetch.mock.calls[0]![0]).toBe('/api/sessions/a%20b/events?limit=200')
  await fetchHistoryPage('a b', 50)
  expect(fetch.mock.calls[1]![0]).toBe('/api/sessions/a%20b/events?limit=200&before=50')
})

describe('getUnmerged', () => {
  it("returns the fork's left-behind branch, or null when there is none", async () => {
    const branch = { branch: 'chamber/x', into: 'main', ahead: 2, merge: 'git -C /r merge chamber/x' }
    const fn = stubFetch(async () => json({ unmerged: branch }))
    expect(await getUnmerged('a b')).toEqual(branch)
    expect(fn.mock.calls[0]![0]).toBe('/api/sessions/a%20b/unmerged')
    stubFetch(async () => json({ unmerged: null }))
    expect(await getUnmerged('f1')).toBeNull()
  })
})

describe('fetchHealth', () => {
  it('returns online when server answers ok', async () => {
    const fn = stubFetch(async () => json({ status: 'ok' }))
    expect(await fetchHealth()).toBe('online')
    expect(fn).toHaveBeenCalledWith('/api/health', expect.objectContaining({ credentials: 'same-origin' }))
  })

  it('returns unauthorized on 401', async () => {
    stubFetch(async () => new Response('', { status: 401 }))
    expect(await fetchHealth()).toBe('unauthorized')
  })

  it('returns offline on other statuses', async () => {
    stubFetch(async () => new Response('', { status: 500 }))
    expect(await fetchHealth()).toBe('offline')
  })

  it('returns offline when body is not ok', async () => {
    stubFetch(async () => json({ status: 'degraded' }))
    expect(await fetchHealth()).toBe('offline')
  })

  it('returns offline on network error', async () => {
    stubFetch(async () => {
      throw new TypeError('network')
    })
    expect(await fetchHealth()).toBe('offline')
  })
})

describe('session API', () => {
  it('announces an expired login when the API answers 401', async () => {
    stubFetch(async () => new Response('unauthorized', { status: 401 }))
    const seen = vi.fn()
    window.addEventListener(UNAUTHORIZED_EVENT, seen)
    await expect(listSessions()).rejects.toThrow('Signed out')
    window.removeEventListener(UNAUTHORIZED_EVENT, seen)
    expect(seen).toHaveBeenCalledTimes(1)
  })

  it('lists sessions', async () => {
    const fn = stubFetch(async () => json([{ id: 'a' }]))
    expect(await listSessions()).toEqual([{ id: 'a' }])
    expect(fn).toHaveBeenCalledWith('/api/sessions', expect.objectContaining({ credentials: 'same-origin' }))
  })

  it('creates a session with a JSON body', async () => {
    const fn = stubFetch(async () => json({ id: 'new' }, 201))
    await createSession('claude', '/tmp/x')
    const [url, init] = fn.mock.calls[0]!
    expect(url).toBe('/api/sessions')
    expect(init).toMatchObject({ method: 'POST', headers: { 'Content-Type': 'application/json' } })
    expect(JSON.parse(String(init?.body))).toEqual({ agent: 'claude', cwd: '/tmp/x' })
  })

  it('gets a session by id', async () => {
    const fn = stubFetch(async () => json({ id: 'a b' }))
    await getSession('a b')
    expect(fn.mock.calls[0]![0]).toBe('/api/sessions/a%20b')
  })

  it('sends a message and tolerates an empty response', async () => {
    const fn = stubFetch(async () => new Response('', { status: 202 }))
    await expect(sendMessage('a', 'hi')).resolves.toBeUndefined()
    expect(JSON.parse(String(fn.mock.calls[0]![1]?.body))).toEqual({ text: 'hi' })
  })

  it('interrupts a session', async () => {
    const fn = stubFetch(async () => new Response('', { status: 202 }))
    await interrupt('a')
    expect(fn.mock.calls[0]![1]).toMatchObject({ method: 'POST' })
  })

  it('fetches events since a sequence', async () => {
    const fn = stubFetch(async () => json([{ seq: 2 }]))
    expect(await fetchEvents('a', 1)).toEqual([{ seq: 2 }])
    expect(fn.mock.calls[0]![0]).toBe('/api/sessions/a/events?since=1')
  })

  it('throws with the server message on errors', async () => {
    stubFetch(async () => new Response('nope', { status: 500 }))
    await expect(listSessions()).rejects.toThrow('nope')
  })

  it('falls back to the status text on empty error bodies', async () => {
    stubFetch(async () => new Response('', { status: 500, statusText: 'oops' }))
    await expect(listSessions()).rejects.toThrow('500 oops')
  })
})

describe('request API', () => {
  it('lists pending requests', async () => {
    const fn = stubFetch(async () => json([{ id: 'r1' }]))
    expect(await listRequests()).toEqual([{ id: 'r1' }])
    expect(fn.mock.calls[0]![0]).toBe('/api/requests')
  })

  it('posts an answer to a request', async () => {
    const fn = stubFetch(async () => new Response('', { status: 202 }))
    await respondRequest('s a', 'r 1', { behavior: 'allow', allowForSession: true })
    expect(fn.mock.calls[0]![0]).toBe('/api/sessions/s%20a/requests/r%201')
    expect(JSON.parse(String(fn.mock.calls[0]![1]?.body))).toEqual({ behavior: 'allow', allowForSession: true })
  })
})

describe('account API', () => {
  it('gets the codex account', async () => {
    const fn = stubFetch(async () => json({ agent: 'codex', loggedIn: true }))
    expect(await getAccount('codex')).toEqual({ agent: 'codex', loggedIn: true })
    expect(fn.mock.calls[0]![0]).toBe('/api/account?agent=codex')
  })

  it('starts a login', async () => {
    const fn = stubFetch(async () => json({ userCode: 'CODE', url: 'https://x' }))
    await startLogin('codex')
    expect(fn.mock.calls[0]![0]).toBe('/api/agents/codex/login')
    expect(fn.mock.calls[0]![1]).toMatchObject({ method: 'POST' })
  })
})

describe('steer API', () => {
  it('posts steer text', async () => {
    const fn = stubFetch(async () => new Response('', { status: 202 }))
    await steer('a', 'more')
    expect(fn.mock.calls[0]![0]).toBe('/api/sessions/a/steer')
    expect(JSON.parse(String(fn.mock.calls[0]![1]?.body))).toEqual({ text: 'more' })
  })
})

describe('markSeen API', () => {
  it('posts the item read up to, or none', async () => {
    const fn = stubFetch(async () => new Response('{"id":"a"}', { status: 200 }))
    await markSeen('s a', 'i3')
    expect(fn.mock.calls[0]![0]).toBe('/api/sessions/s%20a/seen')
    expect(JSON.parse(String(fn.mock.calls[0]![1]?.body))).toEqual({ item: 'i3' })
    await markSeen('a')
    expect(JSON.parse(String(fn.mock.calls[1]![1]?.body))).toEqual({})
  })
})

describe('stopTask API', () => {
  it('posts to the task stop endpoint', async () => {
    const fn = stubFetch(async () => new Response('', { status: 202 }))
    await stopTask('s a', 'task 1')
    expect(fn.mock.calls[0]![0]).toBe('/api/sessions/s%20a/tasks/task%201/stop')
  })
})

describe('quota API', () => {
  it('lists quotas', async () => {
    const fn = stubFetch(async () => json([{ agent: 'codex' }]))
    expect(await getQuotas()).toEqual([{ agent: 'codex' }])
    expect(fn.mock.calls[0]![0]).toBe('/api/quotas')
  })

  it('refreshes a quota', async () => {
    const fn = stubFetch(async () => json({ agent: 'codex' }))
    await refreshQuota('codex')
    expect(fn.mock.calls[0]![0]).toBe('/api/quotas/codex/refresh')
  })
})

describe('setApprovalReviewer API', () => {
  it('posts the reviewer and returns the session', async () => {
    const fn = stubFetch(async () => json({ id: 's a', approvalReviewer: 'auto_review' }))
    const session = await setApprovalReviewer('s a', 'auto_review')
    expect(session.approvalReviewer).toBe('auto_review')
    const [url, init] = fn.mock.calls[0]
    expect(url).toBe('/api/sessions/s%20a/approval-reviewer')
    expect(init?.method).toBe('POST')
    expect(JSON.parse(String(init?.body))).toEqual({ reviewer: 'auto_review' })
  })
})

describe('listFolders API', () => {
  it('asks for a path and hidden folders', async () => {
    const fn = stubFetch(async () => json({ path: '/a b', home: '/h', folders: [] }))
    const listing = await listFolders('/a b', true)
    expect(listing.path).toBe('/a b')
    expect(fn.mock.calls[0][0]).toBe('/api/folders?path=%2Fa+b&hidden=1')
  })

  it('defaults to home without hidden folders', async () => {
    const fn = stubFetch(async () => json({ path: '/h', home: '/h', folders: [] }))
    await listFolders()
    expect(fn.mock.calls[0][0]).toBe('/api/folders')
  })
})

describe('searchMessages API', () => {
  it('encodes the query', async () => {
    const fn = stubFetch(async () => json([{ sessionId: 's', itemId: 'i', snippet: '[[a]]', matches: 1 }]))
    const hits = await searchMessages('a b&c')
    expect(hits[0].sessionId).toBe('s')
    expect(fn.mock.calls[0][0]).toBe('/api/search?q=a+b%26c')
  })
})

describe('model API', () => {
  it('lists models and sets a session model', async () => {
    const fn = stubFetch(async () => json([{ id: 'opus', name: 'Opus' }]))
    expect((await listModels('claude'))[0].id).toBe('opus')
    expect(fn.mock.calls[0][0]).toBe('/api/agents/claude/models')
    const set = stubFetch(async () => json({ id: 's a', model: 'opus', effort: 'high' }))
    expect((await setModel('s a', { model: 'opus', effort: 'high' })).effort).toBe('high')
    expect(set.mock.calls[0][0]).toBe('/api/sessions/s%20a/model')
    expect(JSON.parse(String(set.mock.calls[0][1]?.body))).toEqual({ model: 'opus', effort: 'high' })
  })

  it('creates a session with a model choice', async () => {
    const fn = stubFetch(async () => json({ id: 'n' }))
    await createSession('codex', '/p', { model: 'gpt', effort: '' })
    expect(JSON.parse(String(fn.mock.calls[0][1]?.body))).toEqual({ agent: 'codex', cwd: '/p', model: 'gpt', effort: '' })
  })
})

// hang is a fetch that never answers until its signal aborts.
function hang() {
  return stubFetch(
    (_url, init) =>
      new Promise<Response>((_resolve, reject) => {
        const signal = init?.signal
        if (signal?.aborted) reject(signal.reason)
        signal?.addEventListener('abort', () => reject(signal.reason))
      }),
  )
}

describe('request timeouts', () => {
  it('gives up on a request DSX never answers', async () => {
    vi.useFakeTimers()
    hang()
    const asked = getSession('a')
    const outcome = expect(asked).rejects.toSatisfy((err) => describeError(err) === "DSX didn't answer")
    await vi.advanceTimersByTimeAsync(TIMEOUT_MS)
    await outcome
  })

  it('waits longer for a message, which may start the agent', async () => {
    vi.useFakeTimers()
    hang()
    let settled = false
    const sent = sendMessage('a', 'hi').finally(() => (settled = true))
    sent.catch(() => {})
    await vi.advanceTimersByTimeAsync(60_000)
    expect(settled).toBe(false)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(settled).toBe(true)
  })

  it('waits longer for a worktree to be created', async () => {
    vi.useFakeTimers()
    hang()
    let settled = false
    const created = createWorktreeSession('claude', '/p', 'b').finally(() => (settled = true))
    created.catch(() => {})
    await vi.advanceTimersByTimeAsync(TIMEOUT_MS + 1000)
    expect(settled).toBe(false)
    await vi.advanceTimersByTimeAsync(10 * 60_000)
    expect(settled).toBe(true)
  })

  it('asks for the existing branch only when told to', async () => {
    const fetch = stubFetch(async () => json({ id: 's1' }))
    await createWorktreeSession('claude', '/p', 'b')
    await createWorktreeSession('claude', '/p', 'b', undefined, true)
    const bodies = fetch.mock.calls.map(([, init]) => JSON.parse(String(init?.body)) as Record<string, unknown>)
    expect(bodies[0]).toEqual({ agent: 'claude', cwd: '/p', branch: 'b' })
    expect(bodies[1]).toEqual({ agent: 'claude', cwd: '/p', branch: 'b', continue: true })
  })

  it('stops the clock once the answer arrives', async () => {
    vi.useFakeTimers()
    stubFetch(async () => json([]))
    await listSessions()
    expect(vi.getTimerCount()).toBe(0)
  })

  it('reports an unreachable health check as offline', async () => {
    vi.useFakeTimers()
    hang()
    const health = fetchHealth()
    await vi.advanceTimersByTimeAsync(TIMEOUT_MS)
    expect(await health).toBe('offline')
  })
})

describe('ApiError', () => {
  it('carries the status of a refused request', async () => {
    stubFetch(async () => json({ error: 'session not found' }, 404))
    const err = await getSession('x').catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect((err as ApiError).status).toBe(404)
    expect((err as ApiError).message).toBe('session not found')
  })

  it("carries the refusal's code, so two refusals with one status tell apart", async () => {
    stubFetch(async () => json({ error: 'Folder /p no longer exists', code: 'folder_gone' }, 422))
    const err = await getSession('x').catch((e: unknown) => e)
    expect((err as ApiError).code).toBe('folder_gone')
    stubFetch(async () => json({ error: 'session not found' }, 404))
    expect(((await getSession('x').catch((e: unknown) => e)) as ApiError).code).toBeUndefined()
  })

  it('keeps a body that is not a JSON error as it is', async () => {
    stubFetch(async () => new Response('<html><title>Bad gateway</title></html>', { status: 502, statusText: 'Bad Gateway' }))
    const err = await getSession('x').catch((e: unknown) => e)
    expect((err as ApiError).status).toBe(502)
    expect(describeError(err)).toBe('Bad gateway')
  })
})

describe('errorMessage', () => {
  it('reads the error field of a JSON body', () => {
    expect(errorMessage('{"error":"boom"}', '500 Internal')).toBe('boom')
  })

  it('keeps other bodies whole', () => {
    expect(errorMessage('{"error":3}', 'x')).toBe('{"error":3}')
    expect(errorMessage('{"error":""}', 'x')).toBe('{"error":""}')
    expect(errorMessage('["boom"]', 'x')).toBe('["boom"]')
    expect(errorMessage('null', 'x')).toBe('null')
    expect(errorMessage('plain text', 'x')).toBe('plain text')
  })

  it('falls back to the status for an empty body', () => {
    expect(errorMessage('', '404 Not Found')).toBe('404 Not Found')
  })
})

describe('requestRaw', () => {
  it('returns the response for the caller to read', async () => {
    stubFetch(async () => new Response('body', { status: 404 }))
    const res = await requestRaw('/api/x')
    expect(res.status).toBe(404)
    expect(await res.text()).toBe('body')
  })

  it('announces an expired login', async () => {
    stubFetch(async () => new Response('', { status: 401 }))
    const seen = vi.fn()
    window.addEventListener(UNAUTHORIZED_EVENT, seen)
    await expect(requestRaw('/api/x')).rejects.toThrow('Signed out')
    window.removeEventListener(UNAUTHORIZED_EVENT, seen)
    expect(seen).toHaveBeenCalledTimes(1)
  })

  it('aborts when the caller does', async () => {
    hang()
    const controller = new AbortController()
    const res = requestRaw('/api/x', { signal: controller.signal })
    controller.abort()
    await expect(res).rejects.toSatisfy((err) => (err as Error).name === 'AbortError')
  })

  it('aborts at once with a caller signal already aborted', async () => {
    hang()
    await expect(requestRaw('/api/x', { signal: AbortSignal.abort() })).rejects.toBeDefined()
  })
})

describe('forkSession', () => {
  it('sends a selected agent as JSON and keeps an empty request for native forks', async () => {
    const fn = stubFetch(async () => json({ id: 'fork' }))
    await forkSession('a b', 'codex')
    expect(fn).toHaveBeenLastCalledWith('/api/sessions/a%20b/fork', expect.objectContaining({
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ agent: 'codex' }),
    }))
    await forkSession('a b')
    expect(fn.mock.calls.at(-1)?.[1]?.body).toBeUndefined()
  })
})


describe('agent preset API', () => {
  it('sets a session preset', async () => {
    const fn = stubFetch(async () => json({ id: 's 1', preset: 'reviewer' }))
    const got = await setSessionPreset('s 1', 'reviewer')
    expect(got.preset).toBe('reviewer')
    expect(fn.mock.calls[0]![0]).toBe('/api/sessions/s%201/preset')
    expect(JSON.parse(String(fn.mock.calls[0]![1]?.body))).toEqual({ preset: 'reviewer' })
  })

  it('lists tool sets and presets with and without a location', async () => {
    const fn = stubFetch(async () => json({ sets: [], groups: [], tools: [] }))
    await getToolSets()
    expect(fn.mock.calls[0]![0]).toBe('/api/native/tool-sets')
    const list = stubFetch(async () => json({ presets: [] }))
    await listAgentPresets()
    await listAgentPresets({ session: 's 1' })
    await listAgentPresets({ cwd: '/repo/x' })
    expect(list.mock.calls.map(([url]) => url)).toEqual([
      '/api/agent-presets',
      '/api/agent-presets?session=s%201',
      '/api/agent-presets?cwd=%2Frepo%2Fx',
    ])
  })

  it('saves and removes presets by scope', async () => {
    const fn = stubFetch(async () => json({ presets: [] }))
    const preset = { id: 'my id', name: 'Mine', agent: 'native' as const, toolSets: ['read-only'] }
    await saveAgentPreset('personal', preset, { session: 's1' })
    expect(fn.mock.calls[0]![0]).toBe('/api/agent-presets/personal/my%20id?session=s1')
    expect(fn.mock.calls[0]![1]).toMatchObject({ method: 'PUT' })
    expect(JSON.parse(String(fn.mock.calls[0]![1]?.body))).toEqual(preset)
    await removeAgentPreset('project', 'my id', { cwd: '/repo' })
    expect(fn.mock.calls[1]![0]).toBe('/api/agent-presets/project/my%20id?cwd=%2Frepo')
    expect(fn.mock.calls[1]![1]).toMatchObject({ method: 'DELETE' })
  })

  it('sends presets on session and worktree creation only when chosen', async () => {
    const fn = stubFetch(async () => json({ id: 'n' }, 201))
    await createSession('native', '/repo', { model: 'm', effort: 'high' }, 'reviewer')
    expect(JSON.parse(String(fn.mock.calls[0]![1]?.body))).toEqual({ agent: 'native', cwd: '/repo', model: 'm', effort: 'high', preset: 'reviewer' })
    await createWorktreeSession('native', '/repo', 'b', undefined, false, 'reviewer')
    expect(JSON.parse(String(fn.mock.calls[1]![1]?.body))).toEqual({ agent: 'native', cwd: '/repo', branch: 'b', preset: 'reviewer' })
  })
})

describe('native web settings and skills API', () => {
  it('reads and saves web settings and lists skills', async () => {
    const getFn = stubFetch(async () => json({ enabled: false, fetchEnabled: false, provider: 'brave', timeoutSeconds: 15, fetchTimeoutSeconds: 20, maxResults: 5 }))
    const got = await getNativeWebSettings()
    expect(getFn.mock.calls[0]![0]).toBe('/api/native/web-settings')
    expect(got.provider).toBe('brave')

    const putFn = stubFetch(async () => json({ enabled: true, fetchEnabled: true, provider: 'searxng', endpoint: 'http://localhost:8080', timeoutSeconds: 15, fetchTimeoutSeconds: 20, maxResults: 5 }))
    await saveNativeWebSettings({ enabled: true, fetchEnabled: true, provider: 'searxng', endpoint: 'http://localhost:8080', timeoutSeconds: 15, fetchTimeoutSeconds: 20, maxResults: 5 })
    expect(putFn.mock.calls[0]![0]).toBe('/api/native/web-settings')
    expect(putFn.mock.calls[0]![1]).toMatchObject({ method: 'PUT' })

    const skillsFn = stubFetch(async () => json({ project: '/repo', skills: [] }))
    await listNativeSkills({ session: 's1' })
    await listNativeSkills({ cwd: '/repo' })
    expect(skillsFn.mock.calls.map(([url]) => url)).toEqual([
      '/api/native/skills?session=s1',
      '/api/native/skills?cwd=%2Frepo',
    ])
  })
})

describe('native LSP settings API', () => {
  it('lists, saves, and deletes LSP servers with optional session scope', async () => {
    const listFn = stubFetch(async () => json({ project: '/repo', servers: [] }))
    const listed = await listNativeLSP('s1')
    expect(listFn.mock.calls[0]![0]).toBe('/api/native/lsp?session=s1')
    expect(listed.servers).toEqual([])

    const saveFn = stubFetch(async () => json({ project: '/repo', servers: [{ name: 'gopls', enabled: true, command: 'gopls', extensions: { '.go': 'go' } }] }))
    await saveNativeLSP('project', { name: 'gopls', enabled: true, command: 'gopls', extensions: { '.go': 'go' } }, 's1')
    expect(saveFn.mock.calls[0]![0]).toBe('/api/native/lsp/project/gopls?session=s1')
    expect(saveFn.mock.calls[0]![1]).toMatchObject({ method: 'PUT' })

    const delFn = stubFetch(async () => json({ project: '/repo', servers: [] }))
    await removeNativeLSP('project', 'gopls', 's1')
    expect(delFn.mock.calls[0]![0]).toBe('/api/native/lsp/project/gopls?session=s1')
    expect(delFn.mock.calls[0]![1]).toMatchObject({ method: 'DELETE' })
  })
})
