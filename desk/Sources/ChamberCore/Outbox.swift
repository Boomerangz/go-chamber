import ChamberWire

/// A message the owner sent that the transcript does not show yet.
public struct Outgoing: Equatable, Sendable, Identifiable {
    public enum State: Equatable, Sendable {
        case queued, sending, sent
    }

    public var key: Int
    /// The words that are sent: what was typed, trimmed.
    public var value: String
    /// What was typed, as typed: this goes back to the draft on failure.
    public var raw: String
    /// The pictures sent with it, by their upload ids.
    public var images: [String]
    /// The owner's last message when this one was written: its echo comes
    /// after that.
    public var after: ItemID?
    public var state: State
    /// It went to the running turn instead of starting one.
    public var steer = false

    public var id: Int { key }

    /// What its line in the transcript says.
    public var shown: String {
        if !value.isEmpty { return value }
        return images.count == 1 ? "[1 image]" : "[\(images.count) images]"
    }
}

/// The messages of one session on their way to the server: they go out one
/// at a time in the order written, and stay on screen until the transcript
/// has them.
public struct Outbox: Equatable, Sendable {
    public enum Flight: Equatable, Sendable {
        case send, steer
    }

    public private(set) var entries: [Outgoing] = []
    private var counter = 0

    public init() {}

    /// Queues what was typed; nil when there is nothing to send.
    @discardableResult
    public mutating func enqueue(_ raw: String, images: [String] = [], after: ItemID?) -> Int? {
        let value = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !value.isEmpty || !images.isEmpty else { return nil }
        counter += 1
        entries.append(Outgoing(key: counter, value: value, raw: raw, images: images, after: after, state: .queued))
        return counter
    }

    /// The message to send now: the first not delivered yet.
    public var next: Outgoing? {
        entries.first { $0.state != .sent }
    }

    public var hasUnsent: Bool { next != nil }

    /// What is being sent at this moment.
    public var inFlight: Flight? {
        entries.first { $0.state == .sending }.map { $0.steer ? .steer : .send }
    }

    public mutating func begin(_ key: Int, steer: Bool) {
        change(key) {
            $0.state = .sending
            $0.steer = steer
        }
    }

    public mutating func delivered(_ key: Int) {
        change(key) { $0.state = .sent }
    }

    /// Drops a delivered message whose echo never came.
    public mutating func forget(_ key: Int) {
        entries.removeAll { $0.key == key }
    }

    /// Takes a message the server refused out of the queue, with everything
    /// not delivered behind it, and returns their words for the draft.
    public mutating func giveBack(from key: Int) -> String {
        guard let index = entries.firstIndex(where: { $0.key == key }) else { return "" }
        let back = entries[index...].filter { $0.state != .sent }
        entries.removeAll { entry in back.contains { $0.key == entry.key } }
        return back.map(\.raw)
            .filter { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
            .joined(separator: "\n\n")
    }

    /// The messages the transcript does not show yet. One that waits always
    /// shows; one on its way or delivered shows until a new message of the
    /// owner's with the same words and pictures appears after the one that
    /// was last when it was written.
    public func unrecorded(in chat: ChatState, historical: Set<ItemID> = []) -> [Outgoing] {
        var claimed: Set<ItemID> = []
        return entries.filter { entry in
            guard entry.state != .queued else { return true }
            let start = entry.after.flatMap { chat.order.firstIndex(of: $0) }.map { $0 + 1 } ?? 0
            for id in chat.order[start...] where !claimed.contains(id) && !historical.contains(id) {
                guard let item = chat.items[id], item.kind == .userMessage, item.parentItemId == nil,
                    (item.text ?? "") == entry.value, (item.images ?? []) == entry.images
                else { continue }
                claimed.insert(id)
                return false
            }
            return true
        }
    }

    /// Words that could not be sent, put before what was typed since.
    public static func restore(_ message: String, before draft: String) -> String {
        if message.isEmpty { return draft }
        return draft.isEmpty ? message : message + "\n\n" + draft
    }

    /// The owner's latest message in the transcript.
    public static func lastOwnMessage(in chat: ChatState) -> ItemID? {
        chat.order.last { id in
            guard let item = chat.items[id] else { return false }
            return item.kind == .userMessage && item.parentItemId == nil
        }
    }

    private mutating func change(_ key: Int, _ update: (inout Outgoing) -> Void) {
        guard let index = entries.firstIndex(where: { $0.key == key }) else { return }
        update(&entries[index])
    }
}

/// What the composer says and allows.
public enum Composer {
    /// Whether there is something to send. A running turn takes words only.
    public static func canSubmit(text: String, images: Int, busy: Bool) -> Bool {
        if !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return true }
        return !busy && images > 0
    }

    /// The send button's name.
    public static func label(busy: Bool, inFlight: Outbox.Flight?, uploading: Bool) -> String {
        if uploading, !busy { return "Uploading…" }
        switch inFlight {
        case .steer: return "Steering…"
        case .send: return "Sending…"
        case nil: return busy ? "Steer" : "Send"
        }
    }

    public static func placeholder(busy: Bool) -> String {
        busy ? "Steer the running turn…  ↵ steer · ⇧↵ newline" : "Message the agent…  ↵ send · ⇧↵ newline"
    }

    /// What cut the last turn short, after "Turn interrupted".
    public static func interrupted(_ interruption: Interruption?) -> String {
        let why =
            switch interruption?.reason {
            case .crashed: "the agent process exited unexpectedly"
            case .idleTimeout: "the agent was stopped after being idle"
            case .serverRestart: "go-chamber restarted mid-turn"
            case .quota: "the subscription limit was reached"
            case .unknown(let reason): reason
            case nil: "the turn ended abnormally"
            }
        let asked = interruption?.withRequest == true
        return why + "." + (asked ? " It was waiting for your answer; Continue and the agent asks again." : "")
    }

    /// The note beside a message that is on its way.
    public static func note(for outgoing: Outgoing, offline: Bool) -> String {
        switch outgoing.state {
        case .sending: "sending…"
        case .queued: offline ? "queued · waits for go-chamber" : "queued"
        case .sent: "sent"
        }
    }
}
