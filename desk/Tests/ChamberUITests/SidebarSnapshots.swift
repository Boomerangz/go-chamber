import AppKit
import ChamberCore
import ChamberVM
import ChamberWire
import Foundation
import SwiftUI
import Testing

@testable import ChamberUI

// MARK: - A server made of fixed answers

struct CannedSessions: SessionsSource {
    var listed: [SessionSnapshot] = []
    var waiting: [Request] = []

    func sessions() async throws -> [SessionSnapshot] { listed }
    func requests() async throws -> [Request] { waiting }
}

/// Finds the same in the messages whatever is asked, or refuses.
struct CannedSearch: MessageSearch {
    var hits: [SearchHit] = []
    var refusal: String?

    func search(_ query: String) async throws -> [SearchHit] {
        if let refusal { throw CannedRefusal(text: refusal) }
        return hits
    }
}

@MainActor
final class CannedEvents: EventsSource {
    enum Script {
        case online(protocol: Int)
        case refused
        case down
    }

    private let script: Script
    private var kept: [AsyncThrowingStream<SocketFrame, any Error>.Continuation] = []

    init(_ script: Script) { self.script = script }

    func open() -> EventLine {
        EventLine(frames: frames()) { _ in }
    }

    private func frames() -> AsyncThrowingStream<SocketFrame, any Error> {
        let (stream, continuation) = AsyncThrowingStream<SocketFrame, any Error>.makeStream()
        switch script {
        case .online(let version):
            let hello = ServerVersionFrame(type: Wire.frameServerVersion, version: "1.4.0", protocol: version)
            continuation.yield(.serverVersion(hello))
            kept.append(continuation)
        case .refused:
            continuation.finish(throwing: SocketEnd.unauthorized)
        case .down:
            continuation.finish(throwing: SocketEnd.failed("connection refused"))
        }
        return stream
    }
}

/// A sidebar model brought to rest on canned answers.
@MainActor
final class Staged {
    let model: SidebarModel
    private let running: Task<Void, Never>

    init(
        _ sessions: [SessionSnapshot] = [], waiting: [Request] = [],
        events: CannedEvents.Script = .online(protocol: Wire.protocolVersion), search: CannedSearch = CannedSearch()
    ) async throws {
        let model = SidebarModel(
            sessions: CannedSessions(listed: sessions, waiting: waiting), events: CannedEvents(events), search: search
        ) { _ in try? await Task.sleep(for: .seconds(3600)) }
        self.model = model
        running = Task { await model.run() }
        for _ in 0..<5000 {
            switch (events, model.connection) {
            case (.online, .online) where model.isLoaded, (.refused, .unauthorized), (.down, .offline): return
            default: try await Task.sleep(for: .milliseconds(1))
            }
        }
        throw CancellationError()
    }

    deinit { running.cancel() }

    /// Types into the search field and waits for the server's answer, not
    /// for the pause the typing is given.
    func look(for query: String) async throws {
        model.query = query
        model.retrySearch()
        // The asking starts once this task lets go of the main actor.
        try await Task.sleep(for: .milliseconds(30))
        for _ in 0..<5000 where model.messageSearch == .searching {
            try await Task.sleep(for: .milliseconds(1))
        }
    }
}

// MARK: - What the sidebar shows

let noon = ISO8601DateFormatter().date(from: "2026-09-25T12:00:00Z")!

/// The ages and dividers are the same on a machine in any time zone.
let utc: Calendar = {
    var calendar = Calendar(identifier: .gregorian)
    calendar.timeZone = TimeZone(identifier: "UTC")!
    return calendar
}()

private func session(
    _ id: String, _ title: String, agent: AgentKind = .claude, cwd: String = "/Users/me/Develop/go-chamber",
    status: SessionStatus = .detached, minutesAgo: Double, unseen: Bool = false, pinned: Bool? = nil,
    parentId: String? = nil, branch: String? = nil, archivedDaysAgo: Double? = nil
) -> SessionSnapshot {
    let at = noon.addingTimeInterval(-60 * minutesAgo)
    return SessionSnapshot(
        pinned: pinned, id: id, agent: agent, cwd: cwd, nativeId: "native-\(id)", parentId: parentId, status: status,
        title: title, activeAt: at,
        worktree: branch.map { Worktree(repo: cwd, path: "/w", branch: $0, base: "main") },
        archivedAt: archivedDaysAgo.map { noon.addingTimeInterval(-86_400 * $0) },
        seen: unseen ? nil : Seen(at: at), endedAt: status == .running ? nil : at)
}

/// What was put away on earlier days: one with a subagent that went along.
let putAway: [SessionSnapshot] = [
    session("away1", "Спайк: транскрипт на TextKit 2", minutesAgo: 60 * 80, archivedDaysAgo: 2),
    session("away1kid", "Measure 5k blocks", minutesAgo: 60 * 81, parentId: "away1"),
    session("away2", "Old quota experiments", agent: .codex, minutesAgo: 60 * 300, archivedDaysAgo: 9),
]

/// Answers the list's housekeeping at once: a session put away comes back
/// put away, and so on.
struct CannedKeeper: SessionKeeper {
    var sessions: [SessionSnapshot] = busyDay
    var refusal: String?

    private func changed(_ id: SessionID, _ change: (inout SessionSnapshot) -> Void) throws -> SessionSnapshot {
        if let refusal { throw CannedRefusal(text: refusal) }
        var session =
            sessions.first { $0.id == id } ?? SessionSnapshot(id: id, agent: .claude, cwd: "/p", status: .idle)
        change(&session)
        return session
    }

    func rename(_ session: SessionID, to title: String) async throws -> SessionSnapshot {
        try changed(session) { $0.title = title }
    }
    func setPinned(_ on: Bool, of session: SessionID) async throws -> SessionSnapshot {
        try changed(session) { $0.pinned = on }
    }
    func archive(_ session: SessionID) async throws -> SessionSnapshot {
        try changed(session) { $0.archivedAt = noon }
    }
    func unarchive(_ session: SessionID) async throws -> SessionSnapshot {
        try changed(session) { $0.archivedAt = nil }
    }
    func delete(_ session: SessionID) async throws { _ = try changed(session) { _ in } }
    func interrupt(_ session: SessionID) async throws { _ = try changed(session) { _ in } }
    func fork(_ session: SessionID, as agent: AgentKind?) async throws -> SessionSnapshot {
        try changed(session) { $0.id += "-fork" }
    }
}

struct CannedRefusal: Error, CustomStringConvertible {
    var text: String
    var description: String { text }
}

/// A day's work: something pinned, something running with a subagent,
/// something waiting, something new, and a quiet second project.
let busyDay: [SessionSnapshot] = [
    session("pin", "Нативный клиент: план и фазы", minutesAgo: 190, pinned: true),
    session("run", "Sidebar view model that follows the server", status: .running, minutesAgo: 1),
    session("kid", "Explore the web sidebar", status: .running, minutesAgo: 1, parentId: "run"),
    session("ask", "Починить флейки в pty", agent: .codex, status: .idle, minutesAgo: 12),
    session("news", "Wire constants for the Swift client", status: .idle, minutesAgo: 47, unseen: true),
    session(
        "tree", "Terminal resume protocol v2", status: .interrupted, minutesAgo: 300, branch: "chamber/term-resume"),
    session("old", "Quota meters near the limit", agent: .opencode, minutesAgo: 60 * 26),
    session("docs", "Smoke checklist", agent: .native, cwd: "/Users/me/Develop/notes", minutesAgo: 60 * 50),
]

let asking = [
    Request(
        id: "r1", sessionId: "ask", kind: .permission, title: "Run command",
        prompt: "Codex wants to run: go test ./internal/adapters/pty -race -count=20",
        payload: .object([
            "toolName": .string("command"),
            "input": .object(["command": .string("go test ./internal/adapters/pty -race -count=20")]),
        ]), state: .pending)
]

private func cli(_ agent: AgentKind, found: Bool = true, hint: String? = nil, forks: Bool = false) -> CLIStatus {
    let none = AgentCapabilities(
        steer: false, images: false, fork: forks, subagents: false, permissionModes: false, approvalReviewer: false,
        login: false, quotas: false, historyImport: false)
    return CLIStatus(agent: agent, capabilities: none, found: found, hint: hint)
}

private let claudeEfforts = ["low", "medium", "high", "xhigh", "max"]

/// What the Claude CLI offers.
let claudeModels = [
    ModelInfo(
        id: "fable", name: "Fable", description: "Most capable, for the hardest long-running work",
        efforts: claudeEfforts),
    ModelInfo(id: "opus", name: "Opus", description: "Deep reasoning for complex tasks", efforts: claudeEfforts),
    ModelInfo(
        id: "sonnet", name: "Sonnet", description: "Fast and capable for everyday coding", efforts: claudeEfforts),
    ModelInfo(id: "haiku", name: "Haiku", description: "Fastest, for quick and simple tasks"),
]

/// A list through several providers, kept from before, with a default named.
let routedModels = [
    ModelInfo(
        stale: true, id: "anthropic/claude-opus", name: "Claude Opus", provider: "Anthropic",
        efforts: ["high", "max"]),
    ModelInfo(
        id: "anthropic/claude-haiku", name: "Claude Haiku", description: "small and quick", provider: "Anthropic"),
    ModelInfo(
        id: "openai/gpt-5.1-codex", name: "GPT-5.1 Codex", provider: "OpenAI", efforts: ["minimal", "low", "high"],
        default: true),
    ModelInfo(id: "openai/gpt-5.1-mini", name: "GPT-5.1 mini", provider: "OpenAI"),
    ModelInfo(id: "openrouter/qwen3-coder", name: "Qwen3 Coder", description: "262k context", provider: "OpenRouter"),
]

/// A server with every agent but Codex installed.
let withoutCodex = [
    cli(.claude), cli(.codex, found: false, hint: "npm i -g @openai/codex"), cli(.opencode), cli(.native),
]

let develop = FolderListing(
    path: "/Users/me/Develop", parent: "/Users/me", home: "/Users/me",
    folders: [
        Folder(name: "agent-reflection", path: "/Users/me/Develop/agent-reflection", repo: true),
        Folder(name: "go-chamber", path: "/Users/me/Develop/go-chamber", repo: true),
        Folder(name: "notes", path: "/Users/me/Develop/notes"),
        Folder(name: "scratch", path: "/Users/me/Develop/scratch"),
    ])

private func option(_ label: String, _ description: String? = nil) -> JSONValue {
    var fields: [String: JSONValue] = ["label": .string(label)]
    if let description { fields["description"] = .string(description) }
    return .object(fields)
}

/// A question with one answer and one with several, half answered.
let wondering = [
    Request(
        id: "q1", sessionId: "ask", kind: .question, title: "Question", prompt: "Claude has a question",
        payload: .object([
            "toolName": .string("AskUserQuestion"),
            "input": .object([
                "questions": .array([
                    .object([
                        "question": .string("Где чинить порядок закрытия?"), "header": .string("Подход"),
                        "options": .array([
                            option("В Close", "дождаться ребёнка, потом закрыть pty"),
                            option("В reaper", "общий сборщик для всех сессий"),
                        ]),
                    ]),
                    .object([
                        "question": .string("Which checks should run after the fix?"), "multiSelect": .bool(true),
                        "custom": .bool(false),
                        "options": .array([option("go vet"), option("race, 20 runs"), option("the whole suite")]),
                    ]),
                ])
            ]),
        ]), state: .pending),
    Request(id: "q2", sessionId: "ask", kind: .permission, state: .pending),
]

let planning = [
    Request(
        id: "p1", sessionId: "ask", kind: .permission, title: "Ready to code?",
        payload: .object([
            "toolName": .string("ExitPlanMode"),
            "input": .object([
                "plan": .string(
                    "## Порядок закрытия\n\n1. Дождаться ребёнка в `Close`.\n2. Закрыть pty.\n3. Прогнать "
                        + "тест **20 раз** с `-race`.\n\n```go\n_ = cmd.Wait()\nreturn pty.Close()\n```\n")
            ]),
            "suggestions": .array([.object(["type": .string("setMode"), "mode": .string("acceptEdits")])]),
        ]), state: .pending)
]

let filling = [
    Request(
        id: "e1", sessionId: "ask", kind: .elicitation, title: "github",
        payload: .object([
            "message": .string("Which repository should the issue go to?"),
            "requestedSchema": .object([
                "required": .array([.string("repo")]),
                "properties": .object([
                    "repo": .object(["type": .string("string"), "title": .string("Repository")]),
                    "draft": .object([
                        "type": .string("boolean"), "title": .string("Open as a draft"),
                        "description": .string("Nobody is notified until it is published."),
                    ]),
                ]),
            ]),
        ]), state: .pending)
]

@MainActor @Suite(.serialized, .enabled(if: Snapshot.canRender)) struct SidebarSnapshots {
    private let size = CGSize(width: 300, height: 520)

    private func sidebar(_ staged: Staged, keeping: KeepingModel? = nil, pointed: SessionID? = nil) -> some View {
        SidebarView(
            model: staged.model, keeping: keeping, now: noon, pointed: pointed, open: { _ in }, changeServer: {}
        )
        .environment(\.marksHoldStill, true)
        .environment(\.calendar, utc)
    }

    private func keeping(_ staged: Staged, refusal: String? = nil) -> KeepingModel {
        KeepingModel(keeper: CannedKeeper(refusal: refusal), sidebar: staged.model) { _ in
            try? await Task.sleep(for: .seconds(3600))
        }
    }

    /// What is put away, unfolded, with a request waiting in it; the row
    /// the pointer is over offers its menu.
    @Test(arguments: [false, true]) func whatIsPutAway(dark: Bool) async throws {
        var waits = asking[0]
        waits.sessionId = "away1kid"
        let staged = try await Staged(Array(busyDay.prefix(4)) + putAway, waiting: [waits])
        staged.model.activeID = "away2"
        let verdict = try Snapshot.verify(
            sidebar(staged, keeping: keeping(staged), pointed: "ask"),
            named: dark ? "sidebar-archived-dark" : "sidebar-archived", size: size, dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    /// A session being named in its row, over the fold of what is put
    /// away and the word that one more just went there.
    @Test func aSessionBeingNamedAndOneJustPutAway() async throws {
        let staged = try await Staged(busyDay + putAway)
        let keeping = keeping(staged)
        keeping.archive("old")
        for _ in 0..<5000 where keeping.word == nil { try await Task.sleep(for: .milliseconds(1)) }
        keeping.beginRename("news")
        keeping.name = "Wire constants, Swift side"
        let verdict = try Snapshot.verify(sidebar(staged, keeping: keeping), named: "sidebar-renaming", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func somethingThatCouldNotBeDone() async throws {
        let staged = try await Staged(busyDay)
        let keeping = keeping(staged, refusal: "session is busy: a turn is running")
        keeping.askDelete("run")
        keeping.delete()
        for _ in 0..<5000 where keeping.word == nil { try await Task.sleep(for: .milliseconds(1)) }
        let verdict = try Snapshot.verify(sidebar(staged, keeping: keeping), named: "sidebar-refused", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test(arguments: [false, true]) func aBusyDay(dark: Bool) async throws {
        let staged = try await Staged(busyDay, waiting: asking)
        staged.model.activeID = "run"
        let verdict = try Snapshot.verify(
            sidebar(staged), named: dark ? "sidebar-busy-dark" : "sidebar-busy", size: size, dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aFoldedProjectAndOneShownWhole() async throws {
        let many = (1...7).map { index in
            session("s\(index)", "Session number \(index)", minutesAgo: 60 * 20 * Double(index))
        }
        let staged = try await Staged(many + [busyDay[7]])
        staged.model.show(.all, in: "/Users/me/Develop/go-chamber")
        staged.model.fold("/Users/me/Develop/notes")
        let verdict = try Snapshot.verify(sidebar(staged), named: "sidebar-folds", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    /// Looking for a word: the sessions that have it in their names, the
    /// one put away among them, then those the server found it said in.
    @Test(arguments: [false, true]) func lookingForAWord(dark: Bool) async throws {
        let said = CannedSearch(hits: [
            SearchHit(sessionId: "old", itemId: "i0", snippet: "listed for its name already", matches: 1),
            SearchHit(
                sessionId: "run", itemId: "i1",
                snippet: "…the [[quota]] meter reads 92% an hour before the [[quota]] window resets, so the bar…",
                matches: 3),
            SearchHit(sessionId: "docs", itemId: "i2", snippet: "Check the [[Quota]] line after a refresh", matches: 1),
        ])
        let staged = try await Staged(busyDay + putAway, search: said)
        staged.model.activeID = "docs"
        staged.model.fold("/Users/me/Develop/go-chamber")
        try await staged.look(for: "quota")
        let verdict = try Snapshot.verify(
            sidebar(staged), named: dark ? "sidebar-search-dark" : "sidebar-search", size: size, dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func lookingForWhatIsNowhere() async throws {
        let staged = try await Staged(busyDay + putAway)
        try await staged.look(for: "heron")
        let verdict = try Snapshot.verify(sidebar(staged), named: "sidebar-search-empty", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aSearchOfMessagesThatFailed() async throws {
        let staged = try await Staged(busyDay, search: CannedSearch(refusal: "the server is restarting"))
        try await staged.look(for: "wire")
        let verdict = try Snapshot.verify(sidebar(staged), named: "sidebar-search-failed", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func noSessionsYet() async throws {
        let staged = try await Staged()
        let verdict = try Snapshot.verify(sidebar(staged), named: "sidebar-empty", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aServerThatWentAway() async throws {
        let staged = try await Staged(events: .down)
        let verdict = try Snapshot.verify(sidebar(staged), named: "sidebar-offline", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aServerThatRefusesTheToken() async throws {
        let staged = try await Staged(events: .refused)
        let verdict = try Snapshot.verify(sidebar(staged), named: "sidebar-unauthorized", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aServerOfAnotherProtocol() async throws {
        let staged = try await Staged(busyDay, events: .online(protocol: Wire.protocolVersion + 1))
        let verdict = try Snapshot.verify(sidebar(staged), named: "sidebar-version", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test(.enabled(if: ProcessInfo.processInfo.environment["SNAPSHOT_RECORD"] != "1"))
    func aChangedViewIsCaught() async throws {
        let staged = try await Staged(busyDay, waiting: asking)
        staged.model.activeID = "run"
        // The same day with another session open is not the reference.
        _ = try Snapshot.verify(sidebar(staged), named: "sidebar-busy", size: size)
        staged.model.activeID = "news"
        let verdict = try Snapshot.verify(sidebar(staged), named: "sidebar-busy", size: size)
        #expect(!verdict.matched, "\(verdict)")
        try? FileManager.default.removeItem(at: Snapshot.folder.appending(path: "sidebar-busy.failed.png"))
    }
}

@MainActor @Suite(.serialized, .enabled(if: Snapshot.canRender)) struct WorkspaceSnapshots {
    private let size = CGSize(width: 1000, height: 560)

    private func workspace(_ model: WorkspaceModel, notice: String? = nil) -> some View {
        Workspace(model: model, notice: notice, now: noon, changeServer: {})
            .environment(\.marksHoldStill, true)
            .environment(\.calendar, utc)
    }

    /// The window on a busy day, with a session open once its transcript
    /// has come.
    private func room(
        open id: SessionID? = nil, history: CannedHistory = CannedHistory(), sessions: [SessionSnapshot] = busyDay,
        actions: NoActions = NoActions(), waiting: [Request] = asking, pauses: Duration = .seconds(3600),
        files: CannedFiles = CannedFiles()
    ) async throws -> (model: WorkspaceModel, staged: Staged) {
        let staged = try await Staged(sessions, waiting: waiting)
        let model = WorkspaceModel(
            sidebar: staged.model, history: history, actions: actions, answers: actions, starter: actions,
            settings: actions, completions: actions, files: files, keeper: CannedKeeper(sessions: sessions),
            sleep: { _ in try? await Task.sleep(for: pauses) })
        guard let id else { return (model, staged) }
        model.open(id)
        for _ in 0..<5000 where model.transcript?.phase == .loading { try await Task.sleep(for: .milliseconds(1)) }
        // The heading names the model once its agent's list is here.
        for _ in 0..<5000 where model.settings.map({ $0.shelf.models == nil && $0.shelf.failure == nil }) == true {
            try await Task.sleep(for: .milliseconds(1))
        }
        return (model, staged)
    }

    /// The busy day with one session set up another way.
    private func day(_ id: SessionID, _ change: (inout SessionSnapshot) -> Void) -> [SessionSnapshot] {
        busyDay.map { session in
            var session = session
            if session.id == id { change(&session) }
            return session
        }
    }

    /// A menu as its popover shows it, from the top of the picture.
    private func menu(_ view: some View) -> some View {
        view.frame(maxHeight: .infinity, alignment: .top)
            .background(Theme.paper)
            .environment(\.marksHoldStill, true)
    }

    /// The switcher over the window: what waits first, the open session
    /// tagged, then the sessions it can start where the owner is.
    @Test(arguments: [false, true]) func theSwitcherOverTheWindow(dark: Bool) async throws {
        let room = try await room(open: "ask", history: CannedHistory(events: shortTalk))
        room.model.switcher.show()
        room.model.switcher.move(1)
        let verdict = try Snapshot.verify(
            workspace(room.model), named: dark ? "switcher-dark" : "switcher", size: size, dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    /// A few letters: the ones that matched stand over a rule, and what
    /// was put away comes last under its heading.
    @Test func theSwitcherWithLettersTyped() async throws {
        let room = try await room(sessions: busyDay + putAway)
        room.model.switcher.show()
        room.model.switcher.query = "quo"
        let verdict = try Snapshot.verify(workspace(room.model), named: "switcher-query", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func theSwitcherWithNothingFound() async throws {
        let room = try await room()
        room.model.switcher.show()
        room.model.switcher.query = "zebra crossing"
        let verdict = try Snapshot.verify(workspace(room.model), named: "switcher-nothing", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    /// More to go to than the panel holds: the list scrolls under the field.
    @Test func theSwitcherWithALongList() async throws {
        let many = (1...24).map { index in
            session("s\(index)", "Session number \(index)", minutesAgo: 30 * Double(index))
        }
        let room = try await room(sessions: many, waiting: [])
        room.model.switcher.show()
        let verdict = try Snapshot.verify(workspace(room.model), named: "switcher-long", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    /// The window in another reading setup. The scheme is the app's own
    /// for the time of one picture: nothing else is drawn meanwhile.
    private func dressed(
        _ setup: Appearance, _ model: WorkspaceModel, named name: String, size: CGSize, dark: Bool = false
    ) throws -> Snapshot.Verdict {
        Theme.scheme.current = setup.colours
        defer { Theme.scheme.current = Schemes.chamber }
        return try Snapshot.verify(
            workspace(model).environment(\.look, Look(setup)), named: name, size: size, dark: dark)
    }

    @Test func theWindowInAnotherScheme() async throws {
        let room = try await room(open: "ask", history: CannedHistory(events: shortTalk))
        var setup = Appearance()
        setup.scheme = "solarized"
        let light = try dressed(setup, room.model, named: "workspace-solarized", size: size)
        #expect(light.matched, "\(light)")
        setup.scheme = "nord"
        let dark = try dressed(setup, room.model, named: "workspace-nord-dark", size: size, dark: true)
        #expect(dark.matched, "\(dark)")
    }

    @Test func theTranscriptLargeAndWideWithTheAgentsInColour() async throws {
        let room = try await room(open: "ask", history: CannedHistory(events: shortTalk))
        var setup = Appearance()
        setup.text = .large
        setup.wide = true
        setup.agentIcons = .color
        let wide = CGSize(width: 1500, height: 560)
        let verdict = try dressed(setup, room.model, named: "workspace-large-wide", size: wide)
        #expect(verdict.matched, "\(verdict)")
        setup.text = .small
        setup.wide = false
        let small = try dressed(setup, room.model, named: "workspace-small", size: size)
        #expect(small.matched, "\(small)")
    }

    // The window at its smallest, and at sizes between: nothing is cut
    // off, the name of the session keeps the room there is.
    @Test(arguments: [CGSize(width: 640, height: 400), CGSize(width: 820, height: 520)])
    func aSessionOpenInASmallWindow(size: CGSize) async throws {
        let room = try await room(open: "ask", history: CannedHistory(events: shortTalk))
        let verdict = try Snapshot.verify(workspace(room.model), named: "workspace-\(Int(size.width))", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    // Zoomed, the window is drawn larger in the room of its least size.
    @Test(arguments: [75, 150, 200]) func aSessionOpenZoomed(percent: Int) async throws {
        let room = try await room(open: "ask", history: CannedHistory(events: shortTalk))
        let keeper = MemoryAppearance()
        keeper.appearance.interfaceZoom = percent
        let zoom = CGFloat(percent) / 100
        let view = Dressed(by: AppearanceModel(keeper: keeper), minimum: CGSize(width: 640, height: 400)) {
            workspace(room.model)
        }
        let verdict = try Snapshot.verify(
            view, named: "workspace-zoom-\(percent)", size: CGSize(width: 760 * zoom, height: 460 * zoom))
        #expect(verdict.matched, "\(verdict)")
    }

    /// The list put away: the open session has the whole window.
    @Test func theListPutAway() async throws {
        let room = try await room(open: "ask", history: CannedHistory(events: shortTalk))
        room.model.toggleSidebar()
        let verdict = try Snapshot.verify(workspace(room.model), named: "workspace-no-sidebar", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func nothingOpenYet() async throws {
        let room = try await room()
        let verdict = try Snapshot.verify(workspace(room.model), named: "workspace-nothing-open", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test(arguments: [false, true]) func aSessionOpen(dark: Bool) async throws {
        let room = try await room(open: "ask", history: CannedHistory(events: shortTalk))
        let verdict = try Snapshot.verify(
            workspace(room.model), named: dark ? "workspace-open-dark" : "workspace-open", size: size, dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    /// A window where the owner followed a link to a file.
    private func reading(_ link: String) async throws -> WorkspaceModel {
        let code = (1...60).map { "func step\($0)() error { return run(\($0)) }" }.joined(separator: "\n")
        let room = try await room(
            open: "ask", history: CannedHistory(events: shortTalk),
            files: CannedFiles(files: ["internal/app/steps.go": Data(code.utf8)]))
        #expect(room.model.follow(link) == nil)
        for _ in 0..<5000 where room.model.viewer?.phase == .loading { try await Task.sleep(for: .milliseconds(1)) }
        return room.model
    }

    @Test func aFileLiesOverTheTranscriptInAWindowWithNoRoomBeside() async throws {
        let model = try await reading("internal/app/steps.go#L12")
        let verdict = try Snapshot.verify(workspace(model), named: "workspace-file-over", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aFileStandsBesideTheTranscriptInAWideWindow() async throws {
        let model = try await reading("internal/app/steps.go#L12")
        let verdict = try Snapshot.verify(
            workspace(model), named: "workspace-file-beside", size: CGSize(width: 1600, height: 560))
        #expect(verdict.matched, "\(verdict)")
    }

    /// The heading of a session put away, its name being typed there.
    @Test func aHeadingBeingNamedOfASessionPutAway() async throws {
        let sessions = day("ask") { $0.archivedAt = noon.addingTimeInterval(-86_400) }
        let room = try await room(open: "ask", history: CannedHistory(events: shortTalk), sessions: sessions)
        room.model.keeping.beginRename("ask", in: .heading)
        room.model.keeping.name = "Гонка в закрытии pty"
        let named = try Snapshot.verify(workspace(room.model), named: "workspace-heading-naming", size: size)
        #expect(named.matched, "\(named)")
        room.model.keeping.cancelRename()
        let archived = try Snapshot.verify(workspace(room.model), named: "workspace-heading-archived", size: size)
        #expect(archived.matched, "\(archived)")
    }

    private func forkQuestion(_ change: (inout ForkForm) -> Void = { _ in }) -> some View {
        var form = ForkForm(
            session: busyDay.first { $0.id == "ask" } ?? busyDay[0],
            agents: [
                cli(.claude, forks: true), cli(.codex, forks: true),
                cli(.opencode, found: false, hint: "brew install opencode"), cli(.native, forks: true),
            ])
        change(&form)
        return menu(ForkMenu(form: form, pick: { _ in }, cancel: {}, create: {}))
    }

    @Test(arguments: [false, true]) func theQuestionBeforeAFork(dark: Bool) throws {
        let verdict = try Snapshot.verify(
            forkQuestion(), named: dark ? "fork-menu-dark" : "fork-menu", size: CGSize(width: 300, height: 330),
            dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aForkForAnotherAgentAndOneThatCannotBeMade() throws {
        let other = try Snapshot.verify(
            forkQuestion { $0.picked = $0.session.agent == .codex ? .claude : .codex }, named: "fork-menu-other",
            size: CGSize(width: 300, height: 330))
        #expect(other.matched, "\(other)")
        let blocked = try Snapshot.verify(
            forkQuestion { form in
                form.agents = form.agents.map { cli($0.agent, found: $0.found, hint: $0.hint, forks: false) }
            }, named: "fork-menu-blocked", size: CGSize(width: 300, height: 330))
        #expect(blocked.matched, "\(blocked)")
    }

    @Test func aSessionWithNothingSaid() async throws {
        let room = try await room(open: "ask")
        let verdict = try Snapshot.verify(workspace(room.model), named: "workspace-open-empty", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aTranscriptThatCouldNotBeLoaded() async throws {
        let down = CannedHistory(failure: HistoryUnavailable(reason: "the server does not answer", notFound: false))
        let room = try await room(open: "ask", history: down)
        let verdict = try Snapshot.verify(workspace(room.model), named: "workspace-open-failed", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test(arguments: [false, true]) func messagesOnTheirWayToARunningTurn(dark: Bool) async throws {
        let room = try await room(
            open: "run", history: CannedHistory(events: shortTalk), actions: NoActions(manner: .silent))
        let composer = try #require(room.model.composer)
        composer.text = "Сначала прогони тесты, потом уже правь."
        room.model.submit()
        composer.text = "And keep the diff small:\nno drive-by renames."
        room.model.submit()
        composer.text = "One more thing while you are at it:\nthe footer wraps on a narrow window,\nlook at that too"
        for _ in 0..<2000 where composer.outbox.inFlight == nil { try await Task.sleep(for: .milliseconds(1)) }
        let verdict = try Snapshot.verify(
            workspace(room.model), named: dark ? "workspace-sending-dark" : "workspace-sending", size: size,
            dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aTurnCutShortThatWouldNotGoOn() async throws {
        let room = try await room(
            open: "tree", history: CannedHistory(events: shortTalk),
            actions: NoActions(manner: .refusing("the agent's CLI is not installed")))
        let composer = try #require(room.model.composer)
        composer.resume()
        for _ in 0..<2000 where composer.failure == nil { try await Task.sleep(for: .milliseconds(1)) }
        let verdict = try Snapshot.verify(workspace(room.model), named: "workspace-interrupted", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test(arguments: [false, true]) func aQuestionHalfAnswered(dark: Bool) async throws {
        let room = try await room(open: "ask", history: CannedHistory(events: shortTalk), waiting: wondering)
        let request = try #require(room.model.requests.first)
        guard case .questions(let questions) = request.card.body else { return }
        request.answers.toggle("В Close", in: questions[0])
        request.answers.toggle("race, 20 runs", in: questions[1])
        request.answers.toggle("go vet", in: questions[1])
        let verdict = try Snapshot.verify(
            workspace(room.model), named: dark ? "workspace-question-dark" : "workspace-question",
            size: CGSize(width: 1000, height: 760), dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aPlanToApprove() async throws {
        let room = try await room(open: "ask", history: CannedHistory(events: shortTalk), waiting: planning)
        let verdict = try await Snapshot.verifyTranscript(
            workspace(room.model), named: "workspace-plan", size: CGSize(width: 1000, height: 760))
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aPermissionBeingDenied() async throws {
        let room = try await room(
            open: "ask", history: CannedHistory(events: shortTalk),
            actions: NoActions(manner: .refusing("the request is gone")))
        let request = try #require(room.model.requests.first)
        request.denying = true
        request.reason = "не на main"
        request.deny()
        for _ in 0..<2000 where request.failure == nil { try await Task.sleep(for: .milliseconds(1)) }
        let verdict = try Snapshot.verify(
            workspace(room.model), named: "workspace-denying", size: CGSize(width: 1000, height: 760))
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func theOverviewShowsAResultUntilItIsSeen() async throws {
        let done = SessionSnapshot(
            id: "done", agent: .claude, cwd: "/work/example", status: .idle, title: "Проверка сборки", endedAt: noon)
        let room = try await room(sessions: [done], waiting: [])
        let result = try Snapshot.verify(
            OverviewWindow(workspace: room.model), named: "session-overview", size: CGSize(width: 460, height: 340))
        #expect(result.matched, "\(result)")
    }

    @Test func aFormToFill() async throws {
        let room = try await room(open: "ask", history: CannedHistory(events: shortTalk), waiting: filling)
        room.model.requests.first?.values.set("igorzygin/go-chamber", for: "repo")
        room.model.requests.first?.values.set(true, for: "draft")
        let verdict = try Snapshot.verify(
            workspace(room.model), named: "workspace-form", size: CGSize(width: 1000, height: 760))
        #expect(verdict.matched, "\(verdict)")
    }

    @Test(arguments: [false, true]) func theStartFormUnfolded(dark: Bool) async throws {
        let room = try await room(
            open: "ask", history: CannedHistory(events: shortTalk), actions: NoActions(clis: withoutCodex))
        await room.model.start.load()
        room.model.start.isOpen = true
        let verdict = try Snapshot.verify(
            workspace(room.model), named: dark ? "workspace-start-dark" : "workspace-start", size: size, dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aStartInAFolderThatIsNotThere() async throws {
        let room = try await room(actions: NoActions(manner: .refusing("folder not found: /Users/me/Develop/gone")))
        room.model.start.isOpen = true
        room.model.start.pick(.codex)
        room.model.start.folder = "/Users/me/Develop/gone"
        room.model.start.submit()
        for _ in 0..<2000 where room.model.start.folderProblem == nil { try await Task.sleep(for: .milliseconds(1)) }
        let verdict = try Snapshot.verify(workspace(room.model), named: "workspace-start-refused", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test(arguments: [false, true]) func theServersFolders(dark: Bool) async throws {
        let room = try await room(actions: NoActions(listing: develop))
        let browser = room.model.start.browser
        browser.home()
        for _ in 0..<2000 where browser.listing == nil { try await Task.sleep(for: .milliseconds(1)) }
        let view = FolderBrowserView(browser: browser) {}.environment(\.marksHoldStill, true)
        let verdict = try Snapshot.verify(
            view, named: dark ? "start-folders-dark" : "start-folders", size: CGSize(width: 340, height: 380),
            dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aFolderThatCouldNotBeListed() async throws {
        let room = try await room()
        let browser = room.model.start.browser
        browser.open(at: "/Users/me/Secret")
        for _ in 0..<2000 where browser.failure == nil { try await Task.sleep(for: .milliseconds(1)) }
        let view = FolderBrowserView(browser: browser) {}.environment(\.marksHoldStill, true)
        let verdict = try Snapshot.verify(view, named: "start-folders-failed", size: CGSize(width: 340, height: 380))
        #expect(verdict.matched, "\(verdict)")
    }

    @Test(arguments: [false, true]) func aSessionThatNeverAsksAndAModelOnItsWay(dark: Bool) async throws {
        let sessions = day("run") {
            $0.model = "opus"
            $0.effort = "high"
            $0.permissionMode = "bypassPermissions"
        }
        let room = try await room(
            open: "run", history: CannedHistory(events: shortTalk), sessions: sessions,
            actions: NoActions(manner: .silent, models: claudeModels))
        let settings = try #require(room.model.settings)
        // The server has not answered yet: the choice shows, unsettled.
        settings.choose(model: "sonnet")
        let verdict = try Snapshot.verify(
            workspace(room.model), named: dark ? "workspace-settings-dark" : "workspace-settings", size: size,
            dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    // In a narrow window the model, the mode, the fork and the folder are
    // behind one button: on a sheet of the paper, no wider than a menu
    // however long the way to the folder.
    @Test(arguments: [false, true]) func theChoicesANarrowHeadingPutsAway(dark: Bool) async throws {
        var sessions = day("run") {
            $0.model = "opus"
            $0.effort = "high"
            $0.permissionMode = "bypassPermissions"
        }
        let at = try #require(sessions.firstIndex { $0.id == "run" })
        sessions[at].cwd = "/Users/me/Develop/clients/a-long-way-down/to/the/folder/of/go-chamber"
        let room = try await room(
            open: "run", history: CannedHistory(events: shortTalk), sessions: sessions,
            actions: NoActions(manner: .silent, models: claudeModels))
        let session = try #require(room.model.sidebar.open)
        let view = HeadingActions(session: session, settings: room.model.settings, keeping: room.model.keeping)
            // As a popover holds it: at the size it asks for.
            .fixedSize()
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background(Theme.paper2)
        let verdict = try Snapshot.verify(
            view, named: dark ? "heading-actions-dark" : "heading-actions", size: CGSize(width: 460, height: 90),
            dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    /// Types into the open session's composer as its field does.
    private func type(_ text: String, in model: WorkspaceModel) throws -> ComposerModel {
        let composer = try #require(model.composer)
        composer.text = text
        composer.caret(at: text.utf16.count, in: text)
        return composer
    }

    @Test(arguments: [false, true]) func theAgentsCommandsOverTheComposer(dark: Bool) async throws {
        let commands = [
            Command(
                name: "review", description: "Review a pull request", argumentHint: "[pr-number]", insert: "/review"),
            Command(
                name: "release-notes", description: "Draft the notes of the next release", insert: "/release-notes"),
            Command(name: "rebase", insert: "/rebase"),
            Command(
                name: "security-review",
                description: "Complete a security review of the pending changes on the current branch",
                insert: "/security-review"),
            Command(name: "init", description: "Initialize CLAUDE.md", insert: "/init"),
        ]
        let room = try await room(
            open: "run", history: CannedHistory(events: shortTalk), actions: NoActions(commands: commands))
        let composer = try type("/re", in: room.model)
        for _ in 0..<2000 where !composer.completion.isOpen { try await Task.sleep(for: .milliseconds(1)) }
        _ = composer.steer(.down)
        let verdict = try Snapshot.verify(
            workspace(room.model), named: dark ? "workspace-completing-commands-dark" : "workspace-completing-commands",
            size: size, dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func theFilesAMentionFindsOverTheComposer() async throws {
        let files = [
            FileMatch(path: "desk/Sources/", dir: true),
            FileMatch(path: "desk/Sources/ChamberCore/SessionList.swift"),
            FileMatch(path: "desk/Sources/ChamberCore/SessionSettings.swift"),
            FileMatch(path: "internal/adapters/sqlite/sessions.go"),
            FileMatch(path: "internal/adapters/http/sessions.go"),
            FileMatch(path: "web/src/lib/sessions.ts"),
            FileMatch(path: "web/src/lib/sessions.test.ts"),
            FileMatch(
                path: "docs/a/very/deep/folder/of/notes/about/the/way/sessions/are/kept/between/runs/sessions.md"),
            FileMatch(path: "e2e/tests/sessions.spec.ts"),
            FileMatch(path: "e2e/tests/sessions-archive.spec.ts"),
        ]
        let room = try await room(
            open: "run", history: CannedHistory(events: shortTalk), actions: NoActions(files: files),
            pauses: .zero)
        let composer = try type("look at @sess", in: room.model)
        for _ in 0..<2000 where !composer.completion.isOpen { try await Task.sleep(for: .milliseconds(1)) }
        let verdict = try Snapshot.verify(workspace(room.model), named: "workspace-completing-files", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    // The list stands over the transcript, a text view of AppKit's own:
    // a click on the list must not land in the text under it. (A press sent
    // through Accessibility does land there; the mouse's own does not.)
    @Test func aClickOnTheListDoesNotFallThroughToTheTranscript() async throws {
        let room = try await room(
            open: "run", history: CannedHistory(events: shortTalk),
            actions: NoActions(files: [FileMatch(path: "main.go")]), pauses: .zero)
        let composer = try type("look at @ma", in: room.model)
        for _ in 0..<2000 where !composer.completion.isOpen { try await Task.sleep(for: .milliseconds(1)) }
        let hosting = NSHostingView(rootView: workspace(room.model).frame(width: size.width, height: size.height))
        // In a window nobody sees, behind every other: without a window
        // nothing is hit at all, and in one that was never ordered in
        // SwiftUI takes no press.
        let window = NSWindow(
            contentRect: NSRect(origin: .zero, size: size), styleMask: [.borderless], backing: .buffered, defer: true)
        window.isReleasedWhenClosed = false
        window.contentView = hosting
        window.alphaValue = 0
        window.orderBack(nil)
        defer { window.orderOut(nil) }
        hosting.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(100))

        func find<Kind: NSView>(_ kind: Kind.Type, in view: NSView) -> Kind? {
            if let found = view as? Kind { return found }
            return view.subviews.lazy.compactMap { find(kind, in: $0) }.first
        }
        let field = try #require(find(ComposerTextView.self, in: hosting))
        let box = field.convert(field.bounds, to: hosting)
        func above(_ distance: CGFloat) -> NSPoint {
            NSPoint(x: box.minX + 40, y: hosting.isFlipped ? box.minY - distance : box.maxY + distance)
        }
        // A view is asked where its parent sees the point.
        func hit(_ point: NSPoint) -> NSView? {
            hosting.hitTest(hosting.superview.map { hosting.convert(point, to: $0) } ?? point)
        }
        // Well above the list the transcript takes the click itself.
        #expect(hit(above(220)) is TranscriptTextView)
        // In the row of the list it is SwiftUI's to take, and the row takes
        // what it offers.
        #expect(hit(above(25)) === hosting)
        func click(_ kind: NSEvent.EventType) throws -> NSEvent {
            let place = hosting.convert(above(25), to: nil)
            return try #require(
                NSEvent.mouseEvent(
                    with: kind, location: place, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                    windowNumber: window.windowNumber, context: nil, eventNumber: 0, clickCount: 1, pressure: 1))
        }
        window.sendEvent(try click(.leftMouseDown))
        #expect(composer.text == "look at @ma")
        window.sendEvent(try click(.leftMouseUp))
        for _ in 0..<500 where composer.text == "look at @ma" { try await Task.sleep(for: .milliseconds(1)) }
        #expect(composer.text == "look at @main.go ")
        // Between the rows and the sheet's edge it is still not the text.
        #expect(hit(above(14)) === hosting)
    }

    @Test func aLookupOnItsWayOverTheComposer() async throws {
        let room = try await room(open: "run", history: CannedHistory(events: shortTalk))
        _ = try type("look at @sess", in: room.model)
        let verdict = try Snapshot.verify(workspace(room.model), named: "workspace-completing-searching", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    /// A picture of one colour, as a PNG.
    private func swatch(_ red: CGFloat, _ green: CGFloat, _ blue: CGFloat) throws -> Data {
        let side = 16
        let pixels = try #require(
            NSBitmapImageRep(
                bitmapDataPlanes: nil, pixelsWide: side, pixelsHigh: side, bitsPerSample: 8, samplesPerPixel: 4,
                hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0))
        let colour = NSColor(deviceRed: red, green: green, blue: blue, alpha: 1)
        for x in 0..<side {
            for y in 0..<side { pixels.setColor(colour, atX: x, y: y) }
        }
        return try #require(pixels.representation(using: .png, properties: [:]))
    }

    @Test(arguments: [false, true]) func picturesWaitingInTheTray(dark: Bool) async throws {
        let room = try await room(open: "ask", history: CannedHistory(events: shortTalk), waiting: [])
        let composer = try #require(room.model.composer)
        composer.attach([
            PickedFile(name: "before.png", data: try swatch(0.75, 0.42, 0.2), isImage: true),
            PickedFile(name: "after.png", data: try swatch(0.2, 0.45, 0.4), isImage: true),
            PickedFile(name: "notes.txt", data: Data(), isImage: false),
        ])
        for _ in 0..<2000 where composer.attachments.isUploading { try await Task.sleep(for: .milliseconds(1)) }
        composer.text = "Which of the two reads better?"
        let verdict = try Snapshot.verify(
            workspace(room.model), named: dark ? "workspace-pictures-dark" : "workspace-pictures", size: size,
            dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func picturesOnTheirWayAndOneTheServerRefused() async throws {
        let room = try await room(
            open: "ask", history: CannedHistory(events: shortTalk),
            actions: NoActions(manner: .refusing("image is larger than 10 MB")), waiting: [])
        let composer = try #require(room.model.composer)
        composer.attach([PickedFile(name: "huge-screenshot.png", data: try swatch(0.3, 0.3, 0.6), isImage: true)])
        for _ in 0..<2000 where composer.attachments.isUploading { try await Task.sleep(for: .milliseconds(1)) }
        let silent = try await self.room(
            open: "ask", history: CannedHistory(events: shortTalk), actions: NoActions(manner: .silent), waiting: [])
        let waiting = try #require(silent.model.composer)
        waiting.attach([PickedFile(name: "slow.png", data: try swatch(0.6, 0.3, 0.3), isImage: true)])
        let refused = try Snapshot.verify(workspace(room.model), named: "workspace-picture-refused", size: size)
        #expect(refused.matched, "\(refused)")
        let pending = try Snapshot.verify(workspace(silent.model), named: "workspace-picture-uploading", size: size)
        #expect(pending.matched, "\(pending)")
    }

    @Test func aChoiceTheServerRefused() async throws {
        let room = try await room(
            open: "run", history: CannedHistory(events: shortTalk),
            actions: NoActions(manner: .refusing("model not available"), models: claudeModels))
        let settings = try #require(room.model.settings)
        settings.choose(model: "opus")
        for _ in 0..<2000 where settings.failure == nil { try await Task.sleep(for: .milliseconds(1)) }
        let verdict = try Snapshot.verify(workspace(room.model), named: "workspace-settings-refused", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test(arguments: [false, true]) func theModelsOfAnAgent(dark: Bool) async throws {
        let sessions = day("run") {
            $0.model = "opus"
            $0.effort = "high"
        }
        let room = try await room(open: "run", sessions: sessions, actions: NoActions(models: claudeModels))
        let settings = try #require(room.model.settings)
        let verdict = try Snapshot.verify(
            menu(ModelMenu(settings: settings)), named: dark ? "settings-models-dark" : "settings-models",
            size: CGSize(width: 340, height: 380), dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func modelsOfManyProviders() async throws {
        let room = try await room(open: "old", actions: NoActions(models: routedModels))
        let settings = try #require(room.model.settings)
        let verdict = try Snapshot.verify(
            menu(ModelMenu(settings: settings)), named: "settings-models-providers",
            size: CGSize(width: 340, height: 520))
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func modelsThatCouldNotBeListed() async throws {
        let room = try await room(open: "run", actions: NoActions(models: nil))
        let settings = try #require(room.model.settings)
        let verdict = try Snapshot.verify(
            menu(ModelMenu(settings: settings)), named: "settings-models-failed",
            size: CGSize(width: 340, height: 200))
        #expect(verdict.matched, "\(verdict)")
    }

    @Test(arguments: [false, true]) func theModesOfAnAgent(dark: Bool) async throws {
        let room = try await room(open: "run", sessions: day("run") { $0.permissionMode = "plan" })
        let settings = try #require(room.model.settings)
        let verdict = try Snapshot.verify(
            menu(ModeMenu(settings: settings) {}), named: dark ? "settings-modes-dark" : "settings-modes",
            size: CGSize(width: 280, height: 230), dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aModeThatNeverAsksIsAskedAbout() async throws {
        let room = try await room(open: "run")
        let settings = try #require(room.model.settings)
        settings.pick(mode: "bypassPermissions")
        let verdict = try Snapshot.verify(
            menu(ModeMenu(settings: settings) {}), named: "settings-mode-confirm",
            size: CGSize(width: 280, height: 130))
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aTokenThatCouldNotBeKept() async throws {
        let room = try await room()
        let verdict = try Snapshot.verify(
            workspace(room.model, notice: "The token was not saved: the keychain is locked"),
            named: "workspace-notice", size: size)
        #expect(verdict.matched, "\(verdict)")
    }
}
