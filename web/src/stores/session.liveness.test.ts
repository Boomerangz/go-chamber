import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest'
import type { Item, SessionEvent } from '../lib/api'

vi.mock('../lib/api', () => ({
  listSessions: vi.fn(async () => []),
  listRequests: vi.fn(async () => []),
  getQuotas: vi.fn(async () => []),
  fetchHistoryPage: vi.fn(async () => ({ events: [], before: 0, hasMore: false, lastSeq: 0 })),
  fetchEvents: vi.fn(async () => []),
  fetchHealth: vi.fn(async () => 'offline'),
  getSession: vi.fn(async () => { throw new Error('not found') }),
}))

vi.mock('../lib/chime', () => ({ chimeOnEvent: vi.fn() }))

// applyEvents refuses an item called "poison", standing in for any bug in
// folding an event.
vi.mock('../lib/events', async (importActual) => {
  const actual = await importActual<typeof import('../lib/events')>()
  return {
    ...actual,
    applyEvents: (chat: Parameters<typeof actual.applyEvents>[0], events: SessionEvent[]) => {
      if (events.some((ev) => ev.item?.id === 'poison')) throw new Error('cannot fold')
      return actual.applyEvents(chat, events)
    },
  }
})

import * as api from '../lib/api'
import { resetStore, useSessionStore } from './session'

const store = () => useSessionStore.getState()
const item = (over: Partial<Item> = {}): Item => ({ id: 'i1', sessionId: 'a', kind: 'assistant_message', status: 'completed', ...over })
const event = (over: Partial<SessionEvent>): SessionEvent => ({ seq: 1, sessionId: 'a', type: 'item.updated', item: item(), ...over })

class FakeWS {
  static all: FakeWS[] = []
  onopen: (() => void) | null = null
  onmessage: ((m: { data: string }) => void) | null = null
  onclose: (() => void) | null = null
  onerror: (() => void) | null = null
  closed = false
  constructor() { FakeWS.all.push(this) }
  send() {}
  close() { this.closed = true }
  frame(value: unknown) { this.onmessage?.({ data: typeof value === 'string' ? value : JSON.stringify(value) }) }
}

const show = () => {
  Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'visible' })
  document.dispatchEvent(new Event('visibilitychange'))
}

beforeEach(() => {
  vi.useFakeTimers()
  FakeWS.all = []
  vi.stubGlobal('WebSocket', FakeWS)
  resetStore()
  vi.clearAllMocks()
})

afterEach(() => {
  resetStore()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('main socket liveness', () => {
  it('reconnects a socket that stayed silent for long when the page wakes up', () => {
    store().connect()
    const first = FakeWS.all.at(-1)!
    first.onopen?.()
    vi.advanceTimersByTime(5 * 60_000)
    show()
    expect(first.closed).toBe(true)
    expect(FakeWS.all).toHaveLength(2)
    expect(store().connection).toBe('connecting')
  })

  it('keeps a socket that heard from the server recently', () => {
    store().connect()
    const first = FakeWS.all.at(-1)!
    first.onopen?.()
    vi.advanceTimersByTime(5 * 60_000)
    first.frame({ type: 'presence', active: '' })
    show()
    expect(first.closed).toBe(false)
    expect(FakeWS.all).toHaveLength(1)
  })

  it('ignores the old socket once replaced', () => {
    store().connect()
    const first = FakeWS.all.at(-1)!
    first.onopen?.()
    vi.advanceTimersByTime(5 * 60_000)
    show()
    first.onclose?.()
    expect(store().connection).toBe('connecting')
  })
})

describe('event gaps', () => {
  it('reloads the sessions list when events of a session that is not open went missing', () => {
    store().applyIncoming(event({ sessionId: 'b', seq: 1 }))
    expect(api.listSessions).not.toHaveBeenCalled()
    store().applyIncoming(event({ sessionId: 'b', seq: 5 }))
    expect(api.listSessions).toHaveBeenCalledTimes(1)
  })
})

describe('failures while folding live events', () => {
  it('logs a failed fold and keeps applying later events', async () => {
    vi.useRealTimers()
    const errors = vi.spyOn(console, 'error').mockImplementation(() => {})
    store().connect()
    const ws = FakeWS.all.at(-1)!
    await store().selectSession('a')
    ws.frame(event({ seq: 1, item: item({ id: 'poison' }) }))
    ws.frame(event({ seq: 2, item: item({ id: 'good' }) }))
    await vi.waitFor(() => expect(store().chat.order).toContain('good'))
    expect(errors).toHaveBeenCalled()
    errors.mockRestore()
  })

  it('still ignores malformed frames', () => {
    store().connect()
    const ws = FakeWS.all.at(-1)!
    expect(() => ws.frame('not json')).not.toThrow()
  })
})

describe('closing the chat', () => {
  it('cancels a pending history retry, so a closed chat is not refilled', async () => {
    ;(api.fetchHistoryPage as Mock).mockRejectedValueOnce(new Error('offline'))
    vi.stubGlobal('WebSocket', undefined)
    const pending = store().selectSession('a')
    store().applyIncoming(event({ seq: 2, item: item({ id: 'live' }) }))
    await pending
    expect(store().history).toBe('error')
    store().closeSession()
    await vi.advanceTimersByTimeAsync(1000)
    expect(api.fetchHistoryPage).toHaveBeenCalledTimes(1)
    expect(api.fetchEvents).not.toHaveBeenCalled()
    expect(store().activeId).toBeNull()
    expect(store().chat.order).toEqual([])
  })
})

describe('forgetting a removed session', () => {
  it("drops the session's draft, seen mark and outbox from storage", async () => {
    const { saveDraft, loadDraft } = await import('./drafts')
    const { saveSeen, loadSeen } = await import('../lib/seen')
    const { useOutbox } = await import('./outbox')
    useSessionStore.setState({ sessions: [{ id: 'a', agent: 'claude', cwd: '/p', status: 'idle' }, { id: 'b', agent: 'claude', cwd: '/p', status: 'idle' }] })
    saveDraft('a', 'unsent')
    saveDraft('b', 'keep')
    saveSeen('a', 'i1')
    sessionStorage.setItem('gc.outbox:a', '[]')
    useOutbox.setState({ pending: { a: [{ key: 1, value: 'x', raw: 'x', images: [], shown: 'x', state: 'queued' }] } })
    store().applyIncoming(event({ type: 'session.removed', sessionId: 'a', seq: 3, item: undefined }))
    expect(loadDraft('a')).toBe('')
    expect(loadDraft('b')).toBe('keep')
    expect(loadSeen('a')).toBeNull()
    expect(sessionStorage.getItem('gc.outbox:a')).toBeNull()
    expect(useOutbox.getState().pending.a).toBeUndefined()
  })
})

describe('half-filled answers', () => {
  it('are dropped once their request is resolved, or their session removed', async () => {
    const { renderHook, act } = await import('@testing-library/react')
    const { useAnswerDraft } = await import('./answers')
    const r1 = renderHook(() => useAnswerDraft('a/r1', 'reason', ''))
    const r2 = renderHook(() => useAnswerDraft('a/r2', 'reason', ''))
    act(() => { r1.result.current[1]('one'); r2.result.current[1]('two') })
    act(() => store().applyIncoming(event({ type: 'request.resolved', seq: 1, item: undefined, request: { id: 'r1', sessionId: 'a', kind: 'permission', state: 'resolved' } })))
    expect(r1.result.current[0]).toBe('')
    expect(r2.result.current[0]).toBe('two')
    act(() => store().applyIncoming(event({ type: 'session.removed', seq: 2, item: undefined })))
    expect(r2.result.current[0]).toBe('')
  })
})
