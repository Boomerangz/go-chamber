import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

// The quick switcher's list: the cases of the web's switcher.test.ts, less
// the terminals this client does not have yet.

private func time(_ iso: String) -> Date {
    ISO8601DateFormatter().date(from: iso)!
}

private func s(
    _ id: String, title: String? = nil, agent: AgentKind = .claude, cwd: String? = nil, status: SessionStatus = .idle,
    at: String? = nil, parentId: String? = nil, archivedAt: String? = nil, worktree: Worktree? = nil,
    folderGone: Bool? = nil
) -> SessionSnapshot {
    SessionSnapshot(
        id: id, agent: agent, cwd: cwd ?? "/p/\(id)", parentId: parentId, status: status, title: title ?? id,
        createdAt: time("2026-01-01T00:00:00Z"), activeAt: at.map(time), worktree: worktree,
        archivedAt: archivedAt.map(time), folderGone: folderGone)
}

private func entries(
    _ sessions: [SessionSnapshot], _ query: String = "", waiting: [SessionID: Int] = [:], activeID: SessionID? = nil,
    agents: [AgentKind] = Switcher.usualAgents
) -> [SwitcherEntry] {
    Switcher.entries(sessions: sessions, query: query, activeID: activeID, agents: agents) {
        waiting[$0.id, default: 0]
    }
}

private func sessions(_ entries: [SwitcherEntry]) -> [SwitcherEntry] {
    entries.filter { if case .session = $0.kind { true } else { false } }
}

private func fresh(_ entries: [SwitcherEntry]) -> [SwitcherEntry] {
    entries.filter { if case .new = $0.kind { true } else { false } }
}

private func cwd(_ entry: SwitcherEntry) -> String? {
    if case .new(_, let cwd) = entry.kind { cwd } else { nil }
}

@Suite struct TheSwitchersList {
    @Test func archivedSessionsAndTheirSubagentsStayOut() {
        let all = [s("shown"), s("away", archivedAt: "2026-01-02T00:00:00Z"), s("sub", parentId: "away")]
        #expect(sessions(entries(all)).map(\.id) == ["session:shown"])
    }

    @Test func archivedSessionsAreFoundWhenAskedBelowEverythingElse() {
        let away = "2026-01-02T00:00:00Z"
        let all = [
            s("checkout live"),
            s("checkout old", archivedAt: away),
            s("checkout sub", parentId: "checkout old"),
            s("other old", archivedAt: away),
        ]
        let found = entries(all, "checkout")
        #expect(
            found.map(\.id) == [
                "session:checkout live", "new:claude:/p/checkout live", "new:codex:/p/checkout live",
                "new:opencode:/p/checkout live", "session:checkout old", "session:checkout sub",
            ])
        #expect(found.map(\.archived) == [false, false, false, false, true, true])
        #expect(!entries(all).contains { $0.archived })
    }

    @Test func whatWaitsComesFirstThenWhatRunsThenTheLatest() {
        let all = [
            s("old", at: "2026-01-01T00:00:00Z"),
            s("recent", at: "2026-01-03T00:00:00Z"),
            s("busy", status: .running, at: "2026-01-02T00:00:00Z"),
            s("asks", at: "2026-01-01T00:00:00Z"),
        ]
        let found = sessions(entries(all, waiting: ["asks": 1]))
        #expect(found.map(\.id) == ["session:asks", "session:busy", "session:recent", "session:old"])
        #expect(found.map(\.waiting) == [1, 0, 0, 0])
        #expect(found.map(\.status) == [.waiting, .running, .idle, .idle])
    }

    @Test func aQueryKeepsWhatHasItInTheTitleOrTheFolder() {
        #expect(sessions(entries([s("alpha"), s("beta")], "alpha")).map(\.id) == ["session:alpha"])
        #expect(sessions(entries([s("a", title: "zzz", cwd: "/p/alpha-shell"), s("beta")], "alpha")).count == 1)
    }

    @Test func everyWordOfTheQueryMustBeThereInAnyOrder() {
        #expect(entries([s("a", title: "fix login bug", cwd: "/w/api")], "api login").count == 1)
        #expect(entries([s("a", title: "fix login bug", cwd: "/w/api")], "api logout").isEmpty)
    }

    @Test func lettersInOrderMatchAndAreMarked() throws {
        let entry = try #require(entries([s("a", title: "fix login bug")], "flb").first)
        #expect(entry.id == "session:a")
        #expect(entry.titleHits == [0, 4, 10])
    }

    @Test func aCloserMatchComesFirst() {
        let all = [s("loose", title: "l-o-g-i-n"), s("tight", title: "login page")]
        #expect(entries(all, "login").prefix(2).map(\.id) == ["session:tight", "session:loose"])
    }

    @Test func foldersThatShareALastPartAreToldApart() {
        let found = sessions(entries([s("a", cwd: "/x/web"), s("b", cwd: "/y/web")]))
        #expect(found.map(\.detail).sorted() == ["x/web", "y/web"])
    }

    @Test func theOpenSessionIsTaggedAndCarriesItsTime() throws {
        let entry = try #require(entries([s("a", at: "2026-01-02T00:00:00Z")], activeID: "a").first)
        #expect(entry.current)
        #expect(entry.at == time("2026-01-02T00:00:00Z"))
        #expect(entry.kind == .session("a"))
        // One never active tells when it was made.
        #expect(entries([s("b")]).first?.at == time("2026-01-01T00:00:00Z"))
        #expect(entries([s("b")]).first?.current == false)
    }

    @Test func newSessionsAreOfferedInTheOpenFolderAndInAnyThatMatches() {
        let all = [s("a", cwd: "/w/api"), s("b", cwd: "/w/site")]
        let idle = fresh(entries(all, activeID: "a"))
        #expect(
            idle.map(\.title) == [
                "New Claude session in api", "New Codex session in api", "New OpenCode session in api",
            ])
        #expect(idle.map(\.detail) == ["/w/api", "/w/api", "/w/api"])
        let typed = fresh(entries(all, "new codex site"))
        #expect(typed.map(\.title) == ["New Codex session in site"])
        #expect(typed.map(\.kind) == [.new(agent: .codex, cwd: "/w/site")])
        #expect(typed.first?.status == nil)
        #expect(typed.first?.at == nil)
    }

    @Test func onlyTheAgentsAtHandAreOffered() {
        #expect(fresh(entries([s("a")], agents: [.opencode])).map(\.kind) == [.new(agent: .opencode, cwd: "/p/a")])
        #expect(Switcher.usualAgents == [.claude, .codex, .opencode])
    }

    @Test func nothingAtAllGivesAnEmptyList() {
        #expect(entries([]).isEmpty)
        #expect(entries([], "anything").isEmpty)
    }
}

@Suite struct MatchingLetters {
    @Test func aRunOfLettersBeatsScatteredOnes() throws {
        let run = try #require(Switcher.fuzzyMatch("login", "log"))
        let scattered = try #require(Switcher.fuzzyMatch("l-o-g", "log"))
        #expect(run.score > scattered.score)
        #expect(Switcher.fuzzyMatch("abc", "abd") == nil)
    }

    @Test func aRunIsScoredByWhereItStarts() {
        #expect(Switcher.fuzzyMatch("Login", "log") == Switcher.Match(score: 120, hits: [0, 1, 2]))
        #expect(Switcher.fuzzyMatch("my login", "LOG") == Switcher.Match(score: 117, hits: [3, 4, 5]))
        #expect(Switcher.fuzzyMatch("xlogin", "log") == Switcher.Match(score: 99, hits: [1, 2, 3]))
        #expect(Switcher.fuzzyMatch(String(repeating: "x", count: 30) + "log", "log")?.score == 80)
        #expect(Switcher.fuzzyMatch("anything", "") == Switcher.Match(score: 0, hits: []))
    }

    @Test func scatteredLettersAreScoredByRunsAndWordStarts() {
        #expect(Switcher.fuzzyMatch("fix login bug", "flb") == Switcher.Match(score: 12, hits: [0, 4, 10]))
        #expect(Switcher.fuzzyMatch("abxc", "abc") == Switcher.Match(score: 11, hits: [0, 1, 3]))
        #expect(Switcher.fuzzyMatch("aba", "aa") == Switcher.Match(score: 5, hits: [0, 2]))
        #expect(Switcher.fuzzyMatch("ba-c", "bc") == Switcher.Match(score: 8, hits: [0, 3]))
    }

    @Test func lettersOfOtherAlphabetsCountAsLetters() {
        #expect(Switcher.fuzzyMatch("Починить флейки", "ФЛЕЙ") == Switcher.Match(score: 111, hits: [9, 10, 11, 12]))
    }

    @Test func aSessionIsFoundByItsAgentOrFullPathWithNoLettersMarked() throws {
        let found = entries([s("a", title: "x", agent: .codex, cwd: "/deep/p")], "deep")
        let session = try #require(sessions(found).first)
        #expect(session.titleHits.isEmpty)
        #expect(session.detailHits.isEmpty)
        #expect(sessions(entries([s("a", title: "x", agent: .codex, cwd: "/deep/p")], "CODEX")).count == 1)
    }

    @Test func theFolderIsMarkedWhenTheTitleDoesNotMatch() throws {
        let entry = try #require(entries([s("a", title: "zzz", cwd: "/w/api")], "api").first)
        #expect(entry.kind == .session("a"))
        #expect(entry.titleHits.isEmpty)
        #expect(entry.detailHits == [0, 1, 2])
    }

    @Test func theTitleIsPreferredWhenBothMatchAboutAsWell() throws {
        let entry = try #require(entries([s("a", title: "api work", cwd: "/w/api")], "api").first)
        #expect(entry.titleHits == [0, 1, 2])
        #expect(entry.detailHits.isEmpty)
    }
}

@Suite struct NewSessionsInTheSwitcher {
    private func tree(removed: Bool = false) -> Worktree {
        Worktree(repo: "/w/repo", path: "/w/repo-wt", branch: "chamber/x", base: "main", removed: removed)
    }

    @Test func theyAreOfferedInTheLatestFolderWhenNoneIsOpen() {
        let all = [
            s("a", cwd: "/w/old", at: "2026-01-01T00:00:00Z"),
            s("b", cwd: "/w/new", at: "2026-01-05T00:00:00Z"),
            s("c", cwd: "/w/kid", at: "2026-01-09T00:00:00Z", parentId: "b"),
        ]
        #expect(fresh(entries(all)).map(cwd) == ["/w/new", "/w/new", "/w/new"])
    }

    @Test func foldersComeTheLatestFirstWhenAsked() {
        let all = [
            s("a", cwd: "/w/old", at: "2026-01-01T00:00:00Z"), s("b", cwd: "/w/new", at: "2026-01-05T00:00:00Z"),
        ]
        #expect(fresh(entries(all, "claude")).map(cwd) == ["/w/new", "/w/old"])
    }

    @Test func aWorktreeSessionStartsOneInItsRepository() {
        let found = fresh(entries([s("a", cwd: "/w/repo-wt", worktree: tree())], activeID: "a"))
        #expect(found.map(cwd) == ["/w/repo", "/w/repo", "/w/repo"])
        #expect(found.first?.title == "New Claude session in repo")
    }

    @Test func noneIsOfferedInAFolderThatIsGone() {
        let all = [
            s("a", cwd: "/w/gone", at: "2026-01-03T00:00:00Z", folderGone: true),
            s("b", cwd: "/w/gone", at: "2026-01-02T00:00:00Z"),
            s("c", cwd: "/w/here", at: "2026-01-01T00:00:00Z"),
        ]
        #expect(fresh(entries(all, "new claude")).map(cwd) == ["/w/here"])
        // At rest, an open session whose folder is gone offers nothing new.
        #expect(fresh(entries(all, activeID: "a")).isEmpty)
        // Its session is still there to open.
        #expect(entries(all).contains { $0.id == "session:a" })
    }

    @Test func aRemovedWorktreeFolderIsNeverOfferedAndEachFolderOnce() {
        let all = [
            s("a", cwd: "/w/repo-wt", at: "2026-01-03T00:00:00Z", worktree: tree(removed: true)),
            s("b", cwd: "/w/repo", at: "2026-01-02T00:00:00Z"),
            s("c", cwd: "/w/repo-wt", at: "2026-01-01T00:00:00Z"),
        ]
        #expect(fresh(entries(all, "new claude")).map(cwd) == ["/w/repo"])
    }
}
