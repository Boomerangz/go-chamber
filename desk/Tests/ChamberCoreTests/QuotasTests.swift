import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

private func at(_ text: String) -> Date {
    ISO8601DateFormatter().date(from: text)!
}

private let noon = at("2026-09-25T12:00:00Z")

@Suite struct TheNameOfAQuotaWindow {
    @Test func aWindowToldByItsLengthIsNamedByIt() {
        #expect(Quotas.windowLabel(QuotaWindow(name: "primary", usedPct: 1, status: "300m")) == "5h window")
        #expect(Quotas.windowLabel(QuotaWindow(name: "secondary", usedPct: 1, status: "10080m")) == "7d window")
        #expect(Quotas.windowLabel(QuotaWindow(name: "primary", usedPct: 1, status: "45m")) == "45m window")
        #expect(Quotas.windowLabel(QuotaWindow(name: "primary", usedPct: 1, status: "90m")) == "90m window")
    }

    @Test func claudesWindowsHaveTheirNames() {
        #expect(Quotas.windowLabel(QuotaWindow(name: "five_hour", usedPct: 1, status: "allowed")) == "5h window")
        #expect(Quotas.windowLabel(QuotaWindow(name: "seven_day", usedPct: 1)) == "7d window")
        #expect(Quotas.windowLabel(QuotaWindow(name: "seven_day_opus", usedPct: 1)) == "7d Opus")
        #expect(Quotas.windowLabel(QuotaWindow(name: "seven_day_sonnet", usedPct: 1)) == "7d Sonnet")
    }

    @Test func anUnknownWindowIsReadAsWords() {
        #expect(Quotas.windowLabel(QuotaWindow(name: "weird_window", usedPct: 1)) == "weird window")
        #expect(Quotas.windowLabel(QuotaWindow(name: "weird_window", usedPct: 1, status: "m")) == "weird window")
    }
}

@Suite struct WhenAQuotaResets {
    @Test func noTimeIsNoWord() {
        #expect(Quotas.resetLabel(nil, now: noon) == nil)
        #expect(Quotas.resetLabel(at("0001-01-01T00:00:00Z"), now: noon) == nil)
        #expect(!Quotas.hasReset(nil, now: noon))
        #expect(!Quotas.hasReset(at("0001-01-01T00:00:00Z"), now: noon))
    }

    @Test func aResetBehindIsToldByItsAge() {
        #expect(Quotas.resetLabel(noon, now: noon) == "reset just now")
        #expect(Quotas.resetLabel(at("2026-09-25T11:59:20Z"), now: noon) == "reset just now")
        #expect(Quotas.resetLabel(at("2026-09-25T11:59:00Z"), now: noon) == "reset 1m ago")
        #expect(Quotas.resetLabel(at("2026-09-25T11:48:00Z"), now: noon) == "reset 12m ago")
        #expect(Quotas.resetLabel(at("2026-09-25T11:00:00Z"), now: noon) == "reset 1h ago")
        #expect(Quotas.resetLabel(at("2026-09-24T12:00:00Z"), now: noon) == "reset 1d ago")
        #expect(Quotas.resetLabel(at("2026-09-09T10:00:00Z"), now: noon) == "reset 16d ago")
    }

    @Test func aResetAheadIsToldByWhatIsLeft() {
        #expect(Quotas.resetLabel(at("2026-09-25T12:00:30Z"), now: noon) == "resets in 1m")
        #expect(Quotas.resetLabel(at("2026-09-25T12:12:30Z"), now: noon) == "resets in 12m")
        #expect(Quotas.resetLabel(at("2026-09-25T14:14:00Z"), now: noon) == "resets in 2h 14m")
        #expect(Quotas.resetLabel(at("2026-09-25T15:00:00Z"), now: noon) == "resets in 3h")
        #expect(Quotas.resetLabel(at("2026-09-28T16:00:00Z"), now: noon) == "resets in 3d 4h")
        #expect(Quotas.resetLabel(at("2026-09-27T12:00:00Z"), now: noon) == "resets in 2d")
    }

    @Test func aWindowHasResetFromItsTimeOn() {
        #expect(Quotas.hasReset(noon, now: noon))
        #expect(Quotas.hasReset(at("2026-09-25T11:00:00Z"), now: noon))
        #expect(!Quotas.hasReset(at("2026-09-25T12:00:01Z"), now: noon))
    }
}

@Suite struct HowFullAQuotaIs {
    @Test func theBarTurnsAtSeventyAndAtNinety() {
        #expect(QuotaLevel(percent: 0) == .low)
        #expect(QuotaLevel(percent: 69.9) == .low)
        #expect(QuotaLevel(percent: 70) == .mid)
        #expect(QuotaLevel(percent: 89.9) == .mid)
        #expect(QuotaLevel(percent: 90) == .high)
        #expect(QuotaLevel(percent: 100) == .high)
    }
}

@Suite struct AnAgentsQuotaInOneLine {
    @Test func theFullestWindowSpeaksForTheAgent() {
        let snapshot = QuotaSnapshot(
            agent: .codex,
            windows: [
                QuotaWindow(name: "primary", usedPct: 25.4, resetsAt: at("2026-09-25T13:20:00Z"), status: "300m"),
                QuotaWindow(name: "secondary", usedPct: 5, status: "10080m"),
            ])
        let brief = Quotas.brief(of: snapshot, now: noon)
        #expect(brief.agent == .codex)
        #expect(brief.name == "Codex")
        #expect(brief.percent == "25%")
        #expect(brief.fill == 25.4 / 100)
        #expect(brief.level == .low)
        #expect(brief.when == "5h · resets in 1h 20m")
        #expect(brief.id == "codex")
    }

    @Test func aWindowWithNoResetTimeIsNamedAlone() {
        let snapshot = QuotaSnapshot(agent: .claude, windows: [QuotaWindow(name: "seven_day_opus", usedPct: 93)])
        let brief = Quotas.brief(of: snapshot, now: noon)
        #expect(brief.percent == "93%")
        #expect(brief.level == .high)
        #expect(brief.when == "7d Opus")
    }

    @Test func ofEquallyFullWindowsTheFirstSpeaks() {
        let snapshot = QuotaSnapshot(
            agent: .claude,
            windows: [QuotaWindow(name: "five_hour", usedPct: 40), QuotaWindow(name: "seven_day", usedPct: 40)])
        #expect(Quotas.brief(of: snapshot, now: noon).when == "5h")
    }

    /// Usage from an expired window cannot describe the new period.
    @Test func aWindowThatHasResetIsPassedOver() {
        let snapshot = QuotaSnapshot(
            agent: .claude,
            windows: [
                QuotaWindow(name: "seven_day", usedPct: 99, resetsAt: at("2026-09-25T11:00:00Z")),
                QuotaWindow(name: "five_hour", usedPct: 12, resetsAt: at("2026-09-25T14:00:00Z")),
            ])
        let brief = Quotas.brief(of: snapshot, now: noon)
        #expect(brief.percent == "12%")
        #expect(brief.when == "5h · resets in 2h")
    }

    @Test func withEveryWindowResetTheNumberIsUnknown() {
        let old = QuotaSnapshot(
            agent: .claude, windows: [QuotaWindow(name: "seven_day", usedPct: 30, resetsAt: at("2026-09-20T12:00:00Z"))]
        )
        for snapshot in [old, QuotaSnapshot(agent: .claude), QuotaSnapshot(agent: .claude, windows: [])] {
            let brief = Quotas.brief(of: snapshot, now: noon)
            #expect(brief.percent == "—")
            #expect(brief.fill == nil)
            #expect(brief.level == .low)
            #expect(brief.when == "awaiting update")
        }
    }

    @Test func aBarIsNeverMoreThanFullOrLessThanEmpty() {
        let over = QuotaSnapshot(agent: .claude, windows: [QuotaWindow(name: "five_hour", usedPct: 140)])
        #expect(Quotas.brief(of: over, now: noon).fill == 1)
        #expect(Quotas.brief(of: over, now: noon).percent == "100%")
        let under = QuotaSnapshot(agent: .claude, windows: [QuotaWindow(name: "five_hour", usedPct: -3)])
        #expect(Quotas.brief(of: under, now: noon).fill == 0)
        #expect(Quotas.brief(of: under, now: noon).percent == "0%")
    }

    @Test func anAgentNotKnownGoesByItsOwnWord() {
        let brief = Quotas.brief(of: QuotaSnapshot(agent: .unknown("gemini")), now: noon)
        #expect(brief.name == "gemini")
        #expect(brief.id == "gemini")
    }
}

@Suite struct AnAgentsQuotaInFull {
    private let utc: Calendar = {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: "UTC")!
        return calendar
    }()

    @Test func everyWindowHasItsLine() {
        let snapshot = QuotaSnapshot(
            agent: .codex,
            windows: [
                QuotaWindow(name: "primary", usedPct: 71.5, resetsAt: at("2026-09-25T13:20:00Z"), status: "300m"),
                QuotaWindow(name: "secondary", usedPct: 5, status: "10080m"),
            ], plan: "plus", updatedAt: at("2026-09-25T11:56:00Z"))
        let card = Quotas.card(of: snapshot, now: noon, calendar: utc)
        #expect(card.agent == .codex)
        #expect(card.id == "codex")
        #expect(card.name == "Codex")
        #expect(card.plan == "plus")
        #expect(card.age == "updated 4m ago")
        #expect(card.refresh == "Refresh Codex quotas")
        #expect(
            card.windows == [
                QuotaWindowLine(
                    id: "primary", label: "5h window", percent: "72%", fill: 71.5 / 100, level: .mid,
                    note: "resets in 1h 20m", stale: false),
                QuotaWindowLine(
                    id: "secondary", label: "7d window", percent: "5%", fill: 5.0 / 100, level: .low, note: nil,
                    stale: false),
            ])
    }

    /// After its reset a window's number is old: it is unknown until fresh
    /// numbers arrive.
    @Test func aWindowThatHasResetAwaitsItsNumbers() {
        let snapshot = QuotaSnapshot(
            agent: .claude, windows: [QuotaWindow(name: "seven_day", usedPct: 30, resetsAt: at("2026-09-09T10:00:00Z"))]
        )
        let card = Quotas.card(of: snapshot, now: noon, calendar: utc)
        #expect(
            card.windows == [
                QuotaWindowLine(
                    id: "seven_day", label: "7d window", percent: "—", fill: nil, level: .low,
                    note: "reset 16d ago · awaiting update", stale: true)
            ])
        #expect(card.plan == nil)
        #expect(card.age == nil)
        #expect(Quotas.staleHelp == "Usage from before the reset; awaiting a new report")
    }

    @Test func anEmptyPlanIsNoPlan() {
        let card = Quotas.card(of: QuotaSnapshot(agent: .claude, plan: ""), now: noon, calendar: utc)
        #expect(card.plan == nil)
        #expect(card.windows.isEmpty)
    }

    @Test func aBarIsClippedWhileItsNumberIsSaidAsReported() {
        let snapshot = QuotaSnapshot(agent: .claude, windows: [QuotaWindow(name: "five_hour", usedPct: 104)])
        let line = Quotas.card(of: snapshot, now: noon, calendar: utc).windows[0]
        #expect(line.percent == "104%")
        #expect(line.fill == 1)
        #expect(line.level == .high)
    }
}

@Suite struct KeepingTheQuotasCurrent {
    @Test func aReportTakesThePlaceOfItsAgents() {
        let old = [
            QuotaSnapshot(agent: .claude, windows: [QuotaWindow(name: "five_hour", usedPct: 1)], plan: "max"),
            QuotaSnapshot(agent: .codex, plan: "plus"),
        ]
        let fresh = QuotaSnapshot(agent: .claude, windows: [QuotaWindow(name: "five_hour", usedPct: 9)])
        let next = Quotas.merged(old, with: fresh)
        #expect(next.map(\.agent) == [.claude, .codex])
        #expect(next[0].windows == [QuotaWindow(name: "five_hour", usedPct: 9)])
        // What the report leaves out stays as it was.
        #expect(next[0].plan == "max")
        #expect(next[1] == old[1])
    }

    @Test func aReportOfANewAgentIsAdded() {
        let old = [QuotaSnapshot(agent: .claude)]
        let next = Quotas.merged(old, with: QuotaSnapshot(agent: .codex, plan: "plus"))
        #expect(next.map(\.agent) == [.claude, .codex])
    }
}
