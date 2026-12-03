import ChamberClient
import ChamberCore
import ChamberVM
import ChamberWire
import Foundation
import Testing

// Going through the list by the keyboard against a real server: to the
// next session, the previous one, and the one that waits for the owner.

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

@MainActor @Test func theKeysGoThroughTheListAndToWhatWaits() async throws {
    try await withServer { server in
        let client = APIClient(address: server.address)
        let model = WorkspaceModel(
            sidebar: SidebarModel(sessions: client, events: EventSocket(address: server.address)), history: client,
            actions: client, answers: client, starter: client, settings: client)
        let running = Task { await model.run() }
        defer { running.cancel() }
        try await eventually("online") { model.sidebar.connection == .online && model.sidebar.isLoaded }

        let first = try await client.createSession(agent: .claude, cwd: try server.folder("alpha"))
        try await client.sendMessage("first words", to: first.id)
        try await eventually("the first turn") { model.sidebar.session(first.id)?.endedAt != nil }
        let second = try await client.createSession(agent: .claude, cwd: try server.folder("beta"))
        try await client.sendMessage("second words", to: second.id)
        try await eventually("the second turn") { model.sidebar.session(second.id)?.endedAt != nil }
        let asking = try await client.createSession(agent: .claude, cwd: try server.folder("gamma"))
        try await client.sendMessage("permission to list files", to: asking.id)
        try await eventually("the request") { model.sidebar.waitingSessions == [asking.id] }

        let order = SidebarRows.sessions(in: model.sidebar.rows(now: .now))
        #expect(Set(order) == [first.id, second.id, asking.id])

        // Down from nothing open is the top of the list, and so on to its end.
        model.step(1)
        #expect(model.sidebar.activeID == order[0])
        model.step(1)
        model.step(1)
        model.step(1)
        #expect(model.sidebar.activeID == order[2])
        model.step(-1)
        #expect(model.sidebar.activeID == order[1])
        try await eventually("its transcript") { model.transcript?.phase == .ready }

        // The session that waits is one key away from anywhere.
        model.open(first.id)
        model.goToNextWaiting()
        #expect(model.sidebar.activeID == asking.id)
        try await eventually("the request is shown") { !model.requests.isEmpty }
    }
}
