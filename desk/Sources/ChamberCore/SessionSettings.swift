import ChamberWire

/// The model a session runs on and how hard it thinks. An empty word is the
/// agent's own default.
public struct ModelChoice: Equatable, Sendable {
    public var model: String
    public var effort: String

    public init(model: String = "", effort: String = "") {
        self.model = model
        self.effort = effort
    }

    public init(of session: SessionSnapshot) {
        self.init(model: session.model ?? "", effort: session.effort ?? "")
    }
}

/// Reading an agent's list of models.
public enum Models {
    /// A model as the list shows it.
    public struct Option: Equatable, Sendable, Identifiable {
        public var id: String
        public var name: String
        public var note: String?
        /// The provider, on the first of its models shown.
        public var heading: String?
    }

    /// The efforts to offer with a model: its own, or for a default nobody
    /// named and a model the list does not have, every effort any model takes.
    public static func efforts(for model: String, among models: [ModelInfo]) -> [String] {
        let chosen = models.first { $0.id == model } ?? (model.isEmpty ? models.first { $0.default == true } : nil)
        if let chosen { return chosen.efforts ?? [] }
        var all: [String] = []
        for effort in models.flatMap({ $0.efforts ?? [] }) where !all.contains(effort) { all.append(effort) }
        return all
    }

    /// The choice without an effort its model does not take.
    public static func settled(_ choice: ModelChoice, among models: [ModelInfo]) -> ModelChoice {
        let takes = efforts(for: choice.model, among: models).contains(choice.effort)
        return ModelChoice(model: choice.model, effort: takes ? choice.effort : "")
    }

    public static func label(_ choice: ModelChoice, among models: [ModelInfo]) -> String {
        let name =
            choice.model.isEmpty
            ? "Default model" : models.first { $0.id == choice.model }?.name ?? choice.model
        return choice.effort.isEmpty ? name : "\(name) · \(choice.effort)"
    }

    /// What "Default" stands for, when the agent says, and where it is set.
    public static func defaultNote(among models: [ModelInfo], agent: AgentKind) -> String {
        let config =
            switch agent {
            case .claude: "Claude settings"
            case .codex: "Codex config"
            case .opencode: "OpenCode config"
            case .native: "Native providers"
            case .unknown: "the agent's config"
            }
        guard let named = models.first(where: { $0.default == true }) else { return "From \(config)" }
        return "\(named.name), from \(config)"
    }

    public static func options(among models: [ModelInfo], matching search: String = "") -> [Option] {
        let wanted = search.trimmingCharacters(in: .whitespaces).lowercased()
        let shown = models.filter {
            wanted.isEmpty || "\($0.name) \($0.id) \($0.provider ?? "")".lowercased().contains(wanted)
        }
        return shown.enumerated().map { at, model in
            let first = at == 0 || shown[at - 1].provider != model.provider
            // Providers may name a model alike: there the id tells them apart.
            let note =
                model.provider == nil
                ? model.description : [model.id, model.description].compactMap(\.self).joined(separator: " · ")
            return Option(
                id: model.id, name: model.name, note: note, heading: first ? model.provider : nil)
        }
    }

    /// Whether the agent's list is long enough to be searched, and can be
    /// asked for anew.
    public static func isSearched(for agent: AgentKind) -> Bool {
        agent == .opencode || agent == .native
    }

    /// The folder an agent's list depends on, for the one whose does.
    public static func folder(for agent: AgentKind, in cwd: String) -> String? {
        agent == .opencode ? cwd : nil
    }

    /// The list is one kept from before: asking the provider anew failed.
    public static func isStale(_ models: [ModelInfo]) -> Bool {
        models.contains { $0.stale == true }
    }

    public static func effortWord(for agent: AgentKind) -> String {
        agent == .opencode ? "Variant" : "Reasoning effort"
    }
}

/// How an agent asks before it acts: Claude's permission modes, and the
/// approval-and-sandbox presets of Codex and the native agent. An empty
/// mode leaves it to the agent's own config.
public enum PermissionModes {
    public struct Mode: Equatable, Sendable, Identifiable {
        public var id: String
        public var label: String
    }

    public static func offered(by agent: AgentKind) -> [Mode] {
        switch agent {
        case .claude:
            [
                Mode(id: "default", label: "ask before edits"), Mode(id: "acceptEdits", label: "accept edits"),
                Mode(id: "plan", label: "plan only"), Mode(id: "bypassPermissions", label: "bypass permissions"),
            ]
        case .codex:
            [
                Mode(id: "read-only", label: "read only"), Mode(id: "auto", label: "auto"),
                Mode(id: "full-access", label: "full access"),
            ]
        case .native:
            [
                Mode(id: "read-only", label: "read only"), Mode(id: "auto", label: "ask before changes"),
                Mode(id: "full-access", label: "full access"),
            ]
        case .opencode, .unknown:
            []
        }
    }

    public static func label(of mode: String, for agent: AgentKind) -> String {
        if mode.isEmpty { return "Default mode" }
        return offered(by: agent).first { $0.id == mode }?.label ?? mode
    }

    /// The modes in which the agent acts without asking first.
    public static func neverAsks(_ mode: String?) -> Bool {
        guard let mode else { return false }
        return ["bypassPermissions", "full-access", "danger-full-access"].contains(mode)
    }

    /// Whether the owner is asked before the switch: only on the way to a
    /// mode that never asks, from one that does.
    public static func wantsConfirming(_ mode: String, after current: String) -> Bool {
        neverAsks(mode) && !neverAsks(current)
    }

    public static func warning(before mode: String, for agent: AgentKind) -> String {
        let said = "\(label(of: mode, for: agent)): the agent won't ask before acting."
        // Claude takes this mode only at start, so the session detaches.
        return agent == .claude ? said + " It restarts to apply it." : said
    }

    /// The mark on a session that never asks.
    public static func unguardedWord(for agent: AgentKind) -> String {
        agent == .codex ? "full access" : "no approvals"
    }
}

/// Something of a session the owner chooses and the server keeps. A choice
/// shows at once, unsettled until the server answers; then what the server
/// has shows again, the choice if it agreed and the old value if it refused.
public struct Chosen<Value: Equatable & Sendable>: Equatable, Sendable {
    private var asked: Value?
    private var tickets = 0

    public init() {}

    /// Whether a choice waits for the server's answer.
    public var isUnsettled: Bool { asked != nil }

    /// What to show, the server having `kept`.
    public func shown(over kept: Value) -> Value { asked ?? kept }

    /// Takes a choice; the ticket goes with the answer to it.
    public mutating func ask(_ value: Value) -> Int {
        tickets += 1
        asked = value
        return tickets
    }

    /// The server answered the choice. False when the answer is to a choice
    /// already replaced by another.
    @discardableResult
    public mutating func answered(_ ticket: Int) -> Bool {
        guard ticket == tickets else { return false }
        asked = nil
        return true
    }
}
