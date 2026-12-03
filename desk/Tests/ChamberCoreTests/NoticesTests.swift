import ChamberWire
import Testing

@testable import ChamberCore

private let titled = SessionSnapshot(
    id: "s1", agent: .claude, cwd: "/p/alpha", status: .running, title: "Fix the build")

private func opened(_ id: RequestID = "r1", title: String? = "Run make check?", prompt: String? = nil) -> Event {
    Event(
        seq: 1, sessionId: "s1", type: .requestOpened,
        request: Request(id: id, sessionId: "s1", kind: .permission, title: title, prompt: prompt, state: .pending))
}

private func resolved(_ id: RequestID = "r1") -> Event {
    Event(
        seq: 2, sessionId: "s1", type: .requestResolved,
        request: Request(id: id, sessionId: "s1", kind: .permission, state: .unknown("resolved")))
}

private func ended(_ result: TurnResult? = TurnResult(text: "All green.")) -> Event {
    Event(seq: 3, sessionId: "s1", type: .turnEnded, result: result)
}

@Suite struct WhatTheOwnerIsToldOutsideTheWindow {
    @Test func aRequestCallsTheOwner() {
        var notices = Notices()
        let move = notices.move(for: opened(), in: titled, watching: false)
        #expect(
            move
                == .show(
                    Notice(title: "Fix the build needs you", body: "Run make check?", session: "s1", tag: "request-r1")
                ))
    }

    @Test func aRequestWithoutATitleIsToldByItsPrompt() {
        var notices = Notices()
        let move = notices.move(for: opened(title: "", prompt: "  Which branch?  "), in: titled, watching: false)
        #expect(move?.notice?.body == "Which branch?")
        let bare = notices.move(for: opened("r2", title: nil, prompt: nil), in: titled, watching: false)
        #expect(bare?.notice?.body == "")
    }

    @Test func aFinishedTurnIsToldWithWhatTheAgentSaid() {
        var notices = Notices()
        let move = notices.move(for: ended(), in: titled, watching: false)
        #expect(
            move == .show(Notice(title: "Fix the build finished", body: "All green.", session: "s1", tag: "turn-s1")))
        let silent = notices.move(for: ended(nil), in: titled, watching: false)
        #expect(silent?.notice?.body == "")
    }

    @Test func whatTheOwnerWatchesNeedsNoWord() {
        var notices = Notices()
        #expect(notices.move(for: opened(), in: titled, watching: true) == nil)
        #expect(notices.move(for: ended(), in: titled, watching: true) == nil)
        // Nothing was shown for the request, so nothing is taken back.
        #expect(notices.move(for: resolved(), in: titled, watching: false) == nil)
    }

    @Test func anAnsweredRequestTakesItsWordBack() {
        var notices = Notices()
        _ = notices.move(for: opened(), in: titled, watching: false)
        // Answered here or on another device, watched or not.
        #expect(notices.move(for: resolved(), in: titled, watching: true) == .withdraw(tag: "request-r1"))
        // Only once.
        #expect(notices.move(for: resolved(), in: titled, watching: false) == nil)
        #expect(notices.move(for: resolved("never-asked"), in: titled, watching: false) == nil)
    }

    @Test func aSessionWithoutATitleGoesByItsAgent() {
        var notices = Notices()
        let codex = SessionSnapshot(id: "s1", agent: .codex, cwd: "/p/alpha", status: .idle)
        #expect(notices.move(for: ended(), in: codex, watching: false)?.notice?.title == "Codex session finished")
        // A session the list has not heard of yet.
        #expect(notices.move(for: ended(), in: nil, watching: false)?.notice?.title == "Session finished")
    }

    @Test func subagentsReportToTheirParentsTurn() {
        var notices = Notices()
        var child = titled
        child.parentId = "parent"
        #expect(notices.move(for: opened(), in: child, watching: false) == nil)
        #expect(notices.move(for: ended(), in: child, watching: false) == nil)
        #expect(notices.move(for: resolved(), in: child, watching: false) == nil)
    }

    @Test func aTurnThatBrokeSaysHow() {
        var notices = Notices()
        let failed = notices.move(
            for: ended(TurnResult(text: "partial", isError: true, error: "rate limited")), in: titled, watching: false)
        #expect(failed?.notice?.title == "Fix the build failed")
        #expect(failed?.notice?.body == "rate limited")

        let crashed = notices.move(
            for: ended(TurnResult(interruptionReason: .crashed, text: "partial")), in: titled, watching: false)
        #expect(crashed?.notice?.title == "Fix the build was interrupted")
        #expect(crashed?.notice?.body == "the agent exited")

        // A crash that left an error says the error.
        let both = notices.move(
            for: ended(TurnResult(interruptionReason: .crashed, isError: true, error: "exit 137")), in: titled,
            watching: false)
        #expect(both?.notice?.title == "Fix the build failed")
        #expect(both?.notice?.body == "exit 137")
    }

    @Test func aRestartOfTheServerIsNoNews() {
        var notices = Notices()
        let restarted = ended(TurnResult(interruptionReason: .serverRestart, text: "partial"))
        #expect(notices.move(for: restarted, in: titled, watching: false) == nil)
    }

    @Test func aLongAnswerIsCutShort() {
        var notices = Notices()
        let long = String(repeating: "я", count: 200)
        let body = notices.move(for: ended(TurnResult(text: "  \(long)\n")), in: titled, watching: false)?.notice?.body
        #expect(body == String(repeating: "я", count: 140) + "…")
        let exact = String(repeating: "a", count: 140)
        #expect(notices.move(for: ended(TurnResult(text: exact)), in: titled, watching: false)?.notice?.body == exact)
    }

    @Test func otherEventsAreNoNews() {
        var notices = Notices()
        let started = Event(seq: 1, sessionId: "s1", type: .turnStarted)
        #expect(notices.move(for: started, in: titled, watching: false) == nil)
        // A request event that lost its request says nothing.
        let empty = Event(seq: 2, sessionId: "s1", type: .requestOpened)
        #expect(notices.move(for: empty, in: titled, watching: false) == nil)
        let gone = Event(seq: 3, sessionId: "s1", type: .requestResolved)
        #expect(notices.move(for: gone, in: titled, watching: false) == nil)
    }

    @Test func aFinishedTurnIsTaggedByItsSession() {
        #expect(Notices.turnTag(of: "s1") == "turn-s1")
    }
}
