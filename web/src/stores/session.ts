import { create } from 'zustand'
import { useAttention } from './attention'
import { recordAgentEvent, recordAgentBatch, markAgentUpdate } from '../lib/diagnostics'
import * as api from '../lib/api'
import { rememberSessionDestination } from '../lib/session-start'
import { applyEvents, initialChat, type ChatState } from '../lib/events'
import type { GroupMode } from '../lib/sessions'
import { LiveList } from '../lib/live-list'
import { chimeOnEvent } from '../lib/chime'
import { bindPresence, setActiveClient, startPresence, watchingHere } from '../lib/presence'
import { goalNotice } from '../lib/goalNotice'
import { autoReviewLabels } from '../lib/autoReview'
import { describeError, dropSessionNotices, fail, notify, useNotices } from './notices'
import { parseRoute } from '../lib/route'
import { branchError, folderError } from '../lib/branch'
import { useCLIs } from '../lib/clis'
import { RecentCache } from '../lib/chat-cache'
import { forgetSeen } from '../lib/seen'
import { clearDraft, useDrafts } from './drafts'
import { forgetOutbox } from './outbox'
import { forgetAnswer, forgetSessionAnswers } from './answers'
import { splitGitReferences } from '../lib/git-references'

const START_FAILED = "Couldn't start the session"

export type Connection = 'connecting' | 'online' | 'offline'

export type LoadStatus = 'loading' | 'ready' | 'error'

// HistoryError says why the open chat's transcript didn't load: the
// server doesn't know the session (not_found: retrying won't help), or the
// fetch failed (failed: worth a Retry). reason is the readable cause.
export interface HistoryError {
  kind: 'not_found' | 'failed'
  reason: string
}

// Pane is the view shown on narrow screens, where only one fits at a time.
export type Pane = 'overview' | 'issues' | 'sessions' | 'chat' | 'requests' | 'changes' | 'context' | 'files' | 'trajectory' | 'preview'

export interface SessionStore {
  sessions: api.Session[]
  activeId: string | null
  chat: ChatState
  pendingRequests: api.SessionRequest[]
  quotas: api.QuotaSnapshot[]
  connection: Connection
  updateAvailable: boolean
  pane: Pane
  // groupModes is how each project folder is expanded in the sidebar.
  groupModes: Record<string, GroupMode>
  query: string
  // searchHits are sessions whose messages match the query.
  searchHits: api.SearchHit[]
  // models caches each agent's model catalog; empty when unsupported.
  models: Partial<Record<string, api.ModelInfo[]>>
  // modelsStatus tells a catalog loading or failed from an empty one.
  modelsStatus: Partial<Record<string, LoadStatus>>
  // modelsError says why an agent's catalog failed to load.
  modelsError: Partial<Record<string, string>>
  // sessionsStatus tells a list still loading (or failed) from an empty one.
  sessionsStatus: LoadStatus
  // sessionsError, requestsError and quotasError say why a first load
  // failed, while its status is 'error'.
  sessionsError: string | null
  requestsError: string | null
  quotasError: string | null
  // history is the state of the open chat's transcript fetch.
  history: LoadStatus
  // historyError is set while history is 'error'.
  historyError: HistoryError | null
  messageFocus?: api.MessageSource
  olderBefore: number | null
  olderLoading: boolean
  olderError: string | null
  loadOlder: () => Promise<void>
  // requestsStatus tells a request inbox still loading (or failed) from an
  // empty one.
  requestsStatus: LoadStatus
  // searching is true while the server searches messages for the query.
  searching: boolean
  // searchError is why the last message search failed; null when it didn't.
  searchError: string | null
  // quotasStatus tells quotas still loading (or failed) from none reported.
  quotasStatus: LoadStatus
  // nextRetryAt is when the live socket tries again after a drop (ms epoch).
  nextRetryAt: number | null
  workflowRevision: number

  setPane: (pane: Pane) => void
  setGroupMode: (cwd: string, mode: GroupMode) => void
  setQuery: (query: string) => void
  searchMessages: (query: string) => Promise<void>
  loadModels: (agent: api.AgentKind, cwd?: string, refresh?: boolean) => Promise<void>
  setModel: (sessionId: string, choice: api.ModelChoice) => Promise<boolean>
  loadSessions: () => Promise<void>
  loadRequests: () => Promise<void>
  loadQuotas: () => Promise<void>
  // createSession starts a session in cwd, or in a new worktree on branch chamber/<branch>
  // (with existing, on that branch as it already is).
  // With inForm, a folder that isn't there is left to the form to say.
  createSession: (agent: api.AgentKind, cwd: string, branch?: string, inForm?: boolean, existing?: boolean, prepare?: (created: api.Session) => void | Promise<void>, preset?: string) => Promise<boolean>
  createChat: (prepare?: (created: api.Session) => void, profile?: api.ChatDefaults) => Promise<boolean>
  checkoutPullRequest: (cwd: string, repository: api.HostedRepository, number: number, head: string, branch: string, attach: (created: api.Session) => void) => Promise<void>
  selectSession: (id: string) => Promise<void>
  // closeSession leaves the open session for the empty workspace.
  closeSession: () => void
  send: (text: string, images?: string[], goalBudget?: number, onQueued?: () => void) => Promise<boolean>
  steer: (text: string, onQueued?: () => void) => Promise<boolean>
  interrupt: () => Promise<boolean>
  continueSession: () => Promise<boolean>
  setAutoContinue: (sessionId: string, on: boolean) => Promise<boolean>
  forkSession: (sessionId: string, agent?: api.AgentKind) => Promise<boolean>
  importHistory: (agent: api.AgentKind, nativeId: string) => Promise<boolean>
  stopTask: (sessionId: string, taskId: string) => Promise<boolean>
  setApprovalReviewer: (sessionId: string, reviewer: api.ApprovalReviewer) => Promise<boolean>
  setPinned: (sessionId: string, pinned: boolean) => Promise<boolean>
  renameSession: (sessionId: string, title: string) => Promise<boolean>
  // archiveSession puts a session away from the list; unarchiveSession
  // brings it back.
  archiveSession: (sessionId: string) => Promise<boolean>
  unarchiveSession: (sessionId: string) => Promise<boolean>
  // deleteSession removes go-chamber's record of a session and its
  // subagents; removeWorktree takes its worktree folder too (branch kept).
  deleteSession: (sessionId: string, opts?: api.DeleteOptions) => Promise<boolean>
  setPermissionMode: (sessionId: string, mode: string) => Promise<boolean>
  setSessionPreset: (sessionId: string, preset: string) => Promise<boolean>
  removeWorktree: (sessionId: string, force: boolean) => Promise<void>
  respond: (sessionId: string, requestId: string, answer: api.RequestAnswerInput) => Promise<boolean>
  applyIncoming: (ev: api.SessionEvent) => void
  setConnection: (c: Connection) => void
  // connect keeps the live event socket open, reconnecting when it drops.
  connect: () => void
  // retryNow reconnects at once instead of waiting out the backoff.
  retryNow: () => void
}

const GROUP_MODES_KEY = 'gc.groupModes'

function loadGroupModes(): Record<string, GroupMode> {
  try {
    const raw: unknown = JSON.parse(localStorage.getItem(GROUP_MODES_KEY) ?? '{}')
    return raw && typeof raw === 'object' && !Array.isArray(raw) ? (raw as Record<string, GroupMode>) : {}
  } catch {
    return {}
  }
}

const LAST_MODEL_KEY = 'gc.lastModel'
const LAST_CHAT_EFFORT_KEY = 'gc.lastChatEffort'

function chatModelKey(agent: api.AgentKind, model: string): string {
  return `${agent}:${model}`
}

function lastChatEffort(agent: api.AgentKind, model: string): string | undefined {
  try {
    const efforts = JSON.parse(localStorage.getItem(LAST_CHAT_EFFORT_KEY) ?? '{}') as Record<string, unknown>
    const effort = efforts[chatModelKey(agent, model)]
    return typeof effort === 'string' ? effort : undefined
  } catch {
    return undefined
  }
}

function rememberChatEffort(agent: api.AgentKind, choice: api.ModelChoice): void {
  if (!choice.model) return
  try {
    const all = JSON.parse(localStorage.getItem(LAST_CHAT_EFFORT_KEY) ?? '{}') as Record<string, string>
    localStorage.setItem(LAST_CHAT_EFFORT_KEY, JSON.stringify({ ...all, [chatModelKey(agent, choice.model)]: choice.effort }))
  } catch {
    // Storage unavailable: the configured effort still applies.
  }
}

// lastModel is the model choice last made for an agent; new sessions start
// with it.
function lastModel(agent: api.AgentKind): api.ModelChoice | undefined {
  try {
    const all = JSON.parse(localStorage.getItem(LAST_MODEL_KEY) ?? '{}') as Record<string, api.ModelChoice>
    return all[agent]
  } catch {
    return undefined
  }
}

function rememberModel(agent: api.AgentKind, choice: api.ModelChoice): void {
  try {
    const all = JSON.parse(localStorage.getItem(LAST_MODEL_KEY) ?? '{}') as Record<string, api.ModelChoice>
    localStorage.setItem(LAST_MODEL_KEY, JSON.stringify({ ...all, [agent]: choice }))
  } catch {
    // storage unavailable: new sessions use the agent's default
  }
}

const LAST_MODE_KEY = 'gc.lastPermissionMode'

// startChoice is what a new session of the agent starts with: the model
// and permission mode last chosen for it.
function startChoice(agent: api.AgentKind): (api.ModelChoice & { permissionMode?: string }) | undefined {
  let mode: string | undefined
  try {
    mode = (JSON.parse(localStorage.getItem(LAST_MODE_KEY) ?? '{}') as Record<string, string>)[agent]
  } catch {
    // storage unavailable: the agent's configuration decides
  }
  const model = lastModel(agent)
  if (!mode) return model
  return { model: '', effort: '', ...model, permissionMode: mode }
}

function rememberMode(agent: api.AgentKind, mode: string): void {
  try {
    const all = JSON.parse(localStorage.getItem(LAST_MODE_KEY) ?? '{}') as Record<string, string>
    localStorage.setItem(LAST_MODE_KEY, JSON.stringify({ ...all, [agent]: mode }))
  } catch {
    // storage unavailable: new sessions use the agent's configuration
  }
}

let socket: WebSocket | null = null
let loadedVersion: string | null = null
let searchGeneration = 0
let buffered: api.SessionEvent[] | null = null
let generation = 0
let resyncTimer: ReturnType<typeof setTimeout> | null = null
let reconnectTimer: ReturnType<typeof setTimeout> | null = null
let reconnectDelay = 1000
let healthTimer: ReturnType<typeof setTimeout> | null = null
// HEALTH_PROBE_MS is how often a dropped socket asks /api/health whether the
// server is back: a cheap request, so a restart is noticed within a second or
// two instead of after a backoff that may have grown to half a minute.
const HEALTH_PROBE_MS = 1500
// lastHeard is when the live socket last heard from the server. A socket
// can stay half-open after sleep or a network change and look "online"
// forever; the server sends no frames the page can see while nothing
// happens, so a page waking up after STALE_SOCKET_MS of silence reconnects
// (cheap: it reloads the lists and fetches what the open chat missed).
let lastHeard = 0
const STALE_SOCKET_MS = 60_000
// queued holds live events for the active chat not yet folded in: text
// deltas are applied at most every DELTA_FLUSH_MS so fast streams don't
// re-render the whole chat per token.
let queued: api.SessionEvent[] = []
let queuedAt: number | null = null
let flushTimer: ReturnType<typeof setTimeout> | null = null
const DELTA_FLUSH_MS = 100
// lastSeqs is the last live seq seen per session, to spot events the hub
// dropped for sessions other than the open one.
let lastSeqs: Record<string, number> = {}
// chats keeps the last chats left: a revisit renders at once and fetches
// only the events after their lastSeq.
const chats = new RecentCache<{ chat: ChatState; before: number | null }>(5)
interface FetchedHistory { events: api.SessionEvent[]; page?: api.HistoryPage }
// download is the history fetch under way; see fetchHistory.
let download: { id: string; since: number; events: Promise<FetchedHistory>; abort: AbortController } | null = null
let olderDownload: AbortController | null = null
const sessionLists = new LiveList<api.Session>((s) => s.id, (snapshot, update) => {
  if (snapshot && snapshot.multiRun !== update.multiRun) update = { ...update, multiRun: snapshot.multiRun }
  if (snapshot?.hasGitContextSources && !update.hasGitContextSources) update = { ...update, hasGitContextSources: true }
  return update
})
// A request id is unique only within its session.
const requestKey = (r: api.SessionRequest) => `${r.sessionId}/${r.id}`
const requestLists = new LiveList<api.SessionRequest>(requestKey)
const quotaLists = new LiveList<api.QuotaSnapshot>((q) => q.agent)
let sessionRevision = 0
const sessionRevisions = new Map<string, Partial<Record<keyof api.Session, number>>>()
let preferenceRequest = 0
const modelPreferenceRequests = new Map<string, number>()
const modePreferenceRequests = new Map<api.AgentKind, number>()
const modelsFailed = new Set<string>()
let wakeListening = false

function recordSessionChanges(before: api.Session | undefined, updated: api.Session): void {
  const revisions = sessionRevisions.get(updated.id) ?? {}
  const keys = Object.keys({ ...before, ...updated }) as (keyof api.Session)[]
  for (const key of keys) {
    if (before?.[key] !== updated[key]) revisions[key] = ++sessionRevision
  }
  sessionRevisions.set(updated.id, revisions)
}

// replaceSession swaps in the server's copy: Go omits empty fields, so
// merging would keep values the server has cleared.
function replaceSession(sessions: api.Session[], updated: api.Session): api.Session[] {
  const before = sessions.find((s) => s.id === updated.id)
  if ((before?.pinRevision ?? 0) > (updated.pinRevision ?? 0)) {
    updated = { ...updated, pinned: before?.pinned, pinRevision: before?.pinRevision }
  }
  // Comparison membership is projected by the list endpoint, not session events.
  if (before?.multiRun) updated = { ...updated, multiRun: before.multiRun }
  // Stored Git attachments are projected by the list endpoint and message events.
  if (before?.hasGitContextSources) updated = { ...updated, hasGitContextSources: true }
  // A gone folder is seen by a listing or a refused send; a state update
  // doesn't look, so it keeps the mark until a turn proves the folder back.
  if (before?.folderGone && !('folderGone' in updated) && before.cwd === updated.cwd && updated.status !== 'running' && updated.status !== 'idle') {
    updated = { ...updated, folderGone: true }
  }
  recordSessionChanges(before, updated)
  sessionLists.update(updated.id, updated)
  return sessions.some((s) => s.id === updated.id)
    ? sessions.map((s) => (s.id === updated.id ? updated : s))
    : [...sessions, updated]
}

// A mutation response changes its requested fields, but must retain fields
// updated live since that request began (including fields cleared by Go).
function applySessionMutation(sessions: api.Session[], before: number, updated: api.Session): api.Session[] {
  const current = sessions.find((s) => s.id === updated.id)
  const revisions = sessionRevisions.get(updated.id)
  if (current && revisions) {
    updated = { ...updated }
    const keys = Object.keys(revisions) as (keyof api.Session)[]
    for (const key of keys) {
      if ((revisions[key] ?? 0) <= before) continue
      if (key in current) Object.assign(updated, { [key]: current[key] })
      else Reflect.deleteProperty(updated, key)
    }
  }
  return replaceSession(sessions, updated)
}

async function queueAfterReviewConflict(id: string, text: string, images: string[] | undefined, err: unknown,
  onQueued?: () => void): Promise<boolean | undefined> {
  if (!onQueued || (err as { code?: unknown } | null)?.code !== 'review_active') return undefined
  try {
    await api.queueMessage(id, text, images)
    useNotices.getState().dismissKey('send')
    onQueued()
    return true
  } catch (queueError) {
    fail("Couldn't queue the message", queueError, 'send')
    return false
  }
}

export const useSessionStore = create<SessionStore>((set, get) => ({
  sessions: [],
  activeId: null,
  chat: initialChat(),
  pendingRequests: [],
  quotas: [],
  connection: 'connecting',
  updateAvailable: false,
  pane: 'sessions',
  groupModes: loadGroupModes(),
  query: '',
  searchHits: [],
  models: {},
  modelsStatus: {},
  modelsError: {},
  sessionsStatus: 'loading',
  sessionsError: null,
  requestsError: null,
  quotasError: null,
  history: 'ready',
  historyError: null,
  olderBefore: null,
  olderLoading: false,
  olderError: null,
  requestsStatus: 'loading',
  searching: false,
  searchError: null,
  quotasStatus: 'loading',
  nextRetryAt: null,
  workflowRevision: 0,

  setConnection: (connection) => set({ connection }),
  connect: () => connect(get, set),
  retryNow: () => retryNow(get, set),
  setPane: (pane) => {
    const { sessions, activeId } = get()
    if (pane === 'changes' && sessions.some((session) => session.id === activeId && session.chatWorkspace)) return
    set({ pane })
  },
  setGroupMode: (cwd, mode) => {
    const groupModes = { ...get().groupModes, [cwd]: mode }
    set({ groupModes })
    try {
      localStorage.setItem(GROUP_MODES_KEY, JSON.stringify(groupModes))
    } catch {
      // storage unavailable: keep the mode for this page only
    }
  },
  setQuery: (query) => set({ query }),

  async loadModels(agent, cwd, refresh = false) {
    const key = modelCatalogKey(agent, cwd)
    const serverCache = agent === 'native' || agent === 'codex' || agent === 'antigravity'
    if (!serverCache && !refresh && get().models[key] && !modelsFailed.has(key)) return
    if (get().modelsStatus[key] === 'loading') return
    set({ modelsStatus: { ...get().modelsStatus, [key]: 'loading' } })
    try {
      const list = serverCache && refresh ? await api.listModels(agent, cwd, true) : cwd === undefined ? await api.listModels(agent) : await api.listModels(agent, cwd)
      modelsFailed.delete(key)
      const { [key]: _, ...modelsError } = get().modelsError
      set({ models: { ...get().models, [key]: list }, modelsStatus: { ...get().modelsStatus, [key]: 'ready' }, modelsError })
    } catch (err) {
      // An agent without a catalog says so: that is an answer. Anything else
      // failed: the picker offers only the default and a retry, and asks
      // again next time it opens.
      const why = describeError(err)
      const unsupported = /not supported/i.test(why)
      if (!unsupported) modelsFailed.add(key)
      set({
        models: { ...get().models, [key]: serverCache ? get().models[key] ?? [] : [] },
        modelsStatus: { ...get().modelsStatus, [key]: unsupported ? 'ready' : 'error' },
        ...(unsupported ? {} : { modelsError: { ...get().modelsError, [key]: why } }),
      })
    }
  },

  async setModel(sessionId, choice) {
    const before = sessionRevision
    const preference = ++preferenceRequest
    try {
      const updated = await api.setModel(sessionId, choice)
      set({ sessions: applySessionMutation(get().sessions, before, updated) })
      const key = updated.chatWorkspace ? chatModelKey(updated.agent, choice.model) : updated.agent
      if (preference > (modelPreferenceRequests.get(key) ?? 0)) {
        modelPreferenceRequests.set(key, preference)
        if (updated.chatWorkspace) rememberChatEffort(updated.agent, choice)
        else rememberModel(updated.agent, choice)
      }
      return true
    } catch (err) {
      fail("Couldn't change the model", err)
      return false
    }
  },

  async removeWorktree(sessionId, force) {
    const before = sessionRevision
    const updated = await api.removeWorktree(sessionId, force)
    set({ sessions: applySessionMutation(get().sessions, before, updated) })
  },

  async searchMessages(query) {
    const mine = ++searchGeneration
    if (query.trim().length < 2) {
      set({ searchHits: [], searching: false, searchError: null })
      return
    }
    set({ searching: true, searchError: null })
    try {
      const hits = await api.searchMessages(query.trim())
      if (mine === searchGeneration) set({ searchHits: hits, searching: false })
    } catch (err) {
      if (mine === searchGeneration) set({ searchHits: [], searching: false, searchError: describeError(err) })
    }
  },

  async loadSessions() {
    try {
      const sessions = await sessionLists.load(api.listSessions)
      if (sessions) {
        const current = new Map(get().sessions.map((session) => [session.id, session]))
        for (const session of sessions) recordSessionChanges(current.get(session.id), session)
        set({ sessions, sessionsStatus: 'ready', sessionsError: null })
        useNotices.getState().dismissKey('load-sessions')
      }
    } catch (err) {
      // Before the list ever loaded, the sidebar says so with a Retry; a
      // failed refresh of a shown list can only be told as a notice.
      const shown = get().sessionsStatus === 'ready'
      if (!shown) set({ sessionsStatus: 'error', sessionsError: describeError(err) })
      const open = get().activeId
      if (!shown && open) void fetchOpenSession(get, set, open)
      fail("Couldn't load sessions", err, 'load-sessions', { quiet: !shown })
    }
  },

  async loadRequests() {
    try {
      const pendingRequests = await requestLists.load(api.listRequests)
      if (pendingRequests) {
        set({ pendingRequests, requestsStatus: 'ready', requestsError: null })
        useNotices.getState().dismissKey('load-requests')
      }
    } catch (err) {
      // As with sessions: the tray shows a first failure in place.
      const shown = get().requestsStatus === 'ready'
      if (!shown) set({ requestsStatus: 'error', requestsError: describeError(err) })
      fail("Couldn't load requests", err, 'load-requests', { quiet: !shown })
    }
  },

  async loadQuotas() {
    try {
      const quotas = await quotaLists.load(api.getQuotas)
      if (quotas) set({ quotas, quotasStatus: 'ready', quotasError: null })
    } catch (err) {
      // A first failure is said in place by the sidebar footer.
      const shown = get().quotasStatus === 'ready'
      if (!shown) set({ quotasStatus: 'error', quotasError: describeError(err) })
      fail("Couldn't load quotas", err, 'load-quotas', { quiet: !shown })
    }
  },

  async createSession(agent, cwd, branch, inForm, existing, prepare, preset) {
    try {
      const choice = startChoice(agent)
      const created = branch
        ? await (preset
          ? api.createWorktreeSession(agent, cwd, branch, choice, Boolean(existing), preset)
          : existing ? api.createWorktreeSession(agent, cwd, branch, choice, true) : api.createWorktreeSession(agent, cwd, branch, choice))
        : await (preset ? api.createSession(agent, cwd, choice, preset) : api.createSession(agent, cwd, choice))
      set({ sessions: replaceSession(get().sessions, created) })
      rememberSessionDestination(created.chatWorkspace ? 'chat' : 'project')
      // An earlier failed start is over now.
      useNotices.getState().dismissKey(START_FAILED)
      await prepare?.(created)
      await get().selectSession(created.id)
      return true
    } catch (err) {
      // The form explains a refused folder under its field, and a refused
      // branch under the branch; anything else is a notice.
      const why = describeError(err)
      const inPlace = Boolean(inForm && (folderError(why) || (branch && branchError(why))))
      fail(START_FAILED, err, undefined, { quiet: inPlace })
      return false
    }
  },

  async createChat(prepare, profile) {
    try {
      const defaults = profile ?? await api.getChatDefaults()
      const project = startChoice(defaults.agent)
      const matchingProjectEffort = project?.model === defaults.model ? project.effort : ''
      const choice = defaults.model ? {
        ...project,
        model: defaults.model,
        effort: defaults.effort || (lastChatEffort(defaults.agent, defaults.model) ?? matchingProjectEffort),
      } : project
      const created = await api.createChat(defaults.agent, choice)
      set({ sessions: replaceSession(get().sessions, created) })
      rememberSessionDestination('chat')
      useNotices.getState().dismissKey(START_FAILED)
      prepare?.(created)
      await get().selectSession(created.id)
      return true
    } catch (err) {
      fail(START_FAILED, err)
      return false
    }
  },

  async checkoutPullRequest(cwd, repository, number, head, branch, attach) {
    const created = await api.checkoutGitBoardPullRequest(cwd, repository, number, head, branch, startChoice('native'))
    set({ sessions: replaceSession(get().sessions, created) })
    useNotices.getState().dismissKey(START_FAILED)
    attach(created)
    await get().selectSession(created.id)
  },

  async selectSession(id) {
    // The open session is already live: just bring it forward.
    if (id === get().activeId && get().history !== 'error') {
      set({ pane: 'chat' })
      return
    }
    keepChat(get)
    olderDownload?.abort()
    olderDownload = null
    buffered = null
    dropQueued()
    // A remembered chat shows at once; history stays 'loading' until it has
    // caught up, so what arrived meanwhile still counts as news.
    const cached = chats.get(id)
    set({ activeId: id, chat: cached?.chat ?? initialChat(), olderBefore: cached?.before ?? null, olderLoading: false, olderError: null, pane: 'chat', history: 'loading', historyError: null, messageFocus: undefined })
    connect(get, set)
    if (get().sessionsStatus === 'error') void fetchOpenSession(get, set, id)
    await resync(get, set, id)
  },

  async loadOlder() {
    const { activeId: id, olderBefore: before, olderLoading, history } = get()
    if (!id || before === null || olderLoading || history !== 'ready') return
    const abort = new AbortController()
    olderDownload = abort
    set({ olderLoading: true, olderError: null })
    try {
      const page = await api.fetchHistoryPage(id, before, abort.signal)
      if (olderDownload !== abort || get().activeId !== id) return
      const older = applyEvents(initialChat(), page.events)
      const current = get().chat
      const known = new Set(older.order)
      const historicalItems = new Set(current.historicalItems)
      for (const key of older.order) if (!current.items[key]) historicalItems.add(key)
      const chat = { ...current, historicalItems, items: { ...older.items, ...current.items }, order: [...older.order, ...current.order.filter((key) => !known.has(key))], turnResults: { ...older.turnResults, ...current.turnResults } }
      set({ chat, olderBefore: page.hasMore ? page.before : null })
    } catch (err) {
      if (olderDownload === abort && get().activeId === id) set({ olderError: describeError(err) })
    } finally {
      if (olderDownload === abort) { olderDownload = null; set({ olderLoading: false }) }
    }
  },

  closeSession: () => {
    keepChat(get)
    closeChat(set)
  },

  async send(text, images, goalBudget, onQueued) {
    const id = get().activeId
    if (!id || (!text.trim() && !images?.length)) return false
    try {
      if (goalBudget !== undefined) {
        await api.changeNativeGoal(id, { action: 'set', objective: text, tokenBudget: goalBudget, images })
      } else {
        await (images?.length ? api.sendMessage(id, text, images) : api.sendMessage(id, text))
      }
      useNotices.getState().dismissKey('send')
      return true
    } catch (err) {
      if (goalBudget === undefined) {
        const queued = await queueAfterReviewConflict(id, text, images, err, onQueued)
        if (queued !== undefined) return queued
      }
      // The folder is gone: the chat says so in the composer's place.
      const session = get().sessions.find((s) => s.id === id)
      if ((err as { code?: unknown } | null)?.code === 'folder_gone' && session) {
        set({ sessions: replaceSession(get().sessions, { ...session, folderGone: true }) })
        return false
      }
      // The CLI is missing: once the CLI list knows it, the chat says so in
      // the composer's place.
      if ((err as { code?: unknown } | null)?.code === 'cli_missing' && session) {
        await useCLIs.getState().load()
        if (useCLIs.getState().clis.some((c) => c.agent === session.agent && !c.found)) return false
      }
      fail("Couldn't send the message", err, 'send')
      return false
    }
  },

  async steer(text, onQueued) {
    const id = get().activeId
    if (!id || !text.trim()) return false
    try {
      await api.steer(id, text)
      useNotices.getState().dismissKey('send')
      return true
    } catch (err) {
      const queued = await queueAfterReviewConflict(id, text, undefined, err, onQueued)
      if (queued !== undefined) return queued
      fail("Couldn't steer the turn", err, 'send')
      return false
    }
  },

  async setPermissionMode(sessionId, mode) {
    const before = sessionRevision
    const preference = ++preferenceRequest
    try {
      const updated = await api.setPermissionMode(sessionId, mode)
      set({ sessions: applySessionMutation(get().sessions, before, updated) })
      if (preference > (modePreferenceRequests.get(updated.agent) ?? 0)) {
        modePreferenceRequests.set(updated.agent, preference)
        rememberMode(updated.agent, mode)
      }
      return true
    } catch (err) {
      fail("Couldn't change the permission mode", err)
      return false
    }
  },

  async setSessionPreset(sessionId, preset) {
    const before = sessionRevision
    try {
      const updated = await api.setSessionPreset(sessionId, preset)
      set({ sessions: applySessionMutation(get().sessions, before, updated) })
      return true
    } catch (err) {
      fail("Couldn't change the agent preset", err)
      return false
    }
  },

  async setPinned(sessionId, pinned) {
    const before = sessionRevision
    try {
      const updated = await api.setPinned(sessionId, pinned)
      set({ sessions: applySessionMutation(get().sessions, before, updated) })
      return true
    } catch (err) {
      fail("Couldn't pin the session", err)
      return false
    }
  },

  async renameSession(sessionId, title) {
    const before = sessionRevision
    try {
      const updated = await api.renameSession(sessionId, title)
      set({ sessions: applySessionMutation(get().sessions, before, updated) })
      return true
    } catch (err) {
      fail("Couldn't rename the session", err)
      return false
    }
  },

  async archiveSession(sessionId) {
    const before = sessionRevision
    try {
      const updated = await api.archiveSession(sessionId)
      set({ sessions: applySessionMutation(get().sessions, before, updated) })
      return true
    } catch (err) {
      fail("Couldn't archive the session", err)
      return false
    }
  },

  async unarchiveSession(sessionId) {
    const before = sessionRevision
    try {
      const updated = await api.unarchiveSession(sessionId)
      set({ sessions: applySessionMutation(get().sessions, before, updated) })
      return true
    } catch (err) {
      fail("Couldn't unarchive the session", err)
      return false
    }
  },

  async deleteSession(sessionId, opts) {
    try {
      await (opts ? api.deleteSession(sessionId, opts) : api.deleteSession(sessionId))
    } catch (err) {
      fail("Couldn't delete the session", err)
      return false
    }
    removeSession(get, set, sessionId)
    return true
  },

  async setApprovalReviewer(sessionId, reviewer) {
    const before = sessionRevision
    try {
      const updated = await api.setApprovalReviewer(sessionId, reviewer)
      set({ sessions: applySessionMutation(get().sessions, before, updated) })
      return true
    } catch (err) {
      fail("Couldn't change the approval reviewer", err)
      return false
    }
  },

  async stopTask(sessionId, taskId) {
    try {
      await api.stopTask(sessionId, taskId)
      return true
    } catch (err) {
      fail("Couldn't stop the subagent", err)
      return false
    }
  },

  async interrupt() {
    const id = get().activeId
    if (!id) return false
    try {
      await api.interrupt(id)
      return true
    } catch (err) {
      fail("Couldn't stop the turn", err)
      return false
    }
  },

  async continueSession() {
    const id = get().activeId
    if (!id) return false
    try {
      await api.continueSession(id)
      return true
    } catch (err) {
      fail("Couldn't continue the session", err)
      return false
    }
  },

  async setAutoContinue(sessionId, on) {
    const before = sessionRevision
    try {
      const updated = await api.setAutoContinue(sessionId, on)
      set({ sessions: applySessionMutation(get().sessions, before, updated) })
      return true
    } catch (err) {
      fail("Couldn't change auto-continue", err)
      return false
    }
  },

  async forkSession(sessionId, agent) {
    try {
      const fork = await api.forkSession(sessionId, agent)
      set({ sessions: replaceSession(get().sessions, fork) })
      await get().selectSession(fork.id)
      return true
    } catch (err) {
      fail("Couldn't fork the session", err)
      return false
    }
  },

  async importHistory(agent, nativeId) {
    try {
      const imported = await api.importHistory(agent, nativeId)
      set({ sessions: replaceSession(get().sessions, imported) })
      await get().selectSession(imported.id)
      return true
    } catch (err) {
      // The history panel says so under the conversation (reason: lastError).
      fail("Couldn't open the CLI session", err, undefined, { quiet: true })
      return false
    }
  },

  async respond(sessionId, requestId, answer) {
    try {
      await api.respondRequest(sessionId, requestId, answer)
      return true
    } catch (err) {
      // The request's card or tray line says so in place (reason: lastError).
      fail("Couldn't send the answer", err, undefined, { quiet: true })
      return false
    }
  },

  applyIncoming(ev) {
    useAttention.getState().ingest(ev, Date.now())
    recordAgentEvent()
    const prev = lastSeqs[ev.sessionId]
    lastSeqs[ev.sessionId] = Math.max(prev ?? 0, ev.seq)
    if (prev === undefined || ev.seq > prev) {
      if (ev.type === 'review.started' || ev.type === 'review.finished' || ev.type === 'session.queue') {
        set(({ workflowRevision }) => ({ workflowRevision: workflowRevision + 1 }))
      }
      chimeOnEvent(ev)
      if (ev.type === 'turn.ended' && watchingHere(ev.sessionId)) {
        const notice = goalNotice(ev.result)
        if (notice) notify({ kind: 'info', ...notice, sessionId: ev.sessionId, key: `goal-${ev.sessionId}` })
      }
      if (ev.type === 'review.finished' && ev.review && (watchingHere(ev.sessionId) || watchingHere(ev.review.sourceId))) {
        const title = autoReviewLabels[ev.review.status]
        if (title) notify({ kind: 'info', text: title, sessionId: ev.sessionId, key: `review-${ev.sessionId}` })
      }
    }
    if (prev !== undefined && ev.seq > prev + 1) {
      // The hub dropped events for this slow consumer; the tray and quotas
      // may have missed some, so reload them.
      void get().loadRequests()
      void get().loadQuotas()
      // The open chat refetches its own gap below; any other session may
      // have missed its state change, which only the list brings back.
      if (ev.sessionId !== get().activeId) void get().loadSessions()
    }
    if (ev.type === 'session.removed') {
      removeSession(get, set, ev.sessionId)
      return
    }
    if (ev.type === 'session.multi-run') void get().loadSessions()
    if (ev.session) set({ sessions: replaceSession(get().sessions, ev.session) })
    const item = ev.item
    if (ev.type === 'item.updated' && item?.kind === 'user_message' && item.status === 'completed' && !item.parentItemId && item.text) {
      const sessions = get().sessions
      const session = sessions.find((entry) => entry.id === ev.sessionId)
      if (session?.agent === 'native' && !session.hasGitContextSources && splitGitReferences(item.text).references.length > 0) {
        set({ sessions: replaceSession(sessions, { ...session, hasGitContextSources: true }) })
      }
    }
    if (ev.type === 'quota' && ev.quota) {
      quotaLists.update(ev.quota.agent, ev.quota)
      const quotas = get().quotas
      const known = quotas.some((q) => q.agent === ev.quota!.agent)
      set({
        quotas: known
          ? quotas.map((q) => (q.agent === ev.quota!.agent ? { ...q, ...ev.quota! } : q))
          : [...quotas, ev.quota],
      })
    }
    if (ev.type === 'request.opened' && ev.request) {
      const key = requestKey(ev.request)
      requestLists.update(key, ev.request)
      const rest = get().pendingRequests.filter((r) => requestKey(r) !== key)
      set({ pendingRequests: [...rest, ev.request] })
    }
    if (ev.type === 'request.resolved' && ev.request) {
      const key = requestKey(ev.request)
      requestLists.update(key, null)
      forgetAnswer(key)
      set({ pendingRequests: get().pendingRequests.filter((r) => requestKey(r) !== key) })
      forgetCachedRequest(ev.request)
    }
    const id = get().activeId
    if (!id || ev.sessionId !== id) return
    if (buffered) {
      buffered.push(ev)
      return
    }
    const last = queued.length > 0 ? queued[queued.length - 1]!.seq : get().chat.lastSeq
    if (ev.seq > last + 1) {
      // The hub drops events for slow consumers; refetch the gap from history.
      flush(get, set)
      void resync(get, set, id, ev)
      return
    }
    if (queued.length === 0) queuedAt = performance.now()
    queued.push(ev)
    if (ev.type !== 'text.delta') flush(get, set)
    else flushTimer ??= setTimeout(() => flush(get, set), DELTA_FLUSH_MS)
  },
}))

// keepChat remembers the open chat, once loaded, for a later revisit.
function keepChat(get: () => SessionStore): void {
  const { activeId, chat, history } = get()
  if (activeId && history === 'ready') chats.put(activeId, { chat, before: get().olderBefore })
}

// forgetCachedRequest drops an answered request from a remembered chat, so a
// revisit never shows it again as a card still asking.
function forgetCachedRequest(request: api.SessionRequest): void {
  const kept = chats.get(request.sessionId)
  if (!kept?.chat.requests[request.id]) return
  const requests = { ...kept.chat.requests }
  delete requests[request.id]
  kept.chat = { ...kept.chat, requests }
}

// closeChat empties the workspace, superseding the open chat's history
// fetch and live queue.
function closeChat(set: (partial: Partial<SessionStore>) => void): void {
  if (resyncTimer) clearTimeout(resyncTimer)
  resyncTimer = null
  generation++
  download?.abort.abort()
  olderDownload?.abort()
  olderDownload = null
  buffered = null
  dropQueued()
  set({ activeId: null, chat: initialChat(), history: 'ready', historyError: null, olderBefore: null, olderLoading: false, olderError: null, messageFocus: undefined })
}

// removeSession forgets a deleted session and the subagents below it, with
// their requests. If it was open, the workspace returns to the empty state.
function removeSession(get: () => SessionStore, set: (partial: Partial<SessionStore>) => void, id: string): void {
  const { sessions, pendingRequests, activeId } = get()
  const gone = new Set([id])
  // Parents come before children only by chance; repeat until settled.
  for (let grew = true; grew; ) {
    grew = false
    for (const s of sessions) {
      if (s.parentId && gone.has(s.parentId) && !gone.has(s.id)) {
        gone.add(s.id)
        grew = true
      }
    }
  }
  for (const sid of gone) {
    sessionLists.update(sid, null)
    sessionRevisions.delete(sid)
    chats.delete(sid)
    delete lastSeqs[sid]
    // What this browser kept for the session goes with it.
    clearDraft(sid)
    forgetSeen(sid)
    forgetOutbox(sid)
    forgetSessionAnswers(sid)
    useDrafts.getState().clearImages(sid)
    useDrafts.getState().clearErrors(sid)
  }
  dropSessionNotices(gone)
  const dropped = pendingRequests.filter((r) => gone.has(r.sessionId))
  for (const r of dropped) requestLists.update(requestKey(r), null)
  set({
    sessions: sessions.filter((s) => !gone.has(s.id)),
    pendingRequests: dropped.length ? pendingRequests.filter((r) => !gone.has(r.sessionId)) : pendingRequests,
  })
  if (!activeId || !gone.has(activeId)) return
  closeChat(set)
  set({ pane: 'sessions' })
  if (typeof location === 'undefined') return
  const route = parseRoute(location.pathname)
  if (route.kind === 'session' && gone.has(route.id)) window.history.replaceState(null, '', '/' + location.search)
}

function connect(
  get: () => SessionStore,
  set: (partial: Partial<SessionStore>) => void,
): void {
  if (socket || typeof WebSocket === 'undefined') return
  listenForWake(get, set)
  if (reconnectTimer) {
    clearTimeout(reconnectTimer)
    reconnectTimer = null
  }
  stopHealthProbe()
  const scheme = typeof location !== 'undefined' && location.protocol === 'https:' ? 'wss' : 'ws'
  const host = typeof location !== 'undefined' ? location.host : 'localhost'
  const ws = new WebSocket(`${scheme}://${host}/api/ws`)
  socket = ws
  lastHeard = Date.now()
  set({ connection: 'connecting' })
  ws.onopen = () => {
    // Say where this page is: the server pushes nothing about a session a
    // focused page shows, and tells every page which one should chime.
    startPresence()
    bindPresence((frame) => {
      try {
        ws.send(frame)
      } catch {
        // Closing already: onclose unbinds, and the next socket says it again.
      }
    })
    reconnectDelay = 1000
    lastHeard = Date.now()
    set({ connection: 'online', nextRetryAt: null })
    // Anything missed while offline: reload the lists the socket feeds.
    lastSeqs = {}
    void get().loadSessions()
    void get().loadRequests()
    void get().loadQuotas()
    // The server subscribes us only now: anything published between the
    // history snapshot and this point never reaches the socket.
    const id = get().activeId
    if (id) void resync(get, set, id)
  }
  ws.onclose = () => {
    if (socket !== ws) return
    socket = null
    bindPresence(null)
    set({ connection: 'offline', nextRetryAt: Date.now() + reconnectDelay })
    reconnectTimer = setTimeout(() => {
      reconnectTimer = null
      connect(get, set)
    }, reconnectDelay)
    reconnectDelay = Math.min(reconnectDelay * 2, 30_000)
    probeHealth(get, set)
  }
  ws.onerror = () => { if (socket === ws) set({ connection: 'offline' }) }
  ws.onmessage = (msg) => {
    if (socket !== ws) return
    lastHeard = Date.now()
    let frame: api.SessionEvent | { type: 'presence'; active?: string } | { type: 'server.version'; version?: unknown }
    try {
      frame = JSON.parse(msg.data as string) as typeof frame
    } catch {
      return // ignore malformed frames
    }
    if (frame.type === 'server.version') {
      if (typeof frame.version === 'string' && frame.version) {
        loadedVersion ??= frame.version
        set({ updateAvailable: loadedVersion !== frame.version })
      }
      return
    }
    if (frame.type === 'presence') {
      setActiveClient((frame as { active?: string }).active ?? '')
      return
    }
    get().applyIncoming(frame as api.SessionEvent)
  }
}

// fetchOpenSession asks for the open session alone when the session list
// failed to load: the chat header needs its folder, model and mode either
// way. A list that arrives first wins.
async function fetchOpenSession(
  get: () => SessionStore,
  set: (partial: Partial<SessionStore>) => void,
  id: string,
): Promise<void> {
  try {
    const session = await api.getSession(id)
    if (get().activeId !== id || get().sessions.some((s) => s.id === id)) return
    set({ sessions: [...get().sessions, session] })
  } catch {
    // The transcript fetch says what is wrong with this session.
  }
}

// probeHealth asks the server, every HEALTH_PROBE_MS while the socket is
// down, whether it is back, and reconnects the moment it says so.
function probeHealth(get: () => SessionStore, set: (partial: Partial<SessionStore>) => void): void {
  stopHealthProbe()
  healthTimer = setTimeout(() => {
    healthTimer = null
    void Promise.resolve()
      .then(() => api.fetchHealth())
      .catch(() => 'offline' as const)
      .then((health) => {
        if (socket) return
        if (health === 'online') retryNow(get, set)
        else if (!healthTimer) probeHealth(get, set)
      })
  }, HEALTH_PROBE_MS)
}

function stopHealthProbe(): void {
  if (healthTimer) clearTimeout(healthTimer)
  healthTimer = null
}

// retryNow skips the rest of the backoff: the owner asked, or the page
// just came back (wake from sleep, network back, tab shown). On a wake a
// socket that has been silent for long may be half-open: it is replaced.
function retryNow(get: () => SessionStore, set: (partial: Partial<SessionStore>) => void, wake = false): void {
  if (socket) {
    if (!wake || Date.now() - lastHeard < STALE_SOCKET_MS) return
    const stale = socket
    socket = null
    bindPresence(null)
    try {
      stale.close()
    } catch {
      // closing a dead socket may throw; it is dropped either way
    }
  }
  reconnectDelay = 1000
  connect(get, set)
}

// listenForWake reconnects as soon as the device can talk again, instead of
// waiting out a backoff that grew while the laptop slept.
function listenForWake(get: () => SessionStore, set: (partial: Partial<SessionStore>) => void): void {
  if (wakeListening || typeof window === 'undefined') return
  wakeListening = true
  const wake = () => {
    if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return
    retryNow(get, set, true)
  }
  window.addEventListener('online', wake)
  document.addEventListener('visibilitychange', wake)
}

// resync fetches the active session's events after chat.lastSeq and folds
// them in, followed by live events that arrived meanwhile (anything buffered
// before the fetch started is in its response). A newer resync (another
// selection, the socket opening, a later gap) supersedes an older one.
async function resync(
  get: () => SessionStore,
  set: (partial: Partial<SessionStore>) => void,
  id: string,
  trigger?: api.SessionEvent,
): Promise<void> {
  if (resyncTimer) clearTimeout(resyncTimer)
  resyncTimer = null
  const mine = ++generation
  flush(get, set)
  const live: api.SessionEvent[] = buffered ?? []
  if (trigger) live.push(trigger)
  buffered = live
  let retry = false
  try {
    const history = await fetchHistory(id, get().chat.lastSeq, () => mine !== generation)
    if (mine !== generation) return
    const folded = applyEvents(get().chat, [...history.events, ...live])
    const chat = { ...folded, lastSeq: Math.max(folded.lastSeq, history.page?.lastSeq ?? 0) }
    set({ chat, history: 'ready', historyError: null, ...(history.page ? { olderBefore: history.page.hasMore ? history.page.before : null } : {}) })
    useNotices.getState().dismissKey('history')
  } catch (err) {
    if (mine === generation) {
      const initial = get().chat
      let lastSeq = initial.lastSeq
      const contiguous: api.SessionEvent[] = []
      for (const ev of live) {
        if (ev.seq > lastSeq + 1) break
        lastSeq = Math.max(lastSeq, ev.seq)
        contiguous.push(ev)
      }
      const chat = applyEvents(initial, contiguous)
      // Keep events beyond a missing prefix for the next history fetch;
      // advancing lastSeq over that gap would make replay discard it.
      // A session the server doesn't know won't turn up by asking again.
      const notFound = (err as { status?: unknown } | null)?.status === 404
      retry = !notFound && live.some((ev) => ev.seq > chat.lastSeq)
      const historyError: HistoryError = { kind: notFound ? 'not_found' : 'failed', reason: describeError(err) }
      set({ chat, history: 'error', historyError })
      // The chat shows the failure in place (historyError), with a Retry.
      fail("Couldn't load the transcript", err, 'history', { quiet: true })
      if (retry) resyncTimer = setTimeout(() => void resync(get, set, id), 1000)
    }
  } finally {
    // A newer resync owns the buffer now; leave it alone.
    if (mine === generation && !retry) buffered = null
  }
}

// fetchHistory fetches id's events after since. A download of the same
// events already under way (the selection's, when the socket opens) is
// shared instead of downloading the transcript twice; as it may predate the
// socket's subscription, only what came after it is asked for next. Any
// other download belongs to a superseded resync and is aborted.
async function fetchHistory(id: string, since: number, stale: () => boolean): Promise<FetchedHistory> {
  const shared = download?.id === id && download.since === since ? download.events : null
  if (!shared) download?.abort.abort()
  const first: FetchedHistory = shared ? await shared : { events: [] }
  if (stale()) return first
  const after = first.events.reduce((seq, ev) => Math.max(seq, ev.seq), Math.max(since, first.page?.lastSeq ?? 0))
  const abort = new AbortController()
  const events: Promise<FetchedHistory> = after === 0
    ? api.fetchHistoryPage(id, 0, abort.signal).then((page) => ({ events: page.events, page }))
    : api.fetchEvents(id, after, abort.signal).then((events) => ({ events }))
  const mine = { id, since: after, events, abort }
  download = mine
  try {
    const next = await events
    return { events: [...first.events, ...next.events], page: first.page ?? next.page }
  } finally {
    if (download === mine) download = null
  }
}

// flush folds queued live events into the active chat.
function flush(get: () => SessionStore, set: (partial: Partial<SessionStore>) => void): void {
  if (flushTimer) {
    clearTimeout(flushTimer)
    flushTimer = null
  }
  if (queued.length === 0) return
  const batch = queued
  recordAgentBatch(performance.now() - (queuedAt ?? performance.now()), batch.length)
  // The batch leaves the queue before folding: an event that can't be
  // folded must not block every later one.
  queued = []
  queuedAt = null
  let chat: ChatState
  try {
    chat = applyEvents(get().chat, batch)
  } catch (err) {
    console.error('go-chamber: could not apply live events', batch, err)
    return
  }
  if (get().activeId) markAgentUpdate(get().activeId!)
  set({ chat })
}

function dropQueued(): void {
  if (flushTimer) clearTimeout(flushTimer)
  flushTimer = null
  queued = []
  queuedAt = null
}

// resetStore restores the initial state; used by tests.
export function resetStore(): void {
  loadedVersion = null
  useAttention.getState().reset()
  preferenceRequest++
  modelPreferenceRequests.clear()
  modePreferenceRequests.clear()
  sessionRevision++
  sessionRevisions.clear()
  modelsFailed.clear()
  sessionLists.reset()
  requestLists.reset()
  quotaLists.reset()
  if (socket) {
    socket.onclose = null
    socket.close()
    socket = null
  }
  if (reconnectTimer) clearTimeout(reconnectTimer)
  reconnectTimer = null
  reconnectDelay = 1000
  stopHealthProbe()
  if (resyncTimer) clearTimeout(resyncTimer)
  resyncTimer = null
  lastSeqs = {}
  chats.clear()
  olderDownload?.abort()
  olderDownload = null
  download?.abort.abort()
  download = null
  dropQueued()
  buffered = null
  generation++
  useSessionStore.setState({
    sessions: [],
    activeId: null,
    chat: initialChat(),
    pendingRequests: [],
    quotas: [],
    connection: 'connecting',
    updateAvailable: false,
    pane: 'sessions',
    groupModes: loadGroupModes(),
    query: '',
    searchHits: [],
    models: {},
    modelsStatus: {},
    modelsError: {},
    sessionsStatus: 'loading',
    sessionsError: null,
    requestsError: null,
    quotasError: null,
    history: 'ready',
    historyError: null,
    olderBefore: null,
    olderLoading: false,
    olderError: null,
    requestsStatus: 'loading',
    searching: false,
    searchError: null,
    quotasStatus: 'loading',
    nextRetryAt: null,
    workflowRevision: 0,
  })
}

export function modelCatalogKey(agent: api.AgentKind, cwd?: string): string {
  return cwd === undefined ? agent : `${agent}:${cwd}`
}
