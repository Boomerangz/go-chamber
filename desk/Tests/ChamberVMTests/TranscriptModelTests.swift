import ChamberCore
import ChamberWire
import Foundation
import Observation
import Testing

@testable import ChamberVM

// MARK: - Fakes

/// A server whose every history call waits for the test to answer it.
@MainActor
final class ScriptedHistory: HistorySource {
    enum Ask: Equatable {
        case latest
        case older(before: Int)
        case after(Int)
    }

    private enum Answer {
        case page(HistoryPage)
        case events([Event])
    }

    private(set) var asked: [Ask] = []
    private var waiting: [CheckedContinuation<Answer, any Error>] = []

    func latest(of session: SessionID) async throws -> HistoryPage {
        try await page(.latest)
    }

    func older(of session: SessionID, before: Int) async throws -> HistoryPage {
        try await page(.older(before: before))
    }

    func events(of session: SessionID, after seq: Int) async throws -> [Event] {
        asked.append(.after(seq))
        guard case .events(let events) = try await withCheckedThrowingContinuation({ waiting.append($0) }) else {
            return []
        }
        return events
    }

    private func page(_ ask: Ask) async throws -> HistoryPage {
        asked.append(ask)
        guard case .page(let page) = try await withCheckedThrowingContinuation({ waiting.append($0) }) else {
            return HistoryPage(before: 0, hasMore: false, lastSeq: 0)
        }
        return page
    }

    /// The calls not answered yet.
    var pending: Int { waiting.count }

    /// Answers the oldest call still waiting.
    func answer(_ events: [Event], before: Int = 0, hasMore: Bool = false, lastSeq: Int? = nil) {
        let page = HistoryPage(
            events: events, before: before, hasMore: hasMore, lastSeq: lastSeq ?? events.last?.seq ?? 0)
        waiting.removeFirst().resume(returning: .page(page))
    }

    func answerEvents(_ events: [Event]) {
        waiting.removeFirst().resume(returning: .events(events))
    }

    func fail(_ reason: String = "no route", notFound: Bool = false) {
        waiting.removeFirst().resume(throwing: HistoryUnavailable(reason: reason, notFound: notFound))
    }

    func fail(with error: any Error) {
        waiting.removeFirst().resume(throwing: error)
    }
}

private func said(
    _ seq: Int, _ id: String, _ text: String = "", status: ItemStatus = .completed, session: String = "s1"
)
    -> Event
{
    Event(
        seq: seq, sessionId: session, type: .itemUpdated,
        item: Item(id: id, sessionId: session, kind: .assistantMessage, status: status, text: text))
}

private func delta(_ seq: Int, _ id: String, _ text: String) -> Event {
    Event(seq: seq, sessionId: "s1", type: .textDelta, delta: Delta(itemId: id, text: text))
}

@MainActor
struct Desk {
    let history = ScriptedHistory()
    let sleep = ManualSleep()
    let model: TranscriptModel

    init(kept: TranscriptModel.Kept? = nil) {
        let sleep = sleep
        model = TranscriptModel(session: "s1", history: history, kept: kept) { await sleep.sleep($0) }
    }

    /// Starts catching up and waits until the server is asked.
    func opening() async throws -> Task<Void, Never> {
        let asked = history.asked.count
        let task = Task { await model.resync() }
        try await eventually("the history is asked for") { history.asked.count > asked }
        return task
    }

    /// A model that has loaded the events.
    func opened(_ events: [Event], before: Int = 0, hasMore: Bool = false) async throws {
        let task = try await opening()
        history.answer(events, before: before, hasMore: hasMore)
        await task.value
    }
}

// MARK: - Tests

@MainActor @Suite struct OpeningATranscript {
    @Test func loadsTheLatestPage() async throws {
        let desk = Desk()
        #expect(desk.model.phase == .loading)
        let task = try await desk.opening()
        #expect(desk.history.asked == [.latest])
        desk.history.answer([said(8, "a"), said(9, "b")], before: 8, hasMore: true)
        await task.value
        #expect(desk.model.phase == .ready)
        #expect(desk.model.chat.order == ["a", "b"])
        #expect(desk.model.hasOlder)
    }

    @Test func holdsLiveEventsWhileHistoryLoadsThenFoldsThem() async throws {
        let desk = Desk()
        let task = try await desk.opening()
        desk.model.receive(said(3, "c"))
        #expect(desk.model.chat.order.isEmpty)
        desk.history.answer([said(1, "a"), said(2, "b")])
        await task.value
        #expect(desk.model.chat.order == ["a", "b", "c"])
    }

    @Test func aKeptTranscriptShowsAtOnceAndAsksOnlyForWhatCameAfter() async throws {
        let first = Desk()
        try await first.opened([said(4, "a"), said(5, "b")], before: 4, hasMore: true)
        let kept = try #require(first.model.kept)

        let desk = Desk(kept: kept)
        #expect(desk.model.chat.order == ["a", "b"])
        #expect(desk.model.phase == .loading)
        #expect(desk.model.hasOlder)
        let task = try await desk.opening()
        #expect(desk.history.asked == [.after(5)])
        desk.history.answerEvents([said(6, "c")])
        await task.value
        #expect(desk.model.chat.order == ["a", "b", "c"])
        #expect(desk.model.phase == .ready)
    }

    @Test func aTranscriptNotLoadedIsNotKept() async throws {
        let desk = Desk()
        #expect(desk.model.kept == nil)
        let task = try await desk.opening()
        desk.history.fail()
        await task.value
        #expect(desk.model.kept == nil)
    }

    @Test func eventsOfOtherSessionsAreNotThisTranscripts() async throws {
        let desk = Desk()
        try await desk.opened([said(1, "a")])
        desk.model.receive(said(2, "x", session: "other"))
        #expect(desk.model.chat.order == ["a"])
        #expect(desk.model.chat.lastSeq == 1)
    }
}

@MainActor @Suite struct FollowingATranscript {
    @Test func foldsALiveEventAtOnce() async throws {
        let desk = Desk()
        try await desk.opened([said(1, "a")])
        desk.model.receive(said(2, "b"))
        #expect(desk.model.chat.order == ["a", "b"])
    }

    @Test func coalescesTextDeltasAndFlushesThemBeforeOtherEvents() async throws {
        let desk = Desk()
        try await desk.opened([said(1, "a", "He", status: .streaming)])
        desk.model.receive(delta(2, "a", "l"))
        desk.model.receive(delta(3, "a", "lo"))
        #expect(desk.model.chat.items["a"]?.text == "He")
        try await eventually("a flush is scheduled") { !desk.sleep.asked.isEmpty }
        // One wait for the batch, however many deltas it gathers.
        #expect(desk.sleep.asked == [TranscriptModel.coalescing])
        desk.sleep.wake()
        try await eventually("the deltas are folded") { desk.model.chat.items["a"]?.text == "Hello" }

        desk.model.receive(delta(4, "a", "!"))
        desk.model.receive(said(5, "b"))
        #expect(desk.model.chat.items["a"]?.text == "Hello!")
        #expect(desk.model.chat.order == ["a", "b"])
        // The wait a flushed delta asked for is over: the next one asks anew.
        desk.model.receive(delta(6, "b", "x"))
        try await eventually("the next batch waits anew") { desk.sleep.asked.count == 3 }
        desk.sleep.wake()
        try await eventually("and is folded") { desk.model.chat.items["b"]?.text == "x" }
    }

    @Test func aDeltaThatWaitsAnnouncesNoChange() async throws {
        let desk = Desk()
        try await desk.opened([said(1, "a", "He", status: .streaming)])
        let changed = Flag()
        withObservationTracking {
            _ = desk.model.chat
            _ = desk.model.phase
        } onChange: {
            changed.raise()
        }
        desk.model.receive(delta(2, "a", "llo"))
        #expect(!changed.isRaised)
        desk.model.receive(said(3, "b"))
        #expect(changed.isRaised)
    }

    @Test func fetchesWhatTheStreamSkipped() async throws {
        let desk = Desk()
        try await desk.opened([said(1, "a")])
        desk.model.receive(said(3, "c"))
        try await eventually("the gap is asked for") { desk.history.asked == [.latest, .after(1)] }
        #expect(desk.model.chat.order == ["a"])
        desk.model.receive(said(4, "d"))
        desk.history.answerEvents([said(2, "b")])
        try await eventually("the gap is filled") { desk.model.chat.order == ["a", "b", "c", "d"] }
        #expect(desk.model.phase == .ready)
    }

    @Test func catchesUpWhenAskedEvenIfNoEventShowsAGap() async throws {
        // The socket connected anew: what was said while it was down is
        // missing, and nothing may follow to reveal it.
        let desk = Desk()
        try await desk.opened([said(1, "a")])
        let task = try await desk.opening()
        #expect(desk.history.asked == [.latest, .after(1)])
        desk.history.answerEvents([said(2, "b")])
        await task.value
        #expect(desk.model.chat.order == ["a", "b"])
    }
}

@MainActor @Suite struct FailingToLoad {
    @Test func saysWhyAndKeepsWhatFollowsOn() async throws {
        let desk = Desk()
        let task = try await desk.opening()
        desk.model.receive(said(1, "a"))
        desk.history.fail("no route")
        await task.value
        #expect(desk.model.phase == .failed(TranscriptFeed.Failure(reason: "no route", notFound: false)))
        #expect(desk.model.chat.order == ["a"])
        // Nothing is known to be missing, so nothing is asked again.
        #expect(desk.sleep.asked.isEmpty)
    }

    @Test func anErrorThatIsNotTheSourcesOwnIsStillSaid() async throws {
        let desk = Desk()
        let task = try await desk.opening()
        desk.history.fail(with: FakeServer.Failure(text: "boom"))
        await task.value
        #expect(desk.model.phase == .failed(TranscriptFeed.Failure(reason: "boom", notFound: false)))
    }

    @Test func triesAgainWhileHeldEventsLieBeyondAGap() async throws {
        let desk = Desk()
        try await desk.opened([said(1, "a")])
        desk.model.receive(said(3, "c"))
        try await eventually("the gap is asked for") { desk.history.pending == 1 }
        desk.history.fail()
        try await eventually("a retry is scheduled") { desk.sleep.asked == [TranscriptModel.retryDelay] }
        #expect(desk.model.chat.order == ["a"])
        desk.sleep.wake()
        try await eventually("the gap is asked for again") { desk.history.asked == [.latest, .after(1), .after(1)] }
        desk.history.answerEvents([said(2, "b")])
        try await eventually("the gap is filled") { desk.model.chat.order == ["a", "b", "c"] }
        #expect(desk.model.phase == .ready)
    }

    @Test func aSessionTheServerDoesNotKnowIsNotAskedForAgain() async throws {
        let desk = Desk()
        try await desk.opened([said(1, "a")])
        desk.model.receive(said(3, "c"))
        try await eventually("the gap is asked for") { desk.history.pending == 1 }
        desk.history.fail("session not found", notFound: true)
        try await eventually("the failure shows") {
            desk.model.phase == .failed(TranscriptFeed.Failure(reason: "session not found", notFound: true))
        }
        #expect(desk.sleep.asked.isEmpty)
    }

    @Test func retryingShowsLoadingAndAsksAgain() async throws {
        let desk = Desk()
        let task = try await desk.opening()
        desk.history.fail()
        await task.value
        let again = Task { await desk.model.retry() }
        try await eventually("the history is asked for again") { desk.history.asked == [.latest, .latest] }
        #expect(desk.model.phase == .loading)
        desk.history.answer([said(1, "a")])
        await again.value
        #expect(desk.model.phase == .ready)
        #expect(desk.model.chat.order == ["a"])
    }

    @Test func closingCancelsAPendingRetry() async throws {
        let desk = Desk()
        try await desk.opened([said(1, "a")])
        desk.model.receive(said(3, "c"))
        try await eventually("the gap is asked for") { desk.history.pending == 1 }
        desk.history.fail()
        try await eventually("a retry is scheduled") { !desk.sleep.asked.isEmpty }
        desk.model.close()
        desk.sleep.wake()
        for _ in 0..<50 { await Task.yield() }
        #expect(desk.history.asked == [.latest, .after(1)])
    }
}

@MainActor @Suite struct SupersededFetches {
    @Test func aStaleAnswerDoesNotOverwriteANewerFetch() async throws {
        let desk = Desk()
        let first = try await desk.opening()
        let second = try await desk.opening()
        #expect(desk.history.asked == [.latest, .latest])
        desk.history.answer([said(1, "stale")])
        await first.value
        #expect(desk.model.chat.order.isEmpty)
        #expect(desk.model.phase == .loading)
        desk.history.answer([said(1, "a"), said(2, "b")])
        await second.value
        #expect(desk.model.chat.order == ["a", "b"])
    }

    @Test func aStaleFailureIsIgnoredAndLeavesTheNewerFetchItsHeldEvents() async throws {
        let desk = Desk()
        let first = try await desk.opening()
        desk.model.receive(said(3, "c"))
        let second = try await desk.opening()
        desk.history.fail()
        await first.value
        #expect(desk.model.phase == .loading)
        desk.history.answer([said(1, "a"), said(2, "b")])
        await second.value
        #expect(desk.model.chat.order == ["a", "b", "c"])
        #expect(desk.sleep.asked.isEmpty)
    }

    @Test func anAnswerAfterClosingIsDropped() async throws {
        let desk = Desk()
        let task = try await desk.opening()
        desk.model.close()
        desk.history.answer([said(1, "a")])
        await task.value
        #expect(desk.model.chat.order.isEmpty)
        desk.model.receive(said(2, "b"))
        #expect(desk.model.chat.order.isEmpty)
    }

    @Test func aCancelledFetchSaysNothing() async throws {
        let desk = Desk()
        let task = try await desk.opening()
        desk.history.fail(with: CancellationError())
        await task.value
        #expect(desk.model.phase == .loading)
    }
}

@MainActor @Suite struct OlderHistory {
    @Test func prependsThePageBeforeTheCursor() async throws {
        let desk = Desk()
        try await desk.opened([said(5, "c"), said(6, "d")], before: 5, hasMore: true)
        let loading = Task { await desk.model.loadOlder() }
        try await eventually("the older page is asked for") { desk.history.asked == [.latest, .older(before: 5)] }
        #expect(desk.model.olderLoading)
        desk.history.answer([said(3, "a"), said(4, "b")], before: 3, hasMore: false, lastSeq: 6)
        await loading.value
        #expect(desk.model.chat.order == ["a", "b", "c", "d"])
        #expect(!desk.model.olderLoading)
        #expect(!desk.model.hasOlder)
        #expect(desk.model.historical == ["a", "b"])
    }

    @Test func asksForNothingWithoutACursorOrWhileAPageIsOnItsWay() async throws {
        let desk = Desk()
        try await desk.opened([said(1, "a")])
        await desk.model.loadOlder()
        #expect(desk.history.asked == [.latest])

        let paged = Desk()
        try await paged.opened([said(5, "c")], before: 5, hasMore: true)
        let loading = Task { await paged.model.loadOlder() }
        try await eventually("the older page is asked for") { paged.history.pending == 1 }
        await paged.model.loadOlder()
        #expect(paged.history.asked == [.latest, .older(before: 5)])
        paged.history.answer([], before: 0, hasMore: false, lastSeq: 5)
        await loading.value
    }

    @Test func asksForNothingUntilTheTranscriptHasLoaded() async throws {
        let first = Desk()
        try await first.opened([said(5, "c")], before: 5, hasMore: true)
        let desk = Desk(kept: first.model.kept)
        await desk.model.loadOlder()
        #expect(desk.history.asked.isEmpty)
    }

    @Test func keepsTheTailAndCursorAfterAFailureAndLoadsOnTheNextTry() async throws {
        let desk = Desk()
        try await desk.opened([said(5, "c")], before: 5, hasMore: true)
        let failing = Task { await desk.model.loadOlder() }
        try await eventually("the older page is asked for") { desk.history.pending == 1 }
        desk.history.fail("no route")
        await failing.value
        #expect(desk.model.olderFailure == "no route")
        #expect(desk.model.chat.order == ["c"])
        #expect(desk.model.hasOlder)

        let again = Task { await desk.model.loadOlder() }
        try await eventually("the older page is asked for again") { desk.history.pending == 1 }
        #expect(desk.model.olderFailure == nil)
        desk.history.answer([said(4, "b")], before: 4, hasMore: true, lastSeq: 5)
        await again.value
        #expect(desk.model.chat.order == ["b", "c"])
        #expect(desk.model.hasOlder)
    }

    @Test func aPageThatComesAfterClosingIsDropped() async throws {
        let desk = Desk()
        try await desk.opened([said(5, "c")], before: 5, hasMore: true)
        let loading = Task { await desk.model.loadOlder() }
        try await eventually("the older page is asked for") { desk.history.pending == 1 }
        desk.model.close()
        desk.history.answer([said(4, "b")], before: 4, hasMore: false, lastSeq: 5)
        await loading.value
        #expect(desk.model.chat.order == ["c"])
    }

    @Test func aLiveEventDuringThePageIsKept() async throws {
        let desk = Desk()
        try await desk.opened([said(5, "c")], before: 5, hasMore: true)
        let loading = Task { await desk.model.loadOlder() }
        try await eventually("the older page is asked for") { desk.history.pending == 1 }
        desk.model.receive(said(6, "d"))
        desk.history.answer([said(4, "b")], before: 4, hasMore: false, lastSeq: 6)
        await loading.value
        #expect(desk.model.chat.order == ["b", "c", "d"])
    }
}

/// Something that happened, said from a callback.
final class Flag: @unchecked Sendable {
    private let lock = NSLock()
    private var raised = false
    var isRaised: Bool { lock.withLock { raised } }
    func raise() { lock.withLock { raised = true } }
}

@MainActor @Suite struct WhatIsNewInATranscript {
    private func said(_ seq: Int, _ id: String) -> Event {
        Event(
            seq: seq, sessionId: "s1", type: .itemUpdated,
            item: Item(id: id, sessionId: "s1", kind: .assistantMessage, status: .completed, text: id))
    }

    @Test func whatCameSinceTheOwnerLastLookedIsFoundOnceTheTranscriptIsWhole() async throws {
        let history = ScriptedHistory()
        let model = TranscriptModel(session: "s1", history: history, seen: "a")
        var changes = 0
        model.changed = { changes += 1 }
        let loading = Task { await model.resync() }
        try await eventually("asked") { history.pending == 1 }
        model.look(seen: "a", visible: true)
        #expect(model.firstNew == nil)
        let before = changes
        history.answer([said(1, "a"), said(2, "b"), said(3, "c")])
        await loading.value
        // Whoever keeps the model is told that it has more to show.
        #expect(changes > before)
        model.look(seen: "a", visible: true)
        #expect(model.firstNew == "b")
    }

    @Test func aTranscriptNeverLookedAtHasNothingNew() async throws {
        let history = ScriptedHistory()
        let model = TranscriptModel(session: "s1", history: history)
        let loading = Task { await model.resync() }
        try await eventually("asked") { history.pending == 1 }
        history.answer([said(1, "a"), said(2, "b")])
        await loading.value
        model.look(seen: nil, visible: true)
        #expect(model.firstNew == nil)
    }
}
