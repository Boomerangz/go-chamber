import ChamberWire

/// The server's sessions and the requests waiting for the owner, kept
/// current from the event socket.
///
/// A session changes only by a whole snapshot from the server: Go omits
/// empty fields, so a cleared field must disappear, and patching single
/// fields would keep it.
public struct LiveSessions: Equatable, Sendable {
    public private(set) var sessions: [SessionSnapshot] = []
    public private(set) var requests: [Request] = []

    /// The last event number seen per session on this connection.
    private var lastSeqs: [SessionID: Int] = [:]
    /// While a list is being fetched: what events said meanwhile, newer than
    /// the answer on its way. nil marks a removed session.
    private var sinceLoadBegan: [SessionID: SessionSnapshot?]?
    private var arrivedSinceLoadBegan: [SessionID] = []

    public init() {}

    /// Takes one event. Returns true when events of its session were missed
    /// (a hole in the numbers): the lists are stale and want a reload.
    @discardableResult
    public mutating func apply(_ event: Event) -> Bool {
        let missed = track(event)
        if event.type == .sessionRemoved {
            remove(event.sessionId)
            return missed
        }
        if let session = event.session { replace(session) }
        if let request = event.request {
            requests.removeAll { $0.id == request.id && $0.sessionId == request.sessionId }
            if event.type == .requestOpened { requests.append(request) }
        }
        return missed
    }

    /// Takes a session as the server answered a call with it. The socket
    /// says the same, by its own road and a moment later.
    public mutating func learn(_ session: SessionSnapshot) {
        replace(session)
    }

    /// Drops a session the server said it deleted, with its subagents. The
    /// socket says the same, a moment later.
    public mutating func forget(_ id: SessionID) {
        remove(id)
    }

    /// A new connection numbers nothing in common with the last one: its
    /// first event per session is not a hole.
    public mutating func connected() {
        lastSeqs = [:]
    }

    /// Marks the moment a list fetch starts, so finishLoad can tell what
    /// arrived after the server wrote its answer.
    public mutating func beginLoad() {
        sinceLoadBegan = [:]
        arrivedSinceLoadBegan = []
    }

    public mutating func finishLoad(_ list: [SessionSnapshot]) {
        let newer = sinceLoadBegan ?? [:]
        var merged: [SessionSnapshot] = []
        var listed: Set<SessionID> = []
        for session in list {
            listed.insert(session.id)
            switch newer[session.id] {
            case .some(.some(let live)): merged.append(live)
            case .some(.none): continue
            case .none: merged.append(session)
            }
        }
        for id in arrivedSinceLoadBegan where !listed.contains(id) {
            if case .some(.some(let live)) = newer[id] { merged.append(live) }
        }
        sessions = merged
        sinceLoadBegan = nil
        arrivedSinceLoadBegan = []
    }

    public mutating func loadRequests(_ list: [Request]) {
        requests = list
    }

    /// How many things wait for the owner in a session: its open requests,
    /// or one for a turn cut off while it asked.
    public func waiting(for id: SessionID) -> Int {
        let open = requests.count { $0.sessionId == id }
        if open > 0 { return open }
        return sessions.contains { $0.id == id && $0.owesAnswer } ? 1 : 0
    }

    /// Everything that waits for the owner, as the requests tray lists it.
    public var waitingCount: Int {
        requests.count + sessions.count(where: \.owesAnswer)
    }

    // MARK: - Internals

    private mutating func track(_ event: Event) -> Bool {
        let previous = lastSeqs[event.sessionId]
        lastSeqs[event.sessionId] = max(previous ?? 0, event.seq)
        guard let previous else { return false }
        return event.seq > previous + 1
    }

    private mutating func replace(_ incoming: SessionSnapshot) {
        var next = incoming
        if let at = sessions.firstIndex(where: { $0.id == incoming.id }) {
            let local = sessions[at]
            // The owner pinned or unpinned here after the server wrote this.
            if (local.pinRevision ?? 0) > (incoming.pinRevision ?? 0) {
                next.pinned = local.pinned
                next.pinRevision = local.pinRevision
            }
            // Only the list knows a folder is gone; a snapshot of a session
            // at rest in the same folder does not say it came back.
            if local.folderGone == true, incoming.folderGone == nil, incoming.cwd == local.cwd,
                incoming.status != .running, incoming.status != .idle
            {
                next.folderGone = true
            }
            sessions[at] = next
        } else {
            sessions.append(next)
        }
        note(next.id, next)
    }

    /// Removes a session with every subagent under it and their requests.
    private mutating func remove(_ id: SessionID) {
        var gone: Set<SessionID> = [id]
        var grew = true
        while grew {
            grew = false
            for session in sessions where !gone.contains(session.id) {
                if let parent = session.parentId, gone.contains(parent) {
                    gone.insert(session.id)
                    grew = true
                }
            }
        }
        sessions.removeAll { gone.contains($0.id) }
        requests.removeAll { gone.contains($0.sessionId) }
        for id in gone {
            lastSeqs[id] = nil
            note(id, nil)
        }
    }

    private mutating func note(_ id: SessionID, _ session: SessionSnapshot?) {
        guard sinceLoadBegan != nil else { return }
        if sinceLoadBegan?[id] == nil { arrivedSinceLoadBegan.append(id) }
        sinceLoadBegan?[id] = .some(session)
    }
}

extension SessionSnapshot {
    /// An interrupted session whose turn was cut off while a question or a
    /// permission waited for the owner (a restart, a crash): the request is
    /// gone, but the owner still has to come back to it.
    public var owesAnswer: Bool {
        status == .interrupted && interruption?.withRequest == true
    }
}
