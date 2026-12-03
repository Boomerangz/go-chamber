import ChamberCore
import ChamberWire
import Foundation
import Testing

@testable import ChamberVM

/// Answers for the quotas as the server would, or refuses.
@MainActor
final class ScriptedQuotas: QuotaSource {
    var listed: [QuotaSnapshot] = []
    /// Fails the listing with these words.
    var failure: String?
    /// The agents that refuse to report, and why.
    var refusals: [AgentKind: String] = [:]
    /// What an agent reports when asked: it is in the list from then on.
    var reports: [AgentKind: QuotaSnapshot] = [:]
    private(set) var asked: [AgentKind] = []
    private(set) var listings = 0
    /// Holds the next answer until the test lets it go.
    var holdNext = false
    private var held: [CheckedContinuation<Void, Never>] = []

    func release() {
        for one in held { one.resume() }
        held = []
    }

    private func pause() async {
        guard holdNext else { return }
        holdNext = false
        await withCheckedContinuation { held.append($0) }
    }

    func quotas() async throws -> [QuotaSnapshot] {
        listings += 1
        let answer = listed
        let failure = failure
        await pause()
        if let failure { throw FakeServer.Failure(text: failure) }
        return answer
    }

    func refreshQuota(of agent: AgentKind) async throws -> QuotaSnapshot {
        asked.append(agent)
        await pause()
        if let refusal = refusals[agent] { throw FakeServer.Failure(text: refusal) }
        let report = reports[agent] ?? QuotaSnapshot(agent: agent)
        listed = Quotas.merged(listed, with: report)
        return report
    }
}

private func quota(_ agent: AgentKind, _ used: Double, plan: String? = nil) -> QuotaSnapshot {
    QuotaSnapshot(agent: agent, windows: [QuotaWindow(name: "five_hour", usedPct: used)], plan: plan)
}

private func report(_ snapshot: QuotaSnapshot) -> Event {
    Event(seq: 1, sessionId: "s1", type: .quota, quota: snapshot)
}

@MainActor @Suite struct TheQuotasKeptCurrent {
    let source = ScriptedQuotas()
    let model: QuotasModel

    init() {
        model = QuotasModel(source: source)
    }

    @Test func theyAreLoadedWhenAskedFor() async throws {
        #expect(model.status == .idle)
        #expect(model.snapshots.isEmpty)
        #expect(!model.isOpen)
        source.listed = [quota(.claude, 40), quota(.codex, 25, plan: "plus")]
        source.holdNext = true
        let loading = Task { await model.load() }
        try await eventually("the list is asked for") { source.listings == 1 }
        #expect(model.status == .loading)
        source.release()
        await loading.value
        #expect(model.status == .ready)
        #expect(model.snapshots == source.listed)
        #expect(model.loadFailure == nil)
        #expect(!model.isDown)

        let now = Date(timeIntervalSince1970: 1_790_000_000)
        #expect(model.briefs(now: now).map(\.percent) == ["40%", "25%"])
        #expect(model.cards(now: now).map(\.plan) == [nil, "plus"])
    }

    @Test func aLoadThatFailsSaysWhyUntilOneSucceeds() async throws {
        source.failure = "timed out"
        await model.load()
        #expect(model.status == .failed("timed out"))
        #expect(model.loadFailure == "Couldn't load quotas: timed out")
        #expect(model.isDown)

        source.failure = nil
        source.listed = [quota(.claude, 1)]
        source.holdNext = true
        let loading = Task { await model.load() }
        try await eventually("asked again") { source.listings == 2 }
        #expect(model.status == .loading)
        source.release()
        await loading.value
        #expect(model.status == .ready)
        #expect(!model.isDown)
    }

    @Test func whatIsShownStaysWhenALaterLoadFails() async {
        source.listed = [quota(.claude, 40)]
        await model.load()
        source.failure = "timed out"
        await model.load()
        #expect(model.status == .ready)
        #expect(model.snapshots == [quota(.claude, 40)])
    }

    @Test func aReportOnTheSocketTakesItsAgentsPlace() async {
        source.listed = [quota(.claude, 40, plan: "max"), quota(.codex, 25)]
        await model.load()
        model.hear(report(quota(.claude, 55)))
        #expect(model.snapshots == [quota(.claude, 55, plan: "max"), quota(.codex, 25)])
        // Other events are not about quotas.
        model.hear(Event(seq: 2, sessionId: "s1", type: .turnEnded, quota: quota(.claude, 99)))
        model.hear(Event(seq: 3, sessionId: "s1", type: .quota))
        #expect(model.snapshots.first == quota(.claude, 55, plan: "max"))
    }

    @Test func aReportHeardBeforeAnyLoadIsShown() {
        model.hear(report(quota(.codex, 25)))
        #expect(model.status == .idle)
        #expect(model.snapshots == [quota(.codex, 25)])
        #expect(!model.isDown)
    }

    /// What the socket says while a load is under way is newer than the
    /// answer.
    @Test func aReportHeardDuringALoadOutlivesItsAnswer() async throws {
        source.listed = [quota(.claude, 40)]
        source.holdNext = true
        let loading = Task { await model.load() }
        try await eventually("the list is asked for") { source.listings == 1 }
        model.hear(report(quota(.claude, 70)))
        source.release()
        await loading.value
        #expect(model.snapshots == [quota(.claude, 70)])
    }

    @Test func anAnswerOvertakenByALaterLoadIsDropped() async throws {
        source.listed = [quota(.claude, 40)]
        source.holdNext = true
        let first = Task { await model.load() }
        try await eventually("the list is asked for") { source.listings == 1 }
        source.listed = [quota(.claude, 80)]
        await model.load()
        #expect(model.snapshots == [quota(.claude, 80)])
        source.release()
        await first.value
        #expect(model.snapshots == [quota(.claude, 80)])

        // A failure overtaken says nothing either.
        source.failure = "late"
        source.holdNext = true
        let late = Task { await model.load() }
        try await eventually("asked a third time") { source.listings == 3 }
        source.failure = nil
        await model.load()
        source.release()
        await late.value
        #expect(model.status == .ready)
    }

    @Test func theAgentsAreAskedForFreshNumbers() async throws {
        await model.load()
        #expect(model.snapshots.isEmpty)
        source.reports[.codex] = quota(.codex, 25, plan: "plus")
        source.refusals[.claude] = "claude has no numbers"
        source.holdNext = true
        let asking = Task { await model.refresh([.claude, .codex]) }
        try await eventually("an agent is asked") { !source.asked.isEmpty }
        #expect(model.refreshing == [.claude, .codex])
        // One asking at a time for each.
        await model.refresh([.codex])
        await model.refresh([])
        source.release()
        await asking.value
        #expect(Set(source.asked) == [.claude, .codex])
        #expect(source.asked.count == 2)
        #expect(model.refreshing.isEmpty)
        // One of them answered: nothing failed, and the list is read anew.
        #expect(model.refusal == nil)
        #expect(model.snapshots == [quota(.codex, 25, plan: "plus")])
    }

    @Test func anAskingFailsOnlyWhenEveryAgentRefused() async {
        await model.load()
        let listings = source.listings
        source.refusals = [.claude: "unsupported", .codex: "codex is offline"]
        await model.refresh([.claude, .codex])
        #expect(model.refusal == "unsupported")
        #expect(source.listings == listings)
        await model.refresh([.codex])
        #expect(model.refusal == "codex is offline")

        // It is forgotten once an asking succeeds.
        source.refusals = [:]
        await model.refresh([.codex])
        #expect(model.refusal == nil)
        #expect(source.listings == listings + 1)
    }

    @Test func aServerWithoutQuotasHasNoneAndRefusesToAsk() async {
        let none = QuotasModel(source: NoQuotas())
        await none.load()
        #expect(none.status == .ready)
        #expect(none.snapshots.isEmpty)
        await none.refresh([.claude])
        #expect(none.refusal == "quotas are not supported")
    }
}
