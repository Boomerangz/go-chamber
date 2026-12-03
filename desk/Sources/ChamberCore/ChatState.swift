import ChamberWire
import Foundation

/// One session's transcript as its events build it: the items in the order
/// they first appeared, the turn in progress, and what waits for the owner.
///
/// Events at or before the last seen sequence are ignored, so replaying a
/// stretch after a reconnect changes nothing.
public struct ChatState: Equatable, Sendable {
    public private(set) var items: [ItemID: Item] = [:]
    // These are displayed in the transcript but have no item ID on the
    // server. Keep them out of read receipts, turn footers and the outbox.
    struct UnknownEvent: Equatable, Sendable {
        let seq: Int
        let name: String
        var after: ItemID?
    }

    private(set) var unknownEvents: [UnknownEvent] = []
    public private(set) var order: [ItemID] = []
    public private(set) var status: SessionStatus
    public private(set) var lastSeq = 0
    /// The result of the last turn that ended.
    public private(set) var result: TurnResult?
    /// Each finished turn's result, under the last top-level item the turn
    /// showed: where its footer goes.
    public private(set) var turnResults: [ItemID: TurnResult] = [:]
    public private(set) var usage: Usage?
    public private(set) var requests: [RequestID: Request] = [:]
    /// The last turn ended with an error, so nothing calls it "done".
    public private(set) var lastTurnFailed = false

    /// The name of the error item written for a turn that ended with an
    /// error: Claude reports those only in the turn's result.
    public static let turnFailed = "turn failed"

    public init(status: SessionStatus = .detached) {
        self.status = status
    }

    public mutating func apply(_ events: some Sequence<Event>) {
        for event in events { apply(event) }
    }

    public mutating func apply(_ event: Event) {
        guard event.seq > lastSeq else { return }
        lastSeq = event.seq
        switch event.type {
        case .itemUpdated:
            if let item = event.item { upsert(item) }
        case .textDelta:
            // A delta for an item never seen has nothing to extend.
            if let delta = event.delta, !delta.text.isEmpty {
                items[delta.itemId]?.text.append(delta.text)
            }
        case .sessionState:
            if let session = event.session { status = session.status }
        case .turnStarted:
            status = .running
            lastTurnFailed = false
        case .turnEnded:
            endTurn(event)
        case .usage:
            if let usage = event.usage { self.usage = usage }
        case .requestOpened:
            if let request = event.request { requests[request.id] = request }
        case .requestResolved:
            if let request = event.request { requests[request.id] = nil }
        case .unknown(let name):
            unknownEvents.append(UnknownEvent(seq: event.seq, name: name, after: order.last))
        default:
            break
        }
    }

    /// Takes the server's word that nothing is missing up to seq: a history
    /// page leaves out the deltas an item update replaced.
    public mutating func caughtUp(to seq: Int) {
        lastSeq = max(lastSeq, seq)
    }

    /// Puts an older stretch of the transcript before this one and returns
    /// the items it brought. What both have keeps its newer state here and
    /// its older place; the session's own state stays this one's.
    @discardableResult
    public mutating func prepend(_ older: ChatState) -> Set<ItemID> {
        let brought = Set(older.order.filter { items[$0] == nil })
        if !unknownEvents.isEmpty || !older.unknownEvents.isEmpty {
            let seen = Set(older.unknownEvents.map(\.seq))
            let later = unknownEvents.filter { !seen.contains($0.seq) }.map { event in
                var event = event
                if event.after == nil { event.after = older.order.last }
                return event
            }
            unknownEvents = older.unknownEvents + later
        }
        let known = Set(older.order)
        items.merge(older.items) { mine, _ in mine }
        order = older.order + order.filter { !known.contains($0) }
        turnResults.merge(older.turnResults) { mine, _ in mine }
        return brought
    }

    private mutating func upsert(_ item: Item) {
        if items.updateValue(item, forKey: item.id) == nil { order.append(item.id) }
    }

    private mutating func endTurn(_ event: Event) {
        let result = event.result
        // A turn cut off (the agent exited, a restart) ended unfinished.
        status = result?.interruptionReason == nil ? .idle : .interrupted
        if let result { self.result = result }
        // A turn the owner stopped did not fail; its foot says it was stopped.
        lastTurnFailed = result?.isError == true && result?.interruptionReason == nil && result?.stopped != true
        // Codex reports its errors as items of the turn; saying it again
        // would print the failure twice.
        if lastTurnFailed, !errorReportedInTurn {
            let said = [result?.error, result?.text]
                .compactMap { $0?.trimmingCharacters(in: .whitespacesAndNewlines) }
                .first { !$0.isEmpty }
            upsert(
                Item(
                    id: "turn-failed-\(event.seq)", sessionId: event.sessionId, kind: .error, status: .failed,
                    text: said ?? "The turn ended with an error.", name: Self.turnFailed))
        }
        if let result, let last = lastShownTopLevel { turnResults[last] = result }
    }

    /// An error item since the last user message.
    private var errorReportedInTurn: Bool {
        for id in order.reversed() {
            switch items[id]?.kind {
            case .error: return true
            case .userMessage: return false
            default: continue
            }
        }
        return false
    }

    /// The last item the transcript shows at its top level. A child whose
    /// parent is not loaded stands at the top level too.
    private var lastShownTopLevel: ItemID? {
        order.last { id in
            guard let item = items[id], !item.isBlank else { return false }
            return item.parentItemId.flatMap { items[$0] } == nil
        }
    }
}

extension String? {
    /// Appends to the text, starting one where there was none.
    fileprivate mutating func append(_ more: String) {
        self = (self ?? "") + more
    }
}

extension Item {
    /// Nothing to show: a finished assistant message or reasoning without
    /// text (Codex sends them, e.g. after a hook continued the turn), or a
    /// hook with nothing to say — a tool hook runs around every tool call,
    /// mostly silently.
    public var isBlank: Bool {
        let silent = text?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true
        switch kind {
        case .hook:
            return silent && outcome != .blocked && outcome != .error && status != .failed
        case .assistantMessage, .reasoning:
            return status == .completed && silent
        default:
            return false
        }
    }
}
