import ChamberWire
import Foundation

/// Where the owner stopped reading a session, and what came since: the
/// first item that arrived while they were away gets the "new since you
/// left" mark.
///
/// Away means the session was not open or its window out of sight: what
/// arrives in front of the owner is no news. A mark found on arrival stays
/// put while more streams in, until the owner sends a message, which says
/// they have seen everything. While they are away from this window, a look
/// from another device moves the place they stopped at: what was read on
/// the phone is not news at the desk.
public struct Reading: Equatable, Sendable {
    /// The first item that came while the owner was away.
    public private(set) var mark: ItemID?

    /// The last item the owner has read.
    private var anchor: ItemID?
    private var lastSeen: ItemID?
    /// Holds until the owner looks at the loaded transcript: opening the
    /// session or bringing its window back is when news are found.
    private var away = true
    /// How long the transcript was when the owner found the mark.
    private var markedAt: Int?

    /// seen is where the owner stopped on any device, as the server keeps it.
    public init(seen: ItemID?) {
        anchor = seen
        lastSeen = seen
    }

    /// Takes the state of things: where the server says the owner stopped,
    /// whether the window is in sight, and the transcript once it is whole.
    public mutating func look(seen: ItemID?, visible: Bool, ready: Bool, chat: ChatState) {
        if seen != lastSeen {
            lastSeen = seen
            if let seen, away || !visible { anchor = seen }
        }
        let order = chat.order
        if !visible {
            away = true
        } else if ready, let last = order.last {
            if away {
                away = false
                markedAt = Self.firstAfter(anchor, in: order) == nil ? nil : order.count
            }
            if let found = markedAt {
                let since = order.dropFirst(found)
                if since.contains(where: { chat.items[$0].map(Self.isOwners) ?? false }) {
                    anchor = last
                    markedAt = nil
                }
            } else {
                anchor = last
            }
        }
        mark = ready ? Self.firstAfter(anchor, in: order) : nil
    }

    /// The item after the last one read: nil when everything was read, and
    /// when the place is unknown or no longer there.
    static func firstAfter(_ seen: ItemID?, in order: [ItemID]) -> ItemID? {
        guard let seen, let at = order.firstIndex(of: seen), at < order.count - 1 else { return nil }
        return order[at + 1]
    }

    private static func isOwners(_ item: Item) -> Bool {
        item.kind == .userMessage && item.parentItemId == nil
    }
}

extension SessionList {
    /// Whether the server has yet to hear that the owner looks at the
    /// session now, having read up to item (nil: not at its end).
    public static func needsReport(_ session: SessionSnapshot, item: ItemID?) -> Bool {
        if let item, item != session.seen?.item { return true }
        return stamp(session.endedAt) > stamp(session.seen?.at)
    }
}
