import ChamberWire
import Foundation

/// What is known of one agent's login, and of a sign-in under way.
public struct AccountState: Equatable, Sendable {
    public var account: AccountInfo?
    /// The server was asked and has answered, one way or the other.
    public var checked = false
    /// Why the last check failed.
    public var failure: String?
    /// The code to enter, while the agent waits for it.
    public var challenge: LoginChallenge?
    /// The code ran out before it was entered.
    public var expired = false
    /// A code is being asked for.
    public var requesting = false
    /// What went wrong with the sign-in.
    public var error: String?
    /// The code was just copied.
    public var copied = false

    public init() {}
}

/// One agent's account as the window shows it. What is nil is not shown.
public struct AccountLine: Equatable, Sendable, Identifiable {
    public var agent: AgentKind
    public var name: String
    /// Said until the server has answered.
    public var checking: String?
    /// The agent's CLI is not installed, and how to install it.
    public var missing: String?
    public var install: String?
    /// The providers of an agent that has them.
    public var providers: String?
    /// Where the providers are set, for an agent that leaves it to its CLI.
    public var hint: String?
    /// The providers can be asked for again.
    public var refreshes = false
    /// Who is signed in, or that nobody is.
    public var status: String?
    /// What the button that starts a sign-in says.
    public var offer: String?
    public var busy = false
    public var expired = false
    public var challenge: LoginChallenge?
    public var copied = false
    public var error: String?

    public var id: String { agent.rawValue }
}

/// The agents' logins in the words the window shows.
public enum Accounts {
    /// The agents whose accounts are shown: Claude and Codex always, the
    /// others when the server has them.
    public static func shown(_ clis: [CLIStatus]) -> [AgentKind] {
        let listed = Set(clis.map(\.agent))
        return [.claude, .codex] + [AgentKind.native, .opencode].filter(listed.contains)
    }

    /// An agent's line, or nil when its check failed with nothing known:
    /// the heading says that once for all of them.
    public static func line(of agent: AgentKind, _ state: AccountState) -> AccountLine? {
        let name = SessionList.agentName(agent)
        var line = AccountLine(agent: agent, name: name)
        guard state.checked else {
            line.checking = "checking \(name) account…"
            return line
        }
        guard let account = state.account else { return nil }
        if account.cliMissing == true {
            line.missing = "\(name) CLI not found on PATH"
            line.install = installHint(agent)
            return line
        }
        let providers = account.providers ?? []
        let connected = providers.isEmpty ? "No connected providers" : "Providers: \(providers.joined(separator: ", "))"
        if agent == .opencode {
            line.providers = connected
            line.hint =
                "Configure providers with opencode auth login and project opencode.json. Permissions and the default agent come from OpenCode."
            line.refreshes = true
            return line
        }
        if agent == .native { line.providers = connected }
        let signsInHere = agent == .codex || agent == .native
        if account.loggedIn {
            line.status = signedIn(account)
        } else if !signsInHere {
            line.status = "not signed in · sign in with its CLI"
        } else if state.challenge == nil {
            line.expired = state.expired
            line.busy = state.requesting
            line.offer =
                if state.requesting {
                    "Requesting code…"
                } else if state.expired {
                    "New code"
                } else {
                    agent == .native ? "Connect Codex subscription" : "Sign in to Codex"
                }
        }
        line.challenge = state.challenge
        line.copied = state.copied
        line.error = state.error
        return line
    }

    private static func signedIn(_ account: AccountInfo) -> String {
        let mode = account.authMode ?? ""
        if let email = account.email, !email.isEmpty {
            let plan = account.plan ?? ""
            let kind = plan.isEmpty ? mode : plan
            return kind.isEmpty ? "Signed in as \(email)" : "Signed in as \(email) (\(kind))"
        }
        return "Signed in with the \(mode.isEmpty || mode == "cli" ? "CLI login" : mode)"
    }

    private static func installHint(_ agent: AgentKind) -> String? {
        switch agent {
        case .claude: "npm install -g @anthropic-ai/claude-code"
        case .codex: "npm install -g @openai/codex"
        case .opencode: "npm install -g opencode-ai"
        case .native, .unknown: nil
        }
    }

    /// What failed among the checks, said once: every account out of reach
    /// (with the quotas, when they failed too), several of them, or one.
    public static func failure(agents: [AgentKind], states: [AgentKind: AccountState], quotasDown: Bool) -> String? {
        let down = agents.compactMap { agent in states[agent]?.failure.map { (agent, $0) } }
        guard let first = down.first else { return nil }
        let each = down.map { "\(SessionList.agentName($0.0)): \($0.1)" }.joined(separator: "; ")
        if down.count == agents.count {
            let reason = Set(down.map(\.1)).count == 1 ? first.1 : each
            return "Couldn't reach the accounts\(quotasDown ? " or quotas" : ""): \(reason)"
        }
        if down.count > 1 { return "Couldn't check the accounts: \(each)" }
        return "Couldn't check the \(SessionList.agentName(first.0)) account: \(first.1)"
            + (quotasDown ? " (and the quotas)" : "")
    }

    public static func cannotStart(_ agent: AgentKind, _ reason: String) -> String {
        "Couldn't start the \(SessionList.agentName(agent)) sign-in: \(reason)"
    }

    public static func cannotCheck(_ agent: AgentKind, _ reason: String) -> String {
        "Couldn't check the \(SessionList.agentName(agent)) sign-in: \(reason)"
    }
}
