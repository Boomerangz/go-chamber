export type Health = 'online' | 'offline' | 'unauthorized'

export type AgentKind = 'claude' | 'codex' | 'opencode' | 'antigravity' | 'native'
export type SessionStatus = 'detached' | 'idle' | 'running' | 'interrupted'

export interface Interruption {
  reason?: string
  resumeAfter?: string
  // withRequest: the turn was cut off while a question or permission waited
  // for the owner, who still owes it an answer.
  withRequest?: boolean
  // request: the gist of the request it was waiting on, when known.
  request?: string
}

// ApprovalReviewer decides who reviews the agent's approval requests (Codex);
// absent means the agent's own configuration decides.
export type ApprovalReviewer = 'user' | 'auto_review'

export interface SessionGoal {
  objective: string
  status: 'active' | 'paused' | 'blocked' | 'budgetLimited' | 'usageLimited' | 'complete'
  note?: string
  turnsUsed?: number
  tokensUsed?: number
  tokenBudget?: number
  evaluating?: boolean
}

export interface Session {
  pinned?: boolean
  pinRevision?: number
  id: string
  agent: AgentKind
  cwd: string
  chatWorkspace?: string
  nativeId?: string
  parentId?: string
  // forkOf is the session this one branched off from.
  forkOf?: string
  multiRun?: MultiRunMembership
  hasGitContextSources?: boolean
  status: SessionStatus
  backgroundTasks?: number
  // goal is the objective the agent is pursuing across continuations.
  goal?: SessionGoal
  todos?: TodoItem[]
  jobs?: NativeJob[]
  title?: string
  interruption?: Interruption
  // autoContinue resumes a quota-interrupted turn once the limit resets.
  autoContinue?: boolean
  approvalReviewer?: ApprovalReviewer
  // permissionMode is empty when the agent's configuration decides.
  permissionMode?: string
  createdAt?: string
  activeAt?: string
  // model and effort are empty when the agent's configuration decides.
  model?: string
  effort?: string
  stepLimit?: number
  // preset is the Native agent preset chosen for the session.
  preset?: string
  // worktree is set when go-chamber created the session folder as a git worktree.
  worktree?: Worktree
  // archivedAt is set while the session is put away from the list.
  archivedAt?: string
  // folderGone is set when the server last found the session's folder
  // missing (a removed worktree says so by itself).
  folderGone?: boolean
  // seen is where the owner last looked, on any device: when, and the last
  // item read then.
  seen?: Seen
  // endedAt is when a turn last ended.
  endedAt?: string
  lastTurnFailed?: boolean
}

export interface Seen {
  item?: string
  at?: string
}

export interface Worktree {
  repo: string
  path: string
  branch: string
  base: string
  // removed is set once the folder is gone; the branch stays in repo.
  removed?: boolean
}

export type ItemKind =
  | 'user_message'
  | 'assistant_message'
  | 'reasoning'
  | 'tool_call'
  | 'command'
  | 'file_change'
  | 'subagent'
  | 'plan'
  | 'error'
  | 'hook'
  | 'decision'
  | 'context'

export type ItemStatus = 'pending' | 'streaming' | 'completed' | 'failed' | 'stopped'

export interface Item {
  id: string
  sessionId: string
  turnId?: string
  parentItemId?: string
  kind: ItemKind
  status: ItemStatus
  text?: string
  name?: string
  input?: unknown
  path?: string
  diff?: string
  exitCode?: number
  agentId?: string
  // outcome is set for finished hooks.
  outcome?: 'success' | 'blocked' | 'error'
  // decision is how the user resolved an agent request (decision items).
  decision?: 'approved' | 'denied' | 'answered'
  // images are the ids of pictures attached to a user message.
  images?: string[]
  // origin is set when a message or decision did not come from the owner.
  origin?: 'mcp' | 'auto-review' | 'scheduled' | 'session-message'
  senderId?: string
}

export interface Delta {
  itemId: string
  text: string
}

export interface TurnResult {
  text?: string
  isError?: boolean
  error?: string
  costUsd?: number
  inputTokens?: number
  outputTokens?: number
  // interruptionReason is set when the turn was cut short (see Interruption).
  interruptionReason?: string
  // stopped: the owner stopped the turn.
  stopped?: boolean
  autoReview?: boolean
  goal?: { status?: SessionGoal['status']; objective?: string; note?: string }
}

export type EventType =
  | 'session.multi-run'
  | 'session.state'
  | 'session.removed'
  | 'session.queue'
  | 'review.started'
  | 'review.finished'
  | 'turn.started'
  | 'turn.ended'
  | 'item.updated'
  | 'text.delta'
  | 'request.opened'
  | 'request.resolved'
  | 'subagent.spawned'
  | 'team.task'
  | 'quota'
  | 'usage'

export type RequestKind = 'permission' | 'question' | 'elicitation' | 'page'
export type RequestState = 'pending' | 'resolved' | 'stale'

export interface RequestPayload {
  toolName?: string
  input?: RequestInput
  suggestions?: unknown
  toolUseId?: string
  agentId?: string
  // Codex / Native Safety Net: why the agent asks, and (a grant of permissions) what it asks for.
  reason?: string
  safetyNetReason?: string
  permissions?: unknown
  // Agent Page fields for kind === 'page'
  pageId?: string
  title?: string
  kind?: 'html' | 'form'
  body?: string
  schema?: unknown
  waitForResponse?: boolean
}

export interface RequestInput {
  questions?: Question[]
  [key: string]: unknown
}

export interface Question {
  custom?: boolean
  question: string
  header?: string
  multiSelect?: boolean
  options?: { label: string; description?: string; preview?: string }[]
}

export interface SessionRequest {
  id: string
  sessionId: string
  turnId?: string
  itemId?: string
  kind: RequestKind
  title?: string
  prompt?: string
  payload?: RequestPayload
  state: RequestState
  answer?: unknown
  // openedAt is when go-chamber received the request.
  openedAt?: string
}

export interface RequestAnswerInput {
  behavior: 'allow' | 'deny'
  message?: string
  allowForSession?: boolean
  answers?: Record<string, string[]>
  content?: Record<string, unknown>
}

export interface SessionEvent {
  seq: number
  sessionId: string
  type: EventType
  session?: Session
  item?: Item
  delta?: Delta
  request?: SessionRequest
  result?: TurnResult
  review?: { sourceId: string; status: AutoReviewStatus }
  quota?: QuotaSnapshot
  usage?: Usage
  teamTask?: TeamTask
}

export type TeamTaskStatus = 'pending' | 'in_progress' | 'completed' | 'deleted'

export interface TeamTask {
  id: string
  revision: number
  subject: string
  description?: string
  status: TeamTaskStatus
  ownerId?: string
  ownerName?: string
  blockedBy?: string[]
  writeScopes?: string[]
  updatedAt: string
}

export interface TeamTaskView extends TeamTask {
  blocked: boolean
  ready: boolean
  writeScopeWarnings?: string[]
}

export interface TeamBoard {
  rootId: string
  tasks: TeamTaskView[]
}

export function getTeamBoard(id: string): Promise<TeamBoard> {
  return request(`/api/sessions/${encodeURIComponent(id)}/team`)
}

export interface LSPServer {
  name: string
  enabled: boolean
  scope?: 'personal' | 'project'
  command: string
  args?: string[]
  extensions: Record<string, string>
  env?: Record<string, string>
}

export interface NativeLSPList {
  project?: string
  servers: LSPServer[]
}

export function listNativeLSP(sessionId?: string): Promise<NativeLSPList> {
  const q = sessionId ? `?session=${encodeURIComponent(sessionId)}` : ''
  return request(`/api/native/lsp${q}`)
}

export function saveNativeLSP(scope: 'personal' | 'project', server: LSPServer, sessionId?: string): Promise<NativeLSPList> {
  const q = sessionId ? `?session=${encodeURIComponent(sessionId)}` : ''
  return request(`/api/native/lsp/${encodeURIComponent(scope)}/${encodeURIComponent(server.name)}${q}`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(server),
  })
}

export function removeNativeLSP(scope: 'personal' | 'project', name: string, sessionId?: string): Promise<NativeLSPList> {
  const q = sessionId ? `?session=${encodeURIComponent(sessionId)}` : ''
  return request(`/api/native/lsp/${encodeURIComponent(scope)}/${encodeURIComponent(name)}${q}`, { method: 'DELETE' })
}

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

// UNAUTHORIZED_EVENT fires on window when the API rejects the login (the
// cookie expired or the token changed), so the page can show "Signed out".
export const UNAUTHORIZED_EVENT = 'gc:unauthorized'

// TIMEOUT_MS is how long a request may take before it counts as unanswered,
// so a hung server never leaves a control reading "Sending…" for good.
export const TIMEOUT_MS = 30_000
// SLOW_MS is for calls that start an agent CLI or wait on one.
const SLOW_MS = 90_000
// LONG_MS is for calls that move a lot: a git worktree, an uploaded picture.
const LONG_MS = 5 * 60_000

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
async function withDeadline<T>(outer: AbortSignal | null | undefined, ms: number, fn: (signal: AbortSignal) => Promise<T>): Promise<T> {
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
  const res = await withDeadline(init?.signal, timeoutMs, (signal) => fetch(path, { credentials: 'same-origin', ...init, signal }))
  if (res.status === 401) signedOut()
  return res
}

export { request as requestJSON }

async function request<T>(path: string, init?: RequestInit, timeoutMs = TIMEOUT_MS): Promise<T> {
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

const json = (body: unknown): RequestInit => ({
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify(body),
})

export function listSessions(): Promise<Session[]> {
  return request<Session[]>('/api/sessions')
}

export interface ModelChoice {
  model: string
  effort: string
  stepLimit?: number
}

export interface ChatDefaults extends ModelChoice {
  agent: AgentKind
}

export function createSession(agent: AgentKind, cwd: string, choice?: ModelChoice, preset?: string): Promise<Session> {
  return request<Session>('/api/sessions', json({ agent, cwd, ...choice, ...(preset ? { preset } : {}) }), SLOW_MS)
}

export function createChat(agent: AgentKind, choice?: ModelChoice): Promise<Session> {
  return request<Session>('/api/chats', json({ agent, ...choice }), SLOW_MS)
}

export function getChatDefaults(): Promise<ChatDefaults> {
  return request<ChatDefaults>('/api/settings/chats')
}

export function saveChatDefaults(defaults: ChatDefaults): Promise<ChatDefaults> {
  return request<ChatDefaults>('/api/settings/chats', { ...json(defaults), method: 'PUT' })
}

export type CLIAgentKind = Exclude<AgentKind, 'native'>

export interface CLIEnvVarView {
  name: string
  value?: string
  secret?: boolean
  hasValue?: boolean
}

export interface CLIEnvVarInput {
  name: string
  value?: string
  secret?: boolean
}

export interface CLIEnvSettingsResponse {
  agents: Record<CLIAgentKind, CLIEnvVarView[]>
}

export interface CLIEnvSaveResponse {
  agent: CLIAgentKind
  variables: CLIEnvVarView[]
}

export function getCLIEnvSettings(signal?: AbortSignal): Promise<CLIEnvSettingsResponse> {
  return request<CLIEnvSettingsResponse>('/api/settings/cli-env', { signal })
}

export function saveCLIEnvSettings(agent: CLIAgentKind, variables: CLIEnvVarInput[]): Promise<CLIEnvSaveResponse> {
  return request<CLIEnvSaveResponse>(`/api/settings/cli-env/${encodeURIComponent(agent)}`, {
    ...json({ variables }),
    method: 'PUT',
  })
}

export interface RTCSettings {
  enabled: boolean
  iceServers: { urls: string[]; username?: string; credential?: string }[]
  interface: string
}

export function getRTCSettings(signal?: AbortSignal): Promise<RTCSettings> {
  return request<RTCSettings>('/api/settings/webrtc', { signal })
}

export function saveRTCSettings(settings: RTCSettings): Promise<RTCSettings> {
  return request<RTCSettings>('/api/settings/webrtc', { ...json(settings), method: 'PUT' })
}

export interface NativeRuntimeSettings {
  turnStepLimit: number
  persistentShell?: boolean
  retryMaxAttempts?: number
  goalMaxAutoTurns?: number
}

export function getNativeRuntimeSettings(signal?: AbortSignal): Promise<NativeRuntimeSettings> {
  return request<NativeRuntimeSettings>('/api/settings/native', { signal })
}

export function saveNativeRuntimeSettings(settings: NativeRuntimeSettings): Promise<NativeRuntimeSettings> {
  return request<NativeRuntimeSettings>('/api/settings/native', { ...json(settings), method: 'PUT' })
}

export interface TaskSchedule {
  kind: 'once' | 'daily' | 'weekly' | 'cron'
  at?: string
  timezone?: string
  times?: string[]
  days?: number[]
  cron?: string
}

export interface ScheduledTaskInput {
  name: string
  prompt: string
  cwd: string
  agent: AgentKind | ''
  model: string
  effort: string
  enabled: boolean
  goal: boolean
  tokenBudget: number
  targetSessionId?: string
  runInWorktree?: boolean
  baseBranch?: string
  cleanupWorktree?: boolean
  schedule: TaskSchedule
}

export type ProjectEntryKind = 'note' | 'todo' | 'plan'

export interface ProjectEntry {
  id: string
  kind: ProjectEntryKind
  title: string
  body: string
  done: boolean
  planId?: string
  sessionId?: string
  source?: MessageSource
  dependsOn?: string[]
  blocked?: boolean
  fromAgent?: boolean
  revision: number
  updatedAt: string
}

export interface MessageSource {
  sessionId: string
  itemId: string
}

export interface ProjectKnowledge {
  folder: string
  git: boolean
  entries: ProjectEntry[]
  canPin: boolean
  pinned: string[]
}

export type ProjectEntryTarget = 'current' | 'new' | 'worktree' | 'linked'

function knowledgePath(folder: string, suffix = '') {
  return `/api/project-knowledge${suffix}?folder=${encodeURIComponent(folder)}`
}

export function listProjectKnowledge(folder: string, session?: string, signal?: AbortSignal): Promise<ProjectKnowledge> {
  const current = session ? `&session=${encodeURIComponent(session)}` : ''
  return request(knowledgePath(folder) + current, { signal, cache: 'no-store' })
}

export function saveProjectMessageNote(sessionId: string, itemId: string): Promise<{ folder: string; note: ProjectEntry }> {
  return request(`/api/sessions/${encodeURIComponent(sessionId)}/messages/${encodeURIComponent(itemId)}/project-note`, { method: 'POST' })
}

export function setProjectEntryPin(folder: string, id: string, session: string, pinned: boolean): Promise<void> {
  const path = knowledgePath(folder, `/${encodeURIComponent(id)}/pin`)
  return request(`${path}&session=${encodeURIComponent(session)}`, { method: pinned ? 'PUT' : 'DELETE' })
}

export function linkProjectPlanSession(folder: string, entry: ProjectEntry, sessionId: string): Promise<ProjectEntry> {
  return request(knowledgePath(folder, `/${encodeURIComponent(entry.id)}/session`), {
    ...json({ sessionId, revision: entry.revision }), method: 'PUT',
  })
}

export function saveProjectEntry(folder: string, entry: ProjectEntry): Promise<ProjectEntry> {
  const { kind, title, body, done, revision, planId = '', dependsOn = [] } = entry
  const init = json({ kind, title, body, done, revision, planId, dependsOn })
  return entry.id
    ? request(knowledgePath(folder, `/${encodeURIComponent(entry.id)}`), { ...init, method: 'PUT' })
    : request(knowledgePath(folder), init)
}

export function deleteProjectEntry(folder: string, entry: ProjectEntry): Promise<void> {
  return request(`${knowledgePath(folder, `/${encodeURIComponent(entry.id)}`)}&revision=${entry.revision}`, { method: 'DELETE' })
}

export interface ProjectEntryRunOptions {
  sessionId?: string
  intent?: 'improve'
  tokenBudget?: number
}

export function runProjectEntry(folder: string, entry: ProjectEntry, target: ProjectEntryTarget, options?: ProjectEntryRunOptions): Promise<{ sessionId: string; queued?: boolean; error?: string }> {
  return request(knowledgePath(folder, `/${encodeURIComponent(entry.id)}/run`), json({ target, ...options, revision: entry.revision }), LONG_MS)
}

export interface ScheduledTask extends ScheduledTaskInput {
  id: string
  nextAt?: string
  loop?: { path: string; project: boolean; fileEnabled: boolean; version: string; issue?: string }
}

export interface ScheduledLoopDocument {
  markdown: string
  version: string
}

export interface ScheduledRun {
  id: string
  sessionId?: string
  scheduledFor?: string
  startedAt: string
  status: string
  error?: string
  cleanupStatus?: string
  cleanupError?: string
}

export function listScheduledTasks(): Promise<ScheduledTask[]> {
  return request('/api/scheduled-tasks')
}

export function previewScheduledCron(input: { name: string; cwd: string; cron: string; timezone: string }, signal: AbortSignal): Promise<string[]> {
  return request('/api/scheduled-tasks/cron-preview', { ...json(input), signal })
}

export function syncScheduledLoops(cwd: string): Promise<ScheduledTask[]> {
  return request('/api/scheduled-tasks/sync-loops', json({ cwd }))
}

export function getScheduledLoop(id: string): Promise<ScheduledLoopDocument> {
  return request(`/api/scheduled-tasks/${encodeURIComponent(id)}/loop`)
}

export function saveScheduledLoop(id: string, document: ScheduledLoopDocument): Promise<void> {
  return request(`/api/scheduled-tasks/${encodeURIComponent(id)}/loop`, { ...json(document), method: 'PUT' })
}

export function setScheduledLoopEnabled(id: string, version: string, enabled: boolean): Promise<void> {
  return request(`/api/scheduled-tasks/${encodeURIComponent(id)}/loop/enabled`, { ...json({ version, enabled }), method: 'PUT' })
}

export function deleteScheduledLoop(id: string, version: string): Promise<void> {
  return request(`/api/scheduled-tasks/${encodeURIComponent(id)}/loop?version=${encodeURIComponent(version)}`, { method: 'DELETE' })
}

export function saveScheduledTask(input: ScheduledTaskInput, id?: string): Promise<ScheduledTask> {
  return id
    ? request(`/api/scheduled-tasks/${encodeURIComponent(id)}`, { ...json(input), method: 'PUT' })
    : request('/api/scheduled-tasks', json(input))
}

export function deleteScheduledTask(id: string): Promise<void> {
  return request(`/api/scheduled-tasks/${encodeURIComponent(id)}`, { method: 'DELETE' })
}

export function runScheduledTask(id: string, loopVersion?: string): Promise<ScheduledRun> {
  const query = loopVersion ? `?loopVersion=${encodeURIComponent(loopVersion)}` : ''
  return request(`/api/scheduled-tasks/${encodeURIComponent(id)}/run${query}`, { method: 'POST' }, SLOW_MS)
}

export function listScheduledRuns(id: string): Promise<ScheduledRun[]> {
  return request(`/api/scheduled-tasks/${encodeURIComponent(id)}/runs`)
}

export function getSession(id: string): Promise<Session> {
  return request<Session>(`/api/sessions/${encodeURIComponent(id)}`)
}

export function sendMessage(id: string, text: string, images?: string[]): Promise<void> {
  return request<void>(`/api/sessions/${encodeURIComponent(id)}/messages`, json(images?.length ? { text, images } : { text }), SLOW_MS)
}

export interface QueuedMessage {
  id: string
  text: string
  images?: string[]
  state: 'queued' | 'sending' | 'failed'
  error?: string
}

export function listQueuedMessages(id: string, signal: AbortSignal): Promise<QueuedMessage[]> {
  return request(`/api/sessions/${encodeURIComponent(id)}/queue`, { signal })
}

export function queueMessage(id: string, text: string, images?: string[]): Promise<QueuedMessage> {
  return request(`/api/sessions/${encodeURIComponent(id)}/queue`, json({ text, images }), SLOW_MS)
}

export function takeQueuedMessage(session: string, message: string): Promise<QueuedMessage> {
  return request(`/api/sessions/${encodeURIComponent(session)}/queue/${encodeURIComponent(message)}`, { method: 'DELETE' })
}

export type NativeGoalAction =
  | { action: 'set'; objective: string; tokenBudget: number; images?: string[] }
  | { action: 'edit'; objective: string; tokenBudget: number }
  | { action: 'pause' | 'resume' | 'clear' }

export function changeNativeGoal(id: string, action: NativeGoalAction): Promise<void> {
  return request<void>(`/api/sessions/${encodeURIComponent(id)}/goal`, json(action), SLOW_MS)
}

export interface NativeHandoffInput {
  assignment: string
  goal: boolean
  tokenBudget: number
  worktree: boolean
  branch?: string
}

export interface NativeHandoffResult {
  session: Session
  startError?: string
  draft?: string
}

export function startNativeHandoff(id: string, item: string, input: NativeHandoffInput): Promise<NativeHandoffResult> {
  return request(`/api/sessions/${encodeURIComponent(id)}/handoff/${encodeURIComponent(item)}`, json(input), LONG_MS)
}

export interface NativeDelegationInput {
  agent?: AgentKind
  task: string
  model: string
  permissionMode: string
  worktree: boolean
}

export function delegateNativeTask(id: string, input: NativeDelegationInput): Promise<Session> {
  return request(`/api/sessions/${encodeURIComponent(id)}/delegate`, json(input), LONG_MS)
}

export interface UploadedImage {
  id: string
  mimeType: string
}

export function uploadImage(sessionId: string, file: Blob): Promise<UploadedImage> {
  return request<UploadedImage>(`/api/sessions/${encodeURIComponent(sessionId)}/images`, {
    method: 'POST',
    headers: { 'Content-Type': file.type || 'application/octet-stream' },
    body: file,
  }, LONG_MS)
}

export function importWorkspaceImage(sessionId: string, path: string): Promise<UploadedImage> {
  return request(`/api/sessions/${encodeURIComponent(sessionId)}/images/from-workspace`, json({ path }), LONG_MS)
}

export function attachOfficeFile(sessionId: string, file: File, mode: 'text' | 'original'): Promise<{ text: string } | { id: string }> {
  const params = new URLSearchParams({ name: file.name, mode })
  return request(`/api/sessions/${encodeURIComponent(sessionId)}/office?${params}`, {
    method: 'POST', headers: { 'Content-Type': 'application/octet-stream' }, body: file,
  }, LONG_MS)
}

export function imageUrl(sessionId: string, imageId: string): string {
  return `/api/sessions/${encodeURIComponent(sessionId)}/images/${encodeURIComponent(imageId)}`
}

export function interrupt(id: string): Promise<void> {
  return request<void>(`/api/sessions/${encodeURIComponent(id)}/interrupt`, { method: 'POST' })
}

export function continueSession(id: string): Promise<void> {
  return request<void>(`/api/sessions/${encodeURIComponent(id)}/continue`, { method: 'POST' })
}

export function setAutoContinue(id: string, on: boolean): Promise<Session> {
  return request<Session>(`/api/sessions/${encodeURIComponent(id)}/auto-continue`, { method: 'POST', ...json({ on }) })
}

export function forkSession(id: string, agent?: AgentKind): Promise<Session> {
  return request<Session>(`/api/sessions/${encodeURIComponent(id)}/fork`, agent ? json({ agent }) : { method: 'POST' }, SLOW_MS)
}

export function fetchEvents(id: string, since = 0, signal?: AbortSignal): Promise<SessionEvent[]> {
  return request<SessionEvent[]>(`/api/sessions/${encodeURIComponent(id)}/events?since=${since}`, signal ? { signal } : undefined)
}

export interface HistoryPage {
  events: SessionEvent[]
  before: number
  hasMore: boolean
  lastSeq: number
}

export function fetchHistoryPage(id: string, before = 0, signal?: AbortSignal): Promise<HistoryPage> {
  return request<HistoryPage>(`/api/sessions/${encodeURIComponent(id)}/events?limit=200${before ? `&before=${before}` : ''}`, signal ? { signal } : undefined)
}

export function listRequests(): Promise<SessionRequest[]> {
  return request<SessionRequest[]>('/api/requests')
}

export function respondRequest(
  sessionId: string,
  requestId: string,
  answer: RequestAnswerInput,
): Promise<void> {
  return request<void>(
    `/api/sessions/${encodeURIComponent(sessionId)}/requests/${encodeURIComponent(requestId)}`,
    json(answer),
  )
}

export interface AccountInfo {
  agent: AgentKind
  loggedIn: boolean
  providers?: string[]
  authMode?: string
  email?: string
  plan?: string
  // cliMissing: the agent's CLI is not installed, so its login is unknown.
  cliMissing?: boolean
}

// CLIStatus says whether the server found an agent's CLI on its PATH, and
// how to install a missing one.
export interface AgentCapabilities {
  steer: boolean
  images: boolean
  fork: boolean
  subagents: boolean
  permissionModes: boolean
  approvalReviewer: boolean
  login: boolean
  quotas: boolean
  historyImport: boolean
}

export interface CLIStatus {
  name?: string
  capabilities?: AgentCapabilities
  agent: AgentKind
  found: boolean
  path?: string
  hint?: string
}

export function listAgents(): Promise<CLIStatus[]> {
  return request<CLIStatus[]>('/api/agents')
}

export interface LoginChallenge {
  loginId: string
  userCode: string
  url: string
}

export function getAccount(agent: AgentKind): Promise<AccountInfo> {
  return request<AccountInfo>(`/api/account?agent=${agent}`, undefined, SLOW_MS)
}

export function startLogin(agent: AgentKind): Promise<LoginChallenge> {
  return request<LoginChallenge>(`/api/agents/${agent}/login`, { method: 'POST' }, SLOW_MS)
}

export function steer(id: string, text: string): Promise<void> {
  return request<void>(`/api/sessions/${encodeURIComponent(id)}/steer`, json({ text }))
}

export function setApprovalReviewer(id: string, reviewer: ApprovalReviewer): Promise<Session> {
  return request<Session>(`/api/sessions/${encodeURIComponent(id)}/approval-reviewer`, json({ reviewer }))
}

export function renameSession(id: string, title: string): Promise<Session> {
  return request<Session>(`/api/sessions/${encodeURIComponent(id)}/title`, json({ title }))
}

// markSeen tells the server the owner looks at a session, having read up
// to item (none when they are not at the end).
export function markSeen(id: string, item?: string): Promise<Session> {
  return request<Session>(`/api/sessions/${encodeURIComponent(id)}/seen`, json(item ? { item } : {}))
}

// archiveSession puts a session away from the list; it keeps working.
export function archiveSession(id: string): Promise<Session> {
  return request<Session>(`/api/sessions/${encodeURIComponent(id)}/archive`, { method: 'POST' })
}

export function unarchiveSession(id: string): Promise<Session> {
  return request<Session>(`/api/sessions/${encodeURIComponent(id)}/unarchive`, { method: 'POST' })
}

// deleteSession removes go-chamber's record of a session; the agent's own
// transcript on disk stays.
export interface DeleteOptions {
  // removeWorktree takes the session's worktree folder too; its branch stays.
  removeWorktree?: boolean
}

export function deleteSession(id: string, opts?: DeleteOptions): Promise<void> {
  const query = opts?.removeWorktree ? '?worktree=remove' : ''
  return request<void>(`/api/sessions/${encodeURIComponent(id)}${query}`, { method: 'DELETE' }, opts?.removeWorktree ? LONG_MS : undefined)
}

export function setPermissionMode(id: string, mode: string): Promise<Session> {
  return request<Session>(`/api/sessions/${encodeURIComponent(id)}/permission-mode`, json({ mode }))
}

export function setSessionPreset(id: string, preset: string): Promise<Session> {
  return request<Session>(`/api/sessions/${encodeURIComponent(id)}/preset`, json({ preset }))
}

export function stopTask(id: string, taskId: string): Promise<void> {
  return request<void>(
    `/api/sessions/${encodeURIComponent(id)}/tasks/${encodeURIComponent(taskId)}/stop`,
    { method: 'POST' },
  )
}

export interface QuotaWindow {
  name: string
  usedPct: number
  resetsAt?: string
  status?: string
}

export interface QuotaSnapshot {
  agent: AgentKind
  windows: QuotaWindow[] | null
  plan?: string
  reached?: boolean
  updatedAt?: string
}

export interface Usage {
  inputTokens?: number
  outputTokens?: number
  totalTokens?: number
  costUsd?: number
  context?: NativeContext
}

export interface NativeUsageTotals {
  inputTokens: number
  outputTokens: number
  cachedInput: number
  reasoning: number
  requests: number
  costReports: number
  costUsd: number
}

type NativeUsageDay = NativeUsageTotals & { day: string }
type NativeUsageProvider = NativeUsageTotals & { provider: string }
type NativeUsageModel = NativeUsageProvider & { model: string }

export interface NativeUsageReport {
  start: string
  end: string
  total: NativeUsageTotals
  daily: NativeUsageDay[]
  providers: NativeUsageProvider[]
  models: NativeUsageModel[]
}

export function getNativeUsage(days: number, signal: AbortSignal): Promise<NativeUsageReport> {
  return request(`/api/native/usage?days=${days}`, { signal, cache: 'no-store' })
}

export interface NativeContext {
  model: string
  window: number
  estimatedWindow?: boolean
  used: number
  user: number
  assistant: number
  tools: number
  other: number
  messages: number
  accounting: {
    inputTokens: number
    outputTokens: number
    costUsd: number
    costReports: number
    requests: number
    messages: number
    toolClearings?: number
    clearedToolOutputs?: number
    freedToolTokens?: number
    last: { input?: number; output?: number; cachedInput?: number; reasoning?: number; costUsd?: number }
  }
}

export function getQuotas(): Promise<QuotaSnapshot[]> {
  return request<QuotaSnapshot[]>('/api/quotas')
}

export function refreshQuota(agent: AgentKind): Promise<QuotaSnapshot> {
  return request<QuotaSnapshot>(`/api/quotas/${agent}/refresh`, { method: 'POST' }, SLOW_MS)
}

export interface Folder {
  name: string
  path: string
  repo?: boolean
}

export interface FolderListing {
  path: string
  parent?: string
  home: string
  folders: Folder[]
}

// listFolders browses the server's filesystem for the folder picker; an
// empty path means the home folder.
export function listFolders(path = '', hidden = false): Promise<FolderListing> {
  const q = new URLSearchParams()
  if (path) q.set('path', path)
  if (hidden) q.set('hidden', '1')
  const qs = q.toString()
  return request<FolderListing>(`/api/folders${qs ? `?${qs}` : ''}`)
}

export interface SearchHit {
  sessionId: string
  itemId: string
  // snippet wraps matches in [[ and ]].
  snippet: string
  matches: number
  kind?: ItemKind
  seq?: number
}

export function searchMessages(query: string): Promise<SearchHit[]> {
  return request<SearchHit[]>(`/api/search?${new URLSearchParams({ q: query })}`)
}

export interface SessionCandidate {
  id: string
  title: string
  cwd: string
  agent: AgentKind
  activeAt: string
  sameWorkspace: boolean
  mention: string
}

export function completeSessions(id: string, query: string): Promise<SessionCandidate[]> {
  return request<SessionCandidate[]>(`/api/sessions/${encodeURIComponent(id)}/complete/sessions?${new URLSearchParams({ q: query })}`)
}

export function exportSessionURL(id: string, format: 'zip' | 'md', subagents = true): string {
  const qs = new URLSearchParams({ format })
  if (format === 'zip') {
    qs.set('subagents', subagents ? '1' : '0')
  }
  return `/api/sessions/${encodeURIComponent(id)}/export?${qs}`
}

export async function exportSessionMarkdown(id: string): Promise<string> {
  const res = await requestRaw(exportSessionURL(id, 'md'))
  if (!res.ok) {
    throw new Error(`Export failed (${res.status})`)
  }
  return res.text()
}

export interface ModelInfo {
  stale?: boolean
  catalogUpdatedAt?: string
  contextWindow?: number
  provider?: string
  images?: boolean
  structuredOutput?: boolean
  id: string
  name: string
  description?: string
  efforts?: string[]
  defaultEffort?: string
  default?: boolean
}

export function listModels(agent: AgentKind, cwd?: string, refresh = false): Promise<ModelInfo[]> {
  const params = new URLSearchParams(cwd === undefined ? {} : { cwd })
  if (refresh) params.set('refresh', 'true')
  const query = params.size ? `?${params}` : ''
  return request<ModelInfo[]>(`/api/agents/${agent}/models${query}`, undefined, SLOW_MS)
}

export function setModel(id: string, choice: ModelChoice): Promise<Session> {
  return request<Session>(`/api/sessions/${encodeURIComponent(id)}/model`, json(choice))
}

export interface FileChange {
  path: string
  // from is the path a renamed file (status R) had before.
  from?: string
  // status is git's letter (A, M, D, R, T) or '?' for an untracked file.
  status: string
  // added and removed count changed lines; a binary file counts none.
  added?: number
  removed?: number
  binary?: boolean
}

export interface Changes {
  repository: boolean
  // root is the repository's top folder; file paths are relative to it.
  root?: string
  base?: string
  files: FileChange[]
  location?: ChangeLocation
  // commits counts a worktree branch's commits since base.
  commits?: number
  // removed: the session's worktree folder is gone; branch is the one kept.
  removed?: boolean
  branch?: string
}

export interface ChangeLocation {
  branch?: string
  commit?: string
}

// createWorktreeSession starts a session in a new worktree on a new branch,
// or with existing on the branch that is already there.
export function createWorktreeSession(agent: AgentKind, cwd: string, branch: string, choice?: ModelChoice, existing?: boolean, preset?: string): Promise<Session> {
  return request<Session>('/api/worktrees', json({ agent, cwd, branch, ...choice, ...(existing ? { continue: true } : {}), ...(preset ? { preset } : {}) }), LONG_MS)
}

export type ChangeScope = '' | 'uncommitted' | 'staged' | 'unstaged' | 'branch'

export interface PullRequestSubject {
  host: 'github.com' | 'gitlab.com'
  repository: string
  number: number
  url: string
  title: string
  state?: string
  base: string
  head: string
  baseBranch: string
  headBranch: string
  changedFiles: number
}

export interface PullRequestSelection { url: string; snapshot: string }

export interface PullRequestPreview extends PullRequestSubject {
  snapshot: string
  files: { path: string; diff: string }[]
}

export function previewPullRequest(id: string, url: string, signal: AbortSignal): Promise<PullRequestPreview> {
  const query = new URLSearchParams({ url })
  return request(`/api/sessions/${encodeURIComponent(id)}/changes/pull-request?${query}`, { signal }, SLOW_MS)
}

export interface HostedRepository { host: 'github.com' | 'gitlab.com'; repository: string; url: string; checkout?: string }
export type GitBoardKind = 'issue' | 'pull-request'
export type GitBoardState = 'open' | 'closed' | 'all' | 'merged'
export type GitBoardPeople = '' | 'assigned' | 'created' | 'review'

export interface GitBoardItem {
  repository?: HostedRepository
  kind: GitBoardKind
  number: number
  title: string
  body?: string
  url: string
  state: string
  stateReason?: string
  author?: string
  assignees?: string[]
  reviewers?: string[]
  labels?: string[]
  updated: string
  baseBranch?: string
  headBranch?: string
  head?: string
  draft?: boolean
  mergeState?: { queueRequired?: boolean; queued?: boolean; queueEntry?: string; queuePosition?: number; autoMergeAt?: string }
}

export interface GitBoardExclusion { repository: HostedRepository; reason: 'unsupported_host' | 'unavailable' }
export interface GitBoardPage { items: GitBoardItem[]; more: boolean; incomplete?: boolean; exact?: boolean; excluded?: GitBoardExclusion[] }
export interface GitBoardDetail {
  item: GitBoardItem
  permissions: {
    edit?: boolean; close?: boolean; reopen?: boolean; labels?: boolean; assignees?: boolean; reviewers?: boolean
    updateBranch?: boolean; manageMerge?: boolean; autoMerge?: boolean
  }
  editRevision?: string
  checks?: GitBoardChecks
  mergeMethods?: GitBoardMergeMethod[]
}

export interface GitBoardChecks {
  status?: string
  url?: string
  items: { name: string; status: string; url?: string }[]
  unavailable?: boolean
  incomplete?: boolean
}

export type GitBoardMergeMethod = 'merge' | 'squash' | 'rebase' | 'project' | 'queue'

export type GitBoardUpdate = { action: 'edit'; title: string; body: string; revision: string }
  | { action: 'close'; reason?: 'completed' | 'not_planned' }
  | { action: 'reopen' }
  | { action: 'draft' | 'ready' }
  | { action: 'retarget'; baseBranch: string; targetBranch: string }
  | { action: 'merge' | 'auto-merge'; head: string; baseBranch: string; mergeMethod: GitBoardMergeMethod }
  | { action: 'dequeue'; head: string; baseBranch: string; queueEntry: string }
  | { action: 'cancel-auto-merge'; head: string; baseBranch: string; autoMergeAt: string }

export interface GitBoardRepositories {
  root: string; gitRoot: boolean; repositories: HostedRepository[]; excluded?: GitBoardExclusion[]
}

export function gitBoardRepositories(cwd: string, signal: AbortSignal): Promise<GitBoardRepositories> {
  return request(`/api/issues/repositories?${new URLSearchParams({ cwd })}`, { signal }, SLOW_MS)
}

function gitBoardParams(cwd: string, repo: HostedRepository, kind?: GitBoardKind): URLSearchParams {
  const params = new URLSearchParams({ cwd, host: repo.host, repository: repo.repository })
  if (repo.checkout) params.set('checkout', repo.checkout)
  if (kind) params.set('kind', kind)
  return params
}

export function gitBoardItems(cwd: string, repo: HostedRepository | undefined, kind: GitBoardKind, query: {
  state: GitBoardState; people: GitBoardPeople; labels: string[]; search: string; page: number
}, signal: AbortSignal): Promise<GitBoardPage> {
  const params = repo ? gitBoardParams(cwd, repo, kind) : new URLSearchParams({ cwd, kind, scope: 'all' })
  params.set('state', query.state)
  if (query.people) params.set('people', query.people)
  for (const label of query.labels) params.append('label', label)
  if (query.search) params.set('q', query.search)
  if (query.page > 1) params.set('page', String(query.page))
  return request(`/api/issues/items?${params}`, { signal }, SLOW_MS)
}

export function gitBoardDetail(cwd: string, repo: HostedRepository, kind: GitBoardKind, number: number, signal: AbortSignal): Promise<GitBoardDetail> {
  return request(`/api/issues/items/${number}?${gitBoardParams(cwd, repo, kind)}`, { signal }, SLOW_MS)
}

export function gitReference(session: string, url: string, signal: AbortSignal): Promise<GitBoardItem> {
  return request(`/api/sessions/${encodeURIComponent(session)}/git-reference?${new URLSearchParams({ url })}`, { signal }, SLOW_MS)
}

export function gitReferenceDiff(session: string, url: string, signal: AbortSignal): Promise<PullRequestPreview> {
  return request(`/api/sessions/${encodeURIComponent(session)}/git-reference/diff?${new URLSearchParams({ url })}`, { signal }, SLOW_MS)
}

export function updateGitBoardItem(cwd: string, repo: HostedRepository, item: GitBoardItem, change: GitBoardUpdate): Promise<GitBoardItem> {
  return request(`/api/issues/items/${item.number}?${gitBoardParams(cwd, repo, item.kind)}`, { ...json(change), method: 'PATCH' }, SLOW_MS)
}

export function gitBoardBranches(cwd: string, repo: HostedRepository, item: Pick<GitBoardItem, 'number' | 'kind'>, page: number, signal: AbortSignal): Promise<{ branches: string[]; more: boolean }> {
  const params = gitBoardParams(cwd, repo, item.kind)
  params.set('page', String(page))
  return request(`/api/issues/items/${item.number}/branches?${params}`, { signal }, SLOW_MS)
}

export interface GitBoardBranchUpdate {
  method: 'update' | 'rebase'
  head: string
  baseBranch: string
}

export function updateGitBoardBranch(cwd: string, repo: HostedRepository, item: Pick<GitBoardItem, 'number' | 'kind'>, input: GitBoardBranchUpdate): Promise<void> {
  return request(`/api/issues/items/${item.number}/branch-update?${gitBoardParams(cwd, repo, item.kind)}`, json(input), SLOW_MS)
}

export interface GitBoardLabel { name: string; color?: string; description?: string; archived?: boolean }

export function gitBoardLabels(cwd: string, repo: HostedRepository, signal: AbortSignal): Promise<GitBoardLabel[]> {
  return request(`/api/issues/labels?${gitBoardParams(cwd, repo)}`, { signal }, SLOW_MS)
}

export interface GitBoardSelectionChange { add: string[]; remove: string[] }
export interface GitBoardSelectionResult {
  item: GitBoardItem
  remaining: { add: string[] | null; remove: string[] | null }
  warning?: string
}

export function changeGitBoardLabels(cwd: string, repo: HostedRepository, item: GitBoardItem, change: GitBoardSelectionChange): Promise<GitBoardSelectionResult> {
  return request(`/api/issues/items/${item.number}/labels?${gitBoardParams(cwd, repo, item.kind)}`, { ...json(change), method: 'PATCH' }, SLOW_MS)
}

export type GitBoardPeopleRole = 'assignees' | 'reviewers'
export interface GitBoardPerson { username: string; name?: string }

function gitBoardPeoplePath(cwd: string, repo: HostedRepository, item: Pick<GitBoardItem, 'kind' | 'number'>, role: GitBoardPeopleRole): string {
  const params = gitBoardParams(cwd, repo, item.kind)
  params.set('role', role)
  return `/api/issues/items/${item.number}/people?${params}`
}

export function gitBoardPeople(cwd: string, repo: HostedRepository, item: Pick<GitBoardItem, 'kind' | 'number'>, role: GitBoardPeopleRole,
  signal: AbortSignal,
): Promise<GitBoardPerson[]> {
  return request(gitBoardPeoplePath(cwd, repo, item, role), { signal }, SLOW_MS)
}

export function changeGitBoardPeople(cwd: string, repo: HostedRepository, item: GitBoardItem, role: GitBoardPeopleRole,
  change: GitBoardSelectionChange,
): Promise<GitBoardSelectionResult> {
  return request(gitBoardPeoplePath(cwd, repo, item, role), { ...json(change), method: 'PATCH' }, SLOW_MS)
}

export function checkoutGitBoardPullRequest(cwd: string, repository: HostedRepository, number: number, head: string, branch: string,
  choice?: ModelChoice & { permissionMode?: string },
): Promise<Session> {
  return request(`/api/issues/items/${number}/worktree`, json({ cwd, repository, head, branch, ...choice }), LONG_MS)
}

export interface GitBoardReference {
  host: HostedRepository['host']
  repository: string
  kind: GitBoardKind
  number: number
  url: string
  title?: string
}

export interface GitContextSource extends GitBoardReference {
  state?: string
  diffHead?: string
}

export function gitContextSources(id: string, signal: AbortSignal): Promise<GitContextSource[]> {
  return request(`/api/sessions/${encodeURIComponent(id)}/context-sources`, { signal }, SLOW_MS)
}

export interface PullRequestActivityItem {
  id: string
  kind: 'comment' | 'commit' | 'review' | 'event'
  author?: string
  body?: string
  date: string
  url?: string
  commit?: string
  verdict?: string
  path?: string
  line?: number
  parent?: string
  discussion?: string
  canReply?: boolean
  version?: string
  reference?: GitBoardReference
}

function pullRequestActivityPath(id: string): string {
  return `/api/sessions/${encodeURIComponent(id)}/changes/pull-request/activity`
}

export interface HostedActivityPage { items: PullRequestActivityItem[]; more: boolean; canComment?: boolean }

export function pullRequestActivity(id: string, url: string, page: number, signal: AbortSignal): Promise<HostedActivityPage> {
  const query = new URLSearchParams({ url, page: String(page) })
  return request(`${pullRequestActivityPath(id)}?${query}`, { signal }, SLOW_MS)
}

export function changePullRequestComment(id: string, url: string, comment: string, version: string, body?: string): Promise<PullRequestActivityItem | undefined> {
  return request(`${pullRequestActivityPath(id)}/${encodeURIComponent(comment)}`,
    { ...json({ url, version, body }), method: body === undefined ? 'DELETE' : 'PATCH' }, SLOW_MS)
}

export type PullRequestPublicationAction = 'comment' | 'approve' | 'request-changes'

export interface PullRequestPublicationReceipt {
  status: 'not-started' | 'pending' | 'published' | 'partial' | 'rejected' | 'unknown' | 'stale'
  url?: string
  message?: string
  canRetryComment?: boolean
  activity?: PullRequestActivityItem
}

export interface GitBoardDiscussionInput {
  key: string
  action: PullRequestPublicationAction
  body: string
  head?: string
  comment?: string
  discussion?: string
}

export function gitBoardDiscussionAPI(cwd: string, repo: HostedRepository, item: Pick<GitBoardItem, 'kind' | 'number'>) {
  const path = `/api/issues/items/${item.number}/activity`
  const query = gitBoardParams(cwd, repo, item.kind)
  return {
    activity: (page: number, signal: AbortSignal) => request<HostedActivityPage>(`${path}?${query}&page=${page}`, { signal }, SLOW_MS),
    change: (comment: string, version: string, body?: string) => request<PullRequestActivityItem | undefined>(
      `${path}/${encodeURIComponent(comment)}?${query}`, { ...json({ version, body }), method: body === undefined ? 'DELETE' : 'PATCH' }, SLOW_MS),
    publish: (input: GitBoardDiscussionInput) => request<PullRequestPublicationReceipt>(`${path}/publications?${query}`, json(input), LONG_MS),
    status: (key: string) => request<PullRequestPublicationReceipt>(`${path}/publications/${encodeURIComponent(key)}?${query}`),
  }
}

export function replyToPullRequest(id: string, input: {
  key: string; url: string; comment: string; discussion?: string; body: string
}): Promise<PullRequestPublicationReceipt> {
  return request(`${pullRequestActivityPath(id)}/replies`, json(input), LONG_MS)
}

export function publishPullRequest(id: string, input: {
  key: string; action: PullRequestPublicationAction; body: string; pullRequest?: PullRequestSelection
}): Promise<PullRequestPublicationReceipt> {
  return request(`/api/sessions/${encodeURIComponent(id)}/changes/pull-request/publications`, json(input), LONG_MS)
}

export function pullRequestPublicationStatus(id: string, key: string): Promise<PullRequestPublicationReceipt> {
  return request(`/api/sessions/${encodeURIComponent(id)}/changes/pull-request/publications/${encodeURIComponent(key)}`)
}

export interface NativeReviewLink {
  sourceId: string
  reviewId: string
  sourceTitle: string
  reviewTitle: string
  scope: ChangeScope | 'pull-request'
  pullRequest?: PullRequestSubject
  pullRequestSnapshot?: string
  auto?: { status: AutoReviewStatus; rounds?: { findings: string; response?: string }[]; error?: string }
}

export type AutoReviewStatus = 'reviewing' | 'implementing' | 'approved' | 'disputed' | 'limit-reached' | 'stopped' | 'failed' | 'interrupted'

export function nativeReviewLinks(id: string, signal: AbortSignal): Promise<NativeReviewLink[]> {
  return request(`/api/sessions/${encodeURIComponent(id)}/changes/review`, { signal })
}

export function startNativeReview(id: string, input: { scope: ChangeScope; model: string; focus: string; handoff: boolean; auto: boolean; pullRequest?: PullRequestSelection }, signal: AbortSignal): Promise<{
  session: Session; draft?: string; startError?: string
}> {
  return request(`/api/sessions/${encodeURIComponent(id)}/changes/review`, { ...json(input), signal }, LONG_MS)
}

export function stopNativeAutoReview(id: string, reviewer: string): Promise<void> {
  return request(`/api/sessions/${encodeURIComponent(id)}/changes/review/${encodeURIComponent(reviewer)}`, { method: 'DELETE' })
}

export function getChanges(id: string, scope: ChangeScope = ''): Promise<Changes> {
  return request<Changes>(`/api/sessions/${encodeURIComponent(id)}/changes${scope ? `?scope=${scope}` : ''}`)
}

export interface WalkthroughChoice {
  model: string
  language: string
}

export interface WalkthroughHunk {
  path: string
  diff: string
  outdated?: boolean
}

export interface WalkthroughObservation {
  kind: 'decision' | 'cost' | 'limitation' | 'difference' | 'untested'
  text: string
}

export interface WalkthroughStep {
  title: string
  explanation: string
  files: string[]
  hunks?: WalkthroughHunk[]
  importance?: 'normal' | 'key' | 'context'
  observation?: WalkthroughObservation
  outdated?: boolean
}

export interface Walkthrough {
  status: 'idle' | 'running' | 'ready' | 'failed'
  model?: string
  language?: string
  location?: ChangeLocation
  pullRequest?: PullRequestSubject
  currentPullRequest?: PullRequestSubject
  steps?: WalkthroughStep[]
  uncovered?: string[]
  uncoveredHunks?: WalkthroughHunk[]
  stale?: boolean
  unverified?: boolean
  previousChoice?: boolean
  error?: string
}

export type WalkthroughScope = ChangeScope | 'pull-request'

export function changesWalkthrough(id: string, method = 'GET', verify = false, scope: WalkthroughScope = '',
  view?: { choice?: WalkthroughChoice; previous?: WalkthroughChoice; pullRequest?: PullRequestSelection },
): Promise<Walkthrough> {
  const query = new URLSearchParams()
  if (verify) query.set('verify', '1')
  if (scope) query.set('scope', scope)
  if (view?.pullRequest) {
    query.set('pullRequest', view.pullRequest.url)
    query.set('snapshot', view.pullRequest.snapshot)
  }
  if (view?.choice?.model) query.set('model', view.choice.model)
  if (view?.choice?.language) query.set('language', view.choice.language)
  if (view?.previous?.model) query.set('previousModel', view.previous.model)
  if (view?.previous?.language) query.set('previousLanguage', view.previous.language)
  return request(`/api/sessions/${encodeURIComponent(id)}/changes/walkthrough${query.size ? `?${query}` : ''}`, { method }, LONG_MS)
}

export type NativeMCPScope = 'personal' | 'project'

export interface NativeMCPServer {
  name: string
  scope: NativeMCPScope | 'startup'
  enabled: boolean
  command?: string
  args?: string[]
  env?: Record<string, string>
  url?: string
  headerEnv?: Record<string, string>
}

export interface NativeMCPSettings {
  project?: string
  servers: NativeMCPServer[]
  oauthConnected?: Record<string, boolean>
}

const nativeMCPQuery = (id: string | null) => id ? `?session=${encodeURIComponent(id)}` : ''

export function listNativeMCP(id: string | null): Promise<NativeMCPSettings> {
  return request(`/api/native/mcp${nativeMCPQuery(id)}`)
}

export function saveNativeMCP(id: string | null, server: NativeMCPServer): Promise<NativeMCPSettings> {
  return request(`/api/native/mcp/${server.scope}/${encodeURIComponent(server.name)}${nativeMCPQuery(id)}`, { ...json(server), method: 'PUT' })
}

export function removeNativeMCP(id: string | null, server: NativeMCPServer): Promise<NativeMCPSettings> {
  return request(`/api/native/mcp/${server.scope}/${encodeURIComponent(server.name)}${nativeMCPQuery(id)}`, { method: 'DELETE' })
}

export interface NativeMCPInspectTool {
  name: string
  description?: string
}

export interface NativeMCPInspectResult {
  ok: boolean
  serverName: string
  durationMs: number
  tools: NativeMCPInspectTool[]
  error?: string
}

export function testNativeMCP(
  id: string | null,
  input: { scope?: string; name: string; server?: Omit<NativeMCPServer, 'scope' | 'enabled'> },
): Promise<NativeMCPInspectResult> {
  return request(`/api/native/mcp/test${nativeMCPQuery(id)}`, json(input))
}

export function startNativeMCPOAuth(
  id: string | null,
  name: string,
  opts?: { scope?: string; clientId?: string; oauthScope?: string },
): Promise<{ authorizeUrl: string }> {
  return request(`/api/native/mcp/${encodeURIComponent(name)}/oauth/start${nativeMCPQuery(id)}`, json(opts ?? {}))
}

export function disconnectNativeMCPOAuth(id: string | null, name: string, scope: string): Promise<NativeMCPSettings> {
  const params = new URLSearchParams()
  if (id) params.set('session', id)
  if (scope) params.set('scope', scope)
  const q = params.toString() ? `?${params.toString()}` : ''
  return request(`/api/native/mcp/${encodeURIComponent(name)}/oauth${q}`, { method: 'DELETE' })
}

export type AgentPresetScope = 'personal' | 'project'

export interface PresetCommand {
  name: string
  description?: string
  argumentHint?: string
  prompt: string
}

export type PresetHookEvent = 'turn.before' | 'turn.after' | 'step.before' | 'step.after' | 'tool.before' | 'tool.after'

export interface PresetHook {
  id?: string
  name?: string
  event: PresetHookEvent
  command: string
  args?: string[]
  timeoutSeconds?: number
  tools?: string[]
  enabled?: boolean
}

export interface NativeCompactionConfig {
  enabled: boolean
  thresholdPercent: number
  clearToolOutputs: boolean
}

export interface NativeCompactionOverride {
  enabled?: boolean
  thresholdPercent?: number
  clearToolOutputs?: boolean
}

export interface NativeCompactionView {
  project?: string
  defaults: NativeCompactionConfig
  personal: NativeCompactionConfig
  projectOverride?: NativeCompactionOverride
  effective: NativeCompactionConfig
}

export interface NativeHook {
  id: string
  name?: string
  event: PresetHookEvent
  command: string
  args?: string[]
  timeoutSeconds?: number
  tools?: string[]
  enabled: boolean
}

export interface NativeHookEntry extends NativeHook {
  scope: AgentPresetScope
}

export interface NativeHookList {
  project?: string
  hooks: NativeHookEntry[]
}

export interface NativeHookTestResult {
  ok: boolean
  event: PresetHookEvent
  exitCode: number
  durationMs: number
  decision?: string
  reason?: string
  feedback?: string
  instructions?: string
  stdout?: string
  stderr?: string
  error?: string
  skipped?: boolean
}

export interface NativeSessionOverrides {
  compaction?: NativeCompactionOverride
  goalMaxAutoTurns?: number
  skills?: Record<string, boolean>
  mcp?: Record<string, boolean>
  hooks?: Record<string, boolean>
}

export interface SessionCompactionView {
  default: NativeCompactionConfig
  override?: NativeCompactionOverride
  effective: NativeCompactionConfig
}

export interface SessionGoalMaxTurnsView {
  default: number
  override?: number
  effective: number
}

export interface SessionSkillEntry {
  name: string
  description?: string
  scope: string
  source: string
  defaultEnabled: boolean
  sessionOverride?: boolean
  enabled: boolean
}

export interface SessionMCPEntry {
  name: string
  scope: string
  transport: 'local' | 'remote'
  address: string
  defaultEnabled: boolean
  sessionOverride?: boolean
  enabled: boolean
}

export interface SessionHookEntry {
  key: string
  id?: string
  name: string
  event: PresetHookEvent
  command: string
  tools?: string[]
  source: 'personal' | 'project' | 'preset'
  defaultEnabled: boolean
  sessionOverride?: boolean
  enabled: boolean
}

export interface NativeSessionSettingsView {
  sessionId: string
  project?: string
  preset?: string
  hasOverrides: boolean
  overrides: NativeSessionOverrides
  compaction: SessionCompactionView
  goalMaxAutoTurns?: SessionGoalMaxTurnsView
  skills: SessionSkillEntry[]
  mcp: SessionMCPEntry[]
  hooks: SessionHookEntry[]
}

export interface AgentPreset {
  id: string
  name: string
  description?: string
  agent: 'native'
  instructions?: string
  toolSets?: string[]
  excludeTools?: string[]
  commands?: PresetCommand[]
  hooks?: PresetHook[]
}

export interface AgentPresetEntry extends AgentPreset {
  scope: AgentPresetScope | 'builtin'
  builtIn: boolean
}

export interface AgentPresetList {
  project?: string
  presets: AgentPresetEntry[]
}

export interface ToolSetInfo {
  name: string
  description?: string
  groups?: string[]
  tools?: string[]
}

export interface ToolInfo {
  name: string
  group?: string
}

export interface ToolSetsCatalog {
  sets: ToolSetInfo[]
  groups: string[]
  tools: ToolInfo[]
}

export interface PresetLocation {
  session?: string | null
  cwd?: string
}

function presetQuery(location?: PresetLocation): string {
  if (location?.session) return `?session=${encodeURIComponent(location.session)}`
  if (location?.cwd) return `?cwd=${encodeURIComponent(location.cwd)}`
  return ''
}

export function getToolSets(signal?: AbortSignal): Promise<ToolSetsCatalog> {
  return request<ToolSetsCatalog>('/api/native/tool-sets', { signal })
}

export function listAgentPresets(location?: PresetLocation, signal?: AbortSignal): Promise<AgentPresetList> {
  return request<AgentPresetList>(`/api/agent-presets${presetQuery(location)}`, { signal })
}

export function saveAgentPreset(scope: AgentPresetScope, preset: AgentPreset, location?: PresetLocation): Promise<AgentPresetList> {
  return request<AgentPresetList>(`/api/agent-presets/${scope}/${encodeURIComponent(preset.id)}${presetQuery(location)}`, { ...json(preset), method: 'PUT' })
}

export function removeAgentPreset(scope: AgentPresetScope, id: string, location?: PresetLocation): Promise<AgentPresetList> {
  return request<AgentPresetList>(`/api/agent-presets/${scope}/${encodeURIComponent(id)}${presetQuery(location)}`, { method: 'DELETE' })
}

export function getNativeCompaction(location?: PresetLocation, signal?: AbortSignal): Promise<NativeCompactionView> {
  return request<NativeCompactionView>(`/api/native/compaction${presetQuery(location)}`, { signal })
}

export function saveNativeCompaction(scope: AgentPresetScope, override: NativeCompactionOverride, location?: PresetLocation): Promise<NativeCompactionView> {
  return request<NativeCompactionView>(`/api/native/compaction/${scope}${presetQuery(location)}`, { ...json(override), method: 'PUT' })
}

export function listNativeHooks(location?: PresetLocation, signal?: AbortSignal): Promise<NativeHookList> {
  return request<NativeHookList>(`/api/native/hooks${presetQuery(location)}`, { signal })
}

export function saveNativeHook(scope: AgentPresetScope, hook: NativeHook, location?: PresetLocation): Promise<NativeHookList> {
  return request<NativeHookList>(`/api/native/hooks/${scope}/${encodeURIComponent(hook.id)}${presetQuery(location)}`, { ...json(hook), method: 'PUT' })
}

export function removeNativeHook(scope: AgentPresetScope, id: string, location?: PresetLocation): Promise<NativeHookList> {
  return request<NativeHookList>(`/api/native/hooks/${scope}/${encodeURIComponent(id)}${presetQuery(location)}`, { method: 'DELETE' })
}

export function testNativeHook(hook: PresetHook, toolName?: string, location?: PresetLocation): Promise<NativeHookTestResult> {
  return request<NativeHookTestResult>(`/api/native/hooks/test${presetQuery(location)}`, json({ hook, toolName: toolName || undefined }))
}

export function getSessionNativeSettings(sessionId: string, signal?: AbortSignal): Promise<NativeSessionSettingsView> {
  return request<NativeSessionSettingsView>(`/api/sessions/${encodeURIComponent(sessionId)}/native-settings`, { signal })
}

export function saveSessionNativeSettings(sessionId: string, overrides: NativeSessionOverrides): Promise<NativeSessionSettingsView> {
  return request<NativeSessionSettingsView>(`/api/sessions/${encodeURIComponent(sessionId)}/native-settings`, { ...json(overrides), method: 'PUT' })
}

export function resetSessionNativeSettings(sessionId: string): Promise<NativeSessionSettingsView> {
  return request<NativeSessionSettingsView>(`/api/sessions/${encodeURIComponent(sessionId)}/native-settings`, { method: 'DELETE' })
}

export interface NativePermissionRule {
  id: number
  scope: 'personal' | 'project'
  tool: string
  resource: string
  literal: boolean
  effect: 'allow' | 'ask' | 'deny'
}

export interface NativePermissionFileChange {
  source: string
  version: string
  appliedVersion?: string
}

export interface NativePermissionRules {
  project: string
  rules: NativePermissionRule[]
  appliedFile?: NativePermissionFile
  projectFileChanged?: NativePermissionFileChange
}

export interface NativePermissionFile {
  source: string
  version: string
  rules: NativePermissionRule[]
  warnings?: string[]
}

const permissionSessionQuery = (session: string | null) => session ? `?session=${encodeURIComponent(session)}` : ''

function nativePermissionsPath(session: string | null, rule?: NativePermissionRule) {
  const item = rule?.id ? `/${rule.scope}/${rule.id}` : ''
  return `/api/native/permissions${item}${permissionSessionQuery(session)}`
}

export function listNativePermissionRules(session: string | null): Promise<NativePermissionRules> {
  return request(nativePermissionsPath(session))
}

export function saveNativePermissionRule(session: string | null, rule: NativePermissionRule): Promise<NativePermissionRules> {
  const input = json(rule)
  return request(nativePermissionsPath(session, rule), rule.id ? { ...input, method: 'PUT' } : input)
}

export function removeNativePermissionRule(session: string | null, rule: NativePermissionRule): Promise<NativePermissionRules> {
  return request(nativePermissionsPath(session, rule), { method: 'DELETE' })
}

export interface NativeWebSettings {
  enabled: boolean
  fetchEnabled: boolean
  provider: 'brave' | 'tavily' | 'searxng'
  endpoint?: string
  credentialEnv?: string
  timeoutSeconds: number
  fetchTimeoutSeconds: number
  maxResults: number
}

export function getNativeWebSettings(signal?: AbortSignal): Promise<NativeWebSettings> {
  return request<NativeWebSettings>('/api/native/web-settings', { signal })
}

export function saveNativeWebSettings(settings: NativeWebSettings): Promise<NativeWebSettings> {
  return request<NativeWebSettings>('/api/native/web-settings', { ...json(settings), method: 'PUT' })
}

export type TodoStatus = 'pending' | 'in_progress' | 'completed'

export interface TodoItem {
  content: string
  status: TodoStatus
}

export type JobStatus = 'running' | 'stopping' | 'completed' | 'killed' | 'failed'

export interface NativeJob {
  id: string
  kind: string
  label: string
  status: JobStatus
  detail?: string
  exitCode?: number
  startedAt: string
  finishedAt?: string
  outputBytes?: number
  droppedBytes?: number
}

export function cancelNativeJob(sessionId: string, jobId: string): Promise<NativeJob> {
  return request<NativeJob>(`/api/sessions/${encodeURIComponent(sessionId)}/jobs/${encodeURIComponent(jobId)}/cancel`, { method: 'POST' })
}

export interface NativeSkill {
  name: string
  description?: string
  path: string
  dir: string
  scope: 'project' | 'user'
  source: 'agents' | 'claude' | 'codex'
  bodySize: number
  enabled?: boolean
  personalEnabled?: boolean
  projectOverride?: boolean
  editable?: boolean
}

export interface NativeSkillDetail {
  skill: NativeSkill
  content: string
  body: string
}

export interface NativeSkillList {
  project: string
  skills: NativeSkill[]
  priorityOrder?: string[]
}

export function listNativeSkills(location?: PresetLocation, signal?: AbortSignal): Promise<NativeSkillList> {
  return request<NativeSkillList>(`/api/native/skills${presetQuery(location)}`, { signal })
}

export function getNativeSkill(name: string, location?: PresetLocation): Promise<NativeSkillDetail> {
  return request<NativeSkillDetail>(`/api/native/skills/${encodeURIComponent(name)}${presetQuery(location)}`)
}

export function saveNativeSkill(
  scope: 'project' | 'user',
  name: string,
  input: { description: string; body: string },
  location?: PresetLocation,
): Promise<NativeSkillDetail> {
  return request<NativeSkillDetail>(
    `/api/native/skills/${scope}/${encodeURIComponent(name)}${presetQuery(location)}`,
    { ...json(input), method: 'PUT' },
  )
}

export function deleteNativeSkill(scope: 'project' | 'user', name: string, location?: PresetLocation): Promise<void> {
  return request<void>(`/api/native/skills/${scope}/${encodeURIComponent(name)}${presetQuery(location)}`, { method: 'DELETE' })
}

export function setNativeSkillEnabled(
  name: string,
  enabled: boolean | null,
  location?: PresetLocation,
  scope?: 'personal' | 'project',
): Promise<NativeSkillList> {
  const body = scope ? { enabled, scope } : { enabled }
  return request<NativeSkillList>(
    `/api/native/skills/${encodeURIComponent(name)}/enabled${presetQuery(location)}`,
    { ...json(body), method: 'PATCH' },
  )
}

function nativePermissionProjectFilePath(session: string | null) {
  return `/api/native/permissions/project-file${permissionSessionQuery(session)}`
}

export function previewNativePermissionFile(session: string | null): Promise<NativePermissionFile> {
  return request(nativePermissionProjectFilePath(session))
}

export function applyNativePermissionFile(session: string | null, version: string): Promise<NativePermissionRules> {
  return request(nativePermissionProjectFilePath(session), { ...json({ version }), method: 'PUT' })
}

export function clearNativePermissionFile(session: string | null): Promise<NativePermissionRules> {
  return request(nativePermissionProjectFilePath(session), { method: 'DELETE' })
}

export interface MultiRunChoice {
  model: string
  effort?: string
}

export interface MultiRunMembership {
  id: string
  name: string
  cwd: string
}

export type MultiRunVariant = { prompt: string } & ({ choices: MultiRunChoice[] } | { models: string[] })

export type MultiRunInput = {
  name: string
  cwd: string
  isolate: boolean
  branch: string
  autoFusionModel?: string
  autoFusionEffort?: string
} & (MultiRunVariant | { variants: MultiRunVariant[] })

export interface MultiRunEntry {
  model: string
  effort?: string
  variant?: number
  attempt?: number
  status: 'waiting' | 'queued' | 'launched' | 'failed' | 'removed'
  sessionId?: string
  session?: Session
  error?: string
  reply?: string
  ready?: boolean
}

export interface FusionInput {
  model: string
  effort?: string
  sources: string[]
  instructions: string
}

export interface FusionEntry extends MultiRunEntry {
  id: string
  sources?: string[]
  mode?: 'answers' | 'code'
  automatic?: boolean
}

export interface MultiRun {
  id: string
  name: string
  cwd: string
  prompt: string
  prompts?: string[]
  promptImages?: string[]
  createdAt: string
  base?: string
  runs: MultiRunEntry[]
  fusions?: FusionEntry[]
  updating?: boolean
  keptSessionId?: string
  keepStatus?: 'running' | 'partial' | 'complete'
  cleanup?: { sessionId: string; title?: string; status?: 'removed' | 'archived' | 'shared' | 'gone' | 'failed'; snapshotRef?: string; error?: string }[]
}

export function listMultiRuns(): Promise<MultiRun[]> {
  return request('/api/native/multi-runs')
}

export function startMultiRun(input: MultiRunInput): Promise<MultiRun> {
  return request('/api/native/multi-runs', json(input), LONG_MS)
}

export function multiRunSource(session: string): Promise<{ groupId: string; imageCount?: number }> {
  return request(`/api/native/sessions/${encodeURIComponent(session)}/comparison`)
}

export function askAnotherModel(session: string, input: { choices: MultiRunChoice[]; isolate: boolean; branch?: string }): Promise<MultiRun> {
  return request(`/api/native/sessions/${encodeURIComponent(session)}/comparison`, json(input), LONG_MS)
}

export function getMultiRun(id: string): Promise<MultiRun> {
  return request(`/api/native/multi-runs/${encodeURIComponent(id)}`)
}

export function startFusion(id: string, input: FusionInput): Promise<FusionEntry> {
  return request(`/api/native/multi-runs/${encodeURIComponent(id)}/fusion`, json(input), LONG_MS)
}

export type MultiRunMemberAction = 'archive' | 'detach'

export function addMultiRunMember(id: string, variant: number, choice: MultiRunChoice): Promise<void> {
  return request(`/api/native/multi-runs/${encodeURIComponent(id)}/members`, json({ variant, ...choice }), LONG_MS)
}

export function changeMultiRunMember(id: string, session: string, action: MultiRunMemberAction): Promise<void> {
  return request(`/api/native/multi-runs/${encodeURIComponent(id)}/members/${encodeURIComponent(session)}`,
    { ...json({ action }), method: 'PATCH' }, LONG_MS)
}

export function keepMultiRunMember(id: string, sessionId: string): Promise<void> {
  return request(`/api/native/multi-runs/${encodeURIComponent(id)}/keep`, json({ sessionId }), LONG_MS)
}

// Unmerged is a worktree branch a fork left behind (its parent's worktree
// was removed) with commits the repository's branch `into` lacks.
export interface Unmerged {
  branch: string
  into: string
  ahead: number
  // merge is the command that merges branch into `into`.
  merge: string
}

export async function getUnmerged(id: string): Promise<Unmerged | null> {
  const body = await request<{ unmerged: Unmerged | null }>(`/api/sessions/${encodeURIComponent(id)}/unmerged`)
  return body.unmerged
}

export function getFileDiff(id: string, path: string, scope: ChangeScope = ''): Promise<{ diff: string }> {
  return request(`/api/sessions/${encodeURIComponent(id)}/changes/diff?path=${encodeURIComponent(path)}${scope ? `&scope=${scope}` : ''}`)
}

export function removeWorktree(id: string, force: boolean): Promise<Session> {
  return request<Session>(`/api/sessions/${encodeURIComponent(id)}/worktree${force ? '?force=1' : ''}`, { method: 'DELETE' }, LONG_MS)
}

// ExternalSession is a conversation the agent recorded on its own (started
// in a terminal or another client) that can be opened here.
export interface ExternalSession {
  agent: AgentKind
  nativeId: string
  cwd: string
  title?: string
  updatedAt?: string
}

export function listHistory(): Promise<ExternalSession[]> {
  return request<ExternalSession[]>('/api/history')
}

export function importHistory(agent: AgentKind, nativeId: string): Promise<Session> {
  return request<Session>('/api/history/import', json({ agent, nativeId }), SLOW_MS)
}

export function setPinned(id: string, pinned: boolean): Promise<Session> {
  return request<Session>(`/api/sessions/${encodeURIComponent(id)}/pin`, json({ pinned }))
}

export interface WorkspaceEntry {
  name: string
  path: string
  kind: 'dir' | 'file' | 'other'
  size?: number
  modifiedAt?: string
  preview?: 'markdown' | 'code' | 'image' | 'pdf' | 'html' | 'office' | 'binary'
}

export interface WorkspaceList {
  path: string
  entries: WorkspaceEntry[]
  truncated: boolean
}

export function listWorkspaceFiles(id: string, path = '', hidden = false, signal?: AbortSignal): Promise<WorkspaceList> {
  const qs = new URLSearchParams()
  if (path) qs.set('path', path)
  if (hidden) qs.set('hidden', '1')
  const suffix = qs.toString()
  return request<WorkspaceList>(`/api/sessions/${encodeURIComponent(id)}/files${suffix ? '?' + suffix : ''}`, { signal })
}

export interface OfficeCapabilities {
  available: boolean
  version?: string
}

export function getOfficeCapabilities(signal?: AbortSignal): Promise<OfficeCapabilities> {
  return request<OfficeCapabilities>('/api/office/capabilities', { signal })
}

export interface TrajectoryUsage {
  inputTokens?: number
  outputTokens?: number
  totalTokens?: number
  costUsd?: number
  source?: string
  reported: boolean
}

export interface TrajectoryRecord {
  id: string
  kind: string
  name?: string
  status?: string
  parentId?: string
  agentId?: string
  startedAt?: string
  endedAt?: string
  durationMs?: number
  ttftMs?: number
  waitedMs?: number
  input?: string
  inputTruncated?: boolean
  output?: string
  outputTruncated?: boolean
  outputBytes?: number
  exitCode?: number
  path?: string
  diff?: string
  diffTruncated?: boolean
}

export interface TrajectoryTurn {
  key: string
  number: number
  startedAt?: string
  endedAt?: string
  durationMs?: number
  status: string
  result?: { isError?: boolean; stopped?: boolean; error?: string; interruptionReason?: string }
  usage: TrajectoryUsage
  records: TrajectoryRecord[]
  truncated?: boolean
}

export interface TrajectoryPage {
  turns: TrajectoryTurn[]
  before: number
  hasMore: boolean
  lastSeq: number
}

export function getTrajectory(id: string, before?: number, limit = 5, signal?: AbortSignal): Promise<TrajectoryPage> {
  const qs = new URLSearchParams({ limit: String(limit) })
  if (before && before > 0) qs.set('before', String(before))
  return request<TrajectoryPage>(`/api/sessions/${encodeURIComponent(id)}/trajectory?${qs}`, { signal })
}

export type FeedbackRating = '' | 'up' | 'down'

export interface FeedbackEntry {
  target: 'message' | 'session'
  itemId?: string
  rating?: FeedbackRating
  note?: string
  createdAt: string
  updatedAt: string
}

export interface FeedbackBundle {
  messages: FeedbackEntry[]
  session?: FeedbackEntry
}

export function getFeedback(id: string): Promise<FeedbackBundle> {
  return request<FeedbackBundle>(`/api/sessions/${encodeURIComponent(id)}/feedback`)
}

export function putMessageFeedback(id: string, itemId: string, rating: 'up' | 'down', note = ''): Promise<FeedbackEntry> {
  return request<FeedbackEntry>(`/api/sessions/${encodeURIComponent(id)}/feedback/messages/${encodeURIComponent(itemId)}`, {
    ...json({ rating, note }),
    method: 'PUT',
  })
}

export function deleteMessageFeedback(id: string, itemId: string): Promise<void> {
  return request<void>(`/api/sessions/${encodeURIComponent(id)}/feedback/messages/${encodeURIComponent(itemId)}`, {
    method: 'DELETE',
  })
}

export function putSessionFeedback(id: string, rating: FeedbackRating, note = ''): Promise<FeedbackEntry> {
  return request<FeedbackEntry>(`/api/sessions/${encodeURIComponent(id)}/feedback`, {
    ...json({ rating, note }),
    method: 'PUT',
  })
}

export function deleteSessionFeedback(id: string): Promise<void> {
  return request<void>(`/api/sessions/${encodeURIComponent(id)}/feedback`, {
    method: 'DELETE',
  })
}

export interface NativeModelProfile {
  id: string
  name: string
  model: string
  effort?: string
  stepLimit?: number
  preferred?: boolean
}

export interface NativeModelDefault {
  project?: string
  model?: string
  effort?: string
  stepLimit?: number
}

export interface NativeModelSettingsPayload {
  profiles: NativeModelProfile[]
  personal: NativeModelDefault
  project?: NativeModelDefault
  projectRoot?: string
}

export function getNativeModelSettings(sessionId?: string, signal?: AbortSignal): Promise<NativeModelSettingsPayload> {
  const qs = sessionId ? `?${new URLSearchParams({ session: sessionId })}` : ''
  return request<NativeModelSettingsPayload>(`/api/settings/native/models${qs}`, { signal })
}

export function saveNativeModelProfile(profile: NativeModelProfile): Promise<NativeModelProfile> {
  return request<NativeModelProfile>(`/api/settings/native/profiles/${encodeURIComponent(profile.id)}`, {
    ...json(profile),
    method: 'PUT',
  })
}

export function deleteNativeModelProfile(id: string): Promise<void> {
  return request<void>(`/api/settings/native/profiles/${encodeURIComponent(id)}`, { method: 'DELETE' })
}

export function saveNativeModelDefault(scope: 'personal' | 'project', def: NativeModelDefault, sessionId?: string): Promise<NativeModelDefault> {
  const qs = sessionId ? `?${new URLSearchParams({ session: sessionId })}` : ''
  return request<NativeModelDefault>(`/api/settings/native/defaults/${scope}${qs}`, {
    ...json(def),
    method: 'PUT',
  })
}

export function applyNativeSessionProfile(sessionId: string, body: { profileId?: string; model?: string; effort?: string; stepLimit?: number }): Promise<Session> {
  return request<Session>(`/api/sessions/${encodeURIComponent(sessionId)}/profile`, json(body))
}

export interface NativeCodexGatewayStatus {
  baseUrl?: string
  importBaseUrl?: string
  unreadable?: boolean
}

export interface NativeCredentialState {
  openrouter: {
    configured: boolean
    source: 'managed' | 'file' | 'env' | 'none'
    managed: boolean
    canImport: boolean
  }
  codex: {
    configured: boolean
    source: 'managed' | 'none'
  }
  codexGateway?: NativeCodexGatewayStatus
}

export function getNativeCredentials(signal?: AbortSignal): Promise<NativeCredentialState> {
  return request<NativeCredentialState>('/api/settings/native/credentials', { signal })
}

export function saveOpenRouterCredential(key: string): Promise<NativeCredentialState> {
  return request<NativeCredentialState>('/api/settings/native/credentials/openrouter', {
    ...json({ key }),
    method: 'PUT',
  })
}

export function clearOpenRouterCredential(): Promise<NativeCredentialState> {
  return request<NativeCredentialState>('/api/settings/native/credentials/openrouter', {
    method: 'DELETE',
  })
}

export function importOpenRouterCredential(): Promise<NativeCredentialState> {
  return request<NativeCredentialState>('/api/settings/native/credentials/openrouter/import', {
    method: 'POST',
  })
}

export function disconnectCodexCredential(): Promise<NativeCredentialState> {
  return request<NativeCredentialState>('/api/settings/native/credentials/codex', {
    method: 'DELETE',
  })
}

const nativeCodexGatewayPath = '/api/settings/native/credentials/codex/gateway'

export function saveNativeCodexGateway(baseUrl: string, token: string): Promise<NativeCredentialState> {
  return request<NativeCredentialState>(nativeCodexGatewayPath, { ...json({ baseUrl, token }), method: 'PUT' })
}

export function importNativeCodexGateway(baseUrl: string): Promise<NativeCredentialState> {
  return request<NativeCredentialState>(`${nativeCodexGatewayPath}/import`, json({ baseUrl }))
}

export function clearNativeCodexGateway(): Promise<NativeCredentialState> {
  return request<NativeCredentialState>(nativeCodexGatewayPath, { method: 'DELETE' })
}

export interface DevPreviewTarget {
  id: string
  sessionId: string
  host: string
  port: number
  path: string
  inspector: boolean
  nonce: string
  proxyUrl: string
  createdAt: string
}

export function getDevPreview(sessionId: string): Promise<{ target: DevPreviewTarget | null }> {
  return request(`/api/sessions/${encodeURIComponent(sessionId)}/dev-preview`)
}

export function setDevPreview(
  sessionId: string,
  input: { host?: string; port: number; path?: string; inspector?: boolean },
): Promise<{ target: DevPreviewTarget }> {
  return request(`/api/sessions/${encodeURIComponent(sessionId)}/dev-preview`, json(input))
}

export function deleteDevPreview(sessionId: string): Promise<void> {
  return request(`/api/sessions/${encodeURIComponent(sessionId)}/dev-preview`, { method: 'DELETE' })
}

export interface AgentPage {
  id: string
  sessionId: string
  turnId?: string
  requestId?: string
  title: string
  kind: 'html' | 'form'
  body: string
  schema?: unknown
  waitForResponse: boolean
  status: 'open' | 'submitted' | 'dismissed'
  response?: unknown
  createdAt: string
  answeredAt?: string
}

export function listAgentPages(sessionId: string): Promise<{ pages: AgentPage[] }> {
  return request(`/api/sessions/${encodeURIComponent(sessionId)}/pages`)
}

export function respondAgentPage(
  sessionId: string,
  pageId: string,
  action: 'submit' | 'dismiss',
  response?: unknown,
): Promise<{ page: AgentPage }> {
  return request(
    `/api/sessions/${encodeURIComponent(sessionId)}/pages/${encodeURIComponent(pageId)}/respond`,
    json({ action, response }),
  )
}
