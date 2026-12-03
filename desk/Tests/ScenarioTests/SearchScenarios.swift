import ChamberClient
import ChamberCore
import ChamberVM
import ChamberWire
import Foundation
import Testing

// Looking for a session against a real server: by its name, which the list
// knows, and by what was said in it, which the server finds.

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

private func listed(_ rows: [SidebarRow]) -> [SessionID] {
    rows.compactMap { row in
        if case .session(let line) = row { line.id } else { nil }
    }
}

private func hits(_ rows: [SidebarRow]) -> [MessageHitLine] {
    rows.compactMap { row in
        if case .messageHit(let line) = row { line } else { nil }
    }
}

@MainActor @Test func aSessionIsFoundByItsNameAndByWhatWasSaidInIt() async throws {
    try await withServer { server in
        let client = APIClient(address: server.address)
        let sidebar = SidebarModel(sessions: client, events: EventSocket(address: server.address), search: client)
        let running = Task { await sidebar.run() }
        defer { running.cancel() }
        try await eventually("online") { sidebar.connection == .online && sidebar.isLoaded }

        let plan = try await client.createSession(agent: .claude, cwd: try server.folder("alpha"))
        try await client.sendMessage("the plan for spring", to: plan.id)
        let notes = try await client.createSession(agent: .claude, cwd: try server.folder("beta"))
        try await client.sendMessage("notes of the day", to: notes.id)
        try await eventually("both first turns") {
            sidebar.session(plan.id)?.endedAt != nil && sidebar.session(notes.id)?.endedAt != nil
        }
        let ended = sidebar.session(notes.id)?.endedAt
        try await client.sendMessage("a quiet heron lands", to: notes.id)
        try await eventually("the second turn") {
            sidebar.session(notes.id)?.status == .idle && sidebar.session(notes.id)?.endedAt != ended
        }
        #expect(Set(listed(sidebar.rows(now: .now))) == [plan.id, notes.id])

        // By its name: the list narrows at once, and what the server finds
        // in the same session's messages is not listed twice.
        sidebar.query = "plan"
        #expect(listed(sidebar.rows(now: .now)) == [plan.id])
        try await eventually("the server answered") { sidebar.messageSearch == .idle && !sidebar.hits.isEmpty }
        #expect(sidebar.hits.map(\.sessionId) == [plan.id])
        #expect(hits(sidebar.rows(now: .now)).isEmpty)

        // By what was said: no name has the word, the server finds it.
        sidebar.query = "heron"
        #expect(listed(sidebar.rows(now: .now)).isEmpty)
        try await eventually("the hit") { hits(sidebar.rows(now: .now)).map(\.id) == [notes.id] }
        let hit = try #require(hits(sidebar.rows(now: .now)).first)
        #expect(hit.title == "notes of the day")
        #expect(hit.snippet.filter(\.match).map { $0.text.lowercased() }.contains("heron"))
        #expect(hit.folder == "beta")

        // Nothing looked for: the whole list again.
        sidebar.query = ""
        #expect(Set(listed(sidebar.rows(now: .now))) == [plan.id, notes.id])
        #expect(hits(sidebar.rows(now: .now)).isEmpty)
        #expect(sidebar.hits.isEmpty)
    }
}
