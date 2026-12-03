import ChamberWire

/// What the owner may do with a session from the list.
public enum SessionOffer: Equatable, Sendable {
    case rename, pin, unpin, stop, archive, unarchive
    /// blocked while a turn runs: it is stopped first.
    case delete(blocked: Bool)

    public var title: String {
        switch self {
        case .rename: "Rename"
        case .pin: "Pin"
        case .unpin: "Unpin"
        case .stop: "Stop turn"
        case .archive: "Archive"
        case .unarchive: "Unarchive"
        case .delete(let blocked): blocked ? "Delete… (stop first)" : "Delete…"
        }
    }

    /// Shown, and not to be chosen.
    public var isBlocked: Bool {
        if case .delete(true) = self { true } else { false }
    }
}

extension SessionList {
    /// A session's menu, top to bottom. Only a session of its own is
    /// pinned, and not one put away; a turn that runs can be stopped from
    /// here, and has to be before the session is deleted.
    public static func offers(for session: SessionSnapshot) -> [SessionOffer] {
        let archived = session.archivedAt != nil
        let running = session.status == .running
        var offers: [SessionOffer] = [.rename]
        if session.parentId == nil, !archived { offers.append(session.pinned == true ? .unpin : .pin) }
        if running { offers.append(.stop) }
        offers.append(archived ? .unarchive : .archive)
        offers.append(.delete(blocked: running))
        return offers
    }

    /// What the list says of a session that just left it for the archive.
    public static func archivedWord(_ session: SessionSnapshot) -> String {
        let title = title(of: session)
        return "Archived " + (title.count > 60 ? title.prefix(59) + "…" : title)
    }

    /// What is asked before a session is deleted. The question may cover
    /// the row it is about, so it names it.
    public static func deleteQuestion(_ session: SessionSnapshot) -> String {
        "Delete “\(title(of: session))” from go-chamber?"
    }
}

/// Where a session's name is typed.
public enum NamePlace: Equatable, Sendable {
    case list, heading
}

/// What is asked before a session is forked: which agent goes on with it.
public struct ForkForm: Equatable, Sendable {
    public static let title = "Fork session"
    public static let explains =
        "Create a separate session in the same working directory. File changes are shared."
    public static let handoff = "The new agent will receive a transcript file to continue from."

    public let session: SessionSnapshot
    /// The agents the server has; empty until it has said.
    public var agents: [CLIStatus]
    public var picked: AgentKind

    public init(session: SessionSnapshot, agents: [CLIStatus] = []) {
        self.session = session
        self.agents = agents
        picked = session.agent
    }

    /// The agents on offer, as a new session's form offers them.
    public var choices: [StartForm.Choice] {
        var form = StartForm(picked: picked)
        form.agents = agents
        return form.choices
    }

    /// Said when another agent takes the session over.
    public var note: String? {
        picked == session.agent ? nil : Self.handoff
    }

    /// Why the fork cannot be made as chosen: the agent's CLI is not
    /// there, or the session's own agent cannot fork what it keeps.
    public var blocked: String? {
        if let missing = choices.first(where: { $0.agent == picked })?.missing { return missing }
        guard picked == session.agent, let own = agents.first(where: { $0.agent == picked }), !own.capabilities.fork
        else { return nil }
        return "\(own.name ?? SessionList.agentName(picked)) cannot fork a session of its own: pick another agent"
    }

    /// The agent the server is told: none for the session's own.
    public var sends: AgentKind? {
        picked == session.agent ? nil : picked
    }
}

extension SessionList {
    /// A fork starts from what the agent itself keeps of the session, in
    /// the session's folder: neither may be missing.
    public static func canFork(_ session: SessionSnapshot) -> Bool {
        !(session.nativeId ?? "").isEmpty && session.folderGone != true
    }
}
