import ChamberWire
import Foundation

/// Whether the owner can see a window and is at it.
public struct Attention: Equatable, Sendable {
    public var visible: Bool
    public var focused: Bool

    public init(visible: Bool = false, focused: Bool = false) {
        self.visible = visible
        self.focused = focused
    }
}

/// Where the single owner is, across their windows and pages on every
/// device. Each client tells the server, on the event socket, which session
/// it shows and whether it is visible and focused; the server answers with
/// the client the owner was at last. The server pushes nothing about a
/// session a focused client shows, and this client says nothing about one
/// the owner is looking at here.
public struct Presence: Equatable, Sendable {
    /// This run of the app, among the owner's clients.
    public let client: String
    /// The session the window shows.
    public var session: SessionID?
    public var attention = Attention()
    /// The client the owner was at last; nil until the server says.
    public private(set) var active: String?

    public init(client: String = UUID().uuidString.lowercased()) {
        self.client = client
    }

    /// What this client tells the server.
    public var frame: PresenceFrame {
        PresenceFrame(
            type: Wire.framePresence, client: client, session: session, visible: attention.visible,
            focused: attention.focused)
    }

    /// Takes the server's word on where the owner was last.
    public mutating func hear(_ frame: PresenceFrame) {
        if let active = frame.active { self.active = active }
    }

    /// This is the client the owner was at last, or nobody knows better.
    public var isOwnersLast: Bool {
        guard let active, !active.isEmpty else { return true }
        return active == client
    }

    /// The owner is looking at the session here, now.
    public func isWatching(_ id: SessionID) -> Bool {
        session == id && attention.visible && attention.focused
    }
}
