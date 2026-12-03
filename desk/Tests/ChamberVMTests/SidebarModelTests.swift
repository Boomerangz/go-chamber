import ChamberCore
import ChamberWire
import Foundation
import Testing

@testable import ChamberVM

// MARK: - Fakes

/// Hands the model one connection per connect() and lets the test speak as
/// the server on the latest one.
@MainActor
final class ScriptedEvents: EventsSource {
    private var streams: [AsyncThrowingStream<SocketFrame, any Error>.Continuation] = []
    var connections: Int { streams.count }
    /// What the model told the server, with the connection it said it on.
    private(set) var said: [Said] = []

    struct Said: Equatable {
        var connection: Int
        var frame: PresenceFrame
    }

    func open() -> EventLine {
        let (stream, continuation) = AsyncThrowingStream<SocketFrame, any Error>.makeStream()
        streams.append(continuation)
        let connection = streams.count
        return EventLine(frames: stream) { [weak self] frame in
            await self?.hear(frame, on: connection)
        }
    }

    private func hear(_ frame: PresenceFrame, on connection: Int) {
        said.append(Said(connection: connection, frame: frame))
    }

    func active(_ client: String) {
        send(.presence(PresenceFrame(type: Wire.framePresence, active: client)))
    }

    func send(_ frame: SocketFrame) { streams.last?.yield(frame) }
    func hello(protocol version: Int = Wire.protocolVersion) {
        send(.serverVersion(ServerVersionFrame(type: Wire.frameServerVersion, version: "1.4.0", protocol: version)))
    }
    func end(_ reason: SocketEnd) { streams.last?.finish(throwing: reason) }
    func finishQuietly() { streams.last?.finish() }
}

@MainActor
final class FakeServer: SessionsSource {
    var listed: [SessionSnapshot] = []
    var waiting: [Request] = []
    var failure: String?
    var sessionCalls = 0
    /// Holds the next sessions() answer until the test lets it go.
    var hold: CheckedContinuation<Void, Never>?
    var holdNext = false

    func sessions() async throws -> [SessionSnapshot] {
        sessionCalls += 1
        let answer = listed
        if holdNext {
            holdNext = false
            await withCheckedContinuation { hold = $0 }
        }
        if let failure { throw Failure(text: failure) }
        return answer
    }

    func requests() async throws -> [Request] { waiting }

    struct Failure: Error, CustomStringConvertible {
        var text: String
        var description: String { text }
    }
}

/// A sleep that ends when the test says so.
@MainActor
final class ManualSleep {
    private(set) var asked: [Duration] = []
    private var sleepers: [CheckedContinuation<Void, Never>] = []

    func sleep(_ duration: Duration) async {
        asked.append(duration)
        await withCheckedContinuation { sleepers.append($0) }
    }

    func wake() {
        for sleeper in sleepers { sleeper.resume() }
        sleepers = []
    }
}

@MainActor
struct Bench {
    let events = ScriptedEvents()
    let server = FakeServer()
    let sleep = ManualSleep()
    let search = ScriptedSearch()
    let model: SidebarModel
    let running: Task<Void, Never>

    init() {
        let sleep = sleep
        let model = SidebarModel(
            sessions: server, events: events, presence: Presence(client: "desk"), search: search
        ) {
            await sleep.sleep($0)
        }
        self.model = model
        running = Task { await model.run() }
    }

    func stop() { running.cancel() }
}

/// Lets the model's tasks run until the condition holds.
@MainActor
func eventually(_ what: String = "", _ condition: @MainActor () -> Bool) async throws {
    for _ in 0..<2000 {
        if condition() { return }
        await Task.yield()
    }
    for _ in 0..<500 {
        if condition() { return }
        try await Task.sleep(for: .milliseconds(2))
    }
    Issue.record("never happened: \(what)")
    throw CancellationError()
}

private func s(
    _ id: String, status: SessionStatus = .idle, cwd: String = "/p/alpha", endedAt: Date? = nil
) -> SessionSnapshot {
    SessionSnapshot(id: id, agent: .claude, cwd: cwd, status: status, endedAt: endedAt)
}

private func state(_ seq: Int, _ session: SessionSnapshot) -> SocketFrame {
    .event(Event(seq: seq, sessionId: session.id, type: .sessionState, session: session))
}

// MARK: - Tests

@MainActor @Suite struct Connecting {
    @Test func startsConnectingAndGoesOnlineAtTheHello() async throws {
        let bench = Bench()
        defer { bench.stop() }
        #expect(bench.model.connection == .connecting)
        bench.server.listed = [s("a")]
        try await eventually("a connection") { bench.events.connections == 1 }
        bench.events.hello()
        try await eventually("online with the list") {
            bench.model.connection == .online && bench.model.sidebar.projects.count == 1
        }
        #expect(bench.model.serverVersion == "1.4.0")
        #expect(bench.model.versionMismatch == nil)
        #expect(bench.model.sidebar.projects[0].name == "alpha")
    }

    @Test func aServerOfAnotherProtocolIsShownAsAMismatch() async throws {
        let bench = Bench()
        defer { bench.stop() }
        try await eventually { bench.events.connections == 1 }
        bench.events.hello(protocol: Wire.protocolVersion + 1)
        try await eventually("the mismatch") { bench.model.versionMismatch != nil }
        #expect(
            bench.model.versionMismatch
                == SidebarModel.VersionMismatch(server: Wire.protocolVersion + 1, client: Wire.protocolVersion))
        // The client still works as far as it understands the server.
        #expect(bench.model.connection == .online)
    }

    @Test func aRefusedTokenStopsTheModel() async throws {
        let bench = Bench()
        try await eventually { bench.events.connections == 1 }
        bench.events.end(.unauthorized)
        try await eventually("unauthorized") { bench.model.connection == .unauthorized }
        await bench.running.value
        #expect(bench.events.connections == 1)
        #expect(bench.sleep.asked.isEmpty)
    }
}

@MainActor @Suite struct Reconnecting {
    @Test func aLostConnectionIsRetriedLaterAndLater() async throws {
        let bench = Bench()
        defer { bench.stop() }
        try await eventually { bench.events.connections == 1 }
        bench.events.end(.failed("connection refused"))
        try await eventually("offline") { bench.model.connection == .offline(retryIn: .seconds(1)) }

        bench.sleep.wake()
        try await eventually("a second try") { bench.events.connections == 2 }
        #expect(bench.model.connection == .connecting)
        bench.events.finishQuietly()
        try await eventually("offline again") { bench.model.connection == .offline(retryIn: .seconds(2)) }
        #expect(bench.sleep.asked == [.seconds(1), .seconds(2)])
    }

    @Test func aHelloStartsTheWaitsOver() async throws {
        let bench = Bench()
        defer { bench.stop() }
        try await eventually { bench.events.connections == 1 }
        bench.events.end(.failed("down"))
        try await eventually { bench.sleep.asked.count == 1 }
        bench.sleep.wake()
        try await eventually { bench.events.connections == 2 }
        bench.events.hello()
        try await eventually { bench.model.connection == .online }
        bench.events.end(.lagged)
        try await eventually("offline") { bench.model.connection == .offline(retryIn: .seconds(1)) }
    }

    @Test func aNewConnectionReloadsTheListAndCountsEventsAfresh() async throws {
        let bench = Bench()
        defer { bench.stop() }
        try await eventually { bench.events.connections == 1 }
        bench.events.hello()
        try await eventually { bench.server.sessionCalls == 1 }
        bench.events.send(state(7, s("a")))
        try await eventually { bench.model.sidebar.projects.count == 1 }

        bench.events.end(.lagged)
        try await eventually { bench.sleep.asked.count == 1 }
        bench.server.listed = [s("a"), s("b", cwd: "/p/beta")]
        bench.sleep.wake()
        try await eventually { bench.events.connections == 2 }
        bench.events.hello()
        try await eventually("the reloaded list") { bench.model.sidebar.projects.count == 2 }
        #expect(bench.server.sessionCalls == 2)
        // Far from 7, but the first of this connection: not a hole.
        bench.events.send(state(90, s("a", status: .running)))
        try await eventually { bench.model.sidebar.projects.contains { $0.running } }
        #expect(bench.server.sessionCalls == 2)
    }
}

@MainActor @Suite struct LiveList {
    @Test func eventsChangeTheSidebar() async throws {
        let bench = Bench()
        defer { bench.stop() }
        try await eventually { bench.events.connections == 1 }
        bench.events.hello()
        try await eventually { bench.model.connection == .online }
        bench.events.send(state(1, s("a", status: .running)))
        try await eventually("the session") { bench.model.sidebar.projects.first?.running == true }
        #expect(bench.model.status(of: s("a", status: .running)) == .running)

        let ended = Date(timeIntervalSince1970: 1_790_000_000)
        bench.events.send(state(2, s("a", endedAt: ended)))
        try await eventually("the unseen mark") { bench.model.unseenCount == 1 }
        #expect(bench.model.isUnseen(s("a", endedAt: ended)))

        bench.model.activeID = "a"
        #expect(bench.model.unseenCount == 0)
        #expect(!bench.model.isUnseen(s("a", endedAt: ended)))
    }

    @Test func requestsMakeASessionWait() async throws {
        let bench = Bench()
        defer { bench.stop() }
        bench.server.listed = [s("a", status: .running)]
        bench.server.waiting = [
            Request(id: "r1", sessionId: "a", kind: .unknown("permission"), state: .unknown("open"))
        ]
        try await eventually { bench.events.connections == 1 }
        bench.events.hello()
        try await eventually("the waiting request") { bench.model.waitingCount == 1 }
        #expect(bench.model.status(of: s("a", status: .running)) == .waiting)
    }

    @Test func aHoleInTheEventsReloadsTheList() async throws {
        let bench = Bench()
        defer { bench.stop() }
        try await eventually { bench.events.connections == 1 }
        bench.events.hello()
        try await eventually { bench.server.sessionCalls == 1 }
        bench.events.send(state(1, s("a")))
        bench.server.listed = [s("a"), s("missed", cwd: "/p/beta")]
        bench.events.send(state(5, s("a")))
        try await eventually("the reload") { bench.model.sidebar.projects.count == 2 }
        #expect(bench.server.sessionCalls == 2)
    }

    @Test func whatArrivesDuringAReloadIsNotLostToTheOlderAnswer() async throws {
        let bench = Bench()
        defer { bench.stop() }
        bench.server.listed = [s("a")]
        bench.server.holdNext = true
        try await eventually { bench.events.connections == 1 }
        bench.events.hello()
        try await eventually("the list request") { bench.server.hold != nil }
        bench.events.send(state(1, s("a", status: .running)))
        try await eventually { bench.model.sidebar.projects.first?.running == true }
        bench.server.hold?.resume()
        bench.server.hold = nil
        try await eventually("the load to finish") { bench.model.isLoaded }
        #expect(bench.model.sidebar.projects.first?.running == true)
    }

    @Test func aListThatCannotLoadSaysWhyUntilItDoes() async throws {
        let bench = Bench()
        defer { bench.stop() }
        bench.server.failure = "disk on fire"
        try await eventually { bench.events.connections == 1 }
        bench.events.hello()
        try await eventually("the failure") { bench.model.loadFailure == "disk on fire" }
        #expect(!bench.model.isLoaded)
        bench.server.failure = nil
        await bench.model.reload()
        #expect(bench.model.loadFailure == nil)
        #expect(bench.model.isLoaded)
    }

    @Test func projectsStayWhereTheOwnerSawThem() async throws {
        let bench = Bench()
        defer { bench.stop() }
        let early = Date(timeIntervalSince1970: 1_790_000_000)
        var alpha = s("a")
        alpha.activeAt = early.addingTimeInterval(60)
        var beta = s("b", cwd: "/p/beta")
        beta.activeAt = early
        bench.server.listed = [alpha, beta]
        try await eventually { bench.events.connections == 1 }
        bench.events.hello()
        try await eventually { bench.model.sidebar.projects.map(\.name) == ["alpha", "beta"] }
        // beta becomes the most recent; the order the owner knows stays.
        beta.activeAt = early.addingTimeInterval(600)
        bench.events.send(state(1, beta))
        try await eventually { bench.model.sidebar.projects[1].activeAt == beta.activeAt }
        #expect(bench.model.sidebar.projects.map(\.name) == ["alpha", "beta"])
    }
}

@MainActor @Suite struct Folding {
    private let noon = Date(timeIntervalSince1970: 1_790_000_000)

    /// Seven sessions in one project, a day apart, the first the newest.
    private func loaded() async throws -> Bench {
        let bench = Bench()
        bench.server.listed = (1...7).map { index in
            var session = s("s\(index)")
            session.activeAt = noon.addingTimeInterval(-86_400 * Double(index))
            return session
        }
        try await eventually { bench.events.connections == 1 }
        bench.events.hello()
        try await eventually("the list") { bench.model.isLoaded }
        return bench
    }

    private func sessions(_ model: SidebarModel) -> [String] {
        model.rows(now: noon).compactMap { row in
            if case .session(let line) = row { line.id } else { nil }
        }
    }

    @Test func aProjectShowsItsLatestSessionsUntilAskedForMore() async throws {
        let bench = try await loaded()
        defer { bench.stop() }
        #expect(sessions(bench.model) == ["s1", "s2", "s3", "s4", "s5"])
        #expect(bench.model.rows(now: noon).last == .more(cwd: "/p/alpha", hidden: 2))
        bench.model.show(.all, in: "/p/alpha")
        #expect(sessions(bench.model).count == 7)
        #expect(bench.model.rows(now: noon).last == .more(cwd: "/p/alpha", hidden: 0))
        bench.model.show(.recent, in: "/p/alpha")
        #expect(sessions(bench.model).count == 5)
    }

    @Test func aProjectFoldsAwayAndComesBackToItsLatest() async throws {
        let bench = try await loaded()
        defer { bench.stop() }
        bench.model.show(.all, in: "/p/alpha")
        bench.model.fold("/p/alpha")
        #expect(sessions(bench.model).isEmpty)
        bench.model.fold("/p/alpha")
        #expect(sessions(bench.model) == ["s1", "s2", "s3", "s4", "s5"])
    }

    @Test func theOpenSessionIsMarkedAndStaysListedWhenItsProjectFolds() async throws {
        let bench = try await loaded()
        defer { bench.stop() }
        bench.model.activeID = "s7"
        bench.model.fold("/p/alpha")
        #expect(sessions(bench.model) == ["s7"])
        guard case .session(let line) = bench.model.rows(now: noon).last else {
            Issue.record("no session line")
            return
        }
        #expect(line.active)
    }

    @Test func theOpenSessionIsWhatTheListSaysOfIt() async throws {
        let bench = try await loaded()
        defer { bench.stop() }
        #expect(bench.model.open == nil)
        bench.model.activeID = "s7"
        #expect(bench.model.open?.id == "s7")
        bench.model.activeID = "gone"
        #expect(bench.model.open == nil)
    }

    @Test func aLineCountsWhatWaitsInItsSession() async throws {
        let bench = try await loaded()
        defer { bench.stop() }
        bench.server.waiting = [Request(id: "r1", sessionId: "s3", kind: .permission, state: .pending)]
        await bench.model.reload()
        guard case .session(let first) = bench.model.rows(now: noon)[1] else {
            Issue.record("no session line")
            return
        }
        // What waits leads its project.
        #expect(first.id == "s3")
        #expect(first.waiting == 1)
        #expect(first.status == .waiting)
    }
}

@MainActor @Suite struct SayingWhereTheOwnerIs {
    private func here(
        _ session: SessionID? = nil, visible: Bool = false, focused: Bool = false
    ) -> PresenceFrame {
        PresenceFrame(
            type: Wire.framePresence, client: "desk", session: session, visible: visible, focused: focused)
    }

    private func online() async throws -> Bench {
        let bench = Bench()
        try await eventually { bench.events.connections == 1 }
        bench.events.hello()
        try await eventually("online") { bench.model.connection == .online }
        return bench
    }

    @Test func theWindowSaysWhereItIsOnceTheServerGreetsIt() async throws {
        let bench = Bench()
        defer { bench.stop() }
        bench.model.activeID = "a"
        bench.model.attention = Attention(visible: true, focused: true)
        try await eventually { bench.events.connections == 1 }
        // Nobody listens before the hello.
        #expect(bench.events.said.isEmpty)
        bench.events.hello()
        try await eventually("the first word") { !bench.events.said.isEmpty }
        #expect(bench.events.said.map(\.frame) == [here("a", visible: true, focused: true)])
    }

    @Test func itSaysSoWhenTheOwnerOpensAnotherSessionOrLooksAway() async throws {
        let bench = try await online()
        defer { bench.stop() }
        try await eventually("the first word") { bench.events.said.count == 1 }
        bench.model.attention = Attention(visible: true, focused: true)
        bench.model.activeID = "a"
        bench.model.attention = Attention(visible: true, focused: false)
        bench.model.activeID = nil
        try await eventually("every change") { bench.events.said.count == 5 }
        // In the order they happened.
        #expect(
            bench.events.said.map(\.frame) == [
                here(), here(visible: true, focused: true), here("a", visible: true, focused: true),
                here("a", visible: true), here(visible: true),
            ])
    }

    @Test func whatHasNotChangedIsNotSaidAgain() async throws {
        let bench = try await online()
        defer { bench.stop() }
        bench.model.activeID = "a"
        try await eventually("the session") { bench.events.said.count == 2 }
        bench.model.activeID = "a"
        bench.model.attention = Attention()
        // An event from the server changes nothing about where the owner is.
        bench.events.send(state(1, s("a", status: .running)))
        try await eventually { bench.model.sidebar.projects.first?.running == true }
        #expect(bench.events.said.count == 2)
    }

    @Test func aNewConnectionIsToldAfresh() async throws {
        let bench = try await online()
        defer { bench.stop() }
        bench.model.activeID = "a"
        try await eventually { bench.events.said.count == 2 }
        bench.events.end(.lagged)
        try await eventually { bench.sleep.asked.count == 1 }
        // What changes while the line is down waits for the next one.
        bench.model.attention = Attention(visible: true, focused: true)
        bench.sleep.wake()
        try await eventually { bench.events.connections == 2 }
        #expect(bench.events.said.count == 2)
        bench.events.hello()
        try await eventually("the word on the new line") { bench.events.said.count == 3 }
        #expect(
            bench.events.said.last
                == ScriptedEvents.Said(connection: 2, frame: here("a", visible: true, focused: true)))
    }

    @Test func theServerSaysWhichClientTheOwnerWasAtLast() async throws {
        let bench = try await online()
        defer { bench.stop() }
        #expect(bench.model.presence.isOwnersLast)
        bench.events.active("phone")
        try await eventually("the phone") { !bench.model.presence.isOwnersLast }
        bench.events.active("desk")
        try await eventually("the desk") { bench.model.presence.isOwnersLast }
    }

    @Test func aSessionIsWatchedWhileTheOwnerLooksAtItHere() async throws {
        let bench = try await online()
        defer { bench.stop() }
        bench.model.activeID = "a"
        #expect(!bench.model.presence.isWatching("a"))
        bench.model.attention = Attention(visible: true, focused: true)
        #expect(bench.model.presence.isWatching("a"))
        #expect(!bench.model.presence.isWatching("b"))
    }
}

@MainActor @Suite struct WhatIsPutAway {
    private func away(_ id: String, parentId: String? = nil) -> SessionSnapshot {
        SessionSnapshot(
            id: id, agent: .claude, cwd: "/p/alpha", parentId: parentId, status: .idle,
            archivedAt: parentId == nil ? Date(timeIntervalSince1970: 1_800_000_000) : nil)
    }

    private func online(_ listed: [SessionSnapshot]) async throws -> Bench {
        let bench = Bench()
        bench.server.listed = listed
        try await eventually("a connection") { bench.events.connections == 1 }
        bench.events.hello()
        try await eventually("the list") { bench.model.isLoaded }
        return bench
    }

    private func brief(_ bench: Bench) -> [String] {
        bench.model.rows(now: Date(timeIntervalSince1970: 1_800_000_600)).map { row in
            switch row {
            case .archivedHeading(let line): "Archived (\(line.count))" + (line.open ? "" : " folded")
            case .session(let line): line.id
            case .project(let line): line.name
            default: row.id
            }
        }
    }

    @Test func itLiesUnderAFoldTheOwnerOpens() async throws {
        let bench = try await online([s("a"), away("old")])
        defer { bench.stop() }
        #expect(bench.model.archived.map(\.session.id) == ["old"])
        #expect(!bench.model.archivedOpen)
        #expect(brief(bench) == ["alpha", "a", "Archived (1) folded"])
        bench.model.foldArchived()
        #expect(bench.model.archivedOpen)
        #expect(brief(bench) == ["alpha", "a", "Archived (1)", "old"])
        bench.model.foldArchived()
        #expect(brief(bench) == ["alpha", "a", "Archived (1) folded"])
    }

    /// The sidebar always shows where the owner is.
    @Test func theFoldOpensWhenTheOpenSessionLiesInIt() async throws {
        let bench = try await online([s("a"), away("old"), away("kid", parentId: "old")])
        defer { bench.stop() }
        bench.model.activeID = "kid"
        #expect(bench.model.archivedOpen)
        // The owner may fold it over the open one, and it stays so.
        bench.model.foldArchived()
        #expect(!bench.model.archivedOpen)
        bench.events.send(state(1, s("a", status: .running)))
        try await eventually("the event") { bench.model.session("a")?.status == .running }
        #expect(!bench.model.archivedOpen)
    }

    @Test func theFoldOpensWhenTheOpenSessionIsPutAway() async throws {
        let bench = try await online([s("a"), s("b")])
        defer { bench.stop() }
        bench.model.activeID = "a"
        #expect(!bench.model.archivedOpen)
        bench.model.learn(away("a"))
        #expect(bench.model.archived.map(\.session.id) == ["a"])
        #expect(bench.model.archivedOpen)
        // Another one put away does not open what the owner folded.
        bench.model.foldArchived()
        bench.model.learn(away("b"))
        #expect(!bench.model.archivedOpen)
    }

    @Test func aSessionTheOwnerDeletedLeavesAtOnce() async throws {
        let bench = try await online([s("a"), s("b")])
        defer { bench.stop() }
        bench.model.forget("a")
        #expect(bench.model.listed.map(\.id) == ["b"])
        #expect(bench.model.sidebar.projects.first?.count == 1)
    }
}
