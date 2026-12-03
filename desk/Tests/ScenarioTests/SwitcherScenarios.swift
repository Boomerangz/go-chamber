import ChamberClient
import ChamberCore
import ChamberVM
import ChamberWire
import Foundation
import Testing

// The quick switcher against a real server: going to a session by a few of
// its letters, and starting one in a folder the list knows.

@MainActor
private func eventually(_ what: String, within seconds: Double = 10, _ condition: @MainActor () -> Bool) async throws {
    let deadline = ContinuousClock.now + .seconds(seconds)
    while ContinuousClock.now < deadline {
        if condition() { return }
        try await Task.sleep(for: .milliseconds(10))
    }
    Issue.record("never happened: \(what)")
    throw CancellationError()
}

@MainActor @Test func theSwitcherGoesToASessionAndStartsOne() async throws {
    try await withServer { server in
        let client = APIClient(address: server.address)
        let model = WorkspaceModel(
            sidebar: SidebarModel(sessions: client, events: EventSocket(address: server.address)), history: client,
            actions: client, answers: client, starter: client, settings: client)
        let running = Task { await model.run() }
        defer { running.cancel() }
        try await eventually("online") { model.sidebar.connection == .online && model.sidebar.isLoaded }
        try await eventually("the agents are known") { !model.start.form.agents.isEmpty }

        let alpha = try server.folder("alpha")
        let beta = try server.folder("beta")
        let plan = try await client.createSession(agent: .claude, cwd: alpha)
        try await client.sendMessage("the plan for spring", to: plan.id)
        let notes = try await client.createSession(agent: .claude, cwd: beta)
        try await client.sendMessage("notes of the day", to: notes.id)
        try await eventually("both first turns") {
            model.sidebar.session(plan.id)?.endedAt != nil && model.sidebar.session(notes.id)?.endedAt != nil
        }

        // A few letters of its name are enough to go to a session.
        let switcher = model.switcher
        switcher.show()
        #expect(Set(switcher.entries.prefix(2).map(\.id)) == ["session:\(plan.id)", "session:\(notes.id)"])
        switcher.query = "pln spr"
        // The folders of a test server have long paths that a few scattered
        // letters may be found in: the closest match is what counts.
        #expect(switcher.entries.first?.kind == .session(plan.id))
        switcher.choose()
        #expect(!switcher.isOpen)
        try await eventually("the session is open") {
            model.sidebar.activeID == plan.id && model.transcript?.phase == .ready
        }

        // Asked for by its agent and folder, a new session is started there
        // and opened.
        switcher.show()
        #expect(switcher.entries.first { $0.kind == .session(plan.id) }?.current == true)
        switcher.query = "new codex beta"
        #expect(switcher.entries.first?.kind == .new(agent: .codex, cwd: beta))
        switcher.choose()
        try await eventually("the new session is open") {
            guard let open = model.sidebar.open else { return false }
            return open.id != plan.id && open.id != notes.id && model.transcript?.phase == .ready
        }
        let started = try #require(model.sidebar.open)
        #expect(started.agent == .codex)
        #expect(started.cwd == beta)
    }
}
