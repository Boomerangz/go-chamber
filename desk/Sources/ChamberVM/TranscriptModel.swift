import ChamberCore
import ChamberWire
import Foundation
import Observation

/// Why a stretch of a transcript could not be fetched.
public struct HistoryUnavailable: Error, Equatable, Sendable {
    public var reason: String
    /// The server does not know the session.
    public var notFound: Bool

    public init(reason: String, notFound: Bool) {
        self.reason = reason
        self.notFound = notFound
    }
}

/// Where a transcript reads what it has not heard live. A call fails with
/// HistoryUnavailable, or with CancellationError when it was cut short.
public protocol HistorySource: Sendable {
    /// The latest page of the session's events.
    func latest(of session: SessionID) async throws -> HistoryPage
    /// The page that ends before the cursor an earlier page gave.
    func older(of session: SessionID, before: Int) async throws -> HistoryPage
    /// Every event after the sequence number.
    func events(of session: SessionID, after seq: Int) async throws -> [Event]
}

/// One session's transcript, kept whole: loaded from history, followed live,
/// refetched where the stream skipped, and paged backwards on demand.
///
/// A model serves one visit to a session; close() ends it.
@MainActor @Observable
public final class TranscriptModel {
    /// Text deltas are folded in at most this often, so a fast stream does
    /// not redraw the transcript per token.
    public static let coalescing: Duration = .milliseconds(100)
    /// How long a failed fetch waits before the next try.
    public static let retryDelay: Duration = .seconds(1)

    /// A loaded transcript, to show at once on the next visit.
    public struct Kept: Equatable, Sendable {
        public var chat: ChatState
        public var olderBefore: Int?
        public var historical: Set<ItemID>
    }

    public let sessionID: SessionID
    public private(set) var chat: ChatState
    public private(set) var phase: TranscriptFeed.Phase
    /// There is history before what is loaded.
    public private(set) var hasOlder: Bool
    /// The items older pages brought, as opposed to what was just said.
    public private(set) var historical: Set<ItemID>
    public private(set) var olderLoading = false
    /// The first item that came while the owner was away: the "new since
    /// you left" mark stands before it.
    public private(set) var firstNew: ItemID?
    /// Why the last older page did not come, until the next try.
    public private(set) var olderFailure: String?

    /// Told each time the transcript has something else to show.
    @ObservationIgnored public var changed: (@MainActor () -> Void)?

    @ObservationIgnored private var feed: TranscriptFeed
    @ObservationIgnored private var reading: Reading
    @ObservationIgnored private let history: any HistorySource
    /// Where the pictures of what is shown are fetched to.
    @ObservationIgnored private let pictures: PictureShelf?
    @ObservationIgnored private let sleep: @MainActor (Duration) async -> Void
    /// Counts fetches: only the latest one's answer is taken.
    @ObservationIgnored private var generation = 0
    @ObservationIgnored private var closed = false
    @ObservationIgnored private var fetching: Task<Void, Never>?
    @ObservationIgnored private var catchingUp: Task<Void, Never>?
    @ObservationIgnored private var retrying: Task<Void, Never>?
    @ObservationIgnored private var flushing: Task<Void, Never>?

    /// seen is where the owner stopped reading the session, on any device.
    public init(
        session: SessionID, history: any HistorySource, kept: Kept? = nil, pictures: PictureShelf? = nil,
        seen: ItemID? = nil,
        sleep: @escaping @MainActor (Duration) async -> Void = { try? await Task.sleep(for: $0) }
    ) {
        sessionID = session
        reading = Reading(seen: seen)
        self.history = history
        self.pictures = pictures
        self.sleep = sleep
        let feed = TranscriptFeed(
            chat: kept?.chat ?? ChatState(), olderBefore: kept?.olderBefore, historical: kept?.historical ?? [])
        self.feed = feed
        chat = feed.chat
        phase = feed.phase
        hasOlder = feed.olderBefore != nil
        historical = feed.historical
    }

    /// The transcript as it is, when it is whole.
    public var kept: Kept? {
        guard phase == .ready else { return nil }
        return Kept(chat: feed.chat, olderBefore: feed.olderBefore, historical: feed.historical)
    }

    /// Fetches what the transcript lacks: at opening, when the socket
    /// connects anew, and where the live stream skipped. A later call
    /// supersedes one under way.
    public func resync() async {
        guard !closed else { return }
        retrying?.cancel()
        retrying = nil
        fetching?.cancel()
        generation += 1
        let mine = generation
        let since = feed.beginResync()
        publish()
        let fetch = Task { [history, sessionID] in
            do {
                if since == 0 {
                    let page = try await history.latest(of: sessionID)
                    self.finish(mine) { $0.finishResync(page) }
                } else {
                    let events = try await history.events(of: sessionID, after: since)
                    self.finish(mine) { $0.finishResync(events) }
                }
            } catch {
                self.fail(mine, error)
            }
        }
        fetching = fetch
        await fetch.value
    }

    /// Takes a live event of the session.
    public func receive(_ event: Event) {
        guard !closed, event.sessionId == sessionID else { return }
        switch feed.receive(event) {
        case .held:
            break
        case .folded:
            flushing?.cancel()
            flushing = nil
            publish()
        case .flushSoon:
            guard flushing == nil else { return }
            flushing = Task {
                await sleep(Self.coalescing)
                guard !Task.isCancelled else { return }
                flushing = nil
                feed.flush()
                publish()
            }
        case .resync:
            flushing?.cancel()
            flushing = nil
            catchingUp = Task { await resync() }
        }
    }

    /// Takes where the server says the owner stopped reading and whether
    /// the window is in sight: what is new is found when they come to a
    /// transcript that is whole.
    public func look(seen: ItemID?, visible: Bool) {
        reading.look(seen: seen, visible: visible, ready: phase == .ready, chat: chat)
        if firstNew != reading.mark { firstNew = reading.mark }
    }

    /// Loads the page before the oldest one loaded.
    public func loadOlder() async {
        guard !closed, !olderLoading, phase == .ready, let before = feed.olderBefore else { return }
        olderLoading = true
        olderFailure = nil
        defer { olderLoading = false }
        do {
            let page = try await history.older(of: sessionID, before: before)
            guard !closed else { return }
            feed.prepend(page)
            publish()
        } catch is CancellationError {
            // Cut short: nothing to say.
        } catch {
            guard !closed else { return }
            olderFailure = Self.said(error).reason
        }
    }

    /// Tries again after a failure, at the owner's word.
    public func retry() async {
        feed.startOver()
        publish()
        await resync()
    }

    /// Ends the visit: nothing fetched or heard from here on is taken.
    public func close() {
        closed = true
        generation += 1
        for task in [fetching, catchingUp, retrying, flushing] { task?.cancel() }
    }

    // MARK: - Internals

    private func finish(_ mine: Int, _ take: (inout TranscriptFeed) -> Void) {
        guard mine == generation else { return }
        take(&feed)
        publish()
    }

    private func fail(_ mine: Int, _ error: any Error) {
        // A superseded fetch has nothing to say, nor has one cut short.
        guard mine == generation, !(error is CancellationError) else { return }
        let failure = Self.said(error)
        let again = feed.failResync(failure.reason, notFound: failure.notFound)
        publish()
        guard again else { return }
        retrying = Task {
            await sleep(Self.retryDelay)
            guard !Task.isCancelled else { return }
            await resync()
        }
    }

    private static func said(_ error: any Error) -> HistoryUnavailable {
        error as? HistoryUnavailable ?? HistoryUnavailable(reason: "\(error)", notFound: false)
    }

    /// Shows what the feed holds. A value is assigned only when it differs
    /// (the transcript: whenever asked), so nothing redraws for nothing.
    private func publish() {
        chat = feed.chat
        pictures?.want(chat.pictures, of: sessionID)
        if phase != feed.phase { phase = feed.phase }
        let older = feed.olderBefore != nil
        if hasOlder != older { hasOlder = older }
        if historical != feed.historical { historical = feed.historical }
        changed?()
    }
}
