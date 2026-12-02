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

    func open() -> AsyncThrowingStream<SocketFrame, any Error> {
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
        events: CannedEvents.Script = .online(protocol: Wire.protocolVersion)
    ) async throws {
        let model = SidebarModel(
            sessions: CannedSessions(listed: sessions, waiting: waiting), events: CannedEvents(events)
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
    parentId: String? = nil, branch: String? = nil
) -> SessionSnapshot {
    let at = noon.addingTimeInterval(-60 * minutesAgo)
    return SessionSnapshot(
        pinned: pinned, id: id, agent: agent, cwd: cwd, nativeId: "native-\(id)", parentId: parentId, status: status,
        title: title, activeAt: at,
        worktree: branch.map { Worktree(repo: cwd, path: "/w", branch: $0, base: "main") },
        seen: unseen ? nil : Seen(at: at), endedAt: status == .running ? nil : at)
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

let asking = [Request(id: "r1", sessionId: "ask", kind: .permission, state: .pending)]

@MainActor @Suite(.serialized, .enabled(if: Snapshot.canRender)) struct SidebarSnapshots {
    private let size = CGSize(width: 300, height: 520)

    private func sidebar(_ staged: Staged) -> some View {
        SidebarView(model: staged.model, now: noon, open: { _ in }, changeServer: {})
            .environment(\.marksHoldStill, true)
            .environment(\.calendar, utc)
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
        actions: NoActions = NoActions()
    ) async throws -> (model: WorkspaceModel, staged: Staged) {
        let staged = try await Staged(sessions, waiting: asking)
        let model = WorkspaceModel(
            sidebar: staged.model, history: history, actions: actions,
            sleep: { _ in try? await Task.sleep(for: .seconds(3600)) })
        guard let id else { return (model, staged) }
        model.open(id)
        for _ in 0..<5000 where model.transcript?.phase == .loading { try await Task.sleep(for: .milliseconds(1)) }
        return (model, staged)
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

    @Test func aTokenThatCouldNotBeKept() async throws {
        let room = try await room()
        let verdict = try Snapshot.verify(
            workspace(room.model, notice: "The token was not saved: the keychain is locked"),
            named: "workspace-notice", size: size)
        #expect(verdict.matched, "\(verdict)")
    }
}
