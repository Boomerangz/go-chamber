import ChamberClient
import ChamberCore
import ChamberVM
import ChamberWire
import Foundation
import Testing

// What a window tells its owner outside itself, against a real server: an
// agent that asks, and a turn that ends while nobody looks.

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

/// Keeps what would have been shown on this Mac.
@MainActor
private final class Told: OwnerNotifier {
    var shown: [Notice] = []
    var withdrawn: [String] = []

    func show(_ notice: Notice, aloud: Bool) { shown.append(notice) }
    func withdraw(tag: String) { withdrawn.append(tag) }
}

@MainActor @Test func theOwnerIsToldOfWhatTheyDoNotWatch() async throws {
    try await withServer { server in
        let client = APIClient(address: server.address)
        let told = Told()
        let model = WorkspaceModel(
            sidebar: SidebarModel(
                sessions: client, events: EventSocket(address: server.address), presence: Presence(client: "desk")),
            history: client, actions: client, answers: client, starter: client, settings: client, notifier: told)
        let running = Task { await model.run() }
        defer { running.cancel() }
        try await eventually("online") { model.sidebar.connection == .online && model.sidebar.isLoaded }

        // A session started elsewhere asks for a decision while the window
        // shows nothing.
        let session = try await client.createSession(agent: .claude, cwd: try server.folder("alpha"))
        try await client.sendMessage("permission to list files", to: session.id)
        try await eventually("the call") { told.shown.count == 1 }
        let call = told.shown[0]
        #expect(call.title.hasSuffix(" needs you"))
        #expect(call.body == "Run command")
        #expect(call.session == session.id)

        // The owner comes to the window and answers there: the call is
        // taken back, and the turn ends before their eyes.
        model.attend(Attention(visible: true, focused: true))
        model.open(session.id)
        try await eventually("the card") { model.requests.count == 1 }
        model.requests[0].allow()
        try await eventually("the call taken back") { told.withdrawn.contains(call.tag) }
        try await eventually("the turn ends") { model.transcript?.chat.status == .idle }
        #expect(told.shown.count == 1)

        // They turn to another app; the next turn's end is told.
        model.attend(Attention(visible: true, focused: false))
        try await client.sendMessage("hello", to: session.id)
        try await eventually("the finished turn") { told.shown.count == 2 }
        #expect(told.shown[1].title.hasSuffix(" finished"))
        #expect(told.shown[1].tag == "turn-\(session.id)")
        #expect(!told.shown[1].body.isEmpty)

        // Coming back takes it away.
        model.attend(Attention(visible: true, focused: true))
        #expect(told.withdrawn.last == "turn-\(session.id)")
    }
}
