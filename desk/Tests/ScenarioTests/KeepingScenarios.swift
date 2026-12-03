import ChamberClient
import ChamberCore
import ChamberVM
import ChamberWire
import Foundation
import Testing

// Keeping the list against a real server: a session is named, pinned, put
// away, brought back and deleted from the sidebar, and another client sees
// each of it.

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

/// A window on the server with a session that has had its first turn.
@MainActor
private func desk(
    on server: ChamberServer, _ body: @MainActor (WorkspaceModel, SessionID, APIClient) async throws -> Void
) async throws {
    let client = APIClient(address: server.address)
    let model = WorkspaceModel(
        sidebar: SidebarModel(sessions: client, events: EventSocket(address: server.address)), history: client,
        actions: client, answers: client, starter: client, settings: client, keeper: client)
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

@MainActor
private func title(_ model: WorkspaceModel, _ id: SessionID) -> String? {
    model.sidebar.session(id).map(SessionList.title(of:))
}

@MainActor @Test func aSessionIsNamedFromTheSidebar() async throws {
    try await withServer { server in
        try await desk(on: server) { model, id, client in
            #expect(title(model, id) == "first words")
            model.keeping.beginRename(id)
            #expect(model.keeping.renaming == id)
            #expect(model.keeping.name == "first words")
            model.keeping.name = "  The plan "
            model.keeping.commitRename()
            #expect(model.keeping.renaming == nil)
            try await eventually("the name") { title(model, id) == "The plan" }
            #expect(try await client.sessions().first?.title == "The plan")
            #expect(model.keeping.word == nil)

            // A name given up leaves the agent's.
            model.keeping.beginRename(id)
            model.keeping.name = ""
            model.keeping.commitRename()
            try await eventually("no name") { title(model, id) == "New Claude session" }
        }
    }
}

@MainActor @Test func aSessionIsPinnedAndLetGo() async throws {
    try await withServer { server in
        try await desk(on: server) { model, id, client in
            #expect(model.sidebar.sidebar.pinned.isEmpty)
            model.keeping.pin(id, true)
            try await eventually("pinned") {
                model.sidebar.sidebar.pinned.map(\.session.id) == [id] && model.sidebar.sidebar.projects.isEmpty
            }
            #expect(try await client.sessions().first?.pinned == true)
            model.keeping.pin(id, false)
            try await eventually("let go") {
                model.sidebar.sidebar.pinned.isEmpty && model.sidebar.sidebar.projects.count == 1
            }
        }
    }
}

@MainActor @Test func aSessionIsPutAwayAndBroughtBack() async throws {
    try await withServer { server in
        try await desk(on: server) { model, id, client in
            model.keeping.archive(id)
            try await eventually("put away") {
                model.sidebar.sidebar.projects.isEmpty && model.sidebar.archived.map(\.session.id) == [id]
            }
            #expect(try await client.sessions().first?.archivedAt != nil)
            // The list says where it went, and offers it back.
            #expect(model.keeping.word == KeepingModel.Word(text: "Archived first words", undo: id))
            model.keeping.undo()
            try await eventually("back") {
                model.sidebar.archived.isEmpty && model.sidebar.sidebar.projects.count == 1
            }
            #expect(model.keeping.word == nil)

            // Put away again, it comes back from where it lies too.
            model.keeping.archive(id)
            try await eventually("put away again") { !model.sidebar.archived.isEmpty }
            model.keeping.unarchive(id)
            try await eventually("back again") { model.sidebar.archived.isEmpty }
        }
    }
}

@MainActor @Test func aDeletedSessionLeavesTheListAndTheWindow() async throws {
    try await withServer { server in
        try await desk(on: server) { model, id, client in
            model.open(id)
            try await eventually("the transcript") { model.transcript?.phase == .ready }
            model.keeping.askDelete(id)
            #expect(model.keeping.doomed?.id == id)
            // Asked, and nothing done yet.
            #expect(try await client.sessions().count == 1)
            model.keeping.delete()
            try await eventually("gone") { model.sidebar.session(id) == nil && model.keeping.doomed == nil }
            #expect(model.transcript == nil)
            #expect(model.sidebar.activeID == nil)
            #expect(try await client.sessions().isEmpty)
            #expect(model.keeping.word == nil)
        }
    }
}

/// A session another client deletes leaves this window too.
@MainActor @Test func aSessionDeletedElsewhereIsClosedHere() async throws {
    try await withServer { server in
        try await desk(on: server) { model, id, client in
            model.open(id)
            try await eventually("the transcript") { model.transcript?.phase == .ready }
            try await client.delete(id)
            try await eventually("gone") { model.sidebar.session(id) == nil && model.transcript == nil }
            #expect(model.sidebar.activeID == nil)
        }
    }
}

@MainActor @Test func aRunningTurnIsStoppedFromTheList() async throws {
    try await withServer { server in
        try await desk(on: server) { model, id, client in
            // A turn that waits on a permission keeps running.
            try await client.sendMessage("ask for permission", to: id)
            try await eventually("running") {
                model.sidebar.session(id)?.status == .running && !model.sidebar.requests(of: id).isEmpty
            }
            // A running session is not deleted: the server says why.
            model.keeping.askDelete(id)
            model.keeping.delete()
            try await eventually("refused") { model.keeping.word?.failed == true }
            #expect(model.sidebar.session(id) != nil)
            model.keeping.stop(id)
            try await eventually("stopped") { model.sidebar.session(id)?.status != .running }
        }
    }
}

@MainActor @Test func aSessionIsNamedFromItsHeading() async throws {
    try await withServer { server in
        try await desk(on: server) { model, id, client in
            model.open(id)
            model.keeping.beginRename(id, in: .heading)
            #expect(model.keeping.isNaming(id, in: .heading))
            model.keeping.name = "The plan"
            model.keeping.commitRename()
            try await eventually("the name") { model.sidebar.open.map(SessionList.title(of:)) == "The plan" }
            #expect(try await client.sessions().first?.title == "The plan")
        }
    }
}

@MainActor @Test func aSessionIsForkedAndTheForkOpens() async throws {
    try await withServer { server in
        try await desk(on: server) { model, id, client in
            model.open(id)
            try await eventually("the agents") { !model.start.form.agents.isEmpty }
            model.keeping.askFork(id)
            let form = try #require(model.keeping.forkForm)
            #expect(form.picked == .claude)
            #expect(form.blocked == nil)
            model.keeping.fork()
            try await eventually("the fork opens") { model.sidebar.activeID != nil && model.sidebar.activeID != id }
            let fork = try #require(model.sidebar.open)
            #expect(fork.forkOf == id)
            #expect(fork.agent == .claude)
            #expect(SessionList.title(of: fork) == "first words (fork)")
            try await eventually("its transcript") { model.transcript?.phase == .ready }
            #expect(model.keeping.word == nil)
            // Another client lists both.
            #expect(Set(try await client.sessions().map(\.id)) == [id, fork.id])
        }
    }
}

@MainActor @Test func aForkGoesOnWithAnotherAgent() async throws {
    try await withServer { server in
        try await desk(on: server) { model, id, client in
            model.open(id)
            try await eventually("the agents") { !model.start.form.agents.isEmpty }
            model.keeping.askFork(id)
            model.keeping.pickFork(.codex)
            #expect(model.keeping.forkForm?.note != nil)
            model.keeping.fork()
            try await eventually("the fork opens") { model.sidebar.activeID != nil && model.sidebar.activeID != id }
            let fork = try #require(model.sidebar.open)
            #expect(fork.forkOf == id)
            #expect(fork.agent == .codex)
        }
    }
}
