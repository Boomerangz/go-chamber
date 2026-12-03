import ChamberWire
import Foundation

/// What a new session starts with: the agent and the folder, and what
/// stands in the way of starting.
public struct StartForm: Equatable, Sendable {
    /// One agent the form offers.
    public struct Choice: Equatable, Sendable {
        public var agent: AgentKind
        public var name: String
        /// Why a session cannot start with it, when its CLI is not there.
        public var missing: String?
    }

    /// The agents a server knows of before it was asked.
    static let known: [AgentKind] = [.claude, .codex, .opencode, .native]

    /// The agents the server has and whether their CLI is there; empty
    /// until it has said.
    public var agents: [CLIStatus] = []
    /// The agent the owner chose last.
    public var picked: AgentKind
    /// The folder the owner typed or chose; nil until they did.
    public var typed: String?

    public init(picked: AgentKind = .claude) {
        self.picked = picked
    }

    public var choices: [Choice] {
        if agents.isEmpty {
            return Self.known.map { Choice(agent: $0, name: SessionList.agentName($0)) }
        }
        return agents.map { cli in
            let name = cli.name ?? SessionList.agentName(cli.agent)
            var missing: String?
            if !cli.found {
                missing = "The \(name) CLI is not installed"
                if let hint = cli.hint, !hint.isEmpty { missing = "\(missing ?? ""): \(hint)" }
            }
            return Choice(agent: cli.agent, name: name, missing: missing)
        }
    }

    /// The agent a session would start with: the chosen one, or, when its
    /// CLI is missing, the first that has one.
    public var agent: AgentKind {
        let choices = choices
        if choices.contains(where: { $0.agent == picked && $0.missing == nil }) { return picked }
        return choices.first { $0.missing == nil }?.agent ?? picked
    }

    /// The folder in the field: what the owner put there, else the open
    /// session's start folder, else the one last started in. A folder the
    /// server found gone is not offered.
    public func folder(open: SessionSnapshot?, remembered: String, among sessions: [SessionSnapshot]) -> String {
        if let typed { return typed }
        let gone = SessionList.goneFolders(sessions)
        if let open {
            let start = SessionList.startFolderFinder(sessions)(open)
            if !gone.contains(start) { return start }
        }
        return gone.contains(remembered) ? "" : remembered
    }

    /// The folder as it is sent.
    public static func cleaned(_ folder: String) -> String {
        folder.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// What is wrong with the folder before the server is asked.
    public static func problem(with folder: String) -> String? {
        cleaned(folder).isEmpty ? "Choose a folder first" : nil
    }
}
