import ChamberWire
import Foundation

/// What the owner looks for in the sidebar, and what the server found of it
/// in the messages so far.
public struct ListSearch: Equatable, Sendable {
    /// How the server's search of the messages stands.
    public enum Messages: Equatable, Sendable {
        case idle
        case searching
        case failed(String)
    }

    /// The fewest letters the server is asked about.
    public static let fewest = 2

    public var query: String
    public var hits: [SearchHit]
    public var messages: Messages

    public init(query: String, hits: [SearchHit] = [], messages: Messages = .idle) {
        self.query = query
        self.hits = hits
        self.messages = messages
    }

    /// The query as it is looked for.
    public var words: String { query.trimmingCharacters(in: .whitespaces) }

    /// Something is looked for: the list shows what was found.
    public var isOn: Bool { !words.isEmpty }

    /// The messages are worth asking the server about.
    public var asksServer: Bool { words.count >= Self.fewest }
}

/// A line the list says about its search.
public enum SearchNote: Equatable, Sendable {
    case searching
    case failed(String)
    case nothing
    /// Nothing but sessions put away has the words.
    case onlyArchived

    public var text: String {
        switch self {
        case .searching: "searching messages…"
        case .failed(let reason): "Couldn't search messages: \(reason)"
        case .nothing: "No matching sessions"
        case .onlyArchived: "Only archived sessions match"
        }
    }
}

/// A session the server found by what was said in it.
public struct MessageHitLine: Equatable, Sendable, Identifiable {
    public var session: SessionSnapshot
    /// The words around the best match.
    public var snippet: [SnippetPart]
    /// How many of its messages match.
    public var matches: Int
    /// The window shows this session.
    public var active: Bool

    public var id: SessionID { session.id }
    public var title: String { SessionList.title(of: session) }
    /// The folder it works in, by its last name.
    public var folder: String { basename(session.cwd) }

    public var meta: String {
        matches > 1 ? "\(folder) · \(matches) messages" : folder
    }
}
