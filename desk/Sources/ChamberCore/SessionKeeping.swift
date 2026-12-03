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
