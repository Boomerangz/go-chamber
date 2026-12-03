import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

// Ported from web/src/lib/events.test.ts, events.batch.test.ts and the
// isBlank cases of tree.test.ts.

private func item(
    _ id: String = "i1", kind: ItemKind = .assistantMessage, status: ItemStatus = .streaming, text: String? = nil,
    parent: String? = nil
) -> Item {
    Item(id: id, sessionId: "s1", parentItemId: parent, kind: kind, status: status, text: text)
}

private func ev(_ seq: Int, _ type: EventType = .itemUpdated) -> Event {
    Event(seq: seq, sessionId: "s1", type: type)
}

private func ev(_ seq: Int, _ item: Item?) -> Event {
    Event(seq: seq, sessionId: "s1", type: .itemUpdated, item: item)
}

private func delta(_ seq: Int, _ id: String, _ text: String) -> Event {
    Event(seq: seq, sessionId: "s1", type: .textDelta, delta: Delta(itemId: id, text: text))
}

private func ended(_ seq: Int, _ result: TurnResult? = nil) -> Event {
    Event(seq: seq, sessionId: "s1", type: .turnEnded, result: result)
}

private func user(_ id: String) -> Item {
    item(id, kind: .userMessage, status: .completed, text: "go")
}

/// The state after the events, one at a time.
private func chat(_ status: SessionStatus = .detached, _ events: Event...) -> ChatState {
    var state = ChatState(status: status)
    for event in events { state.apply(event) }
    return state
}

@Suite struct ApplyingEvents {
    @Test func addsNewItemsInOrder() {
        let state = chat(.detached, ev(1, item("a")), ev(2, item("b")))
        #expect(state.order == ["a", "b"])
        #expect(state.lastSeq == 2)
    }

    @Test func updatesAnExistingItemWithoutDuplicatingOrder() {
        let state = chat(
            .detached, ev(1, item("a", text: "partial")), ev(2, item("a", status: .completed, text: "final")))
        #expect(state.order == ["a"])
        #expect(state.items["a"]?.text == "final")
    }

    @Test func appendsStreamedText() {
        let state = chat(.detached, ev(1, item("a", text: "Hel")), delta(2, "a", "lo"))
        #expect(state.items["a"]?.text == "Hello")
    }

    @Test func ignoresDeltasForUnknownItems() {
        var expected = ChatState()
        expected.apply(ev(1, .sessionTitle))
        #expect(chat(.detached, delta(1, "missing", "x")) == expected)
    }

    @Test func ignoresStaleEvents() {
        var state = chat(.detached, ev(5, item("a")))
        let before = state
        state.apply(ev(3, item("b")))
        #expect(state == before)
    }

    @Test func tracksSessionStatus() {
        var state = chat(.detached, ev(1, .turnStarted))
        #expect(state.status == .running)
        state.apply(ended(2, TurnResult(text: "done")))
        #expect(state.status == .idle)
        #expect(state.result == TurnResult(text: "done"))
        var told = ev(3, .sessionState)
        told.session = SessionSnapshot(id: "s1", agent: .claude, cwd: "/p", status: .interrupted)
        state.apply(told)
        #expect(state.status == .interrupted)
    }

    @Test func tracksTokenUsage() {
        var counted = ev(1, .usage)
        counted.usage = Usage(totalTokens: 42, costUsd: 0.01)
        var state = chat(.detached, counted)
        #expect(state.usage == Usage(totalTokens: 42, costUsd: 0.01))
        state.apply(ev(2, .usage))
        #expect(state.usage == Usage(totalTokens: 42, costUsd: 0.01))
    }

    @Test func toleratesEventsWithoutTheirPayload() {
        let state = chat(.detached, ev(1, nil), ev(2, .textDelta), ev(3, .sessionState))
        #expect(state.order.isEmpty)
        #expect(state.lastSeq == 3)
        #expect(state.status == .detached)
    }

    @Test func anEventOfAKindFromANewerServerKeepsTheSessionStatus() {
        let state = chat(.idle, ev(1, .unknown("session.teleported")))
        #expect(state.lastSeq == 1)
        #expect(state.status == .idle)
    }
    @Test func anUnknownEventKeepsItsPlaceAcrossHistoryPagesWithoutBecomingAReadReceipt() {
        let older = chat(.idle, ev(1, item("before", text: "one")))
        var state = chat(.idle, ev(2, .unknown("session.changed")), ev(3, item("after", text: "two")))
        state.prepend(older)
        state.apply(ev(4, .unknown("session.moved")))
        state.apply(ev(4, .unknown("session.moved")))
        state.apply(ended(5, TurnResult(inputTokens: 3)))
        #expect(state.order == ["before", "after"])
        #expect(state.turnResults["after"]?.inputTokens == 3)
        let rows = TranscriptRows.rows(of: state)
        #expect(rows.map(\.id) == ["before", "server-event-2", "after", "after#foot", "server-event-4"])
    }

}

@Suite struct RequestEvents {
    private func request(_ id: String, _ state: RequestState = .pending) -> Request {
        Request(id: id, sessionId: "s1", kind: .permission, title: "Run", state: state)
    }

    private func about(_ seq: Int, _ type: EventType, _ request: Request?) -> Event {
        var event = ev(seq, type)
        event.request = request
        return event
    }

    @Test func addsAndRemovesRequests() {
        var state = chat(.running, about(1, .requestOpened, request("r1")))
        #expect(Array(state.requests.keys) == ["r1"])
        state.apply(about(2, .requestResolved, request("r1", .resolved)))
        #expect(state.requests.isEmpty)
    }

    @Test func toleratesRequestEventsWithoutPayloads() {
        let state = chat(.running, about(1, .requestOpened, nil), about(2, .requestResolved, nil))
        #expect(state.requests.isEmpty)
    }

    @Test func resolvingARequestNeverOpenedChangesNothing() {
        let state = chat(.running, about(1, .requestResolved, request("ghost", .resolved)))
        #expect(state.requests.isEmpty)
    }
}

@Suite struct FailedTurns {
    @Test func writesAFailedTurnIntoTheTranscriptAndRemembersItFailed() throws {
        var state = chat(
            .detached, ev(1, .turnStarted), ev(2, user("u1")),
            ended(3, TurnResult(isError: true, error: "API Error: overloaded")))
        #expect(state.lastTurnFailed)
        let written = try #require(state.order.last.flatMap { state.items[$0] })
        #expect(written.kind == .error)
        #expect(written.status == .failed)
        #expect(written.name == ChatState.turnFailed)
        #expect(written.text == "API Error: overloaded")
        #expect(written.sessionId == "s1")
        state.apply(ev(4, .turnStarted))
        #expect(!state.lastTurnFailed)
    }

    @Test func doesNotCallATurnTheOwnerStoppedFailed() {
        let state = chat(
            .detached, ev(1, user("u1")), ended(2, TurnResult(isError: true, error: "interrupted", stopped: true)))
        #expect(!state.lastTurnFailed)
        #expect(state.order == ["u1"])
        #expect(state.turnResults["u1"]?.stopped == true)
    }

    @Test func keepsACutOffTurnOnRecordAndDoesNotCallItFinishedOrFailed() {
        let state = chat(.running, ev(1, user("u1")), ended(2, TurnResult(interruptionReason: .crashed)))
        #expect(state.status == .interrupted)
        #expect(!state.lastTurnFailed)
        #expect(state.order == ["u1"])
        #expect(state.turnResults["u1"]?.interruptionReason == .crashed)
    }

    @Test func fallsBackToTheResultTextThenToAPlainSentence() {
        var state = chat(.detached, ended(1, TurnResult(text: "Prompt is too long", isError: true)))
        #expect(state.items[state.order[0]]?.text == "Prompt is too long")
        state.apply(ev(2, user("u2")))
        state.apply(ended(3, TurnResult(isError: true, error: "  ")))
        #expect(state.order.last.flatMap { state.items[$0] }?.text == "The turn ended with an error.")
    }

    @Test func doesNotRepeatAnErrorTheAgentAlreadyReportedInThisTurn() {
        let state = chat(
            .detached, ev(1, user("u1")), ev(2, item("e1", kind: .error, status: .failed, text: "boom")),
            ended(3, TurnResult(isError: true, error: "boom")))
        #expect(state.order == ["u1", "e1"])
        #expect(state.lastTurnFailed)
    }

    @Test func reportsAnErrorFromAnEarlierTurnAgainInANewOne() {
        let state = chat(
            .detached, ev(1, item("e1", kind: .error, status: .failed, text: "boom")), ev(2, user("u1")),
            ended(3, TurnResult(isError: true, error: "again")))
        #expect(state.order.count == 3)
    }

    @Test func leavesSuccessfulAndInterruptedTurnsAlone() {
        var state = chat(.detached, ended(1, TurnResult(text: "ok")))
        #expect(state.order.isEmpty)
        #expect(!state.lastTurnFailed)
        state.apply(ended(2, TurnResult(interruptionReason: .crashed, isError: true, error: "x")))
        #expect(state.order.isEmpty)
        #expect(!state.lastTurnFailed)
        state.apply(ended(3))
        #expect(!state.lastTurnFailed)
    }

    @Test func isIdempotentOnReplayAndWorksInsideABatch() {
        let events = [
            ev(1, user("u1")), ended(2, TurnResult(isError: true, error: "boom")), ev(3, item("a2", text: "later")),
        ]
        var once = ChatState()
        once.apply(events)
        #expect(once.order.count == 3)
        #expect(once.items[once.order[1]]?.kind == .error)
        var twice = once
        twice.apply(events)
        #expect(twice == once)
    }
}

@Suite struct TurnResults {
    @Test func keepsEachTurnResultUnderTheLastItemTheTurnShows() {
        let first = TurnResult(costUsd: 0.01, inputTokens: 10, outputTokens: 5)
        let second = TurnResult(inputTokens: 20)
        var state = ChatState()
        state.apply([
            ev(1, item("u1", kind: .userMessage)), ev(2, item("a1")),
            ev(3, item("child", kind: .toolCall, parent: "a1")), ended(4, first),
            ev(5, item("u2", kind: .userMessage)), ev(6, item("a2")),
            ev(7, item("blank", status: .completed, text: "")), ended(8, second),
        ])
        #expect(state.turnResults == ["a1": first, "a2": second])
        #expect(state.result == second)
    }

    @Test func aChildWhoseParentIsNotLoadedCountsAsTopLevel() {
        var state = ChatState()
        state.apply([ev(1, item("orphan", kind: .toolCall, parent: "gone")), ended(2, TurnResult(inputTokens: 1))])
        #expect(state.turnResults.keys.sorted() == ["orphan"])
    }

    @Test func putsAFailedTurnResultOnItsErrorLine() {
        var state = ChatState()
        state.apply([
            ev(1, item("u1", kind: .userMessage)), ended(2, TurnResult(isError: true, error: "boom", inputTokens: 3)),
        ])
        #expect(state.turnResults[state.order[1]]?.inputTokens == 3)
    }

    @Test func keepsNothingForATurnWithoutAResultOrWithoutItems() {
        var state = chat(.detached, ended(1, TurnResult(inputTokens: 1)))
        #expect(state.turnResults.isEmpty)
        state.apply(ev(2, item("a")))
        state.apply(ended(3))
        #expect(state.turnResults.isEmpty)
    }
}

@Suite struct Batches {
    @Test func aStreamingBatchTouchesOnlyItsItem() {
        var state = ChatState()
        state.apply((1...5000).map { ev($0, item("i\($0)", text: "")) })
        let before = state
        state.apply((1...200).map { delta(5000 + $0, "i5000", "x") })
        #expect(state.items["i5000"]?.text == String(repeating: "x", count: 200))
        #expect(before.items["i5000"]?.text == "")
        #expect(state.items["i1"] == before.items["i1"])
        #expect(state.order == before.order)
        #expect(state.lastSeq == 5200)
    }

    @Test func aBatchIsTheSameAsItsEventsOneByOne() {
        var opened = ev(5, .requestOpened)
        opened.request = Request(id: "r", sessionId: "s1", kind: .permission, title: "Run", state: .pending)
        var resolved = ev(6, .requestResolved)
        resolved.request = opened.request
        var counted = ev(7, .usage)
        counted.usage = Usage(totalTokens: 42)
        let events = [
            ev(1, item("a", text: "")), delta(2, "a", "one"), delta(2, "a", "duplicate"),
            delta(3, "missing", "ignored"), ev(4, .turnStarted), opened, resolved, counted,
            ev(8, item("a", status: .completed, text: "final")), ended(9, TurnResult(text: "done")),
        ]
        var batched = ChatState()
        batched.apply(events)
        var stepped = ChatState()
        for event in events { stepped.apply(event) }
        #expect(batched == stepped)
        #expect(batched.order == ["a"])
        #expect(batched.items["a"]?.text == "final")
        var again = batched
        again.apply(events)
        #expect(again == batched)
        again.apply([])
        #expect(again == batched)
    }
}

@Suite struct BlankItems {
    private func hook(status: ItemStatus = .completed, text: String? = nil, outcome: HookOutcome? = .success) -> Item {
        Item(id: "h", sessionId: "s1", kind: .hook, status: status, text: text, name: "PreToolUse", outcome: outcome)
    }

    @Test func hidesAFinishedAssistantMessageWithoutText() {
        #expect(item("m", status: .completed, text: " ").isBlank)
        #expect(!item("m", status: .streaming).isBlank)
        #expect(!item("m", status: .completed, text: "hi").isBlank)
    }

    @Test func hidesFinishedReasoningWithoutTextButNotWhileItStreams() {
        #expect(item("r", kind: .reasoning, status: .completed, text: "").isBlank)
        #expect(item("r", kind: .reasoning, status: .completed).isBlank)
        #expect(!item("r", kind: .reasoning, status: .streaming).isBlank)
        #expect(!item("r", kind: .reasoning, status: .completed, text: "why").isBlank)
    }

    @Test func hidesAHookThatHadNothingToSayRunningOrDone() {
        #expect(hook().isBlank)
        #expect(hook(text: "\n").isBlank)
        #expect(hook(status: .streaming, outcome: nil).isBlank)
        #expect(hook(status: .stopped, outcome: nil).isBlank)
    }

    @Test func keepsAHookThatSaidSomethingBlockedTheAgentOrFailed() {
        #expect(!hook(text: "context added").isBlank)
        #expect(!hook(outcome: .blocked).isBlank)
        #expect(!hook(status: .failed, outcome: .error).isBlank)
        #expect(!hook(status: .failed, outcome: nil).isBlank)
    }

    @Test func otherKindsAreNeverBlank() {
        #expect(!item("t", kind: .toolCall, status: .completed).isBlank)
        #expect(!item("u", kind: .userMessage, status: .completed, text: "").isBlank)
    }
}
