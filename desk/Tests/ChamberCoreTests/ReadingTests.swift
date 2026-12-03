import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

// Where the owner stopped reading, and what came since: the cases of the
// web's lib/seen.test.ts (useUnseen) and lib/visits.test.ts (needsReport).

private func user(_ id: String, parent: String? = nil) -> Item {
    Item(id: id, sessionId: "s1", parentItemId: parent, kind: .userMessage, status: .completed, text: id)
}

private func reply(_ id: String) -> Item {
    Item(id: id, sessionId: "s1", kind: .assistantMessage, status: .completed, text: id)
}

private func chat(_ items: Item...) -> ChatState {
    var state = ChatState()
    for (index, item) in items.enumerated() {
        state.apply(Event(seq: index + 1, sessionId: "s1", type: .itemUpdated, item: item))
    }
    return state
}

@Suite struct WhatCameSinceTheOwnerLeft {
    @Test func whatArrivedSinceTheLastVisitIsMarkedAndTheMarkStaysWhileMoreStreamsIn() {
        var reading = Reading(seen: "a")
        reading.look(seen: "a", visible: true, ready: true, chat: chat(user("a"), reply("b")))
        #expect(reading.mark == "b")
        reading.look(seen: "a", visible: true, ready: true, chat: chat(user("a"), reply("b"), reply("c")))
        #expect(reading.mark == "b")
    }

    @Test func whatArrivesWhileTheOwnerIsLookingIsNotMarked() {
        var reading = Reading(seen: "a")
        reading.look(seen: "a", visible: true, ready: true, chat: chat(user("a")))
        #expect(reading.mark == nil)
        // The owner sends a message and the agent answers, all on screen.
        reading.look(seen: "a", visible: true, ready: true, chat: chat(user("a"), user("c")))
        #expect(reading.mark == nil)
        reading.look(seen: "a", visible: true, ready: true, chat: chat(user("a"), user("c"), reply("d")))
        #expect(reading.mark == nil)
    }

    @Test func whatArrivedWhileTheWindowWasOutOfSightIsMarked() {
        var reading = Reading(seen: "a")
        reading.look(seen: "a", visible: true, ready: true, chat: chat(user("a")))
        reading.look(seen: "a", visible: false, ready: true, chat: chat(user("a")))
        reading.look(seen: "a", visible: false, ready: true, chat: chat(user("a"), reply("b")))
        reading.look(seen: "a", visible: false, ready: true, chat: chat(user("a"), reply("b"), reply("c")))
        reading.look(seen: "a", visible: true, ready: true, chat: chat(user("a"), reply("b"), reply("c")))
        #expect(reading.mark == "b")
    }

    @Test func theMarkGoesOnceTheOwnerSendsAMessage() {
        var reading = Reading(seen: "a")
        reading.look(seen: "a", visible: true, ready: true, chat: chat(user("a"), reply("b")))
        #expect(reading.mark == "b")
        reading.look(seen: "a", visible: true, ready: true, chat: chat(user("a"), reply("b"), user("c")))
        #expect(reading.mark == nil)
        reading.look(
            seen: "a", visible: true, ready: true, chat: chat(user("a"), reply("b"), user("c"), reply("d")))
        #expect(reading.mark == nil)
    }

    /// What a subagent was told is no word of the owner's.
    @Test func aMessageInsideASubagentDoesNotTakeTheMarkAway() {
        var reading = Reading(seen: "a")
        reading.look(seen: "a", visible: true, ready: true, chat: chat(user("a"), reply("b")))
        reading.look(
            seen: "a", visible: true, ready: true, chat: chat(user("a"), reply("b"), user("task", parent: "b")))
        #expect(reading.mark == "b")
    }

    @Test func aMarkWhoseNewsIncludeAMessageSentFromElsewhereStays() {
        var reading = Reading(seen: "a")
        let all = chat(user("a"), user("b"), reply("c"))
        reading.look(seen: "a", visible: true, ready: true, chat: all)
        #expect(reading.mark == "b")
        reading.look(seen: "a", visible: true, ready: true, chat: all)
        #expect(reading.mark == "b")
    }

    @Test func nothingIsDecidedBeforeTheTranscriptIsIn() {
        var reading = Reading(seen: "b")
        reading.look(seen: "b", visible: true, ready: false, chat: chat(user("a")))
        #expect(reading.mark == nil)
        reading.look(seen: "b", visible: true, ready: true, chat: chat(user("a"), reply("b"), reply("c")))
        #expect(reading.mark == "c")
    }

    @Test func aSessionNeverLookedAtHasNothingMarked() {
        var reading = Reading(seen: nil)
        reading.look(seen: nil, visible: true, ready: true, chat: chat(user("a"), reply("b")))
        #expect(reading.mark == nil)
        // And what comes while it is watched is no news either.
        reading.look(seen: nil, visible: true, ready: true, chat: chat(user("a"), reply("b"), reply("c")))
        #expect(reading.mark == nil)
    }

    @Test func aSeenItemThatIsNotInTheTranscriptMarksNothing() {
        var reading = Reading(seen: "gone")
        reading.look(seen: "gone", visible: true, ready: true, chat: chat(user("a"), reply("b")))
        #expect(reading.mark == nil)
    }

    @Test func anEmptyTranscriptMarksNothing() {
        var reading = Reading(seen: "a")
        reading.look(seen: "a", visible: true, ready: true, chat: chat())
        #expect(reading.mark == nil)
    }

    @Test func whatTheOwnerReadOnAnotherDeviceWhileAwayFromThisOneIsNoNews() {
        var reading = Reading(seen: "b")
        reading.look(seen: "b", visible: true, ready: true, chat: chat(user("a"), reply("b")))
        reading.look(seen: "b", visible: false, ready: true, chat: chat(user("a"), reply("b")))
        // The phone sends a message and reads the answer.
        let all = chat(user("a"), reply("b"), user("c"), reply("d"))
        reading.look(seen: "c", visible: false, ready: true, chat: all)
        reading.look(seen: "d", visible: false, ready: true, chat: all)
        reading.look(seen: "d", visible: true, ready: true, chat: all)
        #expect(reading.mark == nil)
    }

    @Test func afterTheOwnersOwnMessageFromAnotherDeviceWhatTheyHaveNotReadIsMarked() {
        var reading = Reading(seen: "b")
        reading.look(seen: "b", visible: true, ready: true, chat: chat(user("a"), reply("b")))
        reading.look(seen: "b", visible: false, ready: true, chat: chat(user("a"), reply("b")))
        let all = chat(user("a"), reply("b"), user("c"), reply("d"))
        reading.look(seen: "c", visible: false, ready: true, chat: all)
        reading.look(seen: "c", visible: true, ready: true, chat: all)
        #expect(reading.mark == "d")
    }

    /// The server echoes this window's own look: it moves nothing here.
    @Test func aLookFromElsewhereWhileTheOwnerWatchesHereMovesNothing() {
        var reading = Reading(seen: "a")
        let all = chat(user("a"), reply("b"), reply("c"))
        reading.look(seen: "a", visible: true, ready: true, chat: all)
        #expect(reading.mark == "b")
        reading.look(seen: "c", visible: true, ready: true, chat: all)
        #expect(reading.mark == "b")
    }

    @Test func aSeenMarkThatWasTakenAwayLeavesTheAnchorWhereItWas() {
        var reading = Reading(seen: "a")
        reading.look(seen: nil, visible: false, ready: true, chat: chat(user("a"), reply("b")))
        reading.look(seen: nil, visible: true, ready: true, chat: chat(user("a"), reply("b")))
        #expect(reading.mark == "b")
    }
}

@Suite struct TellingTheServerOfALook {
    private func s(seenItem: String? = nil, seenAt: Double? = nil, endedAt: Double? = nil) -> SessionSnapshot {
        SessionSnapshot(
            id: "a", agent: .claude, cwd: "/p", status: .idle,
            seen: seenItem == nil && seenAt == nil
                ? nil : Seen(item: seenItem, at: seenAt.map { Date(timeIntervalSince1970: 1_700_000_000 + $0) }),
            endedAt: endedAt.map { Date(timeIntervalSince1970: 1_700_000_000 + $0) })
    }

    @Test func itIsToldOnlyWhatItDoesNotKnow() {
        let known = s(seenItem: "i3", seenAt: 500, endedAt: 500)
        #expect(!SessionList.needsReport(known, item: "i3"))
        #expect(!SessionList.needsReport(known, item: nil))
        #expect(SessionList.needsReport(known, item: "i4"))
        #expect(SessionList.needsReport(s(seenItem: "i3", seenAt: 500, endedAt: 560), item: nil))
        #expect(!SessionList.needsReport(s(), item: nil))
        #expect(SessionList.needsReport(s(), item: "i1"))
    }

    /// A turn that runs has ended before: looked at since or not.
    @Test func aRunningSessionsLastEndCountsToo() {
        var running = s(seenItem: "i3", seenAt: 500, endedAt: 560)
        running.status = .running
        #expect(SessionList.needsReport(running, item: nil))
    }
}
