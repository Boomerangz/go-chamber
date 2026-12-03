import ChamberClient
import ChamberCore
import ChamberVM
import ChamberWire
import Foundation
import Testing

// A session's settings against a real server: the model it runs on, how
// hard it thinks, and how it asks before acting.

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

/// A window on the server with a new session open in it.
@MainActor
private func desk(
    on server: ChamberServer, _ body: @MainActor (WorkspaceModel, SettingsModel) async throws -> Void
) async throws {
    let client = APIClient(address: server.address)
    let model = WorkspaceModel(
        sidebar: SidebarModel(sessions: client, events: EventSocket(address: server.address)), history: client,
        actions: client, answers: client, starter: client, settings: client)
    let running = Task { await model.run() }
    defer { running.cancel() }
    try await eventually("online") { model.sidebar.connection == .online && model.sidebar.isLoaded }
    let session = try await client.createSession(agent: .claude, cwd: try server.folder("alpha"))
    await model.sidebar.reload()
    model.open(session.id)
    try await eventually("the empty transcript") { model.transcript?.phase == .ready }
    try await body(model, try #require(model.settings))
}

/// Asks the agent something and gives what it answered.
@MainActor
private func ask(_ model: WorkspaceModel, _ question: String) async throws -> String {
    let composer = try #require(model.composer)
    let before = answers(model).count
    composer.text = question
    model.submit()
    try await eventually("the answer to \(question)") {
        answers(model).count > before && model.transcript?.chat.status == .idle
    }
    return answers(model).last ?? ""
}

@MainActor
private func answers(_ model: WorkspaceModel) -> [String] {
    guard let chat = model.transcript?.chat else { return [] }
    return chat.order.compactMap { chat.items[$0] }.filter { $0.kind == .assistantMessage }.map { $0.text ?? "" }
}

@MainActor @Test func aSessionsModelAndEffortAreChosenInTheWindow() async throws {
    try await withServer { server in
        try await desk(on: server) { model, settings in
            // The agent's list comes with the session.
            try await eventually("the models") { settings.shelf.models != nil }
            #expect(settings.options.map(\.id) == ["fable", "opus", "sonnet", "haiku"])
            #expect(settings.modelLabel == "Default model")
            #expect(settings.defaultNote == "From Claude settings")

            settings.choose(model: "opus")
            #expect(settings.modelLabel == "Opus")
            #expect(settings.isChoosingModel)
            try await eventually("the server took the model") { !settings.isChoosingModel }
            #expect(model.sidebar.open?.model == "opus")
            #expect(settings.efforts == ["low", "medium", "high", "xhigh", "max"])

            settings.choose(effort: "high")
            try await eventually("the server took the effort") { !settings.isChoosingModel }
            #expect(settings.modelLabel == "Opus · high")
            #expect(settings.failure == nil)

            // The agent starts with what was chosen.
            #expect(try await ask(model, "which model are you?") == "model: opus effort: high")

            // And changes while it lives. Haiku takes no effort: it goes.
            settings.choose(model: "haiku")
            #expect(settings.modelLabel == "Haiku")
            try await eventually("the server took the next model") { !settings.isChoosingModel }
            #expect(settings.failure == nil)
            #expect(model.sidebar.open?.model == "haiku")
            #expect(model.sidebar.open?.effort == nil)
            #expect(try await ask(model, "which model now?") == "model: haiku effort: ")

            // A model the agent will not run is refused, and the choice goes back.
            settings.choose(model: "bad-model")
            try await eventually("the refusal") { settings.failure != nil }
            #expect(settings.failure?.hasPrefix("Couldn't change the model: ") == true)
            #expect(settings.choice.model == "haiku")
            #expect(model.sidebar.open?.model == "haiku")
        }
    }
}

@MainActor @Test func aSessionsPermissionModeIsChosenInTheWindow() async throws {
    try await withServer { server in
        try await desk(on: server) { model, settings in
            #expect(settings.modes.map(\.id) == ["default", "acceptEdits", "plan", "bypassPermissions"])
            #expect(settings.modeLabel == "Default mode")

            settings.pick(mode: "plan")
            #expect(settings.modeLabel == "plan only")
            try await eventually("the server took the mode") { !settings.isChoosingMode }
            #expect(model.sidebar.open?.permissionMode == "plan")
            #expect(settings.failure == nil)
            #expect(try await ask(model, "what is the current mode?") == "mode: plan")

            // While the agent lives the mode changes under it.
            settings.pick(mode: "acceptEdits")
            try await eventually("the server took the next mode") { !settings.isChoosingMode }
            #expect(try await ask(model, "and the current mode?") == "mode: acceptEdits")

            // A mode that never asks waits for a yes.
            settings.pick(mode: "bypassPermissions")
            #expect(settings.warning?.hasPrefix("bypass permissions: the agent won't ask before acting.") == true)
            #expect(settings.mode == "acceptEdits")
            settings.confirm()
            try await eventually("the server took the yes") { !settings.isChoosingMode && settings.warning == nil }
            #expect(settings.failure == nil)
            #expect(settings.isUnguarded)
            #expect(model.sidebar.open?.permissionMode == "bypassPermissions")
            // The agent is started anew to take it.
            #expect(try await ask(model, "the current mode again?") == "mode: bypassPermissions")
        }
    }
}
