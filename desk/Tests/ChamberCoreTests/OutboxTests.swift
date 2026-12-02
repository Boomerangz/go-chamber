import ChamberWire
import Testing

@testable import ChamberCore

private func said(_ id: String, _ text: String, images: [String]? = nil, parent: String? = nil) -> Item {
    Item(
        id: id, sessionId: "s1", parentItemId: parent, kind: .userMessage, status: .completed, text: text,
        images: images)
}

private func chat(_ items: Item...) -> ChatState {
    var state = ChatState()
    for (index, item) in items.enumerated() {
        state.apply(Event(seq: index + 1, sessionId: "s1", type: .itemUpdated, item: item))
    }
    return state
}

@Suite struct QueueingMessages {
    @Test func aMessageWaitsInTheOrderItWasWritten() {
        var outbox = Outbox()
        let first = outbox.enqueue("  one \n", after: nil)
        let second = outbox.enqueue("two", images: ["img"], after: "u1")
        #expect(outbox.entries.map(\.key) == [first, second])
        #expect(outbox.entries.map(\.value) == ["one", "two"])
        #expect(outbox.entries.map(\.raw) == ["  one \n", "two"])
        #expect(outbox.entries.map(\.state) == [.queued, .queued])
        #expect(outbox.entries[1].after == "u1")
        #expect(outbox.next?.key == first)
        #expect(outbox.hasUnsent)
    }

    @Test func nothingToSayIsNotQueued() {
        var outbox = Outbox()
        #expect(outbox.enqueue(" \n ", after: nil) == nil)
        #expect(outbox.entries.isEmpty)
        #expect(outbox.next == nil)
        #expect(!outbox.hasUnsent)
    }

    @Test func picturesAloneAreAMessage() {
        var outbox = Outbox()
        outbox.enqueue("", images: ["a"], after: nil)
        outbox.enqueue(" ", images: ["a", "b"], after: nil)
        #expect(outbox.entries.map(\.shown) == ["[1 image]", "[2 images]"])
        #expect(outbox.entries.map(\.value) == ["", ""])
    }

    @Test func oneGoesOutAtATimeAndTheNextFollows() throws {
        var outbox = Outbox()
        let first = outbox.enqueue("one", after: nil)!
        let second = outbox.enqueue("two", after: nil)!
        #expect(outbox.inFlight == nil)
        outbox.begin(first, steer: false)
        #expect(outbox.inFlight == .send)
        #expect(outbox.next?.key == first)
        outbox.delivered(first)
        #expect(outbox.entries.map(\.state) == [.sent, .queued])
        #expect(outbox.inFlight == nil)
        #expect(outbox.next?.key == second)
        outbox.begin(second, steer: true)
        #expect(outbox.inFlight == .steer)
        outbox.delivered(second)
        #expect(outbox.next == nil)
        #expect(!outbox.hasUnsent)
    }

    @Test func aSentMessageIsForgottenWhenAskedTo() throws {
        var outbox = Outbox()
        let first = outbox.enqueue("one", after: nil)!
        outbox.begin(first, steer: false)
        outbox.delivered(first)
        outbox.forget(first)
        #expect(outbox.entries.isEmpty)
    }

    @Test func aRefusedMessageComesBackWithEverythingBehindIt() throws {
        var outbox = Outbox()
        let first = outbox.enqueue("one", after: nil)!
        outbox.begin(first, steer: false)
        outbox.delivered(first)
        let second = outbox.enqueue(" two ", after: nil)!
        outbox.enqueue("", images: ["img"], after: nil)
        outbox.enqueue("three", after: nil)
        outbox.begin(second, steer: false)
        #expect(outbox.giveBack(from: second) == " two \n\nthree")
        // What was delivered stays, to be matched with its echo.
        #expect(outbox.entries.map(\.key) == [first])
        #expect(outbox.giveBack(from: 99) == "")
    }

    @Test func whatComesBackGoesBeforeTheDraft() {
        #expect(Outbox.restore("sent", before: "typing") == "sent\n\ntyping")
        #expect(Outbox.restore("sent", before: "") == "sent")
        #expect(Outbox.restore("", before: "typing") == "typing")
    }
}

@Suite struct ShowingWhatIsOnItsWay {
    @Test func aQueuedMessageShowsUntilTheTranscriptHasIt() throws {
        var outbox = Outbox()
        let key = outbox.enqueue("hello", after: "u1")!
        let before = chat(said("u1", "hello"))
        #expect(outbox.unrecorded(in: before).map(\.key) == [key])
        outbox.begin(key, steer: false)
        // The same words said earlier are not this message.
        #expect(outbox.unrecorded(in: before).map(\.key) == [key])
        outbox.delivered(key)
        #expect(outbox.unrecorded(in: before).map(\.key) == [key])
        let after = chat(said("u1", "hello"), said("u2", "hello"))
        #expect(outbox.unrecorded(in: after).isEmpty)
    }

    @Test func whileItWaitsItShowsWhateverTheTranscriptSays() throws {
        var outbox = Outbox()
        let key = outbox.enqueue("hello", after: nil)!
        #expect(outbox.unrecorded(in: chat(said("u1", "hello"))).map(\.key) == [key])
    }

    @Test func anEchoIsTakenByOneMessageOnly() throws {
        var outbox = Outbox()
        let first = outbox.enqueue("again", after: nil)!
        let second = outbox.enqueue("again", after: nil)!
        for key in [first, second] {
            outbox.begin(key, steer: false)
            outbox.delivered(key)
        }
        #expect(outbox.unrecorded(in: chat(said("u1", "again"))).map(\.key) == [second])
        #expect(outbox.unrecorded(in: chat(said("u1", "again"), said("u2", "again"))).isEmpty)
    }

    @Test func onlyTheOwnersOwnNewMessagesCount() throws {
        var outbox = Outbox()
        let key = outbox.enqueue("look", images: ["a"], after: nil)!
        outbox.begin(key, steer: false)
        outbox.delivered(key)
        // A subagent's prompt, other pictures, other words, history.
        #expect(outbox.unrecorded(in: chat(said("x", "look", images: ["a"], parent: "task"))).count == 1)
        #expect(outbox.unrecorded(in: chat(said("x", "look"))).count == 1)
        #expect(outbox.unrecorded(in: chat(said("x", "look!", images: ["a"]))).count == 1)
        let echoed = chat(said("x", "look", images: ["a"]))
        #expect(outbox.unrecorded(in: echoed, historical: ["x"]).count == 1)
        #expect(outbox.unrecorded(in: echoed).isEmpty)
    }

    @Test func theOwnersLastMessageIsWhereANewOneFollows() {
        let state = chat(said("u1", "one"), said("p", "prompt", parent: "task"), said("u2", "two"))
        #expect(Outbox.lastOwnMessage(in: state) == "u2")
        #expect(Outbox.lastOwnMessage(in: chat(said("p", "prompt", parent: "task"))) == nil)
    }
}

@Suite struct ComposerRules {
    @Test func somethingMustBeThereToSend() {
        #expect(Composer.canSubmit(text: "hi", images: 0, busy: false))
        #expect(Composer.canSubmit(text: " ", images: 1, busy: false))
        #expect(!Composer.canSubmit(text: " \n", images: 0, busy: false))
        // A running turn takes words only.
        #expect(!Composer.canSubmit(text: "", images: 1, busy: true))
        #expect(Composer.canSubmit(text: "hi", images: 0, busy: true))
    }

    @Test func theButtonSaysWhatAPressDoes() {
        #expect(Composer.label(busy: false, inFlight: nil, uploading: false) == "Send")
        #expect(Composer.label(busy: true, inFlight: nil, uploading: false) == "Steer")
        #expect(Composer.label(busy: true, inFlight: .steer, uploading: false) == "Steering…")
        #expect(Composer.label(busy: false, inFlight: .send, uploading: false) == "Sending…")
        #expect(Composer.label(busy: false, inFlight: nil, uploading: true) == "Uploading…")
        #expect(Composer.label(busy: true, inFlight: nil, uploading: true) == "Steer")
    }

    @Test func theEmptyFieldSaysWhatItIsFor() {
        #expect(Composer.placeholder(busy: false) == "Message the agent…  ↵ send · ⇧↵ newline")
        #expect(Composer.placeholder(busy: true) == "Steer the running turn…  ↵ steer · ⇧↵ newline")
    }

    @Test func aCutOffTurnSaysWhatCutIt() {
        #expect(Composer.interrupted(nil) == "the turn ended abnormally.")
        #expect(Composer.interrupted(Interruption()) == "the turn ended abnormally.")
        #expect(Composer.interrupted(Interruption(reason: .crashed)) == "the agent process exited unexpectedly.")
        #expect(
            Composer.interrupted(Interruption(reason: .idleTimeout)) == "the agent was stopped after being idle.")
        #expect(Composer.interrupted(Interruption(reason: .serverRestart)) == "go-chamber restarted mid-turn.")
        #expect(Composer.interrupted(Interruption(reason: .quota)) == "the subscription limit was reached.")
        #expect(Composer.interrupted(Interruption(reason: .unknown("moon_phase"))) == "moon_phase.")
        #expect(
            Composer.interrupted(Interruption(reason: .crashed, withRequest: true))
                == "the agent process exited unexpectedly. It was waiting for your answer; Continue and the agent asks again."
        )
    }

    @Test func aMessageOnItsWaySaysHowFarItGot() throws {
        var outbox = Outbox()
        let key = outbox.enqueue("hi", after: nil)!
        #expect(Composer.note(for: outbox.entries[0], offline: false) == "queued")
        #expect(Composer.note(for: outbox.entries[0], offline: true) == "queued · waits for go-chamber")
        outbox.begin(key, steer: false)
        #expect(Composer.note(for: outbox.entries[0], offline: false) == "sending…")
        outbox.delivered(key)
        #expect(Composer.note(for: outbox.entries[0], offline: false) == "sent")
    }
}

@Suite struct RowsOfWhatIsOnItsWay {
    @Test func eachMessageOnItsWayIsARowAfterTheTranscript() throws {
        var outbox = Outbox()
        let first = outbox.enqueue("hello\nthere", after: nil)!
        outbox.enqueue("", images: ["a", "b"], after: nil)
        outbox.begin(first, steer: false)
        let rows = TranscriptRows.outgoing(outbox.entries, offline: false)
        #expect(
            rows == [
                TranscriptRow(id: "out:1", content: .outgoing(text: "hello\nthere", note: "sending…")),
                TranscriptRow(id: "out:2", content: .outgoing(text: "[2 images]", note: "queued")),
            ])
        #expect(rows.allSatisfy { $0.toggles == nil })
        let waiting = TranscriptRows.outgoing(outbox.entries, offline: true)
        #expect(waiting.map(\.content).last == .outgoing(text: "[2 images]", note: "queued · waits for go-chamber"))
        #expect(TranscriptRows.outgoing([], offline: false).isEmpty)
    }
}
