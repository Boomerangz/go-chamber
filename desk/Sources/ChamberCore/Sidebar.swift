import ChamberWire

/// The one state a session shows, the same in the sidebar and the chat.
public enum ShownStatus: Equatable, Sendable {
    case idle, running, interrupted, detached
    /// A request waits for the owner.
    case waiting
    /// A turn just ended on its own.
    case done
    case failed
    /// A status a newer server sent.
    case other(String)

    /// A request waiting for the owner comes first, then a running or
    /// interrupted turn, then how the last turn ended; a session at rest is
    /// idle, or detached once its agent has gone.
    public init(
        status: SessionStatus, started: Bool, waiting: Int, failed: Bool = false, finished: Bool = false,
        owed: Bool = false
    ) {
        if waiting > 0 || owed {
            self = .waiting
        } else if status == .running {
            self = .running
        } else if status == .interrupted {
            self = .interrupted
        } else if failed {
            self = .failed
        } else if finished {
            self = .done
        } else {
            switch status {
            case .detached: self = started ? .detached : .idle
            case .unknown(let name): self = .other(name)
            default: self = .idle
            }
        }
    }

    /// What a sidebar row shows for a session. A session never started (no
    /// native id) is not detached from anything.
    public init(of session: SessionSnapshot, waiting: Int, failed: Bool = false, finished: Bool = false) {
        self.init(
            status: session.status, started: session.nativeId != nil, waiting: waiting, failed: failed,
            finished: finished, owed: session.owesAnswer)
    }

    /// The lowercase word printed beside the state mark.
    public var word: String {
        switch self {
        case .idle: "idle"
        case .running: "running"
        case .interrupted: "interrupted"
        case .detached: "detached"
        case .waiting: "waiting for you"
        case .done: "done"
        case .failed: "failed"
        case .other(let name): name
        }
    }
}

extension SessionList {
    /// A turn ended after the owner last looked, on any device. A running
    /// turn is not news until it ends.
    public static func isUnseen(_ session: SessionSnapshot) -> Bool {
        session.status != .running && stamp(session.endedAt) > stamp(session.seen?.at)
    }

    public static func unseenCount(_ sessions: [SessionSnapshot], activeID: SessionID?) -> Int {
        sessions.count { $0.id != activeID && isUnseen($0) }
    }
}

/// An always-open window that reorders its lists by activity all day breaks
/// the owner's memory of where things are. A stable order keeps each known
/// key where it first appeared; a key never seen before goes on top.
public struct StableOrder: Equatable, Sendable {
    /// Every key seen so far, in place, including ones now away.
    private var memory: [String] = []

    public init() {}

    /// Arranges fresh (keys in their natural order) by what was shown before.
    public mutating func arrange(_ fresh: [String]) -> [String] {
        let known = Set(memory)
        memory = fresh.filter { !known.contains($0) } + memory
        let now = Set(fresh)
        return memory.filter(now.contains)
    }

    public mutating func arrange<Item>(_ items: [Item], by key: (Item) -> String) -> [Item] {
        let order = arrange(items.map(key))
        let place = Dictionary(order.enumerated().map { ($1, $0) }, uniquingKeysWith: { first, _ in first })
        return items.stableSorted { place[key($0), default: 0] < place[key($1), default: 0] }
    }
}

/// The sidebar's two sections: pinned sessions, then projects.
public struct Sidebar: Equatable, Sendable {
    /// Pinned top-level sessions with their subagents, in project order. A
    /// pinned session is not repeated inside its project.
    public var pinned: [SessionNode]
    /// The projects with what is left; one left empty is dropped.
    public var projects: [SessionGroup]

    /// waiting says how many things wait for the owner in a session: those
    /// sessions come first in their project.
    public init(groups: [SessionGroup], waiting: (SessionSnapshot) -> Int = { _ in 0 }) {
        pinned = groups.flatMap { $0.nodes.filter { $0.session.pinned == true } }
        projects = groups.compactMap { group in
            let rest = group.nodes.filter { $0.session.pinned != true }
            guard !rest.isEmpty else { return nil }
            var project = group
            project.nodes = rest.stableSorted { waiting($0.session) > 0 && waiting($1.session) == 0 }
            project.running = rest.contains { $0.anyRunning }
            return project
        }
    }
}

extension SessionNode {
    var anyRunning: Bool {
        session.status == .running || children.contains { $0.anyRunning }
    }
}

/// How long to wait before the next try to reconnect: 1 s, doubling to 30 s.
public struct Backoff: Equatable, Sendable {
    private var delay: Duration = .seconds(1)

    public init() {}

    public mutating func next() -> Duration {
        defer { delay = min(delay * 2, .seconds(30)) }
        return delay
    }

    public mutating func reset() {
        delay = .seconds(1)
    }
}
