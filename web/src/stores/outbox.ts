import { create } from 'zustand'
import type { Item } from '../lib/api'
import { untilBack } from '../components/chat/useLiveDropped'
import { loadDraft, saveDraft } from './drafts'
import { useSessionStore } from './session'

// The outbox holds each session's outgoing messages, from submit until the
// server accepted them, outside the chat component: switching sessions
// unmounts the chat, but what waits keeps its place (and its bubbles) and
// goes through whichever chat of its session is open. Messages not yet
// accepted are also kept in the tab's session storage, so a reload puts
// them back into the draft instead of losing them.

// ECHO_MS is how long an accepted message waits for the agent to record
// it; past this it stops showing as on its way (the turn's own events tell
// what happened).
export const ECHO_MS = 30_000

export interface Outgoing {
  key: number
  // value is the text sent; raw is as typed, for the composer if it fails.
  value: string
  raw: string
  images: string[]
  // shown is what the bubble says.
  shown: string
  // after is the owner's last message when this one was sent: its echo
  // comes after it.
  after?: string
  state: 'queued' | 'sending' | 'sent'
  steer?: boolean
}

export type NewOutgoing = Omit<Outgoing, 'key' | 'state' | 'steer'>

// Dispatch sends a message through the open chat of its session and says
// whether the server accepted it.
export type Dispatch = (out: Outgoing) => Promise<boolean>

interface OutboxStore {
  pending: Record<string, Outgoing[]>
  // restored counts the drafts given back per session, so an open composer
  // reads its draft again.
  restored: Record<string, number>
  // mark says a message is on its way, and whether it steers.
  mark: (sessionId: string, key: number, steer: boolean) => void
}

const STORAGE = 'gc.outbox:'
let page = newPage()
let nextKey = 0
const dispatchers = new Map<string, Dispatch>()
const pumping = new Set<string>()
const echoTimers = new Set<ReturnType<typeof setTimeout>>()

function newPage(): string {
  return typeof crypto !== 'undefined' && 'randomUUID' in crypto ? crypto.randomUUID() : String(Math.random())
}

export const useOutbox = create<OutboxStore>(() => ({
  pending: {},
  restored: {},
  mark: (sessionId, key, steer) => update(sessionId, key, { state: 'sending', steer }),
}))

function list(sessionId: string): Outgoing[] {
  return useOutbox.getState().pending[sessionId] ?? []
}

function put(sessionId: string, next: Outgoing[]): void {
  const pending = { ...useOutbox.getState().pending }
  if (next.length) pending[sessionId] = next
  else delete pending[sessionId]
  useOutbox.setState({ pending })
}

function update(sessionId: string, key: number, change: Partial<Outgoing>): void {
  put(sessionId, list(sessionId).map((o) => (o.key === key ? { ...o, ...change } : o)))
}

interface Stored { page: string; key: number; raw: string }

function readStored(sessionId: string): Stored[] {
  try {
    const raw: unknown = JSON.parse(sessionStorage.getItem(STORAGE + sessionId) ?? '[]')
    return Array.isArray(raw) ? (raw as Stored[]) : []
  } catch {
    return []
  }
}

function writeStored(sessionId: string, entries: Stored[]): void {
  try {
    if (entries.length) sessionStorage.setItem(STORAGE + sessionId, JSON.stringify(entries))
    else sessionStorage.removeItem(STORAGE + sessionId)
  } catch {
    // Storage blocked: a reload would lose what waits, as before.
  }
}

function unstore(sessionId: string, keys: Set<number>): void {
  writeStored(sessionId, readStored(sessionId).filter((e) => e.page !== page || !keys.has(e.key)))
}

// giveBack puts messages that didn't go back into the session's draft,
// ahead of anything typed since; an open composer picks it up.
function giveBack(sessionId: string, texts: string[]): void {
  const message = texts.filter((t) => t.trim()).join('\n\n')
  if (!message) return
  const draft = loadDraft(sessionId)
  saveDraft(sessionId, draft.trim() ? `${message}\n\n${draft}` : message)
  const restored = useOutbox.getState().restored
  useOutbox.setState({ restored: { ...restored, [sessionId]: (restored[sessionId] ?? 0) + 1 } })
}

// enqueue adds a message to its session's outbox and starts sending.
export function enqueue(sessionId: string, message: NewOutgoing): number {
  const key = ++nextKey
  put(sessionId, [...list(sessionId), { ...message, key, state: 'queued' }])
  writeStored(sessionId, [...readStored(sessionId), { page, key, raw: message.raw }])
  void pump(sessionId)
  return key
}

// registerDispatch makes the open chat of a session the one that sends its
// messages; the returned function lets go when it closes.
export function registerDispatch(sessionId: string, dispatch: Dispatch): () => void {
  dispatchers.set(sessionId, dispatch)
  return () => {
    if (dispatchers.get(sessionId) === dispatch) dispatchers.delete(sessionId)
  }
}

// Messages go out one at a time, in the order they were sent. With
// go-chamber out of reach one waits, shown as on its way. If the owner has
// moved to another session by its turn, it and those behind it go back to
// the draft rather than out unseen.
async function pump(sessionId: string): Promise<void> {
  if (pumping.has(sessionId)) return
  pumping.add(sessionId)
  try {
    for (;;) {
      const out = list(sessionId).find((o) => o.state !== 'sent')
      if (!out) return
      await untilBack()
      if (!list(sessionId).some((o) => o.key === out.key)) continue
      const dispatch = dispatchers.get(sessionId)
      let ok = false
      if (dispatch && useSessionStore.getState().activeId === sessionId) {
        update(sessionId, out.key, { state: 'sending' })
        ok = await dispatch(out)
      }
      if (ok) {
        update(sessionId, out.key, { state: 'sent' })
        unstore(sessionId, new Set([out.key]))
        const timer = setTimeout(() => {
          echoTimers.delete(timer)
          put(sessionId, list(sessionId).filter((o) => o.key !== out.key))
        }, ECHO_MS)
        echoTimers.add(timer)
        continue
      }
      // What didn't go, and what waited behind it, goes back to the draft.
      const current = list(sessionId)
      const at = current.findIndex((o) => o.key === out.key)
      const back = current.slice(at).filter((o) => o.state !== 'sent')
      const keys = new Set(back.map((o) => o.key))
      put(sessionId, current.filter((o) => !keys.has(o.key)))
      unstore(sessionId, keys)
      giveBack(sessionId, back.map((o) => o.raw))
    }
  } finally {
    pumping.delete(sessionId)
  }
}

// inFlight says what an outbox is sending now.
export function inFlight(pending: Outgoing[] | undefined): 'send' | 'steer' | null {
  const out = pending?.find((o) => o.state === 'sending')
  return out ? (out.steer ? 'steer' : 'send') : null
}

// recoverUnsent puts messages a previous page of this tab never got
// accepted back into the session's draft.
export function recoverUnsent(sessionId: string): void {
  const stored = readStored(sessionId)
  const orphans = stored.filter((e) => e.page !== page)
  if (!orphans.length) return
  writeStored(sessionId, stored.filter((e) => e.page === page))
  giveBack(sessionId, orphans.map((e) => e.raw))
}

// forgetOutbox drops a deleted session's outbox.
export function forgetOutbox(sessionId: string): void {
  put(sessionId, [])
  writeStored(sessionId, [])
  dispatchers.delete(sessionId)
  const { [sessionId]: _, ...restored } = useOutbox.getState().restored
  useOutbox.setState({ restored })
}

// unrecorded is the session's outgoing messages the transcript doesn't show
// yet. A message counts as recorded once the agent recorded that very
// message (same text and images) after the owner's message it followed;
// each recorded message answers for one sent message only.
export function unrecorded(
  pending: Outgoing[],
  chat: { order: string[]; items: Record<string, Item | undefined>; historicalItems?: ReadonlySet<string> },
): Outgoing[] {
  const claimed = new Set<string>()
  return pending.filter((out) => {
    if (out.state === 'queued') return true
    const from = out.after ? chat.order.indexOf(out.after) + 1 : 0
    for (let i = from; i < chat.order.length; i++) {
      const id = chat.order[i]!
      const item = chat.items[id]
      if (!item || claimed.has(id) || item.kind !== 'user_message' || item.parentItemId || chat.historicalItems?.has(id)) continue
      if ((item.text ?? '') !== out.value || !sameImages(item.images ?? [], out.images)) continue
      claimed.add(id)
      return false
    }
    return true
  })
}

function sameImages(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((id, i) => id === b[i])
}

// resetOutbox empties the outbox as a reload would; used by tests.
export function resetOutbox(): void {
  for (const timer of echoTimers) clearTimeout(timer)
  echoTimers.clear()
  dispatchers.clear()
  pumping.clear()
  page = newPage()
  useOutbox.setState({ pending: {}, restored: {} })
}
