import ChamberWire

/// The open session's transcript and how it stays whole: live events fold in
/// as they come, a skipped sequence number is fetched from history, and what
/// arrives during a fetch waits behind it.
///
/// The feed decides; whoever holds it does the fetching and the waiting.
public struct TranscriptFeed: Equatable, Sendable {
    public struct Failure: Equatable, Sendable {
        public var reason: String
        /// The server does not know the session: asking again will not help.
        public var notFound: Bool

        public init(reason: String, notFound: Bool) {
            self.reason = reason
            self.notFound = notFound
        }
    }

    public enum Phase: Equatable, Sendable {
        /// The transcript has not caught up yet; a kept one may already show.
        case loading
        case ready
        case failed(Failure)
    }

    /// What became of a live event.
    public enum Step: Equatable, Sendable {
        /// A fetch is under way: the event waits behind its answer.
        case held
        /// The transcript has it.
        case folded
        /// A text delta waits to be folded with those that follow it: flush
        /// within the coalescing interval.
        case flushSoon
        /// Events before this one are missing: fetch them.
        case resync
    }

    public private(set) var chat: ChatState
    public private(set) var phase: Phase = .loading
    /// Where the page before the oldest loaded one ends; nil when the
    /// transcript is loaded from its start.
    public private(set) var olderBefore: Int?
    /// The items older pages brought: they were not said just now.
    public private(set) var historical: Set<ItemID> = []

    /// Live events not folded in yet: text deltas wait for a flush.
    private var queued: [Event] = []
    /// Live events held while a fetch is under way.
    private var buffered: [Event]?

    /// A feed for a session, starting from a transcript kept from an earlier
    /// visit when there is one.
    public init(chat: ChatState = ChatState(), olderBefore: Int? = nil, historical: Set<ItemID> = []) {
        self.chat = chat
        self.olderBefore = olderBefore
        self.historical = historical
    }

    public mutating func receive(_ event: Event) -> Step {
        if buffered != nil {
            buffered?.append(event)
            return .held
        }
        let last = queued.last?.seq ?? chat.lastSeq
        if event.seq > last + 1 {
            // The server drops events for a slow reader.
            flush()
            buffered = [event]
            return .resync
        }
        queued.append(event)
        guard event.type != .textDelta else { return .flushSoon }
        flush()
        return .folded
    }

    /// Folds the queued events in.
    public mutating func flush() {
        guard !queued.isEmpty else { return }
        // The batch leaves the queue first, so one event cannot block the next.
        let batch = queued
        queued = []
        chat.apply(batch)
    }

    /// Starts a fetch of what the transcript lacks and returns the sequence
    /// number to ask after; 0 asks for the latest page. From here live
    /// events are held.
    public mutating func beginResync() -> Int {
        flush()
        buffered = buffered ?? []
        return chat.lastSeq
    }

    /// The events after the number beginResync returned.
    public mutating func finishResync(_ events: [Event]) {
        chat.apply(events + (buffered ?? []))
        buffered = nil
        phase = .ready
    }

    /// The latest page of a transcript that had nothing.
    public mutating func finishResync(_ page: HistoryPage) {
        finishResync(page.events ?? [])
        chat.caughtUp(to: page.lastSeq)
        olderBefore = page.hasMore ? page.before : nil
    }

    /// The fetch failed. Says whether to try again: held events lie beyond
    /// what is missing, and only history can fill that in.
    public mutating func failResync(_ reason: String, notFound: Bool) -> Bool {
        let held = buffered ?? []
        var last = chat.lastSeq
        // Folding an event beyond a gap would move lastSeq over the gap and
        // make the next fetch skip it.
        let contiguous = held.prefix { event in
            guard event.seq <= last + 1 else { return false }
            last = max(last, event.seq)
            return true
        }
        chat.apply(contiguous)
        let retry = !notFound && held.contains { $0.seq > chat.lastSeq }
        if !retry { buffered = nil }
        phase = .failed(Failure(reason: reason, notFound: notFound))
        return retry
    }

    /// Shows the transcript as loading again, before a retry the owner asked for.
    public mutating func startOver() {
        phase = .loading
    }

    /// Puts an older page before what is loaded.
    public mutating func prepend(_ page: HistoryPage) {
        var older = ChatState()
        older.apply(page.events ?? [])
        historical.formUnion(chat.prepend(older))
        olderBefore = page.hasMore ? page.before : nil
    }
}
