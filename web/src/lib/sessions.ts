import type { AgentKind, MultiRunMembership, Session } from './api'
import { sessionFailed } from './status'
import { isUnseen } from './visits'
import { basename } from './format'
import { sessionTree, type SessionNode } from './tree'

// GroupMode is how much of a project group the sidebar shows.
export type GroupMode = 'collapsed' | 'recent' | 'all'
export const CHATS_GROUP = ':chats'

export interface SessionGroup {
  cwd: string
  name: string
  // nodes are top-level sessions, newest first, with nested children.
  nodes: ProjectSessionNode[]
  count: number
  running: boolean
  activeAt: number
}

export type ProjectSessionNode = SessionNode & {
  multiRun?: MultiRunMembership & { members: number; pinned: boolean }
}

function stamp(iso: string | undefined): number {
  if (!iso) return 0
  const t = Date.parse(iso)
  return Number.isNaN(t) || new Date(t).getUTCFullYear() < 2000 ? 0 : t
}

const activity = (s: Session) => stamp(s.activeAt) || stamp(s.createdAt)

// shelvedIds are the archived sessions and the subagents below them: they
// leave the list together.
export function shelvedIds(sessions: Session[]): Set<string> {
  const byId = new Map(sessions.map((s) => [s.id, s]))
  const out = new Set<string>()
  for (const s of sessions) {
    // Walk up the parents; the bound guards against a malformed cycle.
    let at: Session | undefined = s
    for (let depth = 0; at && depth < sessions.length; depth++) {
      if (at.archivedAt) {
        out.add(s.id)
        break
      }
      at = at.parentId ? byId.get(at.parentId) : undefined
    }
  }
  return out
}

// archivedSessions are the archived sessions, most recently archived first,
// with their subagents nested.
export function archivedSessions(sessions: Session[]): SessionNode[] {
  const shelved = shelvedIds(sessions)
  return sessionTree(sessions.filter((s) => shelved.has(s.id))).sort((a, b) =>
    (b.session.archivedAt ?? '').localeCompare(a.session.archivedAt ?? ''),
  )
}

// projectOf finds the project folder a session belongs to: a session in a
// worktree (and the subagents under it) belongs to the worktree's repository.
export function projectOf(sessions: Session[], runFolders?: ReadonlyMap<string, string>): (s: Session) => string {
  const byId = new Map(sessions.map((s) => [s.id, s]))
  return (s) => {
    let top = s
    for (let depth = 0; top.parentId && depth < sessions.length; depth++) {
      const parent = byId.get(top.parentId)
      if (!parent) break
      top = parent
    }
    const comparison = top.multiRun && runFolders?.get(top.multiRun.id)
    return comparison ?? top.worktree?.repo ?? s.worktree?.repo ?? s.cwd
  }
}

// startFolder is the folder a new session would start in for one like s:
// a worktree's repository (a worktree of a worktree isn't wanted), and the
// repository too for any session left in a worktree folder since removed.
export function startFolder(sessions: Session[]): (s: Session) => string {
  const removed = new Map<string, string>()
  for (const s of sessions) if (s.worktree?.removed) removed.set(s.worktree.path, s.worktree.repo)
  return (s) => s.worktree?.repo ?? removed.get(s.cwd) ?? s.cwd
}

// goneFolders are the start folders the server found missing when it last
// listed the sessions. A worktree's own folder going says nothing of its
// repository, which is where it would start.
export function goneFolders(sessions: Session[]): Set<string> {
  const start = startFolder(sessions)
  const out = new Set<string>()
  for (const s of sessions) if (s.folderGone && start(s) === s.cwd) out.add(s.cwd)
  return out
}

// recentProjects are the folders sessions were last started in, newest
// first: archived sessions count (their project is still recent), and a
// worktree counts as its repository. A folder that is gone is left out.
export function recentProjects(sessions: Session[], limit: number): { cwd: string; name: string }[] {
  const latest = new Map<string, number>()
  const folder = startFolder(sessions)
  const gone = goneFolders(sessions)
  for (const s of sessions) {
    if (s.parentId || s.chatWorkspace) continue
    const cwd = folder(s)
    if (gone.has(cwd)) continue
    latest.set(cwd, Math.max(latest.get(cwd) ?? 0, activity(s)))
  }
  const cwds = [...latest].sort((a, b) => b[1] - a[1]).slice(0, limit).map(([cwd]) => cwd)
  const names = folderNames(cwds)
  return cwds.map((cwd) => ({ cwd, name: names.get(cwd) ?? basename(cwd) }))
}

// matchingTree keeps the nodes that match a query, or hold a child that
// does, so a matching subagent stays under its parent.
export function matchingTree(nodes: SessionNode[], query: string): SessionNode[] {
  if (!query.trim()) return nodes
  const out: SessionNode[] = []
  for (const n of nodes) {
    const children = matchingTree(n.children, query)
    if (matchesQuery(n.session, query) || children.length > 0) out.push({ ...n, children })
  }
  return out
}

// groupSessions groups the listed (not archived) sessions by working
// folder. Groups and sessions are ordered by last activity, newest first;
// subagent sessions stay nested under their parent.
export function groupSessions(sessions: Session[], collapseRuns = false): SessionGroup[] {
  const shelved = shelvedIds(sessions)
  const runFolders = collapseRuns ? comparisonFolders(sessions, shelved) : undefined
  const project = projectOf(sessions, runFolders)
  const byCwd = new Map<string, Session[]>()
  for (const s of sessions) {
    if (shelved.has(s.id)) continue
    const key = s.chatWorkspace ? CHATS_GROUP : project(s)
    const list = byCwd.get(key) ?? []
    list.push(s)
    byCwd.set(key, list)
  }
  const groups: SessionGroup[] = []
  for (const [cwd, list] of byCwd) {
    const tree = sessionTree(list).sort((a, b) => activity(b.session) - activity(a.session))
    const nodes = runFolders?.size ? collapseComparisons(tree, runFolders) : tree
    groups.push({
      cwd,
      name: cwd === CHATS_GROUP ? 'Chats' : basename(cwd),
      nodes,
      count: nodes.length,
      running: list.some((s) => s.status === 'running'),
      activeAt: Math.max(...list.map(activity)),
    })
  }
  return disambiguate(groups).sort((a, b) => Number(b.cwd === CHATS_GROUP) - Number(a.cwd === CHATS_GROUP) || b.activeAt - a.activeAt)
}

function comparisonFolders(sessions: Session[], shelved: Set<string>): Map<string, string> {
  const counts = new Map<string, { folder: string; count: number; priority: number }>()
  for (const s of sessions) {
    if (!s.multiRun || s.agent !== 'native' || s.parentId || shelved.has(s.id)) continue
    const folder = s.worktree?.repo ?? s.cwd
    const priority = s.worktree?.path === s.multiRun.cwd ? 2 : folder === s.multiRun.cwd ? 1 : 0
    const prior = counts.get(s.multiRun.id)
    if (!prior) counts.set(s.multiRun.id, { folder, count: 1, priority })
    else {
      prior.count++
      if (priority > prior.priority) {
        prior.folder = folder
        prior.priority = priority
      }
    }
  }
  return new Map([...counts].filter(([, row]) => row.count >= 2).map(([id, row]) => [id, row.folder]))
}

function collapseComparisons(nodes: SessionNode[], runFolders: ReadonlyMap<string, string>): ProjectSessionNode[] {
  const members = new Map<string, SessionNode[]>()
  for (const node of nodes) {
    const run = node.session.multiRun
    if (!run || node.session.agent !== 'native' || node.session.parentId || !runFolders.has(run.id)) continue
    const known = members.get(run.id)
    if (known) known.push(node)
    else members.set(run.id, [node])
  }
  return nodes.flatMap((node): ProjectSessionNode[] => {
    const run = node.session.multiRun
    const lanes = run && members.get(run.id)
    if (!run || !lanes) return [node]
    if (!lanes.includes(node)) return [node]
    if (lanes[0] !== node) return []
    return [{
      session: node.session,
      children: [...node.children, ...lanes.slice(1)],
      multiRun: { ...run, members: lanes.length, pinned: lanes.some((lane) => lane.session.pinned) },
    }]
  })
}

// disambiguate names groups that share a folder name by their parent too
// ("app/web", "site/web"), so two projects never look the same.
function disambiguate(groups: SessionGroup[]): SessionGroup[] {
  const names = folderNames(groups.map((g) => g.cwd))
  for (const g of groups) if (g.cwd !== CHATS_GROUP) g.name = names.get(g.cwd) ?? g.name
  return groups
}

// folderNames gives each folder a short name: its last part, or its last
// two parts when another folder has the same last part.
export function folderNames(cwds: string[]): Map<string, string> {
  const unique = [...new Set(cwds)]
  const count = new Map<string, number>()
  for (const cwd of unique) count.set(basename(cwd), (count.get(basename(cwd)) ?? 0) + 1)
  const names = new Map<string, string>()
  for (const cwd of unique) {
    const parts = cwd.split('/').filter(Boolean)
    const name = basename(cwd)
    names.set(cwd, (count.get(name) ?? 0) >= 2 && parts.length >= 2 ? parts.slice(-2).join('/') : name)
  }
  return names
}

export function containsSession(node: SessionNode, id: string): boolean {
  return node.session.id === id || node.children.some((c) => containsSession(c, id))
}

// visibleInGroup picks the sessions shown for a group mode. The open
// session always stays visible so the sidebar never hides where you are.
export function visibleInGroup(
  group: SessionGroup,
  mode: GroupMode,
  recent: number,
  activeId: string | null,
  waiting?: ReadonlyMap<string, number>,
): { shown: ProjectSessionNode[]; hidden: number } {
  if (mode === 'all') return { shown: group.nodes, hidden: 0 }
  const limit = mode === 'collapsed' ? 0 : recent
  const shown = group.nodes.filter((n, i) => i < limit || needsAttentionIn(n, activeId, waiting))
  return { shown, hidden: group.nodes.length - shown.length }
}

function needsAttentionIn(node: SessionNode, activeId: string | null, waiting?: ReadonlyMap<string, number>): boolean {
  const s = node.session
  return s.id === activeId || s.status === 'running' || s.status === 'interrupted' ||
    !!s.backgroundTasks || s.goal?.status === 'active' || (waiting?.get(s.id) ?? 0) > 0 || sessionFailed(s) ||
    isUnseen(s) || node.children.some((child) => needsAttentionIn(child, activeId, waiting))
}

export type Bucket = 'Today' | 'Yesterday' | 'This week' | 'This month' | 'Older'

// bucketOf places an activity time into a coarse bucket for dividers.
export function bucketOf(iso: string | undefined, now: Date = new Date()): Bucket {
  const t = stamp(iso)
  if (!t) return 'Older'
  const day = new Date(now)
  day.setHours(0, 0, 0, 0)
  const start = day.getTime()
  const DAY = 86_400_000
  if (t >= start) return 'Today'
  if (t >= start - DAY) return 'Yesterday'
  if (t >= start - 6 * DAY) return 'This week'
  if (t >= start - 30 * DAY) return 'This month'
  return 'Older'
}

export function relativeTime(iso: string | undefined, now: Date = new Date()): string {
  const t = stamp(iso)
  if (!t) return ''
  const mins = Math.floor((now.getTime() - t) / 60_000)
  if (mins < 1) return 'just now'
  if (mins < 60) return `${mins}m ago`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours}h ago`
  const days = Math.floor(hours / 24)
  if (days < 7) return `${days}d ago`
  const date = new Date(t)
  const sameYear = date.getFullYear() === now.getFullYear()
  return date.toLocaleDateString(undefined, sameYear ? { month: 'short', day: 'numeric' } : { month: 'short', day: 'numeric', year: 'numeric' })
}

// matchesQuery is the client-side part of session search: title, folder
// and agent. Content search happens on the server.
export function matchesQuery(session: Session, query: string): boolean {
  const q = query.trim().toLowerCase()
  if (!q) return true
  return [session.title ?? '', session.cwd, session.agent, session.worktree?.branch ?? ''].some((v) => v.toLowerCase().includes(q))
}

export const agentName: Record<AgentKind, string> = { claude: 'Claude', codex: 'Codex', opencode: 'OpenCode', native: 'Native' }

// sessionTitle is the name shown for a session: its title (the first
// message by default) or a placeholder before anything was sent.
export function sessionTitle(s: Session): string {
  return s.title || `New ${agentName[s.agent]} session`
}

export interface SnippetPart {
  text: string
  match: boolean
}

// snippetParts splits a search snippet into plain and matched text; the
// server marks matches with [[ and ]].
export function snippetParts(snippet: string): SnippetPart[] {
  const parts: SnippetPart[] = []
  const re = /\[\[(.*?)\]\]/g
  let last = 0
  for (let m = re.exec(snippet); m; m = re.exec(snippet)) {
    if (m.index > last) parts.push({ text: snippet.slice(last, m.index), match: false })
    parts.push({ text: m[1], match: true })
    last = m.index + m[0].length
  }
  if (last < snippet.length) parts.push({ text: snippet.slice(last), match: false })
  return parts
}
