import ChamberCore
import ChamberWire
import Foundation
import Observation

/// Where the sidebar reads its lists from.
public protocol SessionsSource: Sendable {
    func sessions() async throws -> [SessionSnapshot]
    func requests() async throws -> [Request]
}

/// Where the sidebar hears what happens on the server.
public protocol EventsSource: Sendable {
    /// Opens one connection. Its stream ends by throwing a SocketEnd, or
    /// quietly; cancelling the reader closes it.
    @MainActor func open() -> AsyncThrowingStream<SocketFrame, any Error>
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
    /// Finished turns nobody looked at, the open session aside.
    public private(set) var unseenCount = 0
    /// Requests and owed answers waiting for the owner.
    public private(set) var waitingCount = 0
    /// Why the lists could not be loaded, until they are.
    public private(set) var loadFailure: String?
    /// The lists were loaded at least once on this run.
    public private(set) var isLoaded = false
    /// The session the window shows.
    public var activeID: SessionID? {
        didSet { refresh() }
    }

    /// Hears every frame after the sidebar took it: the connection is the
    /// sidebar's, and the open session reads the same stream.
    @ObservationIgnored public var listener: (@MainActor (SocketFrame) -> Void)?
    /// Called when the connection comes or goes.
    @ObservationIgnored public var connectionChanged: (@MainActor () -> Void)?
    /// Called each time the lists have come from the server.
    @ObservationIgnored public var loaded: (@MainActor () -> Void)?

    private let sessions: any SessionsSource
    private let events: any EventsSource
    private let sleep: @MainActor (Duration) async -> Void
    private var live = LiveSessions()
    private var projectOrder = StableOrder()
    /// The projects the owner folded or unfolded.
    private var modes: [String: SessionGroup.Mode] = [:]
    private var loads = 0
    private var reloading: Task<Void, Never>?

    public init(
        sessions: any SessionsSource, events: any EventsSource,
        sleep: @escaping @MainActor (Duration) async -> Void = { try? await Task.sleep(for: $0) }
    ) {
        self.sessions = sessions
        self.events = events
        self.sleep = sleep
    }

    /// Keeps a connection open until cancelled or refused: reads it, and
    /// when it is lost waits and opens the next.
    public func run() async {
        var backoff = Backoff()
        defer { reloading?.cancel() }
        while !Task.isCancelled {
            connection = .connecting
            do {
                for try await frame in events.open() {
                    if case .serverVersion = frame { backoff.reset() }
                    take(frame)
                }
            } catch SocketEnd.unauthorized {
                connection = .unauthorized
                return
            } catch {
                // Whatever broke it, the cure is the same: connect again.
            }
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

    /// Every session the server listed, archived ones too.
    public var listed: [SessionSnapshot] { live.sessions }

    public func session(_ id: SessionID) -> SessionSnapshot? {
        live.sessions.first { $0.id == id }
    }

    /// What waits for the owner in a session, in the order it was asked.
    public func requests(of id: SessionID) -> [Request] {
        RequestCard.inOrder(live.requests.filter { $0.sessionId == id })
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
        SidebarRows.rows(of: sidebar, modes: modes, activeID: activeID, now: now, calendar: calendar) { [live] in
            live.waiting(for: $0.id)
        }
    }

    /// Folds a project away, or brings a folded one back to its latest.
    public func fold(_ cwd: String) {
        modes[cwd] = modes[cwd] == .collapsed ? .recent : .collapsed
    }

    /// Shows all of a project, or its latest sessions again.
    public func show(_ mode: SessionGroup.Mode, in cwd: String) {
        modes[cwd] = mode
    }

    // MARK: - Internals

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
        case .presence:
            break
        case .event(let event):
            if live.apply(event) { startReload() }
            refresh()
        }
        listener?(frame)
    }

    private func startReload() {
        reloading?.cancel()
        reloading = Task { await reload() }
    }

    private func refresh() {
        let groups = projectOrder.arrange(SessionList.groups(live.sessions), by: \.cwd)
        let next = Sidebar(groups: groups) { [live] in live.waiting(for: $0.id) }
        if next != sidebar { sidebar = next }
        unseenCount = SessionList.unseenCount(live.sessions, activeID: activeID)
        waitingCount = live.waitingCount
    }
}
