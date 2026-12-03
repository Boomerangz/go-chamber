import ChamberCore
import ChamberWire
import Foundation
import Testing

@testable import ChamberVM

/// Hears what the server is told of the owner's looks.
@MainActor
final class ScriptedSeen: SeenReporter {
    struct Told: Equatable {
        var session: SessionID
        var item: ItemID?
    }

    private(set) var told: [Told] = []
    /// The next word is not taken.
    var refuseNext = false
    /// What the server knows of the sessions it is told about.
    var known: [SessionID: SessionSnapshot] = [:]

    func markSeen(_ session: SessionID, upTo item: ItemID?) async throws -> SessionSnapshot {
        told.append(Told(session: session, item: item))
        if refuseNext {
            refuseNext = false
            throw FakeServer.Failure(text: "offline")
        }
        var answer = known[session] ?? SessionSnapshot(id: session, agent: .claude, cwd: "/p/alpha", status: .idle)
        answer.seen = Seen(item: item ?? answer.seen?.item, at: Date(timeIntervalSince1970: 1_800_000_000))
        known[session] = answer
        return answer
    }
}

// The cases of the web's lib/visits.test.ts ("reporting a look").
@MainActor @Suite struct TellingOfALook {
    private let seen = ScriptedSeen()
    private let sleep = ManualSleep()
    private let learned = Learned()
    private let visits: Visits

    @MainActor final class Learned {
        var sessions: [SessionSnapshot] = []
    }

    init() {
        let sleep = sleep
        let learned = learned
        visits = Visits(
            reporter: seen, sleep: { await sleep.sleep($0) }, learned: { learned.sessions.append($0) })
    }

    private let five = Date(timeIntervalSince1970: 500)
    private let six = Date(timeIntervalSince1970: 560)

    @Test func theServerIsToldOnceTheOwnerHasSettledTheLatestLookWinning() async throws {
        visits.report("a", item: "i1", endedAt: nil)
        visits.report("a", item: "i2", endedAt: nil)
        visits.report("b", item: nil, endedAt: nil)
        try await eventually("they wait") { sleep.asked.count == 3 }
        #expect(sleep.asked.allSatisfy { $0 == Visits.settle })
        #expect(seen.told.isEmpty)
        sleep.wake()
        try await eventually("told") { seen.told.count == 2 }
        #expect(Set(seen.told.map(\.session)) == ["a", "b"])
        #expect(seen.told.contains(.init(session: "a", item: "i2")))
        #expect(seen.told.contains(.init(session: "b", item: nil)))
        // What the server answered is what the list knows now.
        try await eventually("learned") { learned.sessions.count == 2 }
        #expect(learned.sessions.first { $0.id == "a" }?.seen?.item == "i2")
    }

    @Test func itIsSaidAtOnceWhenTheOwnerLeaves() async throws {
        visits.report("a", item: "i1", endedAt: nil)
        visits.flush("a")
        try await eventually("told") { seen.told == [.init(session: "a", item: "i1")] }
        visits.flush("a")
        // The wait that was cut short tells nothing more.
        sleep.wake()
        for _ in 0..<50 { await Task.yield() }
        #expect(seen.told.count == 1)
    }

    @Test func aLookThatWaitsIsNotStartedOverByTheSameLook() async throws {
        visits.report("a", item: "i1", endedAt: five)
        visits.report("a", item: "i1", endedAt: five)
        try await eventually("it waits") { !sleep.asked.isEmpty }
        for _ in 0..<50 { await Task.yield() }
        #expect(sleep.asked.count == 1)
    }

    @Test func aLookTheServerHasNotEchoedYetIsNotRepeated() async throws {
        visits.report("a", item: "i1", endedAt: five)
        try await eventually("it waits") { sleep.asked.count == 1 }
        sleep.wake()
        try await eventually("told") { seen.told.count == 1 }
        visits.report("a", item: "i1", endedAt: five)
        for _ in 0..<50 { await Task.yield() }
        #expect(sleep.asked.count == 1)
        // A turn that ended since is worth another word.
        visits.report("a", item: "i1", endedAt: six)
        try await eventually("it waits again") { sleep.asked.count == 2 }
        sleep.wake()
        try await eventually("told again") { seen.told.count == 2 }
    }

    @Test func aWordTheServerDidNotTakeIsSaidAgainAtTheNextLook() async throws {
        seen.refuseNext = true
        visits.report("a", item: "i1", endedAt: nil)
        visits.flush("a")
        try await eventually("refused") { seen.told.count == 1 && !seen.refuseNext }
        for _ in 0..<50 { await Task.yield() }
        #expect(learned.sessions.isEmpty)
        visits.report("a", item: "i1", endedAt: nil)
        visits.flush("a")
        try await eventually("told") { seen.told.count == 2 }
        try await eventually("learned") { learned.sessions.count == 1 }
    }

    @Test func aWindowThatTellsNothingSaysSo() async {
        await #expect(throws: KeepingUnavailable.self) { _ = try await NoSeen().markSeen("a", upTo: "i1") }
    }
}
