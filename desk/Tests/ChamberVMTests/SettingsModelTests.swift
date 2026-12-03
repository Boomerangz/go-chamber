import ChamberCore
import ChamberWire
import Foundation
import Testing

@testable import ChamberVM

/// A server whose every answer about a session's settings waits for the test.
@MainActor
final class ScriptedSettings: SessionSettings {
    enum Call: Equatable {
        case models(AgentKind, String?, anew: Bool)
        case model(ModelChoice, SessionID)
        case mode(String, SessionID)
    }

    struct Refusal: Error, CustomStringConvertible {
        var description: String
    }

    private(set) var calls: [Call] = []
    private var lists: [CheckedContinuation<[ModelInfo], any Error>] = []
    private var answers: [CheckedContinuation<SessionSnapshot, any Error>] = []

    func models(of agent: AgentKind, in folder: String?, anew: Bool) async throws -> [ModelInfo] {
        calls.append(.models(agent, folder, anew: anew))
        return try await withCheckedThrowingContinuation { lists.append($0) }
    }

    func choose(_ choice: ModelChoice, for session: SessionID) async throws -> SessionSnapshot {
        calls.append(.model(choice, session))
        return try await withCheckedThrowingContinuation { answers.append($0) }
    }

    func setMode(_ mode: String, of session: SessionID) async throws -> SessionSnapshot {
        calls.append(.mode(mode, session))
        return try await withCheckedThrowingContinuation { answers.append($0) }
    }

    var listsAsked: Int { lists.count }
    var answersOwed: Int { answers.count }

    func list(_ models: [ModelInfo]) { lists.removeFirst().resume(returning: models) }
    func listLast(_ models: [ModelInfo]) { lists.removeLast().resume(returning: models) }
    func refuseList(_ why: String) { lists.removeFirst().resume(throwing: Refusal(description: why)) }
    func agree(_ session: SessionSnapshot) { answers.removeFirst().resume(returning: session) }
    func refuse(_ why: String) { answers.removeFirst().resume(throwing: Refusal(description: why)) }
}

private let efforts = ["low", "high"]
private let claudes = [
    ModelInfo(id: "opus", name: "Opus", description: "Deep reasoning", efforts: efforts),
    ModelInfo(id: "haiku", name: "Haiku", description: "Fastest"),
]

private func snapshot(
    _ id: String = "s1", agent: AgentKind = .claude, in cwd: String = "/work", model: String? = nil,
    effort: String? = nil, mode: String? = nil
) -> SessionSnapshot {
    var session = SessionSnapshot(id: SessionID(id), agent: agent, cwd: cwd, status: .idle)
    session.model = model
    session.effort = effort
    session.permissionMode = mode
    return session
}

/// The settings of one listed session.
@MainActor
struct SettingsBench {
    let server = ScriptedSettings()
    let sessions = FakeServer()
    let events = ScriptedEvents()
    let sidebar: SidebarModel
    let catalog: ModelCatalog
    let model: SettingsModel

    init(_ session: SessionSnapshot = snapshot(), others: [SessionSnapshot] = []) async {
        sessions.listed = [session] + others
        sidebar = SidebarModel(sessions: sessions, events: events) { _ in }
        await sidebar.reload()
        catalog = ModelCatalog(settings: server)
        model = SettingsModel(session: session.id, settings: server, catalog: catalog, sidebar: sidebar)
    }

    /// The same window looking at another of its sessions.
    func settings(of id: SessionID) -> SettingsModel {
        SettingsModel(session: id, settings: server, catalog: catalog, sidebar: sidebar)
    }

    /// Asks for the list and answers it.
    func listed(_ models: [ModelInfo]) async throws {
        let before = server.listsAsked
        Task { await model.loadModels() }
        try await eventually("the list is asked for") { server.listsAsked == before + 1 }
        server.list(models)
        try await eventually("the list is here") { model.shelf.models != nil }
    }
}

@MainActor @Suite struct ListingAnAgentsModels {
    @Test func theListIsAskedOfTheSessionsAgent() async throws {
        let bench = await SettingsBench()
        #expect(bench.model.shelf == ModelCatalog.Shelf())
        Task { await bench.model.loadModels() }
        try await eventually("the list is asked for") { bench.server.listsAsked == 1 }
        #expect(bench.server.calls == [.models(.claude, nil, anew: false)])
        #expect(bench.model.shelf.isLoading)
        bench.server.list(claudes)
        try await eventually("the list is here") { bench.model.shelf.models == claudes }
        #expect(!bench.model.shelf.isLoading)
        #expect(bench.model.options.map(\.id) == ["opus", "haiku"])
        #expect(bench.model.defaultNote == "From Claude settings")
    }

    @Test func aListAlreadyHereIsNotAskedForAgain() async throws {
        let bench = await SettingsBench(others: [snapshot("s2")])
        try await bench.listed(claudes)
        await bench.model.loadModels()
        // Another session of the same agent reads the same list.
        let other = bench.settings(of: "s2")
        await other.loadModels()
        #expect(bench.server.calls.count == 1)
        #expect(other.shelf.models == claudes)
    }

    @Test func openCodeListsModelsPerFolder() async throws {
        let bench = await SettingsBench(snapshot(agent: .opencode, in: "/alpha"))
        Task { await bench.model.loadModels() }
        try await eventually("the list is asked for") { bench.server.listsAsked == 1 }
        #expect(bench.server.calls == [.models(.opencode, "/alpha", anew: false)])
        #expect(bench.model.isSearched)
        bench.server.list([])
        try await eventually("the list is here") { bench.model.shelf.models == [] }
    }

    @Test func aListThatFailedSaysSoAndIsAskedForAgain() async throws {
        let bench = await SettingsBench()
        Task { await bench.model.loadModels() }
        try await eventually("the list is asked for") { bench.server.listsAsked == 1 }
        bench.server.refuseList("the Claude CLI is not installed")
        try await eventually("the failure") { bench.model.shelf.failure != nil }
        #expect(bench.model.shelf.failure == "Couldn't load the models: the Claude CLI is not installed")
        #expect(bench.model.shelf.models == nil)
        #expect(!bench.model.shelf.isLoading)

        try await bench.listed(claudes)
        #expect(bench.model.shelf.failure == nil)
    }

    @Test func aListCanBeAskedForAnew() async throws {
        let bench = await SettingsBench(snapshot(agent: .native))
        try await bench.listed(claudes)
        Task { await bench.model.loadModels(anew: true) }
        try await eventually("asked anew") { bench.server.listsAsked == 1 }
        #expect(bench.server.calls.last == .models(.native, nil, anew: true))
        // The old list stays to choose from while the new one is on its way.
        #expect(bench.model.shelf.models == claudes)
        #expect(bench.model.shelf.isLoading)
        bench.server.list([claudes[0]])
        try await eventually("the new list") { bench.model.shelf.models == [claudes[0]] }
        #expect(!bench.model.shelf.isLoading)
    }

    @Test func aRefreshThatFailedKeepsTheOldList() async throws {
        let bench = await SettingsBench(snapshot(agent: .native))
        try await bench.listed(claudes)
        Task { await bench.model.loadModels(anew: true) }
        try await eventually("asked anew") { bench.server.listsAsked == 1 }
        bench.server.refuseList("provider is down")
        try await eventually("the failure") { bench.model.shelf.failure != nil }
        #expect(bench.model.shelf.models == claudes)
    }

    @Test func onlyTheListAskedForLastIsTaken() async throws {
        let bench = await SettingsBench(snapshot(agent: .native))
        Task { await bench.model.loadModels() }
        try await eventually("asked") { bench.server.listsAsked == 1 }
        Task { await bench.model.loadModels(anew: true) }
        try await eventually("asked anew") { bench.server.listsAsked == 2 }
        bench.server.listLast(claudes)
        try await eventually("the new list") { bench.model.shelf.models == claudes }
        bench.server.list([])
        for _ in 0..<50 { await Task.yield() }
        #expect(bench.model.shelf.models == claudes)
        #expect(!bench.model.shelf.isLoading)
    }

    @Test func aSearchNarrowsTheList() async throws {
        let bench = await SettingsBench()
        try await bench.listed(claudes)
        bench.model.search = "hai"
        #expect(bench.model.options.map(\.id) == ["haiku"])
    }
}

@MainActor @Suite struct ChoosingAModel {
    @Test func theSessionsOwnChoiceShows() async throws {
        let bench = await SettingsBench(snapshot(model: "opus", effort: "high"))
        #expect(bench.model.choice == ModelChoice(model: "opus", effort: "high"))
        // Until the list is here the model goes by its id.
        #expect(bench.model.modelLabel == "opus · high")
        try await bench.listed(claudes)
        #expect(bench.model.modelLabel == "Opus · high")
        #expect(bench.model.efforts == efforts)
        #expect(!bench.model.isChoosingModel)
    }

    @Test func aChoiceShowsAtOnceAndSettlesWhenTheServerAgrees() async throws {
        let bench = await SettingsBench()
        try await bench.listed(claudes)
        bench.model.choose(model: "opus")
        #expect(bench.model.choice == ModelChoice(model: "opus", effort: ""))
        #expect(bench.model.isChoosingModel)
        try await eventually("the server is asked") { bench.server.answersOwed == 1 }
        #expect(bench.server.calls.last == .model(ModelChoice(model: "opus", effort: ""), "s1"))

        bench.server.agree(snapshot(model: "opus"))
        try await eventually("it settles") { !bench.model.isChoosingModel }
        #expect(bench.model.choice == ModelChoice(model: "opus", effort: ""))
        // The list of sessions has it too, before the socket says so.
        #expect(bench.sidebar.session("s1")?.model == "opus")
        #expect(bench.model.failure == nil)
    }

    @Test func anEffortIsChosenWithTheModelKept() async throws {
        let bench = await SettingsBench(snapshot(model: "opus"))
        try await bench.listed(claudes)
        bench.model.choose(effort: "high")
        try await eventually("the server is asked") { bench.server.answersOwed == 1 }
        #expect(bench.server.calls.last == .model(ModelChoice(model: "opus", effort: "high"), "s1"))
        bench.server.agree(snapshot(model: "opus", effort: "high"))
        try await eventually("it settles") { !bench.model.isChoosingModel }
        #expect(bench.model.modelLabel == "Opus · high")
    }

    @Test func aModelThatDoesNotTakeTheEffortDropsIt() async throws {
        let bench = await SettingsBench(snapshot(model: "opus", effort: "high"))
        try await bench.listed(claudes)
        bench.model.choose(model: "haiku")
        #expect(bench.model.choice == ModelChoice(model: "haiku", effort: ""))
        #expect(bench.model.efforts.isEmpty)
        try await eventually("the server is asked") { bench.server.answersOwed == 1 }
        #expect(bench.server.calls.last == .model(ModelChoice(model: "haiku", effort: ""), "s1"))
    }

    @Test func choosingWhatIsChosenAsksNothing() async throws {
        let bench = await SettingsBench(snapshot(model: "opus", effort: "high"))
        try await bench.listed(claudes)
        bench.model.choose(model: "opus")
        bench.model.choose(effort: "high")
        #expect(!bench.model.isChoosingModel)
        #expect(bench.server.answersOwed == 0)
    }

    @Test func aRefusedChoiceGoesBackAndSaysWhy() async throws {
        let bench = await SettingsBench(snapshot(model: "opus"))
        try await bench.listed(claudes)
        bench.model.choose(model: "haiku")
        try await eventually("the server is asked") { bench.server.answersOwed == 1 }
        bench.server.refuse("model not available")
        try await eventually("it settles") { !bench.model.isChoosingModel }
        #expect(bench.model.choice == ModelChoice(model: "opus", effort: ""))
        #expect(bench.model.failure == "Couldn't change the model: model not available")
        // The next choice starts clean.
        bench.model.choose(effort: "low")
        #expect(bench.model.failure == nil)
    }

    @Test func onlyTheLastChoiceCounts() async throws {
        let bench = await SettingsBench()
        try await bench.listed(claudes)
        bench.model.choose(model: "opus")
        try await eventually("the server is asked") { bench.server.answersOwed == 1 }
        bench.model.choose(model: "haiku")
        try await eventually("the server is asked again") { bench.server.answersOwed == 2 }
        // The first answer says nothing of the second choice.
        bench.server.refuse("busy")
        for _ in 0..<50 { await Task.yield() }
        #expect(bench.model.choice.model == "haiku")
        #expect(bench.model.isChoosingModel)
        #expect(bench.model.failure == nil)
        bench.server.agree(snapshot(model: "haiku"))
        try await eventually("it settles") { !bench.model.isChoosingModel }
        #expect(bench.model.choice.model == "haiku")
    }

    @Test func aSessionThatIsGoneShowsDefaults() async throws {
        let bench = await SettingsBench()
        let gone = bench.settings(of: "nobody")
        #expect(gone.choice == ModelChoice())
        #expect(gone.mode == "")
        #expect(gone.modes.isEmpty)
        #expect(gone.modelLabel == "Default model")
        await gone.loadModels()
        #expect(bench.server.calls.isEmpty)
    }
}

@MainActor @Suite struct ChoosingAPermissionModeInTheWindow {
    @Test func theAgentsModesAreOffered() async {
        let bench = await SettingsBench(snapshot(mode: "plan"))
        #expect(bench.model.modes.map(\.id) == ["default", "acceptEdits", "plan", "bypassPermissions"])
        #expect(bench.model.mode == "plan")
        #expect(bench.model.modeLabel == "plan only")
        #expect(!bench.model.isUnguarded)
        let none = await SettingsBench(snapshot(agent: .opencode))
        #expect(none.model.modes.isEmpty)
        #expect(none.model.modeLabel == "Default mode")
    }

    @Test func aModeShowsAtOnceAndSettlesWhenTheServerAgrees() async throws {
        let bench = await SettingsBench()
        bench.model.pick(mode: "acceptEdits")
        #expect(bench.model.mode == "acceptEdits")
        #expect(bench.model.isChoosingMode)
        #expect(bench.model.confirming == nil)
        try await eventually("the server is asked") { bench.server.answersOwed == 1 }
        #expect(bench.server.calls == [.mode("acceptEdits", "s1")])
        bench.server.agree(snapshot(mode: "acceptEdits"))
        try await eventually("it settles") { !bench.model.isChoosingMode }
        #expect(bench.model.mode == "acceptEdits")
        #expect(bench.sidebar.session("s1")?.permissionMode == "acceptEdits")
    }

    @Test func aModeThatNeverAsksIsConfirmedFirst() async throws {
        let bench = await SettingsBench(snapshot(mode: "plan"))
        bench.model.pick(mode: "bypassPermissions")
        #expect(bench.model.confirming == "bypassPermissions")
        #expect(
            bench.model.warning == "bypass permissions: the agent won't ask before acting. It restarts to apply it.")
        // Nothing changed yet.
        #expect(bench.model.mode == "plan")
        #expect(!bench.model.isChoosingMode)
        #expect(bench.server.calls.isEmpty)

        bench.model.confirm()
        #expect(bench.model.confirming == nil)
        #expect(bench.model.mode == "bypassPermissions")
        #expect(bench.model.isUnguarded)
        try await eventually("the server is asked") { bench.server.answersOwed == 1 }
        #expect(bench.server.calls == [.mode("bypassPermissions", "s1")])
    }

    @Test func theQuestionCanBeDismissed() async {
        let bench = await SettingsBench(snapshot(agent: .codex, mode: "auto"))
        bench.model.pick(mode: "full-access")
        #expect(bench.model.warning == "full access: the agent won't ask before acting.")
        bench.model.dismiss()
        #expect(bench.model.confirming == nil)
        #expect(bench.model.warning == nil)
        #expect(bench.model.mode == "auto")
        #expect(bench.server.calls.isEmpty)
        // Confirming nothing does nothing.
        bench.model.confirm()
        #expect(bench.server.calls.isEmpty)
    }

    @Test func anotherChoiceDropsTheQuestion() async throws {
        let bench = await SettingsBench()
        bench.model.pick(mode: "bypassPermissions")
        bench.model.pick(mode: "plan")
        #expect(bench.model.confirming == nil)
        #expect(bench.model.mode == "plan")
    }

    @Test func leavingAModeThatNeverAsksIsNotConfirmed() async {
        let bench = await SettingsBench(snapshot(mode: "bypassPermissions"))
        #expect(bench.model.isUnguarded)
        #expect(bench.model.unguardedWord == "no approvals")
        bench.model.pick(mode: "default")
        #expect(bench.model.confirming == nil)
        #expect(bench.model.mode == "default")
    }

    @Test func choosingTheModeItIsInAsksNothing() async {
        let bench = await SettingsBench(snapshot(mode: "plan"))
        bench.model.pick(mode: "plan")
        #expect(!bench.model.isChoosingMode)
        #expect(bench.server.calls.isEmpty)
    }

    @Test func aRefusedModeGoesBackAndSaysWhy() async throws {
        let bench = await SettingsBench(snapshot(mode: "plan"))
        bench.model.pick(mode: "acceptEdits")
        try await eventually("the server is asked") { bench.server.answersOwed == 1 }
        bench.server.refuse("bypassPermissions mode is disabled")
        try await eventually("it settles") { !bench.model.isChoosingMode }
        #expect(bench.model.mode == "plan")
        #expect(bench.model.failure == "Couldn't change the mode: bypassPermissions mode is disabled")
        bench.model.pick(mode: "default")
        #expect(bench.model.failure == nil)
    }
}
