import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

// The sidebar as the lines it prints, top to bottom: the cases of the web's
// SessionList.test.tsx that are about what is listed and in which order.

private func time(_ iso: String) -> Date {
    ISO8601DateFormatter().date(from: iso)!
}

private let now = time("2026-09-25T12:00:00Z")
private let utc: Calendar = {
    var calendar = Calendar(identifier: .gregorian)
    calendar.timeZone = TimeZone(identifier: "UTC")!
    return calendar
}()

private func s(
    _ id: String, status: SessionStatus = .idle, cwd: String = "/p/alpha", at: String? = "2026-09-25T11:00:00Z",
    endedAt: String? = nil, pinned: Bool? = nil, parentId: String? = nil, branch: String? = nil,
    archivedAt: String? = nil
) -> SessionSnapshot {
    SessionSnapshot(
        pinned: pinned, id: id, agent: .claude, cwd: cwd, parentId: parentId, status: status,
        activeAt: at.map(time),
        worktree: branch.map { Worktree(repo: "/p/alpha", path: "/w", branch: $0, base: "main") },
        archivedAt: archivedAt.map(time), endedAt: endedAt.map(time))
}

private func rows(
    _ sessions: [SessionSnapshot], modes: [String: SessionGroup.Mode] = [:], activeID: SessionID? = nil,
    waiting: [SessionID: Int] = [:], archivedOpen: Bool = false
) -> [SidebarRow] {
    let sidebar = Sidebar(groups: SessionList.groups(sessions)) { waiting[$0.id, default: 0] }
    return SidebarRows.rows(
        of: sidebar, modes: modes, activeID: activeID, now: now, calendar: utc,
        archived: SessionList.archived(sessions), archivedOpen: archivedOpen
    ) {
        waiting[$0.id, default: 0]
    }
}

/// A row in a few characters, to compare whole sidebars at a glance.
private func brief(_ rows: [SidebarRow]) -> [String] {
    rows.map { row in
        switch row {
        case .pinnedHeading: "Pinned"
        case .project(let project): "\(project.name)/ (\(project.count))"
        case .bucket(_, let bucket): "— \(bucket.label)"
        case .session(let line): String(repeating: "  ", count: line.depth) + line.id
        case .more(_, let hidden): hidden > 0 ? "Show \(hidden) older" : "Show less"
        case .archivedHeading(let line): "Archived (\(line.count))" + (line.open ? "" : " folded")
        case .note(let note): "(\(note.text))"
        case .messagesHeading: "In messages"
        case .messageHit(let line): "hit \(line.id)"
        }
    }
}

private let seven = (1...7).map { s("s\($0)", at: "2026-09-\(25 - $0)T10:00:00Z") }

@Suite struct Lines {
    @Test func pinnedSessionsComeFirstUnderTheirHeadingWithTheirSubagents() {
        let listed = rows([
            s("plain"), s("pin", pinned: true), s("kid", parentId: "pin"), s("solo", cwd: "/p/beta"),
        ])
        #expect(brief(listed) == ["Pinned", "pin", "  kid", "alpha/ (1)", "plain", "beta/ (1)", "solo"])
    }

    @Test func nothingPinnedNoHeading() {
        #expect(brief(rows([s("a")])) == ["alpha/ (1)", "a"])
        #expect(rows([]).isEmpty)
    }

    @Test func aProjectShowsItsFiveLatestAndOffersTheRest() {
        #expect(brief(rows(seven)) == ["alpha/ (7)", "s1", "s2", "s3", "s4", "s5", "Show 2 older"])
    }

    @Test func aProjectShownWholeIsDividedByAgeAndOffersToFoldBack() {
        let all = rows(seven, modes: ["/p/alpha": .all])
        #expect(
            brief(all) == [
                "alpha/ (7)", "— Yesterday", "s1", "— This week", "s2", "s3", "s4", "s5", "s6", "— This month", "s7",
                "Show less",
            ])
    }

    @Test func aSmallProjectShownWholeNeedsNoDividers() {
        let few = Array(seven.prefix(3))
        #expect(brief(rows(few, modes: ["/p/alpha": .all])) == ["alpha/ (3)", "s1", "s2", "s3"])
    }

    @Test func aFoldedProjectKeepsOnlyItsHeadingAndTheOpenSession() {
        #expect(brief(rows(seven, modes: ["/p/alpha": .collapsed])) == ["alpha/ (7)"])
        #expect(brief(rows(seven, modes: ["/p/alpha": .collapsed], activeID: "s6")) == ["alpha/ (7)", "s6"])
    }

    @Test func theOpenSessionStaysListedBeyondTheLatestFive() {
        #expect(
            brief(rows(seven, activeID: "s7")) == ["alpha/ (7)", "s1", "s2", "s3", "s4", "s5", "s7", "Show 1 older"])
    }

    @Test func everyLineHasItsOwnID() {
        let listed = rows(seven + [s("pin", pinned: true), s("b", cwd: "/p/beta")], modes: ["/p/alpha": .all])
        #expect(Set(listed.map(\.id)).count == listed.count)
    }
}

@Suite struct ProjectLines {
    private func project(_ rows: [SidebarRow]) -> ProjectLine? {
        for case .project(let line) in rows { return line }
        return nil
    }

    @Test func sumsWhatWaitsAndWhatIsNewAcrossItsSessionsAndTheirSubagents() {
        let listed = rows(
            [
                s("a", endedAt: "2026-09-25T11:00:00Z"), s("kid", endedAt: "2026-09-25T11:00:00Z", parentId: "a"),
                s("b", status: .running), s("open", endedAt: "2026-09-25T11:00:00Z"),
            ], activeID: "open", waiting: ["kid": 2, "b": 1])
        let line = project(listed)
        #expect(line?.cwd == "/p/alpha")
        #expect(line?.waiting == 3)
        // The open session is being looked at.
        #expect(line?.unseen == 2)
        #expect(line?.running == true)
        #expect(line?.mode == .recent)
    }

    @Test func aQuietProjectSaysNothing() {
        let line = project(rows([s("a")], modes: ["/p/alpha": .collapsed]))
        #expect(line?.waiting == 0)
        #expect(line?.unseen == 0)
        #expect(line?.running == false)
        #expect(line?.mode == .collapsed)
    }
}

@Suite struct SessionLines {
    private func line(_ id: String, in rows: [SidebarRow]) -> SessionLine? {
        for case .session(let line) in rows where line.id == id { return line }
        return nil
    }

    @Test func aLineSaysWhatItsSessionIsDoingAndWhen() {
        let listed = rows(
            [
                s("run", status: .running, at: "2026-09-25T11:56:00Z"),
                s("ask", at: "2026-09-25T09:00:00Z"),
                s("news", at: "2026-09-24T12:00:00Z", endedAt: "2026-09-24T12:00:00Z"),
            ], waiting: ["ask": 2])
        #expect(line("run", in: listed)?.status == .running)
        #expect(line("run", in: listed)?.age == "4m ago")
        #expect(line("ask", in: listed)?.status == .waiting)
        #expect(line("ask", in: listed)?.waiting == 2)
        #expect(line("ask", in: listed)?.age == "3h ago")
        #expect(line("news", in: listed)?.unseen == true)
        #expect(line("news", in: listed)?.status == .idle)
        #expect(line("run", in: listed)?.unseen == false)
    }

    @Test func theOpenSessionIsMarkedAndIsNeverNews() {
        let listed = rows([s("a", endedAt: "2026-09-25T11:00:00Z")], activeID: "a")
        #expect(line("a", in: listed)?.active == true)
        #expect(line("a", in: listed)?.unseen == false)
    }

    @Test func aWorktreeSessionNamesItsBranchWithoutTheChamberPrefix() {
        let listed = rows([s("w", branch: "chamber/fix-login"), s("own", branch: "feature/x"), s("none")])
        #expect(line("w", in: listed)?.branch == "fix-login")
        #expect(line("own", in: listed)?.branch == "feature/x")
        #expect(line("none", in: listed)?.branch == nil)
    }

    @Test func aLineCarriesItsTitle() {
        var named = s("a")
        named.title = "Fix the login"
        #expect(line("a", in: rows([named]))?.title == "Fix the login")
        #expect(line("a", in: rows([s("a")]))?.title == "New Claude session")
    }
}

// The cases of the web's ArchivedSessions.test.tsx.
@Suite struct PutAway {
    private let listed = [
        s("live"), s("old", archivedAt: "2026-09-20T12:00:00Z"), s("older", archivedAt: "2026-09-01T12:00:00Z"),
        s("kid", parentId: "old"),
    ]

    @Test func withNothingPutAwayThereIsNoSuchSection() {
        #expect(brief(rows([s("live")])) == ["alpha/ (1)", "live"])
    }

    @Test func whatIsPutAwayIsCountedUnderAFoldAtTheFoot() {
        #expect(brief(rows(listed)) == ["alpha/ (1)", "live", "Archived (2) folded"])
    }

    @Test func unfoldedItListsThemLatestPutAwayFirstWithTheirSubagents() {
        #expect(
            brief(rows(listed, archivedOpen: true))
                == ["alpha/ (1)", "live", "Archived (2)", "old", "  kid", "older"])
    }

    @Test func aLineSaysWhenItWasPutAwayAndNothingOfNews() throws {
        let all = rows(
            [s("old", endedAt: "2026-09-25T11:30:00Z", archivedAt: "2026-09-20T12:00:00Z")], archivedOpen: true)
        guard case .session(let line) = try #require(all.last) else {
            Issue.record("not a session")
            return
        }
        #expect(line.archived)
        #expect(line.age == "5d ago")
        #expect(!line.unseen)
    }

    @Test func aLineOfTheListIsNotOnePutAway() throws {
        guard case .session(let line) = try #require(rows([s("live")]).last) else {
            Issue.record("not a session")
            return
        }
        #expect(!line.archived)
    }

    @Test func theFoldCountsWhatWaitsInside() throws {
        let all = rows(listed, waiting: ["old": 1, "kid": 2, "live": 4])
        guard case .archivedHeading(let line) = try #require(all.last) else {
            Issue.record("not the fold")
            return
        }
        #expect(line == ArchivedLine(count: 2, waiting: 3, open: false))
    }

    @Test func theOpenSessionIsMarkedThereToo() throws {
        let all = rows(listed, activeID: "kid", archivedOpen: true)
        let active = all.compactMap { row -> SessionID? in
            if case .session(let line) = row, line.active { line.id } else { nil }
        }
        #expect(active == ["kid"])
    }
}
