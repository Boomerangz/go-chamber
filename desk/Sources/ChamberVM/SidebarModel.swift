import ChamberCore
import ChamberWire
import Foundation
import Observation

/// Where the sidebar reads its lists from.
public protocol SessionsSource: Sendable {
    func sessions() async throws -> [SessionSnapshot]
    func requests() async throws -> [Request]
}

/// Where the sidebar asks what was said in the sessions.
public protocol MessageSearch: Sendable {
    /// The sessions with messages that have the words, the best first.
    func search(_ query: String) async throws -> [SearchHit]
}

/// A sidebar that looks only at the names it has.
public struct NoSearch: MessageSearch {
    public init() {}
    public func search(_ query: String) async throws -> [SearchHit] { [] }
}

/// One connection to the server's events, and the way to speak on it.
public struct EventLine: Sendable {
    /// What the server sends. The stream ends by throwing a SocketEnd, or
    /// quietly; cancelling the reader closes the connection.
    public var frames: AsyncThrowingStream<SocketFrame, any Error>
    /// Tells the server where the owner is. A word that cannot be sent is
    /// lost: the connection that failed it ends, and the next one is told
    /// afresh.
    public var say: @Sendable (PresenceFrame) async -> Void

    public init(
        frames: AsyncThrowingStream<SocketFrame, any Error>, say: @escaping @Sendable (PresenceFrame) async -> Void
    ) {
        self.frames = frames
        self.say = say
    }
}

/// Where the sidebar hears what happens on the server.
public protocol EventsSource: Sendable {
    /// Opens one connection.
    @MainActor func open() -> EventLine
}

/// The sidebar of one server: its sessions by project, kept current, and the
/// state of the connection they come over.
@MainActor @Observable
public final class SidebarModel {
    public enum Connection: Equatable, Sendable {
        case connecting
        case online
        /// The connection is lost; the next try comes after retryIn.
        case offline(retryIn: Duration)
        /// The server refuses the token. Nothing is retried.
        case unauthorized
    }

    /// The server speaks another version of the API than this client was
    /// built for: what it sends may be misread, so the window says so.
    public struct VersionMismatch: Equatable, Sendable {
        public var server: Int
        public var client: Int
    }

    public private(set) var connection: Connection = .connecting {
        didSet { if connection != oldValue { connectionChanged?() } }
    }
    public private(set) var serverVersion: String?
    public private(set) var versionMismatch: VersionMismatch?
    public private(set) var sidebar = Sidebar(groups: [])
    /// The sessions put away, latest first, with their subagents.
    public private(set) var archived: [SessionNode] = []
    /// The fold they lie under is open.
    public private(set) var archivedOpen = false
    /// Finished turns nobody looked at, the open session aside.
    public private(set) var unseenCount = 0
    /// Requests and owed answers waiting for the owner.
    public private(set) var waitingCount = 0
    /// Why the lists could not be loaded, until they are.
    public private(set) var loadFailure: String?
    /// The lists were loaded at least once on this run.
    public private(set) var isLoaded = false
    /// What the owner looks for. The list narrows at once; the server is
    /// asked about the messages when the typing pauses.
    public var query = "" {
        didSet {
            guard query != oldValue else { return }
            refresh()
            seek(after: Self.searchPause)
        }
    }
    /// What the server found in the messages for the query, or for the one
    /// before it while the next answer is on its way.
    public private(set) var hits: [SearchHit] = []
    /// How the search of the messages stands.
    public private(set) var messageSearch: ListSearch.Messages = .idle
    /// How long the typing rests before the server is asked.
    public static let searchPause: Duration = .milliseconds(250)

    /// Something is looked for: the list shows what was found, whole.
    public var isSearching: Bool { search.isOn }
    /// The search field was called for and has not taken the keyboard yet.
    public private(set) var wantsSearch = false

    /// Calls the search field to the keyboard.
    public func callSearch() {
        wantsSearch = true
    }

    /// The search field has the keyboard.
    public func searchTaken() {
        wantsSearch = false
    }

    /// The session the window shows.
    public var activeID: SessionID? {
        didSet {
            refresh()
            presence.session = activeID
            report()
        }
    }
    /// Whether the owner sees the window and is at it; the window says.
    public var attention: Attention {
        get { presence.attention }
        set {
            presence.attention = newValue
            report()
        }
    }
    /// Where the owner is, as far as this client and the server know.
    public private(set) var presence: Presence

    /// Hears every frame after the sidebar took it: the connection is the
    /// sidebar's, and the open session reads the same stream.
    @ObservationIgnored public var listener: (@MainActor (SocketFrame) -> Void)?
    /// Called when the connection comes or goes.
    @ObservationIgnored public var connectionChanged: (@MainActor () -> Void)?
    /// Called each time the lists have come from the server.
    @ObservationIgnored public var loaded: (@MainActor () -> Void)?

    private let sessions: any SessionsSource
    private let events: any EventsSource
    private let messages: any MessageSearch
    /// Counts the searches asked for: only the latest may answer.
    private var seeks = 0
    private var seeking: Task<Void, Never>?
    private let sleep: @MainActor (Duration) async -> Void
    private var live = LiveSessions()
    private var projectOrder = StableOrder()
    /// The projects the owner folded or unfolded.
    private var modes: [String: SessionGroup.Mode] = [:]
    /// The open session lay in the archive when the list was last drawn.
    private var openWasArchived = false
    private var loads = 0
    private var reloading: Task<Void, Never>?
    /// The way to speak on the open connection, once the server greeted it.
    private var speak: AsyncStream<PresenceFrame>.Continuation?
    /// What the open connection was told last.
    private var said: PresenceFrame?

    public init(
        sessions: any SessionsSource, events: any EventsSource, presence: Presence = Presence(),
        search: any MessageSearch = NoSearch(),
        sleep: @escaping @MainActor (Duration) async -> Void = { try? await Task.sleep(for: $0) }
    ) {
        self.sessions = sessions
        self.events = events
        self.messages = search
        self.presence = presence
        self.sleep = sleep
    }

    /// Keeps a connection open until cancelled or refused: reads it, and
    /// when it is lost waits and opens the next.
    public func run() async {
        var backoff = Backoff()
        defer { reloading?.cancel() }
        while !Task.isCancelled {
            connection = .connecting
            let line = events.open()
            // One at a time, so the server hears the changes in their order.
            let (words, speak) = AsyncStream<PresenceFrame>.makeStream()
            let speaking = Task {
                for await word in words { await line.say(word) }
            }
            defer {
                speak.finish()
                speaking.cancel()
            }
            do {
                for try await frame in line.frames {
                    if case .serverVersion = frame {
                        backoff.reset()
                        self.speak = speak
                    }
                    take(frame)
                }
            } catch SocketEnd.unauthorized {
                hangUp()
                connection = .unauthorized
                return
            } catch {
                // Whatever broke it, the cure is the same: connect again.
            }
            hangUp()
            if Task.isCancelled { return }
            let delay = backoff.next()
            connection = .offline(retryIn: delay)
            await sleep(delay)
        }
    }

    /// Fetches the lists anew. What the socket says meanwhile is newer than
    /// the answer and is kept.
    public func reload() async {
        loads += 1
        let mine = loads
        live.beginLoad()
        do {
            async let listed = sessions.sessions()
            async let waiting = sessions.requests()
            let (list, open) = try await (listed, waiting)
            guard mine == loads else { return }
            live.finishLoad(list)
            live.loadRequests(open)
            loadFailure = nil
            isLoaded = true
        } catch {
            // A reload cut short by a newer one has nothing to say.
            guard mine == loads, !Task.isCancelled else { return }
            live.finishLoad(live.sessions)
            loadFailure = "\(error)"
            refresh()
            return
        }
        refresh()
        loaded?()
    }

    /// A session as the list knows it.
    /// Takes a session as the server answered a call with it.
    public func learn(_ session: SessionSnapshot) {
        live.learn(session)
        refresh()
    }

    /// Drops a session the server said it deleted, with its subagents.
    public func forget(_ id: SessionID) {
        live.forget(id)
        refresh()
    }

    /// Every session the server listed, archived ones too.
    public var listed: [SessionSnapshot] { live.sessions }

    public func session(_ id: SessionID) -> SessionSnapshot? {
        live.sessions.first { $0.id == id }
    }

    /// What waits for the owner in a session, in the order it was asked.
    public func requests(of id: SessionID) -> [Request] {
        RequestCard.inOrder(live.requests.filter { $0.sessionId == id })
    }

    /// How many things wait for the owner in a session: its requests, or
    /// the answer a turn cut short still owes.
    public func waiting(in id: SessionID) -> Int {
        live.waiting(for: id)
    }

    /// The sessions with requests waiting, in the order they first asked.
    public var waitingSessions: [SessionID] {
        var seen: Set<SessionID> = []
        return live.requests.map(\.sessionId).filter { seen.insert($0).inserted }
    }

    /// Every request that waits, in any session.
    public var openRequests: Set<RequestID> {
        Set(live.requests.map(\.id))
    }

    /// The session the window shows.
    public var open: SessionSnapshot? {
        activeID.flatMap(session)
    }

    /// What a row shows for a session.
    public func status(of session: SessionSnapshot) -> ShownStatus {
        ShownStatus(of: session, waiting: live.waiting(for: session.id))
    }

    /// A row's "new" mark: a turn ended that the owner has not seen. The
    /// open session is being looked at.
    public func isUnseen(_ session: SessionSnapshot) -> Bool {
        session.id != activeID && SessionList.isUnseen(session)
    }

    /// The sidebar as lines, top to bottom, for the time being now.
    public func rows(now: Date, calendar: Calendar = .current) -> [SidebarRow] {
        SidebarRows.rows(
            of: sidebar, modes: modes, activeID: activeID, now: now, calendar: calendar, archived: archived,
            archivedOpen: archivedOpen, search: search, listed: live.sessions
        ) { [live] in
            live.waiting(for: $0.id)
        }
    }

    /// Asks the server about the messages again, at once: for a search
    /// that failed.
    public func retrySearch() {
        seek(after: nil)
    }

    /// Folds what is put away, or unfolds it. What a search found is
    /// shown whole: there is nothing to fold then.
    public func foldArchived() {
        guard !isSearching else { return }
        archivedOpen.toggle()
    }

    /// Folds a project away, or brings a folded one back to its latest.
    public func fold(_ cwd: String) {
        guard !isSearching else { return }
        modes[cwd] = modes[cwd] == .collapsed ? .recent : .collapsed
    }

    /// Shows all of a project, or its latest sessions again.
    public func show(_ mode: SessionGroup.Mode, in cwd: String) {
        guard !isSearching else { return }
        modes[cwd] = mode
    }

    // MARK: - Internals

    private var search: ListSearch {
        ListSearch(query: query, hits: hits, messages: messageSearch)
    }

    /// Asks the server what the messages have of the query, after a pause
    /// in which the owner may type on. A query too short to ask about
    /// clears what was found.
    private func seek(after pause: Duration?) {
        seeks += 1
        let mine = seeks
        seeking?.cancel()
        let search = search
        guard search.asksServer else {
            hits = []
            messageSearch = .idle
            return
        }
        let words = search.words
        seeking = Task { [messages, sleep] in
            if let pause {
                await sleep(pause)
                guard mine == seeks else { return }
            }
            messageSearch = .searching
            do {
                let found = try await messages.search(words)
                guard mine == seeks else { return }
                hits = found
                messageSearch = .idle
            } catch {
                guard mine == seeks else { return }
                hits = []
                messageSearch = .failed("\(error)")
            }
        }
    }

    private func take(_ frame: SocketFrame) {
        switch frame {
        case .serverVersion(let hello):
            connection = .online
            serverVersion = hello.version
            versionMismatch =
                hello.protocol == Wire.protocolVersion
                ? nil : VersionMismatch(server: hello.protocol, client: Wire.protocolVersion)
            // The server subscribes a socket only now: what happened before
            // is in the lists, not in the stream.
            live.connected()
            startReload()
            report()
        case .presence(let word):
            presence.hear(word)
        case .event(let event):
            if live.apply(event) { startReload() }
            refresh()
        }
        listener?(frame)
    }

    /// Tells the server where the owner is, if it has not heard just that.
    private func report() {
        guard let speak else { return }
        let word = presence.frame
        guard word != said else { return }
        said = word
        speak.yield(word)
    }

    /// The connection is gone, and with it what the server knew of this
    /// client.
    private func hangUp() {
        speak = nil
        said = nil
    }

    private func startReload() {
        reloading?.cancel()
        reloading = Task { await reload() }
    }

    private func refresh() {
        let groups = projectOrder.arrange(SessionList.groups(live.sessions, query: query), by: \.cwd)
        let next = Sidebar(groups: groups) { [live] in live.waiting(for: $0.id) }
        if next != sidebar { sidebar = next }
        let away = SessionList.archived(live.sessions)
        let shown = SessionList.matching(away, query: query)
        if shown != archived { archived = shown }
        // The sidebar shows where the owner is: the fold opens when the
        // open session comes to lie under it, and is theirs to close.
        let inside = activeID.map { id in away.contains { $0.contains(id) } } ?? false
        if inside, !openWasArchived { archivedOpen = true }
        openWasArchived = inside
        unseenCount = SessionList.unseenCount(live.sessions, activeID: activeID)
        waitingCount = live.waitingCount
    }
}

extension SessionNode {
    /// The session or one of the subagents under it.
    func contains(_ id: SessionID) -> Bool {
        session.id == id || children.contains { $0.contains(id) }
    }
}
