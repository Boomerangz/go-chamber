import ChamberClient
import ChamberCore
import ChamberVM
import ChamberWire
import Foundation
import Testing

// Phase 2 of the client: the open session's transcript against a real
// server — loaded from history, followed live, kept for a revisit and paged
// backwards.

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

@MainActor
private func workspace(of address: ServerAddress) -> WorkspaceModel {
    let client = APIClient(address: address)
    return WorkspaceModel(
        sidebar: SidebarModel(sessions: client, events: EventSocket(address: address)), history: client,
        actions: client,
        answers: client, starter: client, settings: client
    )
}

/// What the transcript shows, top to bottom: each top-level item's kind and
/// what it says.
@MainActor
private func lines(_ transcript: TranscriptModel?) -> [String] {
    guard let chat = transcript?.chat else { return [] }
    return ItemTree.nodes(order: chat.order, items: chat.items)
        .filter { ItemTree.shows($0.item, hooks: .objected) }
        .map { "\($0.item.kind.rawValue): \($0.item.text ?? $0.item.name ?? "")" }
}

@MainActor @Test func theOpenSessionShowsItsTranscriptAndFollowsIt() async throws {
    try await withServer { server in
        let model = workspace(of: server.address)
        let running = Task { await model.run() }
        defer { running.cancel() }
        try await eventually("online") { model.sidebar.connection == .online && model.sidebar.isLoaded }

        // A session with a finished turn, made elsewhere.
        let other = APIClient(address: server.address)
        let session = try await other.createSession(agent: .claude, cwd: try server.folder("alpha"))
        try await other.sendMessage("hello", to: session.id)
        try await eventually("the finished turn in the sidebar") {
            model.sidebar.sidebar.projects.first?.nodes.first?.session.endedAt != nil
        }

        // Opening it loads what was said before the window looked.
        model.open(session.id)
        try await eventually("the transcript") { model.transcript?.phase == .ready }
        let transcript = try #require(model.transcript)
        #expect(lines(transcript) == ["user_message: hello", "assistant_message: echo: hello"])
        #expect(transcript.chat.status == .idle)
        #expect(!transcript.hasOlder)
        // The turn's footer stands under its last item.
        let last = try #require(transcript.chat.order.last)
        #expect(transcript.chat.turnResults[last] != nil)

        // The next turn arrives live, with nothing asked of the server.
        try await other.sendMessage("again", to: session.id)
        try await eventually("the second turn") {
            lines(model.transcript).suffix(2) == ["user_message: again", "assistant_message: echo: again"]
                && model.transcript?.chat.status == .idle
        }
        #expect(model.transcript === transcript)
        #expect(lines(transcript).count == 4)
    }
}

@MainActor @Test func aRevisitedSessionCatchesUpWithWhatWasSaidMeanwhile() async throws {
    try await withServer { server in
        let model = workspace(of: server.address)
        let running = Task { await model.run() }
        defer { running.cancel() }
        try await eventually("online") { model.sidebar.connection == .online }

        let other = APIClient(address: server.address)
        let first = try await other.createSession(agent: .claude, cwd: try server.folder("alpha"))
        let second = try await other.createSession(agent: .claude, cwd: try server.folder("beta"))
        try await other.sendMessage("one", to: first.id)
        model.open(first.id)
        try await eventually("the first transcript") {
            lines(model.transcript) == ["user_message: one", "assistant_message: echo: one"]
                && model.transcript?.chat.status == .idle
        }

        // While the owner looks at another session, the first one goes on.
        model.open(second.id)
        try await eventually("the empty second transcript") { model.transcript?.phase == .ready }
        #expect(lines(model.transcript).isEmpty)
        try await other.sendMessage("two", to: first.id)
        try await eventually("the first session ends its turn") {
            model.sidebar.sidebar.projects.flatMap(\.nodes).first { $0.session.id == first.id }?.session.status == .idle
                && model.sidebar.unseenCount == 1
        }

        // Back: what was loaded shows at once, the rest follows.
        model.open(first.id)
        #expect(lines(model.transcript).prefix(2) == ["user_message: one", "assistant_message: echo: one"])
        try await eventually("the caught-up transcript") {
            model.transcript?.phase == .ready
                && lines(model.transcript) == [
                    "user_message: one", "assistant_message: echo: one", "user_message: two",
                    "assistant_message: echo: two",
                ]
        }
    }
}

@MainActor @Test func aLongTranscriptIsReadBackwardsPageByPage() async throws {
    try await withServer { server in
        let client = APIClient(address: server.address)
        let session = try await client.createSession(agent: .claude, cwd: try server.folder("alpha"))
        let model = workspace(of: server.address)
        let running = Task { await model.run() }
        defer { running.cancel() }
        try await eventually("online") { model.sidebar.connection == .online }
        model.open(session.id)
        try await eventually("the empty transcript") { model.transcript?.phase == .ready }
        for word in ["one", "two", "three"] {
            try await client.sendMessage(word, to: session.id)
            try await eventually("the turn about \(word)") {
                lines(model.transcript).last == "assistant_message: echo: \(word)"
                    && model.transcript?.chat.status == .idle
            }
        }
        let whole = lines(model.transcript)
        #expect(whole.count == 6)

        // The same transcript, read from its end in small pages.
        var feed = TranscriptFeed()
        _ = feed.beginResync()
        feed.finishResync(try await client.history(of: session.id, limit: 4))
        #expect(feed.olderBefore != nil)
        var pages = 1
        while let before = feed.olderBefore {
            feed.prepend(try await client.history(of: session.id, before: before, limit: 4))
            pages += 1
            try #require(pages < 100)
        }
        #expect(pages > 2)
        let read = ItemTree.nodes(order: feed.chat.order, items: feed.chat.items)
            .filter { ItemTree.shows($0.item, hooks: .objected) }
            .map { "\($0.item.kind.rawValue): \($0.item.text ?? $0.item.name ?? "")" }
        #expect(read == whole)
        #expect(feed.chat.lastSeq == model.transcript?.chat.lastSeq)
    }
}

@MainActor @Test func aSessionFromANewerServerShowsUnknownEventsInOrder() async throws {
    try await withServer { server in
        let client = APIClient(address: server.address)
        let session = try await client.createSession(agent: .claude, cwd: try server.folder("future"))
        // This server cannot emit a future event. Seed its throwaway history,
        // then read it through the ordinary paged API and workspace model.
        let seed = Process()
        seed.executableURL = URL(filePath: "/usr/bin/sqlite3")
        seed.arguments = [
            server.data.appending(path: "go-chamber.db").path(),
            """
            INSERT INTO events(session_id,seq,type,body)
            SELECT '\(session.id)',coalesce(max(seq),0)+1,'session.teleported',
                json_object('sessionId','\(session.id)','seq',coalesce(max(seq),0)+1,'type','session.teleported')
            FROM events WHERE session_id='\(session.id)';
            """,
        ]
        try seed.run()
        seed.waitUntilExit()
        try #require(seed.terminationStatus == 0)
        let model = workspace(of: server.address)
        model.open(session.id)
        try await eventually("future session history loaded") { model.transcript?.phase == .ready }
        let chat = try #require(model.transcript?.chat)
        let rows = TranscriptRows.rows(of: chat)
        #expect(
            rows.contains { row in
                guard case .line(let line) = row.content else { return false }
                return line.code == "session.teleported"
            })
    }
}
