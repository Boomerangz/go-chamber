import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

// The sidebar while the owner looks for something: the cases of the web's
// SessionList.test.tsx about its search field.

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
    _ id: String, _ title: String? = nil, cwd: String = "/p/alpha", at: String = "2026-09-25T11:00:00Z",
    pinned: Bool? = nil, parentId: String? = nil, branch: String? = nil, archivedAt: String? = nil
) -> SessionSnapshot {
    SessionSnapshot(
        pinned: pinned, id: id, agent: .claude, cwd: cwd, parentId: parentId, status: .idle, title: title,
        activeAt: time(at),
        worktree: branch.map { Worktree(repo: "/p/alpha", path: cwd, branch: $0, base: "main") },
        archivedAt: archivedAt.map(time))
}

private func hit(_ session: String, _ snippet: String = "a [[word]] here", matches: Int = 1) -> SearchHit {
    SearchHit(sessionId: session, itemId: "i-\(session)", snippet: snippet, matches: matches)
}

/// The sidebar as the model lays it out for a query.
private func rows(
    _ sessions: [SessionSnapshot], query: String, hits: [SearchHit] = [], messages: ListSearch.Messages = .idle,
    modes: [String: SessionGroup.Mode] = [:], activeID: SessionID? = nil, archivedOpen: Bool = false
) -> [SidebarRow] {
    SidebarRows.rows(
        of: Sidebar(groups: SessionList.groups(sessions, query: query)), modes: modes, activeID: activeID, now: now,
        calendar: utc, archived: SessionList.archived(sessions, query: query), archivedOpen: archivedOpen,
        search: ListSearch(query: query, hits: hits, messages: messages), listed: sessions)
}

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
        case .messageHit(let line):
            "hit \(line.id): " + line.snippet.map { $0.match ? "<\($0.text)>" : $0.text }.joined() + " | \(line.meta)"
        }
    }
}

private let shelf = [
    s("plan", "The plan for spring"),
    s("wire", "Wire constants", cwd: "/p/beta", at: "2026-09-25T10:00:00Z"),
    s("fix", "Fix the gate", at: "2026-09-25T09:00:00Z"),
]

@Suite struct TheSessionsLookedFor {
    @Test func nothingLookedForLeavesTheListAsItIs() {
        #expect(SessionList.groups(shelf, query: "") == SessionList.groups(shelf))
        #expect(SessionList.groups(shelf, query: "  ") == SessionList.groups(shelf))
        #expect(!ListSearch(query: " ").isOn)
        #expect(ListSearch(query: " a").isOn)
        #expect(brief(rows(shelf, query: "")) == ["alpha/ (2)", "plan", "fix", "beta/ (1)", "wire"])
    }

    @Test func aNameAFolderAnAgentOrABranchFindsASession() {
        let branched = shelf + [s("tree", "Other", cwd: "/w/x", branch: "chamber/heron")]
        #expect(brief(rows(shelf, query: "PLAN")) == ["alpha/ (1)", "plan"])
        #expect(brief(rows(shelf, query: "beta")) == ["beta/ (1)", "wire"])
        #expect(brief(rows(branched, query: "heron")) == ["alpha/ (1)", "tree"])
        #expect(brief(rows(shelf, query: "claude")) == ["alpha/ (2)", "plan", "fix", "beta/ (1)", "wire"])
    }

    @Test func aSubagentFoundKeepsThoseAboveIt() {
        let family = [
            s("top", "Release"),
            s("kid", "Review", parentId: "top"),
            s("grandkid", "Heron watch", parentId: "kid"),
            s("other", "Review too", parentId: "top"),
            s("alone", "Alone", at: "2026-09-25T09:00:00Z"),
        ]
        #expect(brief(rows(family, query: "heron")) == ["alpha/ (1)", "top", "  kid", "    grandkid"])
    }

    @Test func aSubagentStaysInTheProjectOfItsWorktreeSession() {
        let family = [
            s("top", "Release", cwd: "/w/x", branch: "chamber/x"),
            s("kid", "Heron", cwd: "/w/x", parentId: "top"),
        ]
        #expect(brief(rows(family, query: "heron")) == ["alpha/ (1)", "top", "  kid"])
    }

    @Test func aPinnedSessionFoundStaysUnderPinned() {
        let pinned = shelf + [s("pin", "Planning notes", pinned: true)]
        #expect(brief(rows(pinned, query: "plan")) == ["Pinned", "pin", "alpha/ (1)", "plan"])
    }

    @Test func everyProjectShowsAllItFoundWithNoDividersAndNoFold() {
        let many = (1...8).map { s("s\($0)", "Heron \($0)", at: "2026-09-\(25 - $0)T10:00:00Z") }
        let found = rows(many + shelf, query: "heron", modes: ["/p/alpha": .collapsed])
        #expect(brief(found) == ["alpha/ (8)"] + (1...8).map { "s\($0)" })
        guard case .project(let line) = found[0] else {
            Issue.record("no project heading")
            return
        }
        #expect(line.mode == .all)
    }

    @Test func whatIsPutAwayShowsOnlyItsMatchesUnfolded() {
        let away =
            shelf + [
                s("old", "Old plan", archivedAt: "2026-09-20T10:00:00Z"),
                s("older", "Other", archivedAt: "2026-09-19T10:00:00Z"),
                s("kid", "Planning kid", parentId: "older"),
                s("lost", "Nothing", archivedAt: "2026-09-18T10:00:00Z"),
            ]
        #expect(
            brief(rows(away, query: "plan")) == ["alpha/ (1)", "plan", "Archived (2)", "old", "older", "  kid"])
        // The subagent of a session put away is not listed as if it were not.
        #expect(
            brief(rows(away, query: "kid")) == ["(Only archived sessions match)", "Archived (1)", "older", "  kid"])
    }
}

@Suite struct WhatTheServerFoundInMessages {
    @Test func theHitsOfSessionsNotListedComeUnderAHeading() {
        let found = rows(
            shelf, query: "plan",
            hits: [hit("plan"), hit("wire", "the [[plan]] is [[plan]]ned", matches: 3), hit("fix", "no plan")])
        #expect(
            brief(found) == [
                "alpha/ (1)", "plan", "In messages", "hit wire: the <plan> is <plan>ned | beta · 3 messages",
                "hit fix: no plan | alpha",
            ])
    }

    @Test func aHitTellsItsSessionAndWhetherItIsOpen() throws {
        let found = rows(shelf, query: "heron", hits: [hit("wire"), hit("fix")], activeID: "fix")
        let lines = found.compactMap { row -> MessageHitLine? in
            if case .messageHit(let line) = row { line } else { nil }
        }
        #expect(lines.map(\.title) == ["Wire constants", "Fix the gate"])
        #expect(lines.map(\.active) == [false, true])
        #expect(lines.map(\.folder) == ["beta", "alpha"])
        #expect(lines.map(\.session.id) == ["wire", "fix"])
        #expect(found.map(\.id) == ["messages", "hit:wire", "hit:fix"])
    }

    @Test func aSessionFoundByItsNameIsNotListedTwiceEvenPutAway() {
        let away = shelf + [s("old", "Old plan", archivedAt: "2026-09-20T10:00:00Z")]
        let found = rows(away, query: "plan", hits: [hit("old"), hit("plan")])
        #expect(brief(found) == ["alpha/ (1)", "plan", "Archived (1)", "old"])
    }

    @Test func aSessionListedOnlyForItsSubagentStillShowsItsOwnHit() {
        let family = [s("top", "Release"), s("kid", "Heron", parentId: "top")]
        let found = rows(family, query: "heron", hits: [hit("top"), hit("kid")])
        #expect(brief(found) == ["alpha/ (1)", "top", "  kid", "In messages", "hit top: a <word> here | alpha"])
    }

    @Test func aHitOfASessionTheListDoesNotKnowIsLeftOut() {
        #expect(brief(rows(shelf, query: "heron", hits: [hit("gone")])) == ["(No matching sessions)"])
    }

    @Test func nothingIsShownOfHitsOnceNothingIsLookedFor() {
        #expect(brief(rows(shelf, query: "", hits: [hit("wire")], messages: .searching)).count == 5)
    }
}

@Suite struct WhatTheListSaysOfItsSearch {
    @Test func theSearchOfMessagesSaysItRunsAndWhyItFailed() {
        #expect(
            brief(rows(shelf, query: "plan", hits: [hit("wire")], messages: .searching)) == [
                "alpha/ (1)", "plan", "(searching messages…)", "In messages", "hit wire: a <word> here | beta",
            ])
        let failed = rows(shelf, query: "plan", messages: .failed("no route to host"))
        #expect(brief(failed) == ["alpha/ (1)", "plan", "(Couldn't search messages: no route to host)"])
        #expect(failed.last == .note(.failed("no route to host")))
        #expect(failed.last?.id == "note")
    }

    @Test func nothingFoundIsSaidOnceTheServerAnswered() {
        #expect(brief(rows(shelf, query: "heron")) == ["(No matching sessions)"])
        #expect(brief(rows(shelf, query: "heron", messages: .searching)) == ["(searching messages…)"])
        #expect(
            brief(rows(shelf, query: "heron", messages: .failed("offline"))) == ["(Couldn't search messages: offline)"])
        #expect(
            brief(rows(shelf, query: "heron", hits: [hit("wire")])) == [
                "In messages", "hit wire: a <word> here | beta",
            ])
    }

    @Test func matchesOnlyAmongWhatIsPutAwayAreToldSo() {
        let away = shelf + [s("old", "Heron watch", archivedAt: "2026-09-20T10:00:00Z")]
        #expect(brief(rows(away, query: "heron")) == ["(Only archived sessions match)", "Archived (1)", "old"])
    }

    @Test func anEmptyListSaysNothingOfASearchNobodyMade() {
        #expect(brief(rows([], query: "")).isEmpty)
    }
}
