import ChamberCore
import ChamberWire
import Foundation
import Observation

/// What the server lets the owner set on a session, and the lists to choose
/// from.
public protocol SessionSettings: Sendable {
    /// The models an agent offers; in a folder for the agent whose list
    /// depends on one. anew asks the provider again instead of the server's
    /// kept list.
    func models(of agent: AgentKind, in folder: String?, anew: Bool) async throws -> [ModelInfo]
    /// Sets the model and effort; the session as it is afterwards.
    func choose(_ choice: ModelChoice, for session: SessionID) async throws -> SessionSnapshot
    /// Sets how the agent asks before acting.
    func setMode(_ mode: String, of session: SessionID) async throws -> SessionSnapshot
}

/// The agents' lists of models, asked for once per window and kept for
/// every session of the agent.
@MainActor @Observable
public final class ModelCatalog {
    /// One agent's list as far as it is known.
    public struct Shelf: Equatable, Sendable {
        /// nil until the list came.
        public var models: [ModelInfo]?
        public var isLoading = false
        public var failure: String?

        public init(models: [ModelInfo]? = nil, isLoading: Bool = false, failure: String? = nil) {
            self.models = models
            self.isLoading = isLoading
            self.failure = failure
        }
    }

    private struct Key: Hashable {
        var agent: AgentKind
        var folder: String?
    }

    private var shelves: [Key: Shelf] = [:]
    @ObservationIgnored private var asked: [Key: Int] = [:]
    @ObservationIgnored private let settings: any SessionSettings

    public init(settings: any SessionSettings) {
        self.settings = settings
    }

    public func shelf(of agent: AgentKind, in folder: String?) -> Shelf {
        shelves[Key(agent: agent, folder: folder)] ?? Shelf()
    }

    /// Asks for an agent's list unless it is here or on its way; anew asks
    /// whatever is here. Only the list asked for last is taken.
    public func load(_ agent: AgentKind, in folder: String?, anew: Bool = false) async {
        let key = Key(agent: agent, folder: folder)
        var shelf = shelves[key] ?? Shelf()
        if !anew, shelf.isLoading || (shelf.models != nil && shelf.failure == nil) { return }
        let mine = (asked[key] ?? 0) + 1
        asked[key] = mine
        shelf.isLoading = true
        shelf.failure = nil
        shelves[key] = shelf
        do {
            let models = try await settings.models(of: agent, in: folder, anew: anew)
            guard asked[key] == mine else { return }
            shelves[key] = Shelf(models: models)
        } catch {
            guard asked[key] == mine else { return }
            // A list from before is still a list to choose from.
            shelves[key] = Shelf(models: shelf.models, failure: "Couldn't load the models: \(error)")
        }
    }
}

/// The settings of one session: the model it runs on, how hard it thinks
/// and how it asks before acting. A choice shows at once and goes back if
/// the server refuses it.
@MainActor @Observable
public final class SettingsModel {
    public let sessionID: SessionID
    /// What the list of models is narrowed by.
    public var search = ""
    /// The mode that never asks, waiting for the owner's yes.
    public private(set) var confirming: String?
    /// Why the last choice did not take.
    public private(set) var failure: String?

    private var modelChosen = Chosen<ModelChoice>()
    private var modeChosen = Chosen<String>()
    @ObservationIgnored private let settings: any SessionSettings
    @ObservationIgnored private let catalog: ModelCatalog
    @ObservationIgnored private let sidebar: SidebarModel

    public init(session: SessionID, settings: any SessionSettings, catalog: ModelCatalog, sidebar: SidebarModel) {
        sessionID = session
        self.settings = settings
        self.catalog = catalog
        self.sidebar = sidebar
    }

    private var session: SessionSnapshot? { sidebar.session(sessionID) }

    public var agent: AgentKind? { session?.agent }

    // MARK: - The model

    /// The agent's list of models as far as it is known.
    public var shelf: ModelCatalog.Shelf {
        guard let session else { return ModelCatalog.Shelf() }
        return catalog.shelf(of: session.agent, in: Models.folder(for: session.agent, in: session.cwd))
    }

    /// Asks for the agent's list of models unless it is here already.
    public func loadModels(anew: Bool = false) async {
        guard let session else { return }
        await catalog.load(session.agent, in: Models.folder(for: session.agent, in: session.cwd), anew: anew)
    }

    private var models: [ModelInfo] { shelf.models ?? [] }

    public var choice: ModelChoice {
        modelChosen.shown(over: session.map(ModelChoice.init(of:)) ?? ModelChoice())
    }

    /// A choice of model waits for the server's answer.
    public var isChoosingModel: Bool { modelChosen.isUnsettled }

    public var modelLabel: String { Models.label(choice, among: models) }

    public var options: [Models.Option] { Models.options(among: models, matching: search) }

    public var defaultNote: String { Models.defaultNote(among: models, agent: agent ?? .claude) }

    /// The efforts the chosen model takes.
    public var efforts: [String] { Models.efforts(for: choice.model, among: models) }

    public var effortWord: String { Models.effortWord(for: agent ?? .claude) }

    public var isSearched: Bool { agent.map(Models.isSearched(for:)) ?? false }

    public var isStale: Bool { Models.isStale(models) }

    /// Changes the model, keeping the effort where the new one takes it.
    public func choose(model: String) {
        change(to: ModelChoice(model: model, effort: choice.effort))
    }

    public func choose(effort: String) {
        change(to: ModelChoice(model: choice.model, effort: effort))
    }

    private func change(to wanted: ModelChoice) {
        let next = Models.settled(wanted, among: models)
        guard next != choice else { return }
        failure = nil
        let ticket = modelChosen.ask(next)
        Task {
            do {
                let session = try await settings.choose(next, for: sessionID)
                if modelChosen.answered(ticket) { sidebar.learn(session) }
            } catch {
                if modelChosen.answered(ticket) { failure = "Couldn't change the model: \(error)" }
            }
        }
    }

    // MARK: - The mode

    public var modes: [PermissionModes.Mode] { agent.map(PermissionModes.offered(by:)) ?? [] }

    public var mode: String { modeChosen.shown(over: session?.permissionMode ?? "") }

    /// A choice of mode waits for the server's answer.
    public var isChoosingMode: Bool { modeChosen.isUnsettled }

    public var modeLabel: String { PermissionModes.label(of: mode, for: agent ?? .claude) }

    /// The agent acts without asking first.
    public var isUnguarded: Bool { PermissionModes.neverAsks(mode) }

    public var unguardedWord: String { PermissionModes.unguardedWord(for: agent ?? .claude) }

    /// What the owner is asked before a mode that never asks is set.
    public var warning: String? {
        confirming.map { PermissionModes.warning(before: $0, for: agent ?? .claude) }
    }

    /// Takes the owner's choice of a mode; one that never asks is asked
    /// about first.
    public func pick(mode next: String) {
        confirming = nil
        guard next != mode else { return }
        if PermissionModes.wantsConfirming(next, after: mode) {
            confirming = next
        } else {
            change(to: next)
        }
    }

    /// The owner's yes to the mode in question.
    public func confirm() {
        guard let confirming else { return }
        self.confirming = nil
        change(to: confirming)
    }

    public func dismiss() {
        confirming = nil
    }

    private func change(to next: String) {
        failure = nil
        let ticket = modeChosen.ask(next)
        Task {
            do {
                let session = try await settings.setMode(next, of: sessionID)
                if modeChosen.answered(ticket) { sidebar.learn(session) }
            } catch {
                if modeChosen.answered(ticket) { failure = "Couldn't change the mode: \(error)" }
            }
        }
    }
}
