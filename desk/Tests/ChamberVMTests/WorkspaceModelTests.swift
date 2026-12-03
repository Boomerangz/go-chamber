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
    let actions = ScriptedActions()
    let answers = ScriptedAnswers()
    let starter = ScriptedStarter()
    let settings = ScriptedSettings()
    let startMemory = MemoryStart()
    let drafts = Drafts()
    let sleep = ManualSleep()
    let memory = Memory()
    let model: WorkspaceModel
    let running: Task<Void, Never>

    /// What the window was told to keep for its next launch.
    @MainActor
    final class Memory {
        var kept: [SessionID?] = []
    }

    init(lastOpen: SessionID? = nil, listed: [SessionSnapshot] = [], waiting: [Request] = []) {
        let sleep = sleep
        let memory = memory
        server.listed = listed
        server.waiting = waiting
        let sidebar = SidebarModel(sessions: server, events: events) { await sleep.sleep($0) }
        let model = WorkspaceModel(
            sidebar: sidebar, history: history, actions: actions, answers: answers, starter: starter,
            settings: settings, startKeeper: startMemory, drafts: drafts,
            lastOpen: lastOpen,
            remember: { memory.kept.append($0) },
            sleep: { await sleep.sleep($0) })
        self.model = model
        running = Task { await model.run() }
    }

    func stop() { running.cancel() }

    /// A window online, with nothing open.
    static func online(
        lastOpen: SessionID? = nil, listed: [SessionSnapshot] = [], waiting: [Request] = []
    ) async throws -> Room {
        let room = Room(lastOpen: lastOpen, listed: listed, waiting: waiting)
        try await eventually("a connection opens") { room.events.connections == 1 }
        room.events.hello()
        try await eventually("the window is online") { room.model.sidebar.connection == .online }
        try await eventually("the list is loaded") { room.model.sidebar.isLoaded }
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

private func listed(_ id: String) -> SessionSnapshot {
    SessionSnapshot(id: id, agent: .claude, cwd: "/p/alpha", status: .idle)
}

@MainActor @Suite struct ReopeningTheLastSession {
    @Test func whatWasOpenLastTimeOpensOnceTheListHasIt() async throws {
        let room = try await Room.online(lastOpen: "s2", listed: [listed("s1"), listed("s2")])
        defer { room.stop() }
        #expect(room.model.transcript?.sessionID == "s2")
        #expect(room.model.sidebar.activeID == "s2")
        try await eventually("its history is asked for") { room.history.asked == [.latest] }
    }

    @Test func aSessionThatIsGoneIsNotOpened() async throws {
        let room = try await Room.online(lastOpen: "gone", listed: [listed("s1")])
        defer { room.stop() }
        #expect(room.model.transcript == nil)
        #expect(room.model.sidebar.activeID == nil)
    }

    @Test func whatTheOwnerOpensAndClosesIsRemembered() async throws {
        let room = try await Room.online()
        defer { room.stop() }
        room.model.open("s1")
        room.model.open("s1")
        room.model.open("s2")
        room.model.close()
        #expect(room.memory.kept == ["s1", "s2", nil])
    }

    @Test func theLastSessionIsOpenedOnlyOnce() async throws {
        let room = try await Room.online(lastOpen: "s2", listed: [listed("s1"), listed("s2")])
        defer { room.stop() }
        room.model.close()
        // A new connection loads the list again.
        room.events.end(.failed("gone"))
        try await eventually("the window waits to retry") { room.sleep.asked.count == 1 }
        room.sleep.wake()
        try await eventually("it connects again") { room.events.connections == 2 }
        room.events.hello()
        try await eventually("the list is loaded again") { room.server.sessionCalls == 2 }
        try await eventually("the window is online") { room.model.sidebar.connection == .online }
        #expect(room.model.transcript == nil)
    }

    @Test func whatTheOwnerOpenedBeforeTheListCameStays() async throws {
        let room = Room(lastOpen: "s2", listed: [listed("s1"), listed("s2")])
        defer { room.stop() }
        room.model.open("s1")
        try await eventually("a connection opens") { room.events.connections == 1 }
        room.events.hello()
        try await eventually("the list is loaded") { room.model.sidebar.isLoaded }
        #expect(room.model.transcript?.sessionID == "s1")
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

private func typed(_ seq: Int, _ id: String, _ text: String, session: String = "s1") -> Event {
    Event(
        seq: seq, sessionId: session, type: .itemUpdated,
        item: Item(id: id, sessionId: session, kind: .userMessage, status: .completed, text: text))
}

private func turn(_ seq: Int, _ type: EventType, _ status: SessionStatus, session: String = "s1") -> Event {
    Event(
        seq: seq, sessionId: session, type: type,
        session: SessionSnapshot(id: session, agent: .claude, cwd: "/p/alpha", status: status))
}

@MainActor @Suite struct ComposingInTheWorkspace {
    @Test func nothingOpenHasNoComposer() async throws {
        let room = try await Room.online(listed: [listed("s1")])
        defer { room.stop() }
        #expect(room.model.composer == nil)
        #expect(room.model.pending.isEmpty)
        room.model.submit()
        #expect(room.actions.calls.isEmpty)
        try await room.open("s1", with: [])
        #expect(room.model.composer?.sessionID == "s1")
        room.model.close()
        #expect(room.model.composer == nil)
    }

    @Test func whatIsSentShowsUntilTheTranscriptHasIt() async throws {
        let room = try await Room.online(listed: [listed("s1")])
        defer { room.stop() }
        try await room.open("s1", with: [typed(1, "u1", "hi")])
        let composer = try #require(room.model.composer)
        composer.text = "hi"
        room.model.submit()
        try await eventually("it goes out") { room.actions.calls == [.send("hi", [])] }
        #expect(composer.outbox.entries.first?.after == "u1")
        #expect(room.model.pending.map(\.value) == ["hi"])
        room.actions.accept()
        room.events.send(.event(turn(2, .turnStarted, .running)))
        room.events.send(.event(typed(3, "u2", "hi")))
        try await eventually("the transcript has it") { room.model.transcript?.chat.order == ["u1", "u2"] }
        #expect(room.model.pending.isEmpty)
    }

    @Test func theComposerKnowsWhatTheSessionIsDoing() async throws {
        let room = try await Room.online(listed: [listed("s1")])
        defer { room.stop() }
        try await room.open("s1", with: [])
        let composer = try #require(room.model.composer)
        #expect(composer.status == .idle)
        #expect(composer.online)
        room.events.send(.event(turn(1, .turnStarted, .running)))
        try await eventually("the turn shows") { composer.isBusy }
        composer.text = "wait"
        room.model.submit()
        try await eventually("it is steered") { room.actions.calls == [.steer("wait")] }
        room.actions.accept()
        composer.stop()
        try await eventually("the stop is asked") { room.actions.calls.last == .interrupt }
        room.actions.accept()
        room.events.send(.event(turn(2, .turnEnded, .idle)))
        try await eventually("the turn ended") { !composer.isBusy }
        #expect(!composer.isStopping)
    }

    @Test func aQueueKeepsGoingWhileAnotherSessionIsOpen() async throws {
        let room = try await Room.online(listed: [listed("s1"), listed("s2")])
        defer { room.stop() }
        try await room.open("s1", with: [])
        let first = try #require(room.model.composer)
        first.text = "one"
        room.model.submit()
        first.text = "two"
        room.model.submit()
        try await eventually("the first goes out") { room.actions.calls.count == 1 }
        try await room.open("s2", with: [])
        #expect(room.model.composer?.sessionID == "s2")
        #expect(room.model.pending.isEmpty)
        room.actions.accept()
        try await eventually("the second follows") { room.actions.calls == [.send("one", []), .steer("two")] }
        room.events.send(.event(turn(1, .turnStarted, .running)))
        room.events.send(.event(turn(2, .turnEnded, .interrupted)))
        try await eventually("the session left behind is followed") { first.status == .interrupted }
        // Coming back finds the same composer.
        room.model.open("s1")
        #expect(room.model.composer === first)
    }

    @Test func messagesWaitWhileTheWindowIsOffline() async throws {
        let room = try await Room.online(listed: [listed("s1")])
        defer { room.stop() }
        try await room.open("s1", with: [])
        let composer = try #require(room.model.composer)
        room.events.end(.failed("gone"))
        try await eventually("the window is offline") { !composer.online }
        composer.text = "later"
        room.model.submit()
        await Task.yield()
        #expect(room.actions.calls.isEmpty)
        room.sleep.wake()
        try await eventually("it connects again") { room.events.connections == 2 }
        room.events.hello()
        try await eventually("it goes out") { room.actions.calls == [.send("later", [])] }
    }

    @Test func aStatusMissedWhileOfflineComesWithTheList() async throws {
        let room = try await Room.online(listed: [listed("s1")])
        defer { room.stop() }
        try await room.open("s1", with: [])
        let composer = try #require(room.model.composer)
        room.server.listed = [SessionSnapshot(id: "s1", agent: .claude, cwd: "/p/alpha", status: .running)]
        room.events.end(.failed("gone"))
        try await eventually("the window waits to retry") { !room.sleep.asked.isEmpty }
        room.sleep.wake()
        try await eventually("it connects again") { room.events.connections == 2 }
        room.events.hello()
        try await eventually("the list says it runs") { composer.status == .running }
    }

    @Test func aRemovedSessionsDraftIsForgotten() async throws {
        let room = try await Room.online(listed: [listed("s1"), listed("s2")])
        defer { room.stop() }
        try await room.open("s2", with: [])
        let left = try #require(room.model.composer)
        left.text = "never sent"
        try await room.open("s1", with: [])
        #expect(room.drafts.kept == ["s2": "never sent"])
        room.events.send(.event(Event(seq: 1, sessionId: "s2", type: .sessionRemoved)))
        try await eventually("the draft is forgotten") { room.drafts.kept.isEmpty }
        room.model.open("s2")
        #expect(room.model.composer !== left)
    }
}

private func asks(_ seq: Int, _ request: Request, _ type: EventType = .requestOpened) -> Event {
    Event(seq: seq, sessionId: request.sessionId, type: type, request: request)
}

@MainActor @Suite struct RequestsInTheWorkspace {
    @Test func theOpenSessionsRequestsWaitInTheOrderTheyCame() async throws {
        let room = try await Room.online(listed: [listed("s1"), listed("s2")])
        defer { room.stop() }
        #expect(room.model.requests.isEmpty)
        try await room.open("s1", with: [])
        var late = question("q1")
        late.openedAt = Date(timeIntervalSince1970: 200)
        var early = permission("r1")
        early.openedAt = Date(timeIntervalSince1970: 100)
        room.events.send(.event(asks(1, late)))
        room.events.send(.event(asks(1, permission("x", session: "s2"))))
        room.events.send(.event(asks(2, early)))
        try await eventually("both wait") { room.model.requests.map(\.id) == ["r1", "q1"] }
        #expect(room.model.requests.first?.card.title == "Run command")
        // An answered request leaves; the other one stays as it was.
        let kept = room.model.requests[1]
        room.events.send(.event(asks(3, early, .requestResolved)))
        try await eventually("the first left") { room.model.requests.map(\.id) == ["q1"] }
        #expect(room.model.requests.first === kept)
    }

    @Test func whatWaitedBeforeTheWindowOpenedShowsToo() async throws {
        let room = try await Room.online(listed: [listed("s1")], waiting: [permission("r1")])
        defer { room.stop() }
        try await room.open("s1", with: [])
        #expect(room.model.requests.map(\.id) == ["r1"])
        room.model.close()
        #expect(room.model.requests.isEmpty)
    }

    @Test func anAnswerGoesToTheServer() async throws {
        let room = try await Room.online(listed: [listed("s1")], waiting: [permission("r1")])
        defer { room.stop() }
        try await room.open("s1", with: [])
        room.model.requests.first?.allowForSession()
        try await eventually("the answer goes out") { room.answers.pending == 1 }
        #expect(room.answers.sent == [.init(answer: .allowForSession, request: "r1", session: "s1")])
    }

    @Test func aHalfMadeAnswerSurvivesALookElsewhere() async throws {
        let room = try await Room.online(
            listed: [listed("s1"), listed("s2")], waiting: [permission("r1"), permission("r2", session: "s2")])
        defer { room.stop() }
        try await room.open("s1", with: [])
        let first = try #require(room.model.requests.first)
        first.denying = true
        first.reason = "not yet"
        try await room.open("s2", with: [])
        #expect(room.model.requests.map(\.id) == ["r2"])
        room.model.open("s1")
        #expect(room.model.requests.first === first)
        #expect(room.model.requests.first?.reason == "not yet")
        // Once the request is gone, so is what was typed for it.
        room.events.send(.event(asks(1, permission("r1"), .requestResolved)))
        try await eventually("the request left") { room.model.requests.isEmpty }
        room.events.send(.event(asks(2, permission("r1"))))
        try await eventually("it is asked anew") { room.model.requests.count == 1 }
        #expect(room.model.requests.first !== first)
    }

    @Test func theOpenSessionHasItsSettings() async throws {
        var chosen = listed("s1")
        chosen.model = "opus"
        let room = try await Room.online(listed: [chosen, listed("s2")])
        defer { room.stop() }
        #expect(room.model.settings == nil)
        try await room.open("s1", with: [])
        let settings = try #require(room.model.settings)
        #expect(settings.sessionID == "s1")
        #expect(settings.choice.model == "opus")
        // Its agent's models are asked for, to call the model by its name.
        try await eventually("the models are asked for") { room.settings.listsAsked == 1 }
        #expect(room.settings.calls == [.models(.claude, nil, anew: false)])
        room.settings.list([ModelInfo(id: "opus", name: "Opus")])
        try await eventually("the name is known") { settings.modelLabel == "Opus" }

        // Another session of the agent reads the same list.
        try await room.open("s2", with: [])
        #expect(room.model.settings?.sessionID == "s2")
        #expect(room.model.settings?.modelLabel == "Default model")
        #expect(room.model.settings?.options.map(\.id) == ["opus"])
        #expect(room.settings.calls.count == 1)
        room.model.close()
        #expect(room.model.settings == nil)
    }

    @Test func theSessionsAgentDecidesWhatCanBeAllowed() async throws {
        let codex = SessionSnapshot(id: "s1", agent: .codex, cwd: "/p/alpha", status: .running)
        var bare = permission("r1")
        bare.payload = .object(["toolName": .string("command")])
        let room = try await Room.online(listed: [codex], waiting: [bare])
        defer { room.stop() }
        try await room.open("s1", with: [])
        guard case .permission(let permission)? = room.model.requests.first?.card.body else {
            Issue.record("no permission")
            return
        }
        #expect(permission.perSession)
    }
}
