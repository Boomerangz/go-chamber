import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

// The pure half of what web/src/stores/session.ts does for the open chat:
// its cases come from session.test.ts and session.pagination.test.ts.

private func message(
    _ id: String, _ text: String = "", status: ItemStatus = .completed, kind: ItemKind = .assistantMessage
)
    -> Item
{
    Item(id: id, sessionId: "s1", kind: kind, status: status, text: text)
}

private func said(_ seq: Int, _ id: String, _ text: String = "", status: ItemStatus = .completed) -> Event {
    Event(seq: seq, sessionId: "s1", type: .itemUpdated, item: message(id, text, status: status))
}

private func delta(_ seq: Int, _ id: String, _ text: String) -> Event {
    Event(seq: seq, sessionId: "s1", type: .textDelta, delta: Delta(itemId: id, text: text))
}

/// A feed that has caught up with the events.
private func ready(_ events: Event...) -> TranscriptFeed {
    var feed = TranscriptFeed()
    _ = feed.beginResync()
    feed.finishResync(events)
    return feed
}

@Suite struct LiveEvents {
    @Test func aNewFeedIsLoadingAndEmpty() {
        let feed = TranscriptFeed()
        #expect(feed.phase == .loading)
        #expect(feed.chat.order.isEmpty)
        #expect(feed.olderBefore == nil)
    }

    @Test func foldsAnEventInOrderAtOnce() {
        var feed = ready(said(1, "a"))
        #expect(feed.receive(said(2, "b")) == .folded)
        #expect(feed.chat.order == ["a", "b"])
        #expect(feed.chat.lastSeq == 2)
    }

    @Test func holdsTextDeltasUntilFlushed() {
        var feed = ready(said(1, "a", "He", status: .streaming))
        #expect(feed.receive(delta(2, "a", "l")) == .flushSoon)
        #expect(feed.receive(delta(3, "a", "lo")) == .flushSoon)
        #expect(feed.chat.items["a"]?.text == "He")
        feed.flush()
        #expect(feed.chat.items["a"]?.text == "Hello")
        #expect(feed.chat.lastSeq == 3)
    }

    @Test func anotherEventFlushesTheDeltasBeforeIt() {
        var feed = ready(said(1, "a", "He", status: .streaming))
        _ = feed.receive(delta(2, "a", "llo"))
        #expect(feed.receive(said(3, "b")) == .folded)
        #expect(feed.chat.items["a"]?.text == "Hello")
        #expect(feed.chat.order == ["a", "b"])
    }

    @Test func flushingNothingChangesNothing() {
        var feed = ready(said(1, "a"))
        let before = feed
        feed.flush()
        #expect(feed == before)
    }

    @Test func aSkippedSequenceNumberAsksForAResyncAndKeepsTheEvent() {
        var feed = ready(said(1, "a"))
        #expect(feed.receive(said(3, "c")) == .resync)
        #expect(feed.chat.order == ["a"])
        // What comes while the gap is being fetched waits behind it.
        #expect(feed.receive(said(4, "d")) == .held)
        #expect(feed.beginResync() == 1)
        feed.finishResync([said(2, "b")])
        #expect(feed.chat.order == ["a", "b", "c", "d"])
        #expect(feed.chat.lastSeq == 4)
    }

    @Test func aGapIsMeasuredFromTheLastQueuedDelta() {
        var feed = ready(said(1, "a", "", status: .streaming))
        _ = feed.receive(delta(2, "a", "x"))
        #expect(feed.receive(delta(3, "a", "y")) == .flushSoon)
        #expect(feed.receive(delta(5, "a", "!")) == .resync)
        // The deltas before the gap are folded before the fetch asks from them.
        #expect(feed.beginResync() == 3)
        #expect(feed.chat.items["a"]?.text == "xy")
    }

    @Test func anEventAlreadySeenChangesNothing() {
        var feed = ready(said(1, "a", "one"), said(2, "b"))
        _ = feed.receive(said(1, "a", "stale"))
        #expect(feed.chat.items["a"]?.text == "one")
        #expect(feed.chat.lastSeq == 2)
    }
}

@Suite struct Resyncing {
    @Test func theFirstFetchAsksFromTheStartAndTakesThePage() {
        var feed = TranscriptFeed()
        #expect(feed.beginResync() == 0)
        feed.finishResync(HistoryPage(events: [said(41, "a"), said(42, "b")], before: 41, hasMore: true, lastSeq: 42))
        #expect(feed.phase == .ready)
        #expect(feed.chat.order == ["a", "b"])
        #expect(feed.olderBefore == 41)
    }

    @Test func aPageWithNothingOlderLeavesNoCursor() {
        var feed = TranscriptFeed()
        _ = feed.beginResync()
        feed.finishResync(HistoryPage(events: [said(1, "a")], before: 1, hasMore: false, lastSeq: 1))
        #expect(feed.olderBefore == nil)
    }

    @Test func thePagesLastSeqCountsEvenWhenItsEventsStopEarlier() {
        // The server drops the deltas an item update replaces, so the page
        // may end below the session's last sequence number.
        var feed = TranscriptFeed()
        _ = feed.beginResync()
        feed.finishResync(HistoryPage(events: [said(1, "a")], before: 1, hasMore: false, lastSeq: 7))
        #expect(feed.chat.lastSeq == 7)
        #expect(feed.receive(said(8, "b")) == .folded)
    }

    @Test func aPageWithoutEventsIsAnEmptySession() {
        var feed = TranscriptFeed()
        _ = feed.beginResync()
        feed.finishResync(HistoryPage(events: nil, before: 0, hasMore: false, lastSeq: 0))
        #expect(feed.phase == .ready)
        #expect(feed.chat.order.isEmpty)
    }

    @Test func buffersLiveEventsWhileHistoryLoadsThenFoldsThem() {
        var feed = TranscriptFeed()
        _ = feed.beginResync()
        #expect(feed.receive(said(3, "c")) == .held)
        #expect(feed.chat.order.isEmpty)
        feed.finishResync([said(1, "a"), said(2, "b")])
        #expect(feed.chat.order == ["a", "b", "c"])
        // The fetch is over: the next event folds at once.
        #expect(feed.receive(said(4, "d")) == .folded)
    }

    @Test func aLaterFetchAsksOnlyForWhatCameAfter() {
        var feed = ready(said(1, "a"), said(2, "b"))
        #expect(feed.beginResync() == 2)
        feed.finishResync([said(3, "c")])
        #expect(feed.chat.order == ["a", "b", "c"])
        #expect(feed.phase == .ready)
    }

    @Test func aFetchOfLaterEventsKeepsTheCursorOfOlderOnes() {
        var feed = TranscriptFeed()
        _ = feed.beginResync()
        feed.finishResync(HistoryPage(events: [said(9, "a")], before: 9, hasMore: true, lastSeq: 9))
        _ = feed.beginResync()
        feed.finishResync([said(10, "b")])
        #expect(feed.olderBefore == 9)
    }

    @Test func keepsContiguousLiveEventsWhenTheFetchFails() {
        var feed = TranscriptFeed()
        _ = feed.beginResync()
        _ = feed.receive(said(1, "a"))
        _ = feed.receive(said(2, "b"))
        #expect(feed.failResync("no route", notFound: false) == false)
        #expect(feed.phase == .failed(TranscriptFeed.Failure(reason: "no route", notFound: false)))
        #expect(feed.chat.order == ["a", "b"])
        // Nothing is missing, so events fold again as they come.
        #expect(feed.receive(said(3, "c")) == .folded)
    }

    @Test func retriesWithoutSkippingAGapBeforeBufferedLiveEvents() {
        var feed = ready(said(1, "a"))
        _ = feed.beginResync()
        _ = feed.receive(said(4, "d"))
        #expect(feed.failResync("no route", notFound: false) == true)
        // Folding the event would move lastSeq past what is missing.
        #expect(feed.chat.lastSeq == 1)
        #expect(feed.receive(said(5, "e")) == .held)
        #expect(feed.beginResync() == 1)
        feed.finishResync([said(2, "b"), said(3, "c")])
        #expect(feed.chat.order == ["a", "b", "c", "d", "e"])
        #expect(feed.phase == .ready)
    }

    @Test func retainsTheEventThatShowedTheGapWhenItsFetchFails() {
        var feed = ready(said(1, "a"))
        #expect(feed.receive(said(3, "c")) == .resync)
        _ = feed.beginResync()
        #expect(feed.failResync("no route", notFound: false) == true)
        _ = feed.beginResync()
        feed.finishResync([said(2, "b")])
        #expect(feed.chat.order == ["a", "b", "c"])
    }

    @Test func aSessionTheServerDoesNotKnowIsNotAskedForAgain() {
        var feed = ready(said(1, "a"))
        _ = feed.receive(said(3, "c"))
        _ = feed.beginResync()
        #expect(feed.failResync("session not found", notFound: true) == false)
        #expect(feed.phase == .failed(TranscriptFeed.Failure(reason: "session not found", notFound: true)))
    }

    @Test func startingOverShowsLoadingAgain() {
        var feed = TranscriptFeed()
        _ = feed.beginResync()
        _ = feed.failResync("no route", notFound: false)
        feed.startOver()
        #expect(feed.phase == .loading)
    }

    @Test func aKeptChatShowsAtOnceAndLoadsOnlyWhatCameAfter() {
        let before = ready(said(1, "a"), said(2, "b"))
        var feed = TranscriptFeed(chat: before.chat, olderBefore: 1)
        #expect(feed.phase == .loading)
        #expect(feed.chat.order == ["a", "b"])
        #expect(feed.olderBefore == 1)
        #expect(feed.beginResync() == 2)
    }
}

@Suite struct OlderPages {
    private func tail() -> TranscriptFeed {
        var feed = TranscriptFeed()
        _ = feed.beginResync()
        feed.finishResync(
            HistoryPage(events: [said(5, "c", "three"), said(6, "d")], before: 5, hasMore: true, lastSeq: 6))
        return feed
    }

    @Test func prependsOlderItemsAndMovesTheCursor() {
        var feed = tail()
        feed.prepend(HistoryPage(events: [said(3, "a"), said(4, "b")], before: 3, hasMore: true, lastSeq: 6))
        #expect(feed.chat.order == ["a", "b", "c", "d"])
        #expect(feed.olderBefore == 3)
        #expect(feed.chat.lastSeq == 6)
        #expect(feed.historical == ["a", "b"])
    }

    @Test func theFirstPageOfTheSessionEndsThePaging() {
        var feed = tail()
        feed.prepend(HistoryPage(events: [said(1, "a")], before: 1, hasMore: false, lastSeq: 6))
        #expect(feed.olderBefore == nil)
    }

    @Test func anItemTheTailAlreadyHasKeepsItsNewerStateAndItsOlderPlace() {
        // The page is seeded with events that complete items at its edge.
        var feed = tail()
        feed.prepend(
            HistoryPage(
                events: [said(2, "a"), said(3, "c", "th", status: .streaming)], before: 2, hasMore: false, lastSeq: 6))
        #expect(feed.chat.order == ["a", "c", "d"])
        #expect(feed.chat.items["c"]?.text == "three")
        #expect(feed.historical == ["a"])
    }

    @Test func keepsTheFootersOfOlderTurns() {
        var feed = tail()
        let ended = Event(
            seq: 4, sessionId: "s1", type: .turnEnded, result: TurnResult(text: "done", isError: false))
        feed.prepend(HistoryPage(events: [said(3, "a", "one"), ended], before: 3, hasMore: false, lastSeq: 6))
        #expect(feed.chat.turnResults["a"]?.text == "done")
        // The session's state is the tail's, not the old page's.
        #expect(feed.chat.status == tail().chat.status)
        #expect(feed.chat.result == tail().chat.result)
    }

    @Test func liveEventsKeepFoldingAfterAnOlderPage() {
        var feed = tail()
        feed.prepend(HistoryPage(events: [said(3, "a")], before: 3, hasMore: false, lastSeq: 6))
        #expect(feed.receive(said(7, "e")) == .folded)
        #expect(feed.chat.order == ["a", "c", "d", "e"])
    }
}
