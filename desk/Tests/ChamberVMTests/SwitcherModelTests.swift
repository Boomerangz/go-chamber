import ChamberCore
import ChamberWire
import Foundation
import Testing

@testable import ChamberVM

// The quick switcher over the list the sidebar keeps: typing, moving
// through what is found, and going where the owner points.

private func s(
    _ id: String, _ title: String, cwd: String = "/p/alpha", status: SessionStatus = .idle, at: TimeInterval = 0
) -> SessionSnapshot {
    SessionSnapshot(
        id: id, agent: .claude, cwd: cwd, status: status, title: title,
        activeAt: Date(timeIntervalSince1970: 1_700_000_000 + at))
}

private func cli(_ agent: AgentKind, found: Bool = true) -> CLIStatus {
    let none = AgentCapabilities(
        steer: false, images: false, fork: false, subagents: false, permissionModes: false, approvalReviewer: false,
        login: false, quotas: false, historyImport: false)
    return CLIStatus(agent: agent, capabilities: none, found: found)
}

private let shelf = [
    s("plan", "The plan", at: 30), s("wire", "Wire constants", cwd: "/p/beta", at: 20),
    s("fix", "Fix the gate", at: 10),
]

/// A switcher on a sidebar that has its list, with what it asked for.
@MainActor
private final class Stand {
    let bench = Bench()
    private let running: Task<Void, Never>
    let switcher: SwitcherModel
    var went: [SessionID] = []
    var started: [String] = []
    var clis: [CLIStatus] = []

    init(_ sessions: [SessionSnapshot] = shelf, waiting: [Request] = [], loaded: Bool = true) async throws {
        running = bench.running
        switcher = SwitcherModel(sidebar: bench.model)
        switcher.agents = { [unowned self] in clis }
        switcher.go = { [unowned self] in went.append($0) }
        switcher.start = { [unowned self] agent, folder in started.append("\(agent.rawValue) in \(folder)") }
        bench.server.listed = sessions
        bench.server.waiting = waiting
        guard loaded else { return }
        try await eventually { self.bench.events.connections == 1 }
        bench.events.hello()
        try await eventually("the list") { self.bench.model.isLoaded }
    }

    var ids: [String] { switcher.entries.map(\.id) }

    deinit { running.cancel() }
}

@MainActor @Suite struct TheQuickSwitcher {
    @Test func itOpensOnTheListWithWhatWaitsFirst() async throws {
        let asks = Request(id: "r1", sessionId: "fix", kind: .permission, title: "Run", state: .pending)
        let stand = try await Stand(waiting: [asks])
        stand.bench.model.activeID = "wire"
        #expect(!stand.switcher.isOpen)
        stand.switcher.show()
        #expect(stand.switcher.isOpen)
        #expect(
            stand.ids == [
                "session:fix", "session:plan", "session:wire", "new:claude:/p/beta", "new:codex:/p/beta",
                "new:opencode:/p/beta",
            ])
        #expect(stand.switcher.entries[0].waiting == 1)
        #expect(stand.switcher.entries[2].current)
        #expect(stand.switcher.current == 0)
        #expect(stand.switcher.emptyWord == nil)
        #expect(!stand.switcher.isLoading)
    }

    @Test func typingNarrowsTheListAndStartsAtItsTop() async throws {
        let stand = try await Stand()
        stand.switcher.show()
        stand.switcher.move(1)
        stand.switcher.move(1)
        #expect(stand.switcher.current == 2)
        stand.switcher.query = "wire"
        #expect(stand.ids == ["session:wire"])
        #expect(stand.switcher.entries[0].titleHits == [0, 1, 2, 3])
        #expect(stand.switcher.current == 0)
    }

    @Test func movingGoesRoundTheList() async throws {
        let stand = try await Stand()
        stand.switcher.show()
        stand.switcher.query = "the"
        #expect(stand.ids == ["session:plan", "session:fix"])
        stand.switcher.move(-1)
        #expect(stand.switcher.current == 1)
        stand.switcher.move(1)
        #expect(stand.switcher.current == 0)
        stand.switcher.move(1)
        stand.switcher.move(1)
        #expect(stand.switcher.current == 0)
        // The pointer picks a line too; one that is not there picks none.
        stand.switcher.point(1)
        #expect(stand.switcher.current == 1)
        stand.switcher.point(7)
        #expect(stand.switcher.current == 1)
    }

    @Test func theLineStaysInTheListWhenTheListGetsShorter() async throws {
        let stand = try await Stand()
        stand.switcher.show()
        stand.switcher.move(-1)
        #expect(stand.switcher.current == 5)
        stand.bench.model.forget("fix")
        stand.bench.model.forget("plan")
        #expect(stand.switcher.entries.count == 4)
        #expect(stand.switcher.current == 3)
        stand.switcher.move(1)
        #expect(stand.switcher.current == 0)
    }

    @Test func returnGoesToTheSessionAndPutsTheSwitcherAway() async throws {
        let stand = try await Stand()
        stand.switcher.show()
        stand.switcher.query = "gate"
        stand.switcher.choose()
        #expect(stand.went == ["fix"])
        #expect(!stand.switcher.isOpen)
        // The next time it starts afresh.
        stand.switcher.show()
        #expect(stand.switcher.query.isEmpty)
        #expect(stand.switcher.current == 0)
    }

    @Test func aPressedLineIsGoneToWhateverLineIsCurrent() async throws {
        let stand = try await Stand()
        stand.switcher.show()
        stand.switcher.open(stand.switcher.entries[1])
        #expect(stand.went == ["wire"])
        #expect(!stand.switcher.isOpen)
    }

    @Test func aNewSessionIsStartedWithItsAgentInItsFolder() async throws {
        let stand = try await Stand()
        stand.switcher.show()
        stand.switcher.query = "new codex beta"
        #expect(stand.ids == ["new:codex:/p/beta"])
        stand.switcher.choose()
        #expect(stand.started == ["codex in /p/beta"])
        #expect(stand.went.isEmpty)
        #expect(!stand.switcher.isOpen)
    }

    @Test func onlyTheAgentsTheServerHasAreOffered() async throws {
        let stand = try await Stand()
        stand.clis = [cli(.claude, found: false), cli(.native), cli(.codex)]
        stand.switcher.show()
        #expect(stand.ids.filter { $0.hasPrefix("new:") } == ["new:native:/p/alpha", "new:codex:/p/alpha"])
    }

    @Test func nothingToChooseLeavesItOpenAndSaysWhy() async throws {
        let stand = try await Stand()
        stand.switcher.show()
        stand.switcher.query = "zzz"
        #expect(stand.switcher.entries.isEmpty)
        #expect(stand.switcher.current == nil)
        #expect(stand.switcher.emptyWord == "Nothing matches “zzz”")
        stand.switcher.choose()
        stand.switcher.move(1)
        #expect(stand.switcher.isOpen)
        #expect(stand.went.isEmpty)

        let bare = try await Stand([])
        bare.switcher.show()
        #expect(bare.switcher.emptyWord == "No sessions yet")
    }

    @Test func aListNotYetLoadedSaysItLoads() async throws {
        let stand = try await Stand(loaded: false)
        stand.switcher.show()
        #expect(stand.switcher.isLoading)
        #expect(stand.switcher.emptyWord == nil)
    }

    @Test func itIsPutAwayByTheSameKeyOrByEscape() async throws {
        let stand = try await Stand()
        stand.switcher.toggle()
        #expect(stand.switcher.isOpen)
        stand.switcher.query = "plan"
        stand.switcher.toggle()
        #expect(!stand.switcher.isOpen)
        stand.switcher.toggle()
        #expect(stand.switcher.query.isEmpty)
        stand.switcher.close()
        #expect(!stand.switcher.isOpen)
        #expect(stand.went.isEmpty)
    }
}
