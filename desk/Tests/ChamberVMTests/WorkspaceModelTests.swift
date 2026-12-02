import ChamberCore
import ChamberWire
import Foundation
import Testing

@testable import ChamberVM

private func said(_ seq: Int, _ id: String, session: String = "s1") -> Event {
    Event(
        seq: seq, sessionId: session, type: .itemUpdated,
        item: Item(id: id, sessionId: session, kind: .assistantMessage, status: .completed, text: id))
}

@MainActor
struct Room {
    let events = ScriptedEvents()
    let server = FakeServer()
    let history = ScriptedHistory()
    let sleep = ManualSleep()
    let model: WorkspaceModel
    let running: Task<Void, Never>

    init() {
        let sleep = sleep
        let sidebar = SidebarModel(sessions: server, events: events) { await sleep.sleep($0) }
        let model = WorkspaceModel(sidebar: sidebar, history: history) { await sleep.sleep($0) }
        self.model = model
        running = Task { await model.run() }
    }

    func stop() { running.cancel() }

    /// A window online, with nothing open.
    static func online() async throws -> Room {
        let room = Room()
        try await eventually("a connection opens") { room.events.connections == 1 }
        room.events.hello()
        try await eventually("the window is online") { room.model.sidebar.connection == .online }
        return room
    }

    /// Opens a session and answers its first page.
    func open(_ id: SessionID, with events: [Event], before: Int = 0, hasMore: Bool = false) async throws {
        model.open(id)
        try await eventually("the history of \(id) is asked for") { history.pending == 1 }
        history.answer(events, before: before, hasMore: hasMore)
        try await eventually("the transcript of \(id) is ready") { model.transcript?.phase == .ready }
    }
}

@MainActor @Suite struct OpeningSessions {
    @Test func nothingIsOpenAtFirst() async throws {
        let room = try await Room.online()
        defer { room.stop() }
        #expect(room.model.transcript == nil)
        #expect(room.model.sidebar.activeID == nil)
    }

    @Test func openingASessionLoadsItsTranscriptAndMarksItInTheSidebar() async throws {
        let room = try await Room.online()
        defer { room.stop() }
        room.model.open("s1")
        #expect(room.model.sidebar.activeID == "s1")
        #expect(room.model.transcript?.sessionID == "s1")
        #expect(room.model.transcript?.phase == .loading)
        try await eventually("its history is asked for") { room.history.asked == [.latest] }
        room.history.answer([said(1, "a")])
        try await eventually("the transcript shows") { room.model.transcript?.chat.order == ["a"] }
    }

    @Test func theOpenSessionHearsItsEventsAndNotThoseOfOthers() async throws {
        let room = try await Room.online()
        defer { room.stop() }
        try await room.open("s1", with: [said(1, "a")])
        room.events.send(.event(said(1, "x", session: "s2")))
        room.events.send(.event(said(2, "b")))
        try await eventually("the event is folded") { room.model.transcript?.chat.order == ["a", "b"] }
    }

    @Test func openingTheOpenSessionAgainChangesNothing() async throws {
        let room = try await Room.online()
        defer { room.stop() }
        try await room.open("s1", with: [said(1, "a")])
        let before = room.model.transcript
        room.model.open("s1")
        #expect(room.model.transcript === before)
        #expect(room.history.asked == [.latest])
    }

    @Test func openingAFailedSessionAgainTriesAnew() async throws {
        let room = try await Room.online()
        defer { room.stop() }
        room.model.open("s1")
        try await eventually("its history is asked for") { room.history.pending == 1 }
        room.history.fail()
        try await eventually("the failure shows") { room.model.transcript?.phase.isFailed == true }
        room.model.open("s1")
        try await eventually("its history is asked for again") { room.history.asked == [.latest, .latest] }
        room.history.answer([said(1, "a")])
        try await eventually("the transcript shows") { room.model.transcript?.chat.order == ["a"] }
    }

    @Test func switchingClosesTheTranscriptLeftBehind() async throws {
        let room = try await Room.online()
        defer { room.stop() }
        try await room.open("s1", with: [said(1, "a")])
        let left = try #require(room.model.transcript)
        try await room.open("s2", with: [said(1, "x", session: "s2")])
        #expect(room.model.sidebar.activeID == "s2")
        room.events.send(.event(said(2, "b")))
        room.events.send(.event(said(2, "y", session: "s2")))
        try await eventually("the open transcript follows") { room.model.transcript?.chat.order == ["x", "y"] }
        #expect(left.chat.order == ["a"])
    }

    @Test func aRevisitShowsTheKeptTranscriptAndFetchesOnlyWhatCameAfter() async throws {
        let room = try await Room.online()
        defer { room.stop() }
        try await room.open("s1", with: [said(4, "a"), said(5, "b")], before: 4, hasMore: true)
        try await room.open("s2", with: [])
        room.model.open("s1")
        #expect(room.model.transcript?.chat.order == ["a", "b"])
        #expect(room.model.transcript?.phase == .loading)
        #expect(room.model.transcript?.hasOlder == true)
        try await eventually("only the rest is asked for") { room.history.asked.last == .after(5) }
        room.history.answerEvents([said(6, "c")])
        try await eventually("the transcript caught up") { room.model.transcript?.chat.order == ["a", "b", "c"] }
    }

    @Test func aTranscriptLeftWhileLoadingIsNotKept() async throws {
        let room = try await Room.online()
        defer { room.stop() }
        room.model.open("s1")
        try await eventually("its history is asked for") { room.history.pending == 1 }
        room.model.open("s2")
        try await eventually("the other history is asked for") { room.history.pending == 2 }
        room.history.answer([said(1, "late")])
        room.history.answer([])
        try await eventually("the open transcript is ready") { room.model.transcript?.phase == .ready }
        room.model.open("s1")
        #expect(room.model.transcript?.chat.order.isEmpty == true)
        try await eventually("its history is asked from the start") { room.history.pending == 1 }
        #expect(room.history.asked == [.latest, .latest, .latest])
        room.history.answer([])
    }

    @Test func closingLeavesNothingOpenAndKeepsTheTranscriptForLater() async throws {
        let room = try await Room.online()
        defer { room.stop() }
        try await room.open("s1", with: [said(1, "a")])
        room.model.close()
        #expect(room.model.transcript == nil)
        #expect(room.model.sidebar.activeID == nil)
        room.model.open("s1")
        #expect(room.model.transcript?.chat.order == ["a"])
        try await eventually("only the rest is asked for") { room.history.asked.last == .after(1) }
        room.history.answerEvents([])
    }
}

@MainActor @Suite struct ReconnectingTheWorkspace {
    @Test func theOpenTranscriptCatchesUpWhenTheSocketConnectsAnew() async throws {
        let room = try await Room.online()
        defer { room.stop() }
        try await room.open("s1", with: [said(1, "a")])
        room.events.end(.failed("gone"))
        try await eventually("the window waits to reconnect") { !room.sleep.asked.isEmpty }
        room.sleep.wake()
        try await eventually("a second connection opens") { room.events.connections == 2 }
        room.events.hello()
        // What was said while the socket was down is in history only.
        try await eventually("the rest is asked for") { room.history.asked == [.latest, .after(1)] }
        room.history.answerEvents([said(2, "b")])
        try await eventually("the transcript caught up") { room.model.transcript?.chat.order == ["a", "b"] }
    }

    @Test func aHelloWithNothingOpenAsksForNoHistory() async throws {
        let room = try await Room.online()
        defer { room.stop() }
        #expect(room.history.asked.isEmpty)
    }
}
