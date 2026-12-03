import ChamberWire
import Foundation

/// A project's heading in the sidebar.
public struct ProjectLine: Equatable, Sendable {
    public var cwd: String
    public var name: String
    public var count: Int
    /// A session in it is running.
    public var running: Bool
    /// Finished turns nobody looked at, subagents included.
    public var unseen: Int
    /// What waits for the owner, subagents included.
    public var waiting: Int
    public var mode: SessionGroup.Mode
}

/// One session in the sidebar.
public struct SessionLine: Equatable, Sendable, Identifiable {
    public var session: SessionSnapshot
    /// 0 for a session, 1 for its subagent, and so on.
    public var depth: Int
    public var status: ShownStatus
    /// What waits for the owner in this session itself.
    public var waiting: Int
    public var unseen: Bool
    /// The window shows this session.
    public var active: Bool
    /// How long ago it was last active, in a few characters; of a session
    /// put away, how long ago that was.
    public var age: String
    /// It lies in the archive.
    public var archived = false

    public var id: SessionID { session.id }
    public var title: String { SessionList.title(of: session) }

    /// The branch of a worktree session. The prefix go-chamber gives its own
    /// branches says nothing in a list of them.
    public var branch: String? {
        guard let branch = session.worktree?.branch else { return nil }
        return branch.hasPrefix("chamber/") ? String(branch.dropFirst("chamber/".count)) : branch
    }
}

/// The fold the sessions put away lie under.
public struct ArchivedLine: Equatable, Sendable {
    /// The sessions put away, not counting the subagents that went along.
    public var count: Int
    /// What waits for the owner inside, subagents included.
    public var waiting: Int
    public var open: Bool

    public init(count: Int, waiting: Int, open: Bool) {
        self.count = count
        self.waiting = waiting
        self.open = open
    }
}

/// A line of the sidebar, top to bottom.
public enum SidebarRow: Equatable, Sendable, Identifiable {
    case pinnedHeading
    case project(ProjectLine)
    /// A divider by age inside a project shown whole.
    case bucket(cwd: String, ActivityBucket)
    case session(SessionLine)
    /// The fold under a project: hidden older sessions to show, or, with
    /// none hidden, the way back to the latest few.
    case more(cwd: String, hidden: Int)
    /// The fold at the foot of the list.
    case archivedHeading(ArchivedLine)
    /// What the list says of its search.
    case note(SearchNote)
    /// The heading over the sessions found by what was said in them.
    case messagesHeading
    case messageHit(MessageHitLine)

    public var id: String {
        switch self {
        case .pinnedHeading: "pinned"
        case .project(let line): "project:\(line.cwd)"
        case .bucket(let cwd, let bucket): "bucket:\(bucket.label):\(cwd)"
        case .session(let line): "session:\(line.id)"
        case .more(let cwd, _): "more:\(cwd)"
        case .archivedHeading: "archived"
        case .note: "note"
        case .messagesHeading: "messages"
        case .messageHit(let line): "hit:\(line.id)"
        }
    }
}

extension ActivityBucket {
    public var label: String {
        switch self {
        case .today: "Today"
        case .yesterday: "Yesterday"
        case .thisWeek: "This week"
        case .thisMonth: "This month"
        case .older: "Older"
        }
    }
}

public enum SidebarRows {
    /// How many sessions a project shows before "older".
    public static let recent = 5

    /// Lays the sidebar out as lines. modes holds the projects the owner
    /// folded or unfolded; the others show their latest sessions. What is
    /// put away comes last, under a fold of its own.
    ///
    /// With a search, sidebar and archived hold what it found: every project
    /// shows all of that with no folds, and what the server found in the
    /// messages of the listed sessions comes after the projects.
    public static func rows(
        of sidebar: Sidebar, modes: [String: SessionGroup.Mode] = [:], activeID: SessionID? = nil, now: Date,
        calendar: Calendar = .current, archived: [SessionNode] = [], archivedOpen: Bool = false,
        search: ListSearch? = nil, listed: [SessionSnapshot] = [], waiting: (SessionSnapshot) -> Int = { _ in 0 }
    ) -> [SidebarRow] {
        withoutActuallyEscaping(waiting) { waiting in
            let search = search.flatMap { $0.isOn ? $0 : nil }
            var layout = Layout(activeID: activeID, now: now, calendar: calendar, waiting: waiting)
            if !sidebar.pinned.isEmpty {
                layout.rows.append(.pinnedHeading)
                for node in sidebar.pinned { layout.add(node, depth: 0) }
            }
            for group in sidebar.projects {
                layout.add(group, mode: search == nil ? modes[group.cwd] ?? .recent : .all, found: search != nil)
            }
            if let search {
                let nothing = sidebar.pinned.isEmpty && sidebar.projects.isEmpty
                layout.add(search, listed: listed, nothing: nothing, archived: !archived.isEmpty)
            }
            let archivedOpen = archivedOpen || search != nil
            if !archived.isEmpty {
                let inside = archived.reduce(0) { $0 + layout.waiting(in: $1) }
                layout.rows.append(
                    .archivedHeading(ArchivedLine(count: archived.count, waiting: inside, open: archivedOpen)))
                if archivedOpen {
                    for node in archived { layout.add(node, depth: 0, archived: true) }
                }
            }
            return layout.rows
        }
    }

    /// The sessions the lines show, top to bottom, each once: what the
    /// keyboard steps through.
    public static func sessions(in rows: [SidebarRow]) -> [SessionID] {
        var seen: Set<SessionID> = []
        return rows.compactMap { row -> SessionID? in
            switch row {
            case .session(let line): line.id
            case .messageHit(let line): line.id
            default: nil
            }
        }.filter { seen.insert($0).inserted }
    }

    private struct Layout {
        var rows: [SidebarRow] = []
        let activeID: SessionID?
        let now: Date
        let calendar: Calendar
        let waiting: (SessionSnapshot) -> Int

        /// found: the group holds what a search found, shown as one run.
        mutating func add(_ group: SessionGroup, mode: SessionGroup.Mode, found: Bool = false) {
            let line = ProjectLine(
                cwd: group.cwd, name: group.name, count: group.count, running: group.running,
                unseen: group.nodes.reduce(0) { $0 + unseen(in: $1) },
                waiting: group.nodes.reduce(0) { $0 + waiting(in: $1) }, mode: mode)
            rows.append(.project(line))
            let (shown, hidden) = group.visible(mode: mode, recent: SidebarRows.recent, activeID: activeID)
            let whole = mode == .all && !found && group.count > SidebarRows.recent
            var last: ActivityBucket?
            for node in shown {
                if whole {
                    let bucket = ActivityBucket(
                        node.session.activeAt ?? node.session.createdAt, now: now, calendar: calendar)
                    if bucket != last { rows.append(.bucket(cwd: group.cwd, bucket)) }
                    last = bucket
                }
                add(node, depth: 0)
            }
            if mode != .collapsed, hidden > 0 || whole {
                rows.append(.more(cwd: group.cwd, hidden: hidden))
            }
        }

        /// One put away is no news, and tells when it was put away: a
        /// subagent that went along tells when it last did something.
        mutating func add(_ node: SessionNode, depth: Int, archived: Bool = false) {
            let session = node.session
            let own = waiting(session)
            let active = session.id == activeID
            let since = (archived ? session.archivedAt : nil) ?? session.activeAt ?? session.createdAt
            rows.append(
                .session(
                    SessionLine(
                        session: session, depth: depth, status: ShownStatus(of: session, waiting: own), waiting: own,
                        unseen: !archived && !active && SessionList.isUnseen(session), active: active,
                        age: RelativeTime.text(since, now: now, calendar: calendar), archived: archived)))
            for child in node.children { add(child, depth: depth + 1, archived: archived) }
        }

        /// How the search of the messages stands, then the sessions it
        /// found that are not already listed for their own words, then,
        /// with nothing at all to show, that.
        mutating func add(_ search: ListSearch, listed: [SessionSnapshot], nothing: Bool, archived: Bool) {
            switch search.messages {
            case .idle: break
            case .searching: rows.append(.note(.searching))
            case .failed(let reason): rows.append(.note(.failed(reason)))
            }
            var known: [SessionID: SessionSnapshot] = [:]
            for session in listed where !SessionList.matches(session, query: search.query) {
                known[session.id] = session
            }
            let lines = search.hits.compactMap { hit in
                known[hit.sessionId].map { session in
                    MessageHitLine(
                        session: session, snippet: SearchSnippet.parts(hit.snippet), matches: hit.matches,
                        active: session.id == activeID)
                }
            }
            if !lines.isEmpty {
                rows.append(.messagesHeading)
                rows += lines.map(SidebarRow.messageHit)
            }
            if nothing, lines.isEmpty, search.messages == .idle {
                rows.append(.note(archived ? .onlyArchived : .nothing))
            }
        }

        func waiting(in node: SessionNode) -> Int {
            node.children.reduce(waiting(node.session)) { $0 + waiting(in: $1) }
        }

        func unseen(in node: SessionNode) -> Int {
            let own = node.session.id != activeID && SessionList.isUnseen(node.session) ? 1 : 0
            return node.children.reduce(own) { $0 + unseen(in: $1) }
        }
    }
}
