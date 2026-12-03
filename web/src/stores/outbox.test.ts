import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Item } from '../lib/api'
import { loadDraft, resetDrafts, saveDraft } from './drafts'
import { enqueue, forgetOutbox, inFlight, recoverUnsent, registerDispatch, resetOutbox, unrecorded, useOutbox, type Outgoing } from './outbox'
import { resetStore, useSessionStore } from './session'

const out = (value: string, extra: Partial<Omit<Outgoing, 'key' | 'state'>> = {}) => ({ value, raw: value, images: [], shown: value, ...extra })
const pending = (sid = 's1') => useOutbox.getState().pending[sid] ?? []
const settle = () => new Promise((r) => setTimeout(r, 0))

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  vi.stubGlobal('WebSocket', undefined)
  resetStore()
  resetOutbox()
  resetDrafts()
  useSessionStore.setState({ activeId: 's1', connection: 'online', nextRetryAt: null })
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('outbox', () => {
  it('sends messages one at a time, in order, through the open chat of their session', async () => {
    const accepts: ((ok: boolean) => void)[] = []
    const sent: string[] = []
    registerDispatch('s1', (o) => { sent.push(o.value); return new Promise((r) => accepts.push(r)) })
    enqueue('s1', out('one'))
    enqueue('s1', out('two'))
    await settle()
    expect(sent).toEqual(['one'])
    expect(pending().map((p) => p.state)).toEqual(['sending', 'queued'])
    accepts[0]!(true)
    await settle()
    expect(sent).toEqual(['one', 'two'])
    accepts[1]!(true)
    await settle()
    expect(pending().map((p) => p.state)).toEqual(['sent', 'sent'])
  })

  it('keeps the queue across a remount of the chat: the new chat sends what waits', async () => {
    useSessionStore.setState({ connection: 'offline' })
    const first = vi.fn(async () => true)
    const unregister = registerDispatch('s1', first)
    enqueue('s1', out('later'))
    await settle()
    unregister()
    const second = vi.fn(async () => true)
    registerDispatch('s1', second)
    expect(pending()).toHaveLength(1)
    useSessionStore.setState({ connection: 'online' })
    await settle()
    expect(first).not.toHaveBeenCalled()
    expect(second).toHaveBeenCalledTimes(1)
  })

  it('hands off an accepted queue entry without leaving an echo or restoring it to the draft', async () => {
    registerDispatch('s1', async () => 'queued' as const)
    enqueue('s1', out('later', { deferUntilIdle: true }))
    await settle()
    expect(pending()).toEqual([])
    expect(sessionStorage.getItem('gc.outbox:s1')).toBeNull()
    expect(loadDraft('s1')).toBe('')
  })

  it('puts a failed message and those behind it back into the session draft, ahead of what was typed', async () => {
    let accept: (ok: boolean) => void = () => {}
    registerDispatch('s1', () => new Promise((r) => (accept = r)))
    enqueue('s1', out('one'))
    enqueue('s1', out('two'))
    saveDraft('s1', 'typed meanwhile')
    await settle()
    accept(false)
    await settle()
    expect(pending()).toEqual([])
    expect(loadDraft('s1')).toBe('one\n\ntwo\n\ntyped meanwhile')
  })

  it('gives what waits back to the draft when the owner moved to another session', async () => {
    const dispatch = vi.fn(async () => true)
    registerDispatch('s1', dispatch)
    useSessionStore.setState({ activeId: 's2' })
    enqueue('s1', out('stay'))
    await settle()
    expect(dispatch).not.toHaveBeenCalled()
    expect(loadDraft('s1')).toBe('stay')
  })

  it('gives back when no chat of the session is open', async () => {
    enqueue('s1', out('nobody'))
    await settle()
    expect(loadDraft('s1')).toBe('nobody')
  })

  it('remembers unaccepted messages across a reload, and only those', async () => {
    let accept: (ok: boolean) => void = () => {}
    registerDispatch('s1', () => new Promise((r) => (accept = r)))
    enqueue('s1', out('accepted'))
    enqueue('s1', out('waiting', { raw: 'waiting ' }))
    await settle()
    accept(true)
    await settle()
    // A reload: memory is gone, the tab's storage is not.
    const stored = sessionStorage.getItem('gc.outbox:s1')!
    resetOutbox()
    sessionStorage.setItem('gc.outbox:s1', stored)
    saveDraft('s1', 'draft')
    recoverUnsent('s1')
    expect(loadDraft('s1')).toBe('waiting \n\ndraft')
    expect(sessionStorage.getItem('gc.outbox:s1')).toBeNull()
    recoverUnsent('s1')
    expect(loadDraft('s1')).toBe('waiting \n\ndraft')
  })

  it('does not take back what this page still has on its way', async () => {
    useSessionStore.setState({ connection: 'offline' })
    registerDispatch('s1', async () => true)
    enqueue('s1', out('mine'))
    recoverUnsent('s1')
    expect(loadDraft('s1')).toBe('')
    expect(pending()).toHaveLength(1)
  })

  it('survives storage that throws', async () => {
    const spy = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('blocked') })
    const get = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => { throw new Error('blocked') })
    registerDispatch('s1', async () => true)
    enqueue('s1', out('x'))
    await settle()
    recoverUnsent('s1')
    expect(pending()[0]!.state).toBe('sent')
    spy.mockRestore()
    get.mockRestore()
  })

  it('ignores a malformed stored queue', () => {
    sessionStorage.setItem('gc.outbox:s1', '{nope')
    recoverUnsent('s1')
    sessionStorage.setItem('gc.outbox:s1', '{"a":1}')
    recoverUnsent('s1')
    expect(loadDraft('s1')).toBe('')
  })

  it('drops a sent message after a while even if its echo never comes', async () => {
    vi.useFakeTimers()
    registerDispatch('s1', async () => true)
    enqueue('s1', out('lost'))
    await vi.advanceTimersByTimeAsync(0)
    expect(pending()).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(30_000)
    expect(pending()).toEqual([])
  })

  it('says what is in flight', async () => {
    registerDispatch('s1', (o) => {
      useOutbox.getState().mark('s1', o.key, true)
      return new Promise(() => {})
    })
    expect(inFlight(pending())).toBeNull()
    enqueue('s1', out('x'))
    await settle()
    expect(inFlight(pending())).toBe('steer')
  })

  it('forgets a deleted session', async () => {
    useSessionStore.setState({ connection: 'offline' })
    enqueue('s1', out('x'))
    forgetOutbox('s1')
    expect(pending()).toEqual([])
    expect(sessionStorage.getItem('gc.outbox:s1')).toBeNull()
    useSessionStore.setState({ connection: 'online' })
    await settle()
    expect(loadDraft('s1')).toBe('')
  })

  it('ignores a dispatcher that was replaced when the old one unregisters', async () => {
    const old = registerDispatch('s1', async () => false)
    const now = vi.fn(async () => true)
    registerDispatch('s1', now)
    old()
    enqueue('s1', out('x'))
    await settle()
    expect(now).toHaveBeenCalled()
  })
})

describe('unrecorded', () => {
  const user = (id: string, text: string, images?: string[]): Item => ({ id, sessionId: 's1', kind: 'user_message', status: 'completed', text, images })
  const chat = (items: Item[], historical: string[] = []) => ({
    order: items.map((i) => i.id),
    items: Object.fromEntries(items.map((i) => [i.id, i])),
    historicalItems: new Set(historical),
  })
  const p = (key: number, value: string, state: Outgoing['state'], after?: string, images: string[] = []): Outgoing =>
    ({ key, value, raw: value, images, shown: value, state, after })

  it('hides a message once the agent recorded that very message after it was sent', () => {
    const list = [p(1, 'hi', 'sent'), p(2, 'there', 'sending')]
    expect(unrecorded(list, chat([user('u1', 'hi')]))).toEqual([list[1]])
  })

  it('does not take an earlier message with the same text for its echo', () => {
    const list = [p(1, 'again', 'sent', 'u1')]
    expect(unrecorded(list, chat([user('u1', 'again')]))).toEqual(list)
    expect(unrecorded(list, chat([user('u1', 'again'), user('u2', 'again')]))).toEqual([])
  })

  it('lets each recorded message answer for one sent message only', () => {
    const list = [p(1, 'same', 'sent'), p(2, 'same', 'sent')]
    expect(unrecorded(list, chat([user('u1', 'same')]))).toEqual([list[1]])
  })

  it('never matches queued messages, backfilled ones, or ones with other images', () => {
    const list = [p(1, 'q', 'queued'), p(2, 'img', 'sent', undefined, ['a'])]
    expect(unrecorded(list, chat([user('u1', 'q'), user('u2', 'img', ['b'])]))).toEqual(list)
    expect(unrecorded([p(3, 'old', 'sent')], chat([user('old', 'old')], ['old']))).toHaveLength(1)
    expect(unrecorded(list.slice(1), chat([user('u3', 'img', ['a'])]))).toEqual([])
  })

  it('ignores subagent messages and other items', () => {
    const list = [p(1, 'x', 'sent')]
    const sub: Item = { ...user('s', 'x'), parentItemId: 'task' }
    const reply: Item = { id: 'r', sessionId: 's1', kind: 'assistant_message', status: 'completed', text: 'x' }
    expect(unrecorded(list, chat([sub, reply]))).toEqual(list)
  })
})
