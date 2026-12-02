import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

// Ported from web/src/lib/{visits,status,waiting,stable-order}.test.ts and
// the pinned-section cases of SessionList.test.tsx.

private func time(_ iso: String?) -> Date? {
    iso.flatMap { ISO8601DateFormatter().date(from: $0) }
}

private func s(
    _ id: String, status: SessionStatus = .idle, cwd: String = "/p", at: String? = nil, endedAt: String? = nil,
    seenAt: String? = nil, pinned: Bool? = nil, parentId: String? = nil
) -> SessionSnapshot {
    SessionSnapshot(
        pinned: pinned, id: id, agent: .claude, cwd: cwd, parentId: parentId, status: status, activeAt: time(at),
        seen: seenAt.map { Seen(at: time($0)) }, endedAt: time(endedAt))
}

@Suite struct Unseen {
    @Test func marksNothingForASessionWhoseTurnNeverEnded() {
        #expect(!SessionList.isUnseen(s("a", at: "2026-09-25T10:00:00Z")))
    }

    @Test func marksATurnThatEndedAfterTheOwnerLastLooked() {
        #expect(SessionList.isUnseen(s("a", endedAt: "2026-09-25T10:05:00Z")))
        #expect(SessionList.isUnseen(s("a", endedAt: "2026-09-25T10:05:00Z", seenAt: "2026-09-25T10:00:00Z")))
        #expect(!SessionList.isUnseen(s("a", endedAt: "2026-09-25T10:05:00Z", seenAt: "2026-09-25T10:05:00Z")))
    }

    @Test func waitsForARunningTurnToEndBeforeMarkingIt() {
        #expect(!SessionList.isUnseen(s("a", status: .running, endedAt: "2026-09-25T10:05:00Z")))
    }

    @Test func countsTheUnseenSessionsExceptTheOpenOne() {
        let ended = "2026-09-25T10:05:00Z"
        let sessions = [s("a", endedAt: ended), s("b", endedAt: ended), s("c")]
        #expect(SessionList.unseenCount(sessions, activeID: "b") == 1)
        #expect(SessionList.unseenCount(sessions, activeID: nil) == 2)
    }
}

@Suite struct Statuses {
    func shown(
        _ status: SessionStatus = .idle, started: Bool = true, waiting: Int = 0, failed: Bool = false,
        finished: Bool = false, owed: Bool = false
    ) -> ShownStatus {
        ShownStatus(
            status: status, started: started, waiting: waiting, failed: failed, finished: finished, owed: owed)
    }

    @Test func putsARequestWaitingForTheOwnerBeforeARunningTurn() {
        #expect(shown(.running, waiting: 1) == .waiting)
        #expect(ShownStatus.waiting.word == "waiting for you")
    }

    @Test func showsARunningOrInterruptedTurnAsItIs() {
        #expect(shown(.running) == .running)
        #expect(shown(.interrupted, failed: true) == .interrupted)
    }

    @Test func saysTheLastTurnFailedRatherThanIdleAndFlashesDoneForAFinish() {
        #expect(shown(failed: true) == .failed)
        #expect(shown(.detached, failed: true) == .failed)
        #expect(shown(finished: true) == .done)
        #expect(shown() == .idle)
    }

    @Test func callsASessionNeverStartedIdleNotDetached() {
        #expect(shown(.detached, started: false) == .idle)
        #expect(shown(.detached) == .detached)
        #expect(ShownStatus.detached.word == "detached")
    }

    @Test func aStatusFromANewerServerIsShownByItsName() {
        #expect(shown(.unknown("paused")) == .other("paused"))
        #expect(ShownStatus.other("paused").word == "paused")
    }

    @Test func aTurnCutOffWhileItWaitedForTheOwnerStillWaits() {
        var owed = s("a", status: .interrupted)
        owed.interruption = Interruption(withRequest: true)
        #expect(owed.owesAnswer)
        var crashed = s("a", status: .interrupted)
        crashed.interruption = Interruption()
        #expect(!crashed.owesAnswer)
        // Continued: the mark belongs to the old turn.
        owed.status = .running
        #expect(!owed.owesAnswer)
        #expect(shown(.interrupted, owed: true) == .waiting)
    }

    @Test func aSessionShowsItsOwnFacts() {
        var started = s("a", status: .detached)
        started.nativeId = "native"
        #expect(ShownStatus(of: started, waiting: 0) == .detached)
        #expect(ShownStatus(of: s("a", status: .detached), waiting: 0) == .idle)
        #expect(ShownStatus(of: s("a", status: .running), waiting: 2) == .waiting)
    }
}

@Suite struct StableOrders {
    @Test func keepsKnownKeysInPlaceAndPutsNewOnesOnTop() {
        var order = StableOrder()
        #expect(order.arrange(["b", "a"]) == ["b", "a"])
        // Activity moved a above b: the order the owner knows stays.
        #expect(order.arrange(["a", "b"]) == ["b", "a"])
        #expect(order.arrange(["a", "c", "b"]) == ["c", "b", "a"])
    }

    @Test func aKeyThatWentAwayComesBackToItsPlace() {
        var order = StableOrder()
        _ = order.arrange(["a", "b", "c"])
        #expect(order.arrange(["a", "c"]) == ["a", "c"])
        #expect(order.arrange(["c", "b", "a"]) == ["a", "b", "c"])
    }

    @Test func arrangesItemsByTheirKeys() {
        var order = StableOrder()
        _ = order.arrange(["x", "y"])
        #expect(order.arrange([(1, "y"), (2, "x")], by: \.1).map(\.0) == [2, 1])
    }
}

@Suite struct PinnedSection {
    let sessions = [
        s("plain", cwd: "/p/alpha", at: "2026-09-20T10:00:00Z"),
        s("pin", cwd: "/p/alpha", at: "2026-09-24T10:00:00Z", pinned: true),
        s("kid", status: .running, cwd: "/p/alpha", at: "2026-09-24T11:00:00Z", parentId: "pin"),
        s("solo", cwd: "/p/beta", at: "2026-09-25T10:00:00Z", pinned: true),
    ]

    @Test func pinnedSessionsLeaveTheirProjectsAndKeepTheirChildren() {
        let sidebar = Sidebar(groups: SessionList.groups(sessions))
        #expect(sidebar.pinned.map(\.session.id) == ["solo", "pin"])
        #expect(sidebar.pinned[1].children.map(\.session.id) == ["kid"])
        #expect(sidebar.projects.map(\.cwd) == ["/p/alpha"])
        #expect(sidebar.projects[0].nodes.map(\.session.id) == ["plain"])
        #expect(sidebar.projects[0].count == 1)
    }

    @Test func aPinnedSessionDoesNotMakeItsProjectLookBusy() {
        let sidebar = Sidebar(groups: SessionList.groups(sessions))
        #expect(!sidebar.projects[0].running)
    }

    @Test func unpinningMovesASessionBack() {
        var unpinned = sessions
        unpinned[3].pinned = nil
        let sidebar = Sidebar(groups: SessionList.groups(unpinned))
        #expect(sidebar.pinned.map(\.session.id) == ["pin"])
        #expect(sidebar.projects.map(\.cwd) == ["/p/beta", "/p/alpha"])
    }

    @Test func sessionsWithSomethingWaitingComeFirstInTheirProject() {
        let quiet = [
            s("new", at: "2026-09-25T10:00:00Z"), s("mid", at: "2026-09-24T10:00:00Z"),
            s("old", at: "2026-09-20T10:00:00Z"),
        ]
        let sidebar = Sidebar(groups: SessionList.groups(quiet)) { $0.id == "old" ? 1 : 0 }
        #expect(sidebar.projects[0].nodes.map(\.session.id) == ["old", "new", "mid"])
    }
}

@Suite struct Backoffs {
    @Test func doublesFromOneSecondToHalfAMinuteAndStartsOverOnSuccess() {
        var backoff = Backoff()
        let delays = (0..<7).map { _ in backoff.next() }
        #expect(delays == [1, 2, 4, 8, 16, 30, 30].map { Duration.seconds($0) })
        backoff.reset()
        #expect(backoff.next() == .seconds(1))
    }
}
