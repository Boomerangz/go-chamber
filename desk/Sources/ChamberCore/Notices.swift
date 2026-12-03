import ChamberWire
import Foundation

/// A word for the owner outside the window: the agent asks for a decision,
/// or a turn is over.
public struct Notice: Equatable, Sendable {
    public var title: String
    public var body: String
    /// The session it is about; choosing the notice opens it.
    public var session: SessionID
    /// A newer notice replaces an older one of its tag.
    public var tag: String

    public init(title: String, body: String, session: SessionID, tag: String) {
        self.title = title
        self.body = body
        self.session = session
        self.tag = tag
    }
}

/// What to do about the notices on screen.
public enum NoticeMove: Equatable, Sendable {
    case show(Notice)
    /// Takes back what is shown under the tag: a request answered needs
    /// the owner no more.
    case withdraw(tag: String)

    public var notice: Notice? {
        if case .show(let notice) = self { notice } else { nil }
    }
}

/// Turns what happens in the sessions into notices, the way the server does
/// for the owner's other devices (`app.Notifications.For`): a session the
/// owner is watching needs none, a subagent reports to its parent's turn,
/// and an answered request takes its own back.
public struct Notices: Sendable {
    public static let bodyLimit = 140

    /// The requests told about and not answered yet.
    private var asked: Set<RequestID> = []

    public init() {}

    /// The tag of a session's finished turn.
    public static func turnTag(of session: SessionID) -> String { "turn-\(session)" }

    /// What an event deserves. session is what the list knows of the
    /// event's session, watching whether the owner looks at it right now.
    public mutating func move(for event: Event, in session: SessionSnapshot?, watching: Bool) -> NoticeMove? {
        switch event.type {
        case .requestOpened, .turnEnded:
            if watching { return nil }
        case .requestResolved:
            guard let request = event.request, asked.remove(request.id) != nil else { return nil }
        default:
            return nil
        }
        if let parent = session?.parentId, !parent.isEmpty { return nil }
        let name = Self.name(of: session)
        switch event.type {
        case .requestResolved:
            return (event.request?.id).map { .withdraw(tag: Self.requestTag(of: $0)) }
        case .requestOpened:
            guard let request = event.request else { return nil }
            asked.insert(request.id)
            let said = request.title.flatMap { $0.isEmpty ? nil : $0 } ?? request.prompt ?? ""
            return .show(
                Notice(
                    title: "\(name) needs you", body: Self.clip(said), session: event.sessionId,
                    tag: Self.requestTag(of: request.id)))
        default:
            return Self.ending(event, name: name).map(NoticeMove.show)
        }
    }

    // MARK: - Internals

    private static func requestTag(of id: RequestID) -> String { "request-\(id)" }

    private static func name(of session: SessionSnapshot?) -> String {
        guard let session else { return "Session" }
        if let title = session.title, !title.isEmpty { return title }
        return "\(SessionList.agentName(session.agent)) session"
    }

    private static func ending(_ event: Event, name: String) -> Notice? {
        var notice = Notice(
            title: "\(name) finished", body: "", session: event.sessionId, tag: turnTag(of: event.sessionId))
        guard let result = event.result else { return notice }
        notice.body = clip(result.text ?? "")
        // The owner restarted go-chamber and knows.
        if result.interruptionReason == .serverRestart { return nil }
        if result.isError == true {
            notice.title = "\(name) failed"
            notice.body = clip(result.error ?? "")
        } else if result.interruptionReason == .crashed {
            notice.title = "\(name) was interrupted"
            notice.body = "the agent exited"
        }
        return notice
    }

    private static func clip(_ text: String) -> String {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.count <= bodyLimit ? trimmed : trimmed.prefix(bodyLimit) + "…"
    }
}
