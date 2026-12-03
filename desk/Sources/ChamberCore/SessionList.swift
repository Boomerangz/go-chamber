import ChamberWire
import Foundation

/// A session with the subagent sessions started under it.
public struct SessionNode: Equatable, Sendable {
    public var session: SessionSnapshot
    public var children: [SessionNode]

    public init(session: SessionSnapshot, children: [SessionNode] = []) {
        self.session = session
        self.children = children
    }

    func contains(_ id: SessionID) -> Bool {
        session.id == id || children.contains { $0.contains(id) }
    }
}

/// The sessions of one project folder, as the sidebar shows them.
public struct SessionGroup: Equatable, Sendable {
    public var cwd: String
    public var name: String
    /// Top-level sessions, newest first, with nested children.
    public var nodes: [SessionNode]
    public var running: Bool
    /// The latest activity in the group; nil when no session has a time.
    public var activeAt: Date?

    public var count: Int { nodes.count }

    /// How much of a group the sidebar shows.
    public enum Mode: Sendable {
        case collapsed, recent, all
    }

    /// Picks the sessions shown for a mode. The open session always stays
    /// visible, so the sidebar never hides where you are.
    public func visible(mode: Mode, recent: Int, activeID: SessionID?) -> (shown: [SessionNode], hidden: Int) {
        if mode == .all { return (nodes, 0) }
        let limit = mode == .collapsed ? 0 : recent
        let shown = nodes.enumerated().filter { index, node in
            index < limit || activeID.map(node.contains) == true
        }.map(\.element)
        return (shown, nodes.count - shown.count)
    }
}

/// A folder a session can be started in.
public struct Project: Equatable, Sendable {
    public var cwd: String
    public var name: String

    public init(cwd: String, name: String) {
        self.cwd = cwd
        self.name = name
    }
}

/// The rules that turn the server's flat list of sessions into the sidebar.
public enum SessionList {
    /// Nests sessions by parent, preserving order. A session whose parent is
    /// unknown becomes a root.
    public static func tree(_ sessions: [SessionSnapshot]) -> [SessionNode] {
        let known = Set(sessions.map(\.id))
        var children: [SessionID: [SessionSnapshot]] = [:]
        var roots: [SessionSnapshot] = []
        for session in sessions {
            if let parent = session.parentId, known.contains(parent) {
                children[parent, default: []].append(session)
            } else {
                roots.append(session)
            }
        }
        // Sessions in a parent cycle hang under no root and are left out.
        func node(_ session: SessionSnapshot) -> SessionNode {
            SessionNode(session: session, children: (children[session.id] ?? []).map(node))
        }
        return roots.map(node)
    }

    /// The archived sessions and the subagents below them: they leave the
    /// list together.
    public static func shelvedIDs(_ sessions: [SessionSnapshot]) -> Set<SessionID> {
        let byID = index(sessions)
        var out: Set<SessionID> = []
        for session in sessions {
            // Walk up the parents; the bound guards against a malformed cycle.
            var at: SessionSnapshot? = session
            for _ in 0..<sessions.count {
                guard let current = at else { break }
                if current.archivedAt != nil {
                    out.insert(session.id)
                    break
                }
                at = current.parentId.flatMap { byID[$0] }
            }
        }
        return out
    }

    /// The archived sessions, most recently archived first, with their
    /// subagents nested.
    public static func archived(_ sessions: [SessionSnapshot], query: String = "") -> [SessionNode] {
        let shelved = shelvedIDs(sessions)
        let all = tree(sessions.filter { shelved.contains($0.id) })
            .stableSorted { stamp($0.session.archivedAt) > stamp($1.session.archivedAt) }
        return matching(all, query: query)
    }

    /// Groups the listed (not archived) sessions by project folder. Groups
    /// and sessions are ordered by last activity, newest first; subagent
    /// sessions stay nested under their parent. With a query, only what it
    /// finds is grouped, each in the project it has in the whole list.
    public static func groups(_ sessions: [SessionSnapshot], query: String = "") -> [SessionGroup] {
        let shelved = shelvedIDs(sessions)
        let wanted = found(sessions, query: query)
        let project = projectFinder(sessions)
        var order: [String] = []
        var byFolder: [String: [SessionSnapshot]] = [:]
        for session in sessions where !shelved.contains(session.id) && wanted?.contains(session.id) != false {
            let key = project(session)
            if byFolder[key] == nil { order.append(key) }
            byFolder[key, default: []].append(session)
        }
        let names = folderNames(order)
        let groups = order.map { cwd in
            let list = byFolder[cwd] ?? []
            let latest = list.map(activity).max() ?? 0
            return SessionGroup(
                cwd: cwd,
                name: names[cwd] ?? basename(cwd),
                nodes: tree(list).stableSorted { activity($0.session) > activity($1.session) },
                running: list.contains { $0.status == .running },
                activeAt: latest > 0 ? Date(timeIntervalSince1970: latest) : nil)
        }
        return groups.stableSorted { stamp($0.activeAt) > stamp($1.activeAt) }
    }

    /// Gives each folder a short name: its last part, or its last two parts
    /// when another folder has the same last part ("app/web", "site/web").
    public static func folderNames(_ cwds: [String]) -> [String: String] {
        let unique = Set(cwds)
        var count: [String: Int] = [:]
        for cwd in unique { count[basename(cwd), default: 0] += 1 }
        var names: [String: String] = [:]
        for cwd in unique {
            let parts = cwd.split(separator: "/")
            let name = basename(cwd)
            names[cwd] =
                count[name, default: 0] >= 2 && parts.count >= 2 ? parts.suffix(2).joined(separator: "/") : name
        }
        return names
    }

    /// The folders sessions were last started in, newest first: archived
    /// sessions count (their project is still recent), and a worktree counts
    /// as its repository. A folder that is gone is left out.
    public static func recentProjects(_ sessions: [SessionSnapshot], limit: Int) -> [Project] {
        let folder = startFolderFinder(sessions)
        let gone = goneFolders(sessions)
        var order: [String] = []
        var latest: [String: TimeInterval] = [:]
        for session in sessions where session.parentId == nil {
            let cwd = folder(session)
            if gone.contains(cwd) { continue }
            if latest[cwd] == nil { order.append(cwd) }
            latest[cwd] = max(latest[cwd] ?? 0, activity(session))
        }
        let cwds = order.stableSorted { latest[$0, default: 0] > latest[$1, default: 0] }.prefix(limit)
        let names = folderNames(Array(cwds))
        return cwds.map { Project(cwd: $0, name: names[$0] ?? basename($0)) }
    }

    /// The start folders the server found missing when it last listed the
    /// sessions. A worktree's own folder going says nothing of its
    /// repository, which is where a session would start.
    public static func goneFolders(_ sessions: [SessionSnapshot]) -> Set<String> {
        let start = startFolderFinder(sessions)
        return Set(sessions.filter { $0.folderGone == true && start($0) == $0.cwd }.map(\.cwd))
    }

    /// The sessions a query finds by their own words, and those above each:
    /// a subagent found stays under its parent. nil when nothing is looked
    /// for.
    static func found(_ sessions: [SessionSnapshot], query: String) -> Set<SessionID>? {
        if query.trimmingCharacters(in: .whitespaces).isEmpty { return nil }
        let byID = index(sessions)
        var out: Set<SessionID> = []
        for session in sessions where matches(session, query: query) {
            // What is above a session already kept is kept too; that also
            // ends the walk in a malformed cycle.
            var at: SessionSnapshot? = session
            while let current = at, out.insert(current.id).inserted {
                at = current.parentId.flatMap { byID[$0] }
            }
        }
        return out
    }

    /// Keeps the nodes that match a query, or hold a child that does, so a
    /// matching subagent stays under its parent.
    public static func matching(_ nodes: [SessionNode], query: String) -> [SessionNode] {
        if query.trimmingCharacters(in: .whitespaces).isEmpty { return nodes }
        return nodes.compactMap { node in
            let children = matching(node.children, query: query)
            guard matches(node.session, query: query) || !children.isEmpty else { return nil }
            return SessionNode(session: node.session, children: children)
        }
    }

    /// The client-side part of session search: title, folder, agent and
    /// branch. Content search happens on the server.
    public static func matches(_ session: SessionSnapshot, query: String) -> Bool {
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        if q.isEmpty { return true }
        let fields = [session.title ?? "", session.cwd, session.agent.rawValue, session.worktree?.branch ?? ""]
        return fields.contains { $0.lowercased().contains(q) }
    }

    /// The session a step down (1) or up (-1) the list leads to. The list
    /// ends at its ends; from a session it does not show, or from none, a
    /// step starts at the end it comes from.
    public static func step(from current: SessionID?, in list: [SessionID], by step: Int) -> SessionID? {
        guard let current, let at = list.firstIndex(of: current) else { return step > 0 ? list.first : list.last }
        return list[min(list.count - 1, max(0, at + step))]
    }

    /// The next of the sessions that wait for the owner, after the open
    /// one and round the list of them.
    public static func nextWaiting(after current: SessionID?, among waiting: [SessionID]) -> SessionID? {
        guard !waiting.isEmpty else { return nil }
        let at = current.flatMap { waiting.firstIndex(of: $0) } ?? -1
        return waiting[(at + 1) % waiting.count]
    }

    /// The name shown for a session: its title (the first message by
    /// default) or a placeholder before anything was sent.
    public static func title(of session: SessionSnapshot) -> String {
        if let title = session.title, !title.isEmpty { return title }
        return "New \(agentName(session.agent)) session"
    }

    public static func agentName(_ agent: AgentKind) -> String {
        switch agent {
        case .claude: "Claude"
        case .codex: "Codex"
        case .opencode: "OpenCode"
        case .native: "Native"
        case .unknown(let name): name
        }
    }

    // MARK: - Internals

    /// Finds the project folder a session belongs to: a session in a worktree
    /// (and the subagents under it) belongs to the worktree's repository.
    static func projectFinder(_ sessions: [SessionSnapshot]) -> (SessionSnapshot) -> String {
        let byID = index(sessions)
        return { session in
            var top = session
            for _ in 0..<sessions.count {
                guard let parent = top.parentId.flatMap({ byID[$0] }) else { break }
                top = parent
            }
            return top.worktree?.repo ?? session.worktree?.repo ?? session.cwd
        }
    }

    /// The folder a new session would start in for one like the given: a
    /// worktree's repository (a worktree of a worktree isn't wanted), and the
    /// repository too for a session left in a worktree folder since removed.
    static func startFolderFinder(_ sessions: [SessionSnapshot]) -> (SessionSnapshot) -> String {
        var removed: [String: String] = [:]
        for session in sessions {
            if let worktree = session.worktree, worktree.removed == true { removed[worktree.path] = worktree.repo }
        }
        return { $0.worktree?.repo ?? removed[$0.cwd] ?? $0.cwd }
    }

    private static func index(_ sessions: [SessionSnapshot]) -> [SessionID: SessionSnapshot] {
        Dictionary(sessions.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
    }

    static func activity(_ session: SessionSnapshot) -> TimeInterval {
        let active = stamp(session.activeAt)
        return active > 0 ? active : stamp(session.createdAt)
    }
}

/// Seconds since 1970, or 0 for no time: Go's zero time and anything else
/// before 2000 is a field the server never set.
func stamp(_ date: Date?) -> TimeInterval {
    guard let date, date.timeIntervalSince1970 >= 946_684_800 else { return 0 }
    return date.timeIntervalSince1970
}

func basename(_ path: String) -> String {
    path.split(separator: "/").last.map(String.init) ?? path
}

extension Sequence {
    /// Sorts keeping the order of elements that compare equal, which the
    /// standard sort does not promise.
    func stableSorted(by areInIncreasingOrder: (Element, Element) -> Bool) -> [Element] {
        enumerated().sorted { a, b in
            if areInIncreasingOrder(a.element, b.element) { return true }
            if areInIncreasingOrder(b.element, a.element) { return false }
            return a.offset < b.offset
        }.map(\.element)
    }
}
