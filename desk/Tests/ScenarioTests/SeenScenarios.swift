import ChamberClient
import ChamberCore
import ChamberVM
import ChamberWire
import Foundation
import Testing

// What the owner has read, against a real server: reading a session to its
// end in this window makes it no news anywhere, and what is said while the
// window is out of sight is marked when the owner is back.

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

private let here = Attention(visible: true, focused: true)
private let away = Attention(visible: false, focused: false)

/// A window on the server with a session whose first turn another client
/// had, so that nobody has read it.
@MainActor
private func desk(
    on server: ChamberServer, chimes: SessionChimes? = nil,
    _ body: @MainActor (WorkspaceModel, SessionID, APIClient) async throws -> Void
) async throws {
    let client = APIClient(address: server.address)
    let model = WorkspaceModel(
        sidebar: SidebarModel(sessions: client, events: EventSocket(address: server.address)), history: client,
        actions: client, answers: client, starter: client, settings: client, seen: client, chimes: chimes)
    let running = Task { await model.run() }
    defer { running.cancel() }
    try await eventually("online") { model.sidebar.connection == .online && model.sidebar.isLoaded }
    let session = try await client.createSession(agent: .claude, cwd: try server.folder("alpha"))
    try await client.sendMessage("first words", to: session.id)
    try await eventually("the first turn") {
        model.sidebar.session(session.id)?.status == .idle && model.sidebar.session(session.id)?.endedAt != nil
    }
    try await body(model, session.id, client)
}

@MainActor @Test func aSessionReadToItsEndIsNoNewsAnywhere() async throws {
    try await withServer { server in
        try await desk(on: server) { model, id, client in
            let before = try #require(model.sidebar.session(id))
            #expect(SessionList.isUnseen(before))
            model.attend(here)
            model.open(id)
            try await eventually("the transcript") { model.transcript?.phase == .ready }
            let last = try #require(model.transcript?.chat.order.last)
            // The view says the end of the talk is on screen.
            model.reachedEnd(true)
            try await eventually("read") { model.sidebar.session(id)?.seen?.item == last }
            // Another client is told the same.
            let elsewhere = try #require(try await client.sessions().first { $0.id == id })
            #expect(elsewhere.seen?.item == last)
            #expect(!SessionList.isUnseen(elsewhere))
            // The owner sent the first words and looked away: the reply
            // is what is new, and the mark stays while they read.
            let order = try #require(model.transcript?.chat.order)
            let own = try #require(order.first { model.transcript?.chat.items[$0]?.text == "first words" })
            #expect(model.transcript?.firstNew == order.drop { $0 != own }.dropFirst().first)
        }
    }
}

@MainActor @Test func whatIsSaidWhileTheWindowIsOutOfSightIsMarkedOnReturn() async throws {
    try await withServer { server in
        try await desk(on: server) { model, id, client in
            model.attend(here)
            model.open(id)
            try await eventually("the transcript") { model.transcript?.phase == .ready }
            model.reachedEnd(true)
            let read = try #require(model.transcript?.chat.order.last)
            try await eventually("read") { model.sidebar.session(id)?.seen?.item == read }

            // The owner looks elsewhere; the talk goes on from the phone.
            model.attend(away)
            try await client.sendMessage("more words", to: id)
            try await eventually("the second turn") {
                let order = model.transcript?.chat.order ?? []
                return order.count >= 4 && model.sidebar.session(id)?.status == .idle
            }
            let order = try #require(model.transcript?.chat.order)
            let own = try #require(order.first { model.transcript?.chat.items[$0]?.text == "more words" })
            let reply = try #require(order.drop { $0 != own }.dropFirst().first)

            // The owner's own message was read where it was typed: the
            // news starts at the reply to it.
            model.attend(here)
            try await eventually("the mark") { model.transcript?.firstNew == reply }
        }
    }
}

@MainActor @Test func aFinishedTurnIsAnnouncedAndDismissedInTheOverview() async throws {
    try await withServer { server in
        var played: [SessionChime] = []
        let chimes = SessionChimes(enabled: true, save: { _ in }, play: { played.append($0) })
        try await desk(on: server, chimes: chimes) { model, id, client in
            #expect(played == [.done])
            #expect(model.overviewSessions.map(\.id) == [id])
            await model.dismissResult(id)
            #expect(model.overviewSessions.isEmpty)
            #expect(model.sidebar.activeID == nil)
            let elsewhere = try #require(try await client.sessions().first { $0.id == id })
            #expect(!SessionList.isUnseen(elsewhere))
        }
    }
}
