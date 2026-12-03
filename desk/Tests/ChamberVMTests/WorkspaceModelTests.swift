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
    let limits = ScriptedQuotas()
    let logins = ScriptedAccounts()
    let completions = ScriptedCompletions()
    let files = ScriptedFiles()
    let pictures = ScriptedPictures()
    let keeper = ScriptedKeeper()
    let seen = ScriptedSeen()
    let startMemory = MemoryStart()
    let drafts = Drafts()
    let sleep = ManualSleep()
    let memory = Memory()
    let notifier = RecordedNotifier()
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
        let sidebar = SidebarModel(sessions: server, events: events, presence: Presence(client: "desk")) {
            await sleep.sleep($0)
        }
        let model = WorkspaceModel(
            sidebar: sidebar, history: history, actions: actions, answers: answers, starter: starter,
            settings: settings, quotas: limits, accounts: logins, completions: completions, files: files,
            pictures: pictures, keeper: keeper,
            seen: seen, notifier: notifier,
            startKeeper: startMemory,
            drafts: drafts,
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

/// Keeps what the window told the owner outside it.
@MainActor
final class RecordedNotifier: OwnerNotifier {
    enum Told: Equatable {
        case shown(Notice, aloud: Bool)
        case withdrawn(String)
    }

    private(set) var told: [Told] = []

    func show(_ notice: Notice, aloud: Bool) { told.append(.shown(notice, aloud: aloud)) }
    func withdraw(tag: String) { told.append(.withdrawn(tag)) }
}

private func listed(_ id: String) -> SessionSnapshot {
    SessionSnapshot(id: id, agent: .claude, cwd: "/p/alpha", status: .idle)
}

@MainActor @Suite struct ThePicturesOfTheOpenSession {
    private func sent(_ seq: Int, _ id: String, images: [String]) -> Event {
        Event(
            seq: seq, sessionId: "s1", type: .itemUpdated,
            item: Item(id: id, sessionId: "s1", kind: .userMessage, status: .completed, text: id, images: images))
    }

    @Test func whatTheTranscriptShowsIsFetched() async throws {
        let room = try await Room.online(listed: [listed("s1")])
        defer { room.stop() }
        try await room.open("s1", with: [sent(1, "u1", images: ["a"])])
        #expect(room.model.pictures.states == ["a": .waiting])
        try await eventually("asked") { room.pictures.calls == [ScriptedPictures.Call(id: "a", session: "s1")] }
        room.pictures.give("A")
        try await eventually("here") { room.model.pictures.states["a"] == .ready }
        // A message that arrives brings its own.
        room.events.send(.event(sent(2, "u2", images: ["b"])))
        try await eventually("asked") { room.pictures.calls.last == ScriptedPictures.Call(id: "b", session: "s1") }
    }

    @Test func aPictureOpensWholeBesideTheTalk() async throws {
        let room = try await Room.online(listed: [listed("s1")])
        defer { room.stop() }
        // With nothing open there is no talk to open it beside.
        room.model.openPicture("a")
        #expect(room.model.viewer == nil)
        try await room.open("s1", with: [sent(1, "u1", images: ["a"])])
        try await eventually("the small one is asked for") { room.pictures.calls.count == 1 }
        room.model.openPicture("a")
        let viewer = try #require(room.model.viewer)
        #expect(viewer.attached)
        #expect(viewer.path == "a")
        try await eventually("the whole one is asked for") { room.pictures.calls.count == 2 }
        room.pictures.give("small")
        room.pictures.give("WHOLE")
        try await eventually("shown") { viewer.phase == .image(Data("WHOLE".utf8)) }
    }

    @Test func aNewConnectionTriesWhatFailed() async throws {
        let room = try await Room.online(listed: [listed("s1")])
        defer { room.stop() }
        try await room.open("s1", with: [sent(1, "u1", images: ["a"])])
        try await eventually("asked") { room.pictures.calls.count == 1 }
        room.pictures.refuse()
        try await eventually("failed") { room.model.pictures.states["a"] == .failed }
        room.events.hello()
        try await eventually("asked again") { room.pictures.calls.count == 2 }
    }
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

@MainActor @Suite struct CompletingInTheWorkspace {
    @Test func theOpenSessionsComposerCompletesAsItsAgentDoes() async throws {
        let codex = SessionSnapshot(id: "s1", agent: .codex, cwd: "/p/alpha", status: .idle)
        let room = try await Room.online(listed: [codex, listed("s2")])
        defer { room.stop() }
        try await room.open("s1", with: [])
        let composer = try #require(room.model.composer)
        composer.text = "use $re"
        composer.caret(at: 7, in: composer.text)
        // Codex calls its skills with a dollar, and the list is the server's.
        #expect(composer.completion.token?.kind == .command)
        try await eventually("the commands are asked for") { room.completions.calls == [.commands] }
        room.completions.listed("review")
        try await eventually("the list") { composer.completion.isOpen }

        // Claude takes a dollar for money.
        try await room.open("s2", with: [])
        let other = try #require(room.model.composer)
        other.text = "costs $5"
        other.caret(at: 8, in: other.text)
        #expect(other.completion.token == nil)
    }
}

@MainActor @Suite struct TellingTheOwnerOutsideTheWindow {
    private let here = Attention(visible: true, focused: true)

    private func named(_ id: String, _ title: String) -> SessionSnapshot {
        var session = listed(id)
        session.title = title
        return session
    }

    private func ended(_ seq: Int, session: String) -> Event {
        Event(seq: seq, sessionId: session, type: .turnEnded, result: TurnResult(text: "Done."))
    }

    @Test func aRequestCallsTheOwnerAndItsAnswerTakesTheCallBack() async throws {
        let room = try await Room.online(listed: [named("s1", "Fix the build")])
        defer { room.stop() }
        var request = permission("r1")
        request.title = "Run make check?"
        room.events.send(.event(asks(1, request)))
        try await eventually("the call") { room.notifier.told.count == 1 }
        #expect(
            room.notifier.told == [
                .shown(
                    Notice(title: "Fix the build needs you", body: "Run make check?", session: "s1", tag: "request-r1"),
                    aloud: true)
            ])
        room.events.send(.event(asks(2, request, .requestResolved)))
        try await eventually("the call taken back") { room.notifier.told.count == 2 }
        #expect(room.notifier.told.last == .withdrawn("request-r1"))
    }

    @Test func theSessionTheOwnerLooksAtSaysNothingOutside() async throws {
        let room = try await Room.online(listed: [named("s1", "One"), named("s2", "Two")])
        defer { room.stop() }
        room.model.attend(here)
        try await room.open("s1", with: [])
        room.events.send(.event(ended(1, session: "s1")))
        room.events.send(.event(ended(2, session: "s2")))
        try await eventually("the other session's word") { !room.notifier.told.shown.isEmpty }
        #expect(room.notifier.told.shown.map(\.title) == ["Two finished"])

        // The owner looks away: the open session speaks up too.
        room.model.attend(Attention(visible: true, focused: false))
        room.events.send(.event(ended(3, session: "s1")))
        try await eventually("the open session's word") { room.notifier.told.shown.count == 2 }
        #expect(room.notifier.told.shown.last?.title == "One finished")
    }

    @Test func aWindowTheOwnerLeftForAnotherDeviceKeepsQuiet() async throws {
        let room = try await Room.online(listed: [named("s1", "One")])
        defer { room.stop() }
        room.events.active("phone")
        try await eventually("the phone") { !room.model.sidebar.presence.isOwnersLast }
        room.events.send(.event(ended(1, session: "s1")))
        try await eventually("the word") { room.notifier.told.count == 1 }
        guard case .shown(let notice, let aloud) = room.notifier.told[0] else {
            Issue.record("nothing shown")
            return
        }
        #expect(notice.title == "One finished")
        // The device the owner is at makes the sound.
        #expect(!aloud)
    }

    @Test func comingToASessionTakesItsFinishedWordBack() async throws {
        let room = try await Room.online(listed: [named("s1", "One"), named("s2", "Two")])
        defer { room.stop() }
        // A window nobody looks at takes nothing back.
        try await room.open("s1", with: [])
        #expect(room.notifier.told.isEmpty)
        room.model.attend(here)
        #expect(room.notifier.told == [.withdrawn("turn-s1")])
        try await room.open("s2", with: [])
        #expect(room.notifier.told == [.withdrawn("turn-s1"), .withdrawn("turn-s2")])
        // Looking at nothing is looking at no session.
        room.model.close()
        room.model.attend(here)
        #expect(room.notifier.told.count == 2)
    }
}

extension [RecordedNotifier.Told] {
    fileprivate var shown: [Notice] {
        compactMap { if case .shown(let notice, _) = $0 { notice } else { nil } }
    }
}

@MainActor @Suite struct KeepingTheListFromTheWindow {
    @Test func theOpenSessionDeletedHereLeavesTheWindow() async throws {
        let room = try await Room.online(listed: [listed("s1"), listed("s2")])
        defer { room.stop() }
        try await room.open("s1", with: [])
        room.model.keeping.askDelete("s1")
        room.model.keeping.delete()
        try await eventually("gone") { room.model.sidebar.session("s1") == nil }
        #expect(room.keeper.calls == [.delete("s1")])
        #expect(room.model.transcript == nil)
        #expect(room.model.composer == nil)
        #expect(room.model.sidebar.activeID == nil)
        #expect(room.memory.kept.last == .some(nil))
    }

    @Test func anotherSessionDeletedHereLeavesTheOpenOneAlone() async throws {
        let room = try await Room.online(listed: [listed("s1"), listed("s2")])
        defer { room.stop() }
        try await room.open("s1", with: [])
        room.model.keeping.askDelete("s2")
        room.model.keeping.delete()
        try await eventually("gone") { room.model.sidebar.session("s2") == nil }
        #expect(room.model.transcript?.sessionID == "s1")
        #expect(room.model.sidebar.activeID == "s1")
    }

    /// An open subagent goes with the session that spawned it.
    @Test func theOpenSubagentOfADeletedSessionLeavesTheWindow() async throws {
        var kid = listed("kid")
        kid.parentId = "s1"
        let room = try await Room.online(listed: [listed("s1"), kid])
        defer { room.stop() }
        try await room.open("kid", with: [])
        room.model.keeping.askDelete("s1")
        room.model.keeping.delete()
        try await eventually("gone") { room.model.sidebar.listed.isEmpty }
        #expect(room.model.transcript == nil)
        #expect(room.model.sidebar.activeID == nil)
    }

    @Test func theOpenSessionDeletedElsewhereLeavesTheWindow() async throws {
        let room = try await Room.online(listed: [listed("s1"), listed("s2")])
        defer { room.stop() }
        try await room.open("s1", with: [])
        room.model.keeping.beginRename("s1")
        room.events.send(.event(Event(seq: 1, sessionId: "s2", type: .sessionRemoved)))
        try await eventually("the other one is gone") { room.model.sidebar.session("s2") == nil }
        #expect(room.model.transcript?.sessionID == "s1")
        #expect(room.model.keeping.renaming == "s1")
        room.events.send(.event(Event(seq: 1, sessionId: "s1", type: .sessionRemoved)))
        try await eventually("closed") { room.model.transcript == nil }
        #expect(room.model.sidebar.activeID == nil)
        // Nobody names what is not there.
        #expect(room.model.keeping.renaming == nil)
    }

    @Test func theOpenSessionPutAwayStaysOpenAndShowsWhereItLies() async throws {
        let room = try await Room.online(listed: [listed("s1"), listed("s2")])
        defer { room.stop() }
        try await room.open("s1", with: [])
        room.model.keeping.archive("s1")
        try await eventually("put away") { room.model.sidebar.archived.map(\.session.id) == ["s1"] }
        #expect(room.model.transcript?.sessionID == "s1")
        #expect(room.model.sidebar.archivedOpen)
    }
}

@MainActor @Suite struct TellingTheServerWhatWasRead {
    private let here = Attention(visible: true, focused: true)

    private func read(upTo item: ItemID?, at: Double, ended: Double?) -> SessionSnapshot {
        var session = listed("s1")
        session.seen = Seen(item: item, at: Date(timeIntervalSince1970: 1_700_000_000 + at))
        session.endedAt = ended.map { Date(timeIntervalSince1970: 1_700_000_000 + $0) }
        return session
    }

    private func settled(_ room: Room, times: Int = 1) -> Bool {
        room.sleep.asked.filter { $0 == Visits.settle }.count >= times
    }

    @Test func theEndInViewIsToldOnceTheOwnerSettles() async throws {
        let room = try await Room.online(listed: [listed("s1")])
        defer { room.stop() }
        room.model.attend(here)
        try await room.open("s1", with: [said(1, "a"), said(2, "b")])
        #expect(!settled(room))
        // The view says the end of what was said is on screen.
        room.model.reachedEnd(true)
        try await eventually("it waits for the owner to settle") { settled(room) }
        #expect(room.seen.told.isEmpty)
        room.sleep.wake()
        try await eventually("told") { room.seen.told == [.init(session: "s1", item: "b")] }
        // And the list knows what the server answered.
        try await eventually("learned") { room.model.sidebar.session("s1")?.seen?.item == "b" }
    }

    @Test func scrolledAwayALookIsToldWithoutAPlace() async throws {
        let room = try await Room.online(listed: [read(upTo: "a", at: 500, ended: 560)])
        defer { room.stop() }
        room.model.attend(here)
        try await room.open("s1", with: [said(1, "a"), said(2, "b")])
        try await eventually("it waits") { settled(room) }
        room.sleep.wake()
        try await eventually("told") { room.seen.told == [.init(session: "s1", item: nil)] }
    }

    @Test func nothingIsToldThatTheServerKnows() async throws {
        let room = try await Room.online(listed: [read(upTo: "b", at: 560, ended: 560)])
        defer { room.stop() }
        room.model.attend(here)
        try await room.open("s1", with: [said(1, "a"), said(2, "b")])
        room.model.reachedEnd(true)
        for _ in 0..<50 { await Task.yield() }
        #expect(!settled(room))
        #expect(room.seen.told.isEmpty)
    }

    @Test func aWindowOutOfSightTellsNothing() async throws {
        let room = try await Room.online(listed: [listed("s1")])
        defer { room.stop() }
        try await room.open("s1", with: [said(1, "a")])
        room.model.reachedEnd(true)
        for _ in 0..<50 { await Task.yield() }
        #expect(!settled(room))
    }

    @Test func whatWaitedIsSaidAtOnceWhenTheWindowGoesOutOfSight() async throws {
        let room = try await Room.online(listed: [listed("s1")])
        defer { room.stop() }
        room.model.attend(here)
        try await room.open("s1", with: [said(1, "a")])
        room.model.reachedEnd(true)
        try await eventually("it waits") { settled(room) }
        room.model.attend(Attention(visible: false, focused: false))
        try await eventually("told") { room.seen.told == [.init(session: "s1", item: "a")] }
    }

    @Test func whatWaitedIsSaidAtOnceWhenTheSessionIsLeft() async throws {
        let room = try await Room.online(listed: [listed("s1"), listed("s2")])
        defer { room.stop() }
        room.model.attend(here)
        try await room.open("s1", with: [said(1, "a")])
        room.model.reachedEnd(true)
        try await eventually("it waits") { settled(room) }
        room.model.open("s2")
        try await eventually("told") { room.seen.told == [.init(session: "s1", item: "a")] }
        // The next session starts with its end not known to be in view.
        try await eventually("the other history is asked for") { room.history.pending == 1 }
        room.history.answer([said(1, "x", session: "s2")])
        try await eventually("ready") { room.model.transcript?.phase == .ready }
        for _ in 0..<50 { await Task.yield() }
        #expect(room.seen.told.count == 1)
    }

    @Test func whatIsSaidInFrontOfTheOwnerIsReadAsItComes() async throws {
        let room = try await Room.online(listed: [listed("s1")])
        defer { room.stop() }
        room.model.attend(here)
        try await room.open("s1", with: [said(1, "a")])
        room.model.reachedEnd(true)
        try await eventually("it waits") { settled(room) }
        room.events.send(.event(said(2, "b")))
        try await eventually("the event") { room.model.transcript?.chat.order == ["a", "b"] }
        try await eventually("the later look waits in its turn") { settled(room, times: 2) }
        room.sleep.wake()
        try await eventually("told") { room.seen.told.last == .init(session: "s1", item: "b") }
        #expect(room.seen.told.count == 1)
        #expect(room.model.transcript?.firstNew == nil)
    }

    @Test func whatCameWhileTheOwnerWasAwayIsMarked() async throws {
        let room = try await Room.online(listed: [read(upTo: "a", at: 500, ended: 560)])
        defer { room.stop() }
        room.model.attend(here)
        try await room.open("s1", with: [said(1, "a"), said(2, "b"), said(3, "c")])
        #expect(room.model.transcript?.firstNew == "b")
        // The server's echo of this very look does not move the mark.
        room.model.reachedEnd(true)
        try await eventually("it waits") { settled(room) }
        room.sleep.wake()
        try await eventually("learned") { room.model.sidebar.session("s1")?.seen?.item == "c" }
        let echo = read(upTo: "c", at: 600, ended: 560)
        room.events.send(.event(Event(seq: 4, sessionId: "s1", type: .sessionState, session: echo)))
        try await eventually("the echo") { room.model.sidebar.session("s1")?.seen?.at == echo.seen?.at }
        #expect(room.model.transcript?.firstNew == "b")
    }

    @Test func whatComesWhileTheWindowIsOutOfSightIsMarkedWhenItIsBack() async throws {
        let room = try await Room.online(listed: [read(upTo: "a", at: 560, ended: 560)])
        defer { room.stop() }
        room.model.attend(here)
        try await room.open("s1", with: [said(1, "a")])
        #expect(room.model.transcript?.firstNew == nil)
        room.model.attend(Attention(visible: false, focused: false))
        room.events.send(.event(said(2, "b")))
        try await eventually("the event") { room.model.transcript?.chat.order == ["a", "b"] }
        room.model.attend(here)
        #expect(room.model.transcript?.firstNew == "b")
    }

    /// The phone read on: the session's snapshot says so, with no word in
    /// the transcript.
    @Test func whatWasReadElsewhereWhileThisWindowWasOutOfSightIsNoNews() async throws {
        let room = try await Room.online(listed: [read(upTo: "a", at: 560, ended: 560)])
        defer { room.stop() }
        room.model.attend(here)
        try await room.open("s1", with: [said(1, "a")])
        room.model.attend(Attention(visible: false, focused: false))
        room.events.send(.event(said(2, "b")))
        try await eventually("the event") { room.model.transcript?.chat.order == ["a", "b"] }
        #expect(room.model.transcript?.firstNew == "b")
        let elsewhere = read(upTo: "b", at: 600, ended: 560)
        room.events.send(.event(Event(seq: 3, sessionId: "s1", type: .sessionState, session: elsewhere)))
        try await eventually("no news") { room.model.transcript?.firstNew == nil }
    }
}

@MainActor @Suite struct GoingThroughTheListByKeys {
    private func asks(_ id: String, in session: String) -> Request {
        Request(id: id, sessionId: session, kind: .permission, title: "Run", state: .pending)
    }

    private func shelf() -> [SessionSnapshot] {
        var pinned = listed("pin")
        pinned.pinned = true
        var beta = listed("b1")
        beta.cwd = "/p/beta"
        return [listed("a1"), listed("a2"), beta, pinned]
    }

    @Test func theNextAndThePreviousSessionAreThoseOfTheListAsItStands() async throws {
        let room = try await Room.online(listed: shelf())
        defer { room.stop() }
        // Nothing open: down starts at the top, which is what is pinned.
        room.model.step(1)
        #expect(room.model.sidebar.activeID == "pin")
        room.model.step(1)
        #expect(room.model.sidebar.activeID == "a1")
        room.model.step(1)
        room.model.step(1)
        #expect(room.model.sidebar.activeID == "b1")
        // The end of the list is its end.
        room.model.step(1)
        #expect(room.model.sidebar.activeID == "b1")
        room.model.step(-1)
        #expect(room.model.sidebar.activeID == "a2")
        #expect(room.model.transcript?.sessionID == "a2")
    }

    @Test func upFromNothingOpenStartsAtTheFoot() async throws {
        let room = try await Room.online(listed: shelf())
        defer { room.stop() }
        room.model.step(-1)
        #expect(room.model.sidebar.activeID == "b1")
    }

    @Test func whatAFoldHidesIsSteppedOver() async throws {
        let room = try await Room.online(listed: shelf())
        defer { room.stop() }
        room.model.sidebar.fold("/p/alpha")
        room.model.step(1)
        room.model.step(1)
        #expect(room.model.sidebar.activeID == "b1")
        // While something is looked for, the steps go through what is found,
        // which no fold hides.
        room.model.sidebar.query = "/p/"
        room.model.step(-1)
        #expect(room.model.sidebar.activeID == "a2")
    }

    @Test func anEmptyListLeadsNowhere() async throws {
        let room = try await Room.online()
        defer { room.stop() }
        room.model.step(1)
        room.model.goToNextWaiting()
        #expect(room.model.sidebar.activeID == nil)
    }

    @Test func theNextSessionThatWaitsIsGoneToRoundThoseThatDo() async throws {
        let waiting = [asks("r1", in: "a2"), asks("r2", in: "pin"), asks("r3", in: "a2")]
        let room = try await Room.online(listed: shelf(), waiting: waiting)
        defer { room.stop() }
        #expect(room.model.sidebar.waitingSessions == ["a2", "pin"])
        room.model.goToNextWaiting()
        #expect(room.model.sidebar.activeID == "a2")
        room.model.goToNextWaiting()
        #expect(room.model.sidebar.activeID == "pin")
        room.model.goToNextWaiting()
        #expect(room.model.sidebar.activeID == "a2")
    }

    @Test func theSearchFieldIsCalledAndTheListComesBackForIt() async throws {
        let room = try await Room.online(listed: shelf())
        defer { room.stop() }
        #expect(room.model.showsSidebar)
        room.model.toggleSidebar()
        #expect(!room.model.showsSidebar)
        #expect(!room.model.sidebar.wantsSearch)
        room.model.searchSessions()
        #expect(room.model.showsSidebar)
        #expect(room.model.sidebar.wantsSearch)
        // The field says when it has the keyboard.
        room.model.sidebar.searchTaken()
        #expect(!room.model.sidebar.wantsSearch)
        room.model.toggleSidebar()
        room.model.toggleSidebar()
        #expect(room.model.showsSidebar)
    }
}

@MainActor @Suite struct GoingByTheSwitcher {
    @Test func aChosenSessionOpensAndANewOneIsStartedWithItsAgent() async throws {
        var other = listed("s2")
        other.title = "Heron watch"
        other.cwd = "/p/beta"
        let room = try await Room.online(listed: [listed("s1"), other])
        defer { room.stop() }
        let switcher = room.model.switcher
        switcher.show()
        switcher.query = "heron"
        switcher.choose()
        #expect(room.model.sidebar.activeID == "s2")
        #expect(room.model.transcript?.sessionID == "s2")
        #expect(!switcher.isOpen)

        switcher.show()
        switcher.query = "new codex alpha"
        #expect(switcher.entries.map(\.kind) == [.new(agent: .codex, cwd: "/p/alpha")])
        switcher.choose()
        try await eventually("the start is asked") { room.starter.startsAsked == 1 }
        #expect(room.starter.calls.contains(.start(.codex, "/p/alpha")))
        #expect(room.model.start.startingIn == "/p/alpha")
        // The form's own agent is left as it was.
        #expect(room.model.start.agent == .claude)
    }
}

@MainActor @Suite struct TheFootOfTheListInTheWorkspace {
    private func cli(_ agent: AgentKind) -> CLIStatus {
        CLIStatus(
            agent: agent,
            capabilities: AgentCapabilities(
                steer: false, images: false, fork: false, subagents: false, permissionModes: false,
                approvalReviewer: false, login: false, quotas: false, historyImport: false), found: true)
    }

    @Test func aConnectionReadsTheQuotasAndShowsTheAccounts() async throws {
        let room = Room()
        defer { room.stop() }
        room.limits.listed = [QuotaSnapshot(agent: .codex, plan: "plus")]
        room.starter.clis = [cli(.claude), cli(.codex), cli(.opencode)]
        // Nothing is asked before the server is there.
        try await eventually("a connection opens") { room.events.connections == 1 }
        #expect(room.model.quotas.status == .idle)
        #expect(room.model.accounts.agents.isEmpty)

        room.events.hello()
        try await eventually("the quotas are read") { room.model.quotas.status == .ready }
        #expect(room.model.quotas.snapshots == [QuotaSnapshot(agent: .codex, plan: "plus")])
        try await eventually("the accounts are checked") { room.model.accounts.lines.count == 3 }
        #expect(room.model.accounts.agents == [.claude, .codex, .opencode])
        try await eventually("each has answered") { room.model.accounts.lines.allSatisfy { $0.checking == nil } }
    }

    @Test func aReportOnTheSocketReachesTheQuotas() async throws {
        let room = try await Room.online()
        defer { room.stop() }
        try await eventually("the quotas are read") { room.model.quotas.status == .ready }
        let report = QuotaSnapshot(agent: .claude, windows: [QuotaWindow(name: "five_hour", usedPct: 12)])
        room.events.send(.event(Event(seq: 1, sessionId: "s1", type: .quota, quota: report)))
        try await eventually("the report is shown") { room.model.quotas.snapshots == [report] }
    }

    @Test func aConnectionMadeAnewReadsTheQuotasAgainAndAsksAboutWhatFailed() async throws {
        let room = Room()
        defer { room.stop() }
        room.logins.failures[.codex] = "codex stopped"
        try await eventually("a connection opens") { room.events.connections == 1 }
        room.events.hello()
        try await eventually("the check failed") {
            room.model.accounts.failure == "Couldn't check the Codex account: codex stopped"
        }
        try await eventually("the quotas are read") { room.limits.listings == 1 }
        let asked = room.logins.asked.count

        room.logins.failures = [:]
        room.limits.listed = [QuotaSnapshot(agent: .codex, plan: "pro")]
        room.events.end(.failed("gone"))
        try await eventually("the window waits to reconnect") { !room.sleep.asked.isEmpty }
        room.sleep.wake()
        try await eventually("a second connection opens") { room.events.connections == 2 }
        room.events.hello()
        try await eventually("the account is asked about again") { room.model.accounts.failure == nil }
        // Only the one that failed.
        #expect(room.logins.asked.count == asked + 1)
        try await eventually("the quotas are read again") {
            room.model.quotas.snapshots == [QuotaSnapshot(agent: .codex, plan: "pro")]
        }
    }
}

@MainActor @Suite struct ForkingTheOpenSession {
    @Test func theForkOpensOnceItIsMade() async throws {
        var source = listed("s1")
        source.nativeId = "n1"
        let room = try await Room.online(listed: [source])
        defer { room.stop() }
        room.keeper.known["s1"] = source
        try await room.open("s1", with: [said(1, "a")])
        room.model.keeping.askFork("s1")
        #expect(room.model.keeping.forkForm?.session.id == "s1")
        room.model.keeping.fork()
        try await eventually("the fork is open") { room.model.sidebar.activeID == "s1-fork" }
        #expect(room.model.transcript?.sessionID == "s1-fork")
        #expect(room.keeper.calls == [.fork("s1", nil)])
    }
}
