import ChamberClient
import ChamberCore
import ChamberVM
import ChamberWire
import Foundation
import Testing

// The sidebar against a real server: it fills on connect and follows what
// another client does, with nothing asked of it.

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
private func sidebar(of address: ServerAddress) -> SidebarModel {
    SidebarModel(sessions: APIClient(address: address), events: EventSocket(address: address))
}

@MainActor @Test func theSidebarFollowsWhatAnotherClientDoes() async throws {
    try await withServer { server in
        let model = sidebar(of: server.address)
        let running = Task { await model.run() }
        defer { running.cancel() }
        try await eventually("online") { model.connection == .online && model.isLoaded }
        #expect(model.sidebar.projects.isEmpty)
        #expect(model.versionMismatch == nil)

        // Someone else — a phone, the web UI — starts a session and talks.
        let other = APIClient(address: server.address)
        // The server announces a session with its first turn, not when it is
        // created.
        let session = try await other.createSession(agent: .claude, cwd: try server.folder("alpha"))
        try await other.sendMessage("hello from the phone", to: session.id)
        try await eventually("the new session") { model.sidebar.projects.map(\.name) == ["alpha"] }
        try await eventually("the finished turn") {
            guard let shown = model.sidebar.projects.first?.nodes.first?.session else { return false }
            return shown.endedAt != nil && shown.status == .idle
        }
        let shown = try #require(model.sidebar.projects.first?.nodes.first?.session)
        #expect(SessionList.title(of: shown) == "hello from the phone")
        // Nobody looked at the answer yet.
        #expect(model.unseenCount == 1)
        #expect(model.isUnseen(shown))
        model.activeID = session.id
        #expect(model.unseenCount == 0)
    }
}

@MainActor @Test func theSidebarOfAStrangerSaysUnauthorized() async throws {
    try await withServer { server in
        let model = sidebar(of: ServerAddress(baseURL: server.address.baseURL, token: "not-the-token"))
        await model.run()
        #expect(model.connection == .unauthorized)
    }
}

@MainActor @Test func theSidebarGoesOfflineWhenTheServerStops() async throws {
    let (model, running) = try await withServer { server in
        let model = sidebar(of: server.address)
        let running = Task { await model.run() }
        try await eventually("online") { model.connection == .online }
        return (model, running)
    }
    defer { running.cancel() }
    try await eventually("offline") {
        if case .offline = model.connection { true } else { false }
    }
}

@MainActor @Test func theServerLearnsWhereTheOwnerIs() async throws {
    try await withServer { server in
        // A phone is open too, and hears where the owner was last.
        let phone = EventSocket(address: server.address).connect()
        defer { phone.close() }
        let heard = FrameLog(phone)

        let model = SidebarModel(
            sessions: APIClient(address: server.address), events: EventSocket(address: server.address),
            presence: Presence(client: "desk"))
        let running = Task { await model.run() }
        defer { running.cancel() }
        try await eventually("online") { model.connection == .online }

        // The owner comes to the window.
        model.attention = Attention(visible: true, focused: true)
        let atTheDesk = try await heard.first { frame -> Bool? in
            if case .presence(let word) = frame, word.active == "desk" { true } else { nil }
        }
        #expect(atTheDesk)
        try await eventually("the window hears it is the one") { model.presence.active == "desk" }
        #expect(model.presence.isOwnersLast)

        // Then picks up the phone.
        try await phone.send(
            PresenceFrame(type: Wire.framePresence, client: "phone", visible: true, focused: true))
        try await eventually("the phone took over") { !model.presence.isOwnersLast }

        // And puts it away: the window is the only one open.
        phone.close()
        try await eventually("back at the desk") { model.presence.isOwnersLast }
    }
}
