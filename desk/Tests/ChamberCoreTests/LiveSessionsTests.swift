import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

// The rules of web/src/stores/session.ts (applyIncoming, replaceSession,
// removeSession) and lib/live-list.ts, ported with their cases.

private func s(
    _ id: String, status: SessionStatus = .idle, cwd: String = "/p", parentId: String? = nil, title: String? = nil,
    pinned: Bool? = nil, pinRevision: UInt64? = nil, folderGone: Bool? = nil
) -> SessionSnapshot {
    SessionSnapshot(
        pinned: pinned, pinRevision: pinRevision, id: id, agent: .claude, cwd: cwd, parentId: parentId, status: status,
        title: title, folderGone: folderGone)
}

private func state(_ seq: Int, _ session: SessionSnapshot) -> Event {
    Event(seq: seq, sessionId: session.id, type: .sessionState, session: session)
}

private func request(_ id: String, in session: String) -> Request {
    Request(id: id, sessionId: session, kind: .unknown("permission"), state: .unknown("open"))
}

@Suite struct Snapshots {
    @Test func aSnapshotOfAnUnknownSessionAddsIt() {
        var live = LiveSessions()
        live.apply(state(1, s("a")))
        #expect(live.sessions.map(\.id) == ["a"])
    }

    @Test func aSnapshotReplacesTheWholeSessionSoAClearedFieldGoes() {
        var live = LiveSessions()
        live.finishLoad([s("a", status: .running, title: "Old"), s("b")])
        live.apply(state(1, s("a")))
        #expect(live.sessions == [s("a"), s("b")])
    }

    @Test func aTurnStartCarriesASnapshotToo() {
        var live = LiveSessions()
        live.finishLoad([s("a")])
        live.apply(Event(seq: 1, sessionId: "a", type: .turnStarted, session: s("a", status: .running)))
        #expect(live.sessions[0].status == .running)
    }

    @Test func anEventWithoutASnapshotLeavesTheListAlone() {
        var live = LiveSessions()
        live.finishLoad([s("a", title: "Kept")])
        live.apply(Event(seq: 1, sessionId: "a", type: .sessionTitle, title: "Other"))
        #expect(live.sessions == [s("a", title: "Kept")])
    }

    @Test func aNewerLocalPinOutlivesAnOlderSnapshot() {
        var live = LiveSessions()
        live.finishLoad([s("a", pinned: true, pinRevision: 5)])
        live.apply(state(1, s("a", status: .running, pinRevision: 4)))
        #expect(live.sessions[0].pinned == true)
        #expect(live.sessions[0].pinRevision == 5)
        #expect(live.sessions[0].status == .running)
        live.apply(state(2, s("a", pinRevision: 6)))
        #expect(live.sessions[0].pinned == nil)
        #expect(live.sessions[0].pinRevision == 6)
    }

    @Test func aGoneFolderStaysGoneUntilTheSessionRunsOrMoves() {
        var live = LiveSessions()
        live.finishLoad([s("a", status: .detached, folderGone: true)])
        live.apply(state(1, s("a", status: .detached)))
        #expect(live.sessions[0].folderGone == true)
        live.apply(state(2, s("a", status: .idle)))
        #expect(live.sessions[0].folderGone == nil)

        live.finishLoad([s("b", status: .detached, folderGone: true)])
        live.apply(state(3, s("b", status: .detached, cwd: "/elsewhere")))
        #expect(live.sessions[0].folderGone == nil)
    }
}

@Suite struct ServerAnswers {
    @Test func aSessionTheServerAnsweredWithIsTakenLikeASnapshot() {
        var live = LiveSessions()
        live.finishLoad([s("a", title: "Old"), s("b")])
        live.learn(s("a", title: "New"))
        #expect(live.sessions == [s("a", title: "New"), s("b")])
        // It numbers nothing: the next event is no hole.
        let missed = live.apply(state(7, s("a", title: "Newer")))
        #expect(!missed)
    }

    @Test func anAnswerThatCameWhileTheListWasOnItsWayWinsOverTheList() {
        var live = LiveSessions()
        live.finishLoad([s("a", title: "Old")])
        live.beginLoad()
        live.learn(s("a", title: "New"))
        live.finishLoad([s("a", title: "Old")])
        #expect(live.sessions == [s("a", title: "New")])
    }
}

@Suite struct Removal {
    @Test func aRemovedSessionTakesItsSubagentsAndTheirRequests() {
        var live = LiveSessions()
        live.finishLoad([s("a"), s("kid", parentId: "a"), s("grandkid", parentId: "kid"), s("b")])
        live.loadRequests([request("r1", in: "grandkid"), request("r2", in: "b")])
        live.apply(Event(seq: 9, sessionId: "a", type: .sessionRemoved))
        #expect(live.sessions.map(\.id) == ["b"])
        #expect(live.requests.map(\.id) == ["r2"])
    }

    /// The server answered a delete: the list need not wait for the socket
    /// to say the same.
    @Test func aSessionTheOwnerDeletedGoesAtOnceWithItsSubagents() {
        var live = LiveSessions()
        live.finishLoad([s("a"), s("kid", parentId: "a"), s("b")])
        live.loadRequests([request("r1", in: "kid"), request("r2", in: "b")])
        live.forget("a")
        #expect(live.sessions.map(\.id) == ["b"])
        #expect(live.requests.map(\.id) == ["r2"])
        // The socket's word about it afterwards changes nothing.
        live.apply(Event(seq: 9, sessionId: "a", type: .sessionRemoved))
        #expect(live.sessions.map(\.id) == ["b"])
    }

    @Test func aSnapshotAfterRemovalIsANewSession() {
        var live = LiveSessions()
        live.finishLoad([s("a")])
        live.apply(Event(seq: 9, sessionId: "a", type: .sessionRemoved))
        let missed = live.apply(state(1, s("a")))
        #expect(!missed)
        #expect(live.sessions.map(\.id) == ["a"])
    }
}

@Suite struct Requests {
    @Test func anOpenedRequestWaitsUntilItIsResolved() {
        var live = LiveSessions()
        live.finishLoad([s("a")])
        live.apply(Event(seq: 1, sessionId: "a", type: .requestOpened, request: request("r1", in: "a")))
        live.apply(Event(seq: 2, sessionId: "a", type: .requestOpened, request: request("r1", in: "a")))
        #expect(live.requests.map(\.id) == ["r1"])
        #expect(live.waiting(for: "a") == 1)
        #expect(live.waiting(for: "b") == 0)
        live.apply(Event(seq: 3, sessionId: "a", type: .requestResolved, request: request("r1", in: "a")))
        #expect(live.requests.isEmpty)
    }

    @Test func theSameRequestIDInAnotherSessionIsAnotherRequest() {
        var live = LiveSessions()
        live.loadRequests([request("r1", in: "a"), request("r1", in: "b")])
        live.apply(Event(seq: 1, sessionId: "a", type: .requestResolved, request: request("r1", in: "a")))
        #expect(live.requests.map(\.sessionId) == ["b"])
    }

    @Test func anInterruptedTurnThatAskedStillWaits() {
        var owed = s("a", status: .interrupted)
        owed.interruption = Interruption(withRequest: true)
        var live = LiveSessions()
        live.finishLoad([owed, s("b", status: .interrupted)])
        #expect(live.waiting(for: "a") == 1)
        #expect(live.waiting(for: "b") == 0)
        #expect(live.waitingCount == 1)
        live.loadRequests([request("r1", in: "b"), request("r2", in: "b")])
        #expect(live.waitingCount == 3)
    }
}

@Suite struct Gaps {
    /// Applies a session's events by number and says which reported a hole.
    private func holes(_ live: inout LiveSessions, _ id: String, _ seqs: Int...) -> [Bool] {
        seqs.map { live.apply(state($0, s(id))) }
    }

    @Test func aHoleInASessionsNumbersSaysEventsWereMissed() {
        var live = LiveSessions()
        let missed = holes(&live, "a", 4, 5, 8, 9)
        #expect(missed == [false, false, true, false])
    }

    @Test func numbersArePerSession() {
        var live = LiveSessions()
        let missed = holes(&live, "a", 4) + holes(&live, "b", 40) + holes(&live, "a", 5)
        #expect(missed == [false, false, false])
    }

    @Test func aLateDuplicateIsNotAHole() {
        var live = LiveSessions()
        let missed = holes(&live, "a", 5, 3, 6)
        #expect(missed == [false, false, false])
    }

    @Test func aNewConnectionStartsCountingAfresh() {
        var live = LiveSessions()
        live.apply(state(5, s("a")))
        live.connected()
        let missed = holes(&live, "a", 50)
        #expect(missed == [false])
    }
}

@Suite struct ListReloads {
    @Test func whatArrivedWhileTheListWasOnItsWayWinsOverTheList() {
        var live = LiveSessions()
        live.finishLoad([s("a"), s("gone")])
        live.beginLoad()
        live.apply(state(1, s("a", status: .running)))
        live.apply(state(1, s("fresh")))
        live.apply(Event(seq: 2, sessionId: "gone", type: .sessionRemoved))
        // The answer was written before those events.
        live.finishLoad([s("gone"), s("a"), s("other")])
        #expect(live.sessions == [s("a", status: .running), s("other"), s("fresh")])
    }

    @Test func aListThatArrivesWithNothingInBetweenIsTaken() {
        var live = LiveSessions()
        live.apply(state(1, s("old")))
        live.beginLoad()
        live.finishLoad([s("a")])
        #expect(live.sessions == [s("a")])
        // The overlay ended with the load.
        live.apply(state(2, s("a", status: .running)))
        live.finishLoad([s("a")])
        #expect(live.sessions == [s("a")])
    }
}
