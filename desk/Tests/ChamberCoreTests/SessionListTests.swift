import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

// Ported from web/src/lib/sessions.test.ts: the sidebar's grouping rules are
// the same in both clients.

private func time(_ iso: String) -> Date? {
    iso.isEmpty ? nil : ISO8601DateFormatter().date(from: iso)
}

private let now = time("2026-09-25T12:00:00Z")!

private var utc: Calendar {
    var calendar = Calendar(identifier: .gregorian)
    calendar.timeZone = TimeZone(identifier: "UTC")!
    return calendar
}

private func s(
    _ id: String, _ cwd: String, _ at: String, agent: AgentKind = .claude, status: SessionStatus = .idle,
    title: String? = nil, parentId: String? = nil, archivedAt: String = "", worktree: Worktree? = nil,
    folderGone: Bool? = nil
) -> SessionSnapshot {
    SessionSnapshot(
        id: id, agent: agent, cwd: cwd, parentId: parentId, status: status, title: title, createdAt: time(at),
        activeAt: time(at), worktree: worktree, archivedAt: time(archivedAt), folderGone: folderGone)
}

private func ids(_ nodes: [SessionNode]) -> [String] { nodes.map(\.session.id) }

@Suite struct Grouping {
    let groups = SessionList.groups([
        s("a1", "/p/alpha", "2026-09-20T10:00:00Z"),
        s("b1", "/p/beta", "2026-09-25T11:00:00Z", status: .running),
        s("a2", "/p/alpha", "2026-09-24T10:00:00Z"),
        s("child", "/p/alpha", "2026-09-24T10:30:00Z", parentId: "a2"),
        s("old", "/p/gamma", ""),
    ])

    @Test func groupsTopLevelSessionsByFolderMostRecentGroupFirst() {
        #expect(groups.map(\.cwd) == ["/p/beta", "/p/alpha", "/p/gamma"])
        #expect(groups[1].name == "alpha")
    }

    @Test func ordersSessionsNewestFirstAndNestsChildren() {
        let alpha = groups[1]
        #expect(ids(alpha.nodes) == ["a2", "a1"])
        #expect(ids(alpha.nodes[0].children) == ["child"])
        #expect(alpha.count == 2)
    }

    @Test func flagsRunningGroups() {
        #expect(groups[0].running)
        #expect(!groups[1].running)
    }

    @Test func countsARunningChildAsARunningGroup() {
        let g = SessionList.groups([
            s("p", "/x", "2026-09-24T10:00:00Z"), s("c", "/x", "", status: .running, parentId: "p"),
        ])
        #expect(g[0].running)
    }

    @Test func keepsTheServersOrderForSessionsWithTheSameActivity() {
        let same = (0..<40).map { s("s\($0)", "/p", "2026-09-24T10:00:00Z") }
        #expect(ids(SessionList.groups(same)[0].nodes) == same.map(\.id))
    }
}

@Suite struct GroupNames {
    @Test func addsTheParentFolderWhenTwoGroupsShareAName() {
        let groups = SessionList.groups([
            s("a", "/src/app/web", "2026-09-24T10:00:00Z"),
            s("b", "/src/site/web", "2026-09-23T10:00:00Z"),
            s("c", "/src/api", "2026-09-22T10:00:00Z"),
        ])
        #expect(groups.map(\.name) == ["app/web", "site/web", "api"])
    }

    @Test func keepsAPlainNameForARootLevelFolderThatCollides() {
        let groups = SessionList.groups([
            s("a", "/web", "2026-09-24T10:00:00Z"), s("b", "/x/web", "2026-09-23T10:00:00Z"),
        ])
        #expect(groups.map(\.name) == ["web", "x/web"])
    }

    @Test func namesFoldersByTheirLastPart() {
        let names = SessionList.folderNames(["/src/app/web", "/src/site/web", "/src/api", "/src/api"])
        #expect(names == ["/src/app/web": "app/web", "/src/site/web": "site/web", "/src/api": "api"])
    }
}

@Suite struct Visibility {
    let group = SessionList.groups((0..<8).map { s("s\($0)", "/p", "2026-09-2\($0)T00:00:00Z") })[0]

    @Test func hidesEverythingWhenCollapsedExceptTheOpenSession() {
        let closed = group.visible(mode: .collapsed, recent: 5, activeID: nil)
        #expect(closed.shown.isEmpty)
        #expect(closed.hidden == 8)
        #expect(ids(group.visible(mode: .collapsed, recent: 5, activeID: "s0").shown) == ["s0"])
    }

    @Test func showsTheRecentAndKeepsTheOpenSessionVisible() {
        let recent = group.visible(mode: .recent, recent: 5, activeID: nil)
        #expect(ids(recent.shown) == ["s7", "s6", "s5", "s4", "s3"])
        #expect(recent.hidden == 3)
        let withOld = group.visible(mode: .recent, recent: 5, activeID: "s0")
        #expect(ids(withOld.shown) == ["s7", "s6", "s5", "s4", "s3", "s0"])
        #expect(withOld.hidden == 2)
    }

    @Test func showsEverythingInAllMode() {
        let all = group.visible(mode: .all, recent: 5, activeID: nil)
        #expect(all.hidden == 0)
        #expect(all.shown.count == 8)
    }

    @Test func findsAnOpenChildInsideAHiddenParent() {
        let g = SessionList.groups([
            s("new", "/p", "2026-09-25T00:00:00Z"),
            s("old", "/p", "2026-09-01T00:00:00Z"),
            s("kid", "/p", "", parentId: "old"),
        ])[0]
        #expect(ids(g.visible(mode: .recent, recent: 1, activeID: "kid").shown) == ["new", "old"])
    }
}

@Suite struct Times {
    @Test func namesTimeBucketsRelativeToNow() {
        func bucket(_ iso: String) -> ActivityBucket { ActivityBucket(time(iso), now: now, calendar: utc) }
        #expect(bucket("2026-09-25T01:00:00Z") == .today)
        #expect(bucket("2026-09-24T12:00:00Z") == .yesterday)
        #expect(bucket("2026-09-20T12:00:00Z") == .thisWeek)
        #expect(bucket("2026-09-01T12:00:00Z") == .thisMonth)
        #expect(bucket("2026-06-01T12:00:00Z") == .older)
        #expect(bucket("") == .older)
    }

    @Test func formatsShortRelativeTimes() {
        func ago(_ iso: String) -> String {
            RelativeTime.text(time(iso), now: now, calendar: utc, locale: Locale(identifier: "en_US"))
        }
        #expect(ago("2026-09-25T11:59:40Z") == "just now")
        #expect(ago("2026-09-25T11:15:00Z") == "45m ago")
        #expect(ago("2026-09-25T09:00:00Z") == "3h ago")
        #expect(ago("2026-09-22T12:00:00Z") == "3d ago")
        #expect(ago("2026-06-01T12:00:00Z") == "Jun 1")
        #expect(ago("2025-06-01T12:00:00Z") == "Jun 1, 2025")
        #expect(ago("") == "")
        #expect(ago("0001-01-01T00:00:00Z") == "")
    }
}

@Suite struct Search {
    let session = s("x", "/Users/me/go-chamber", "", title: "Fix picker")

    @Test func matchesTitleAndPathCaseInsensitively() {
        #expect(SessionList.matches(session, query: "PICKER"))
        #expect(SessionList.matches(session, query: "chamber"))
        #expect(!SessionList.matches(session, query: "codex"))
        #expect(SessionList.matches(session, query: "  "))
    }

    @Test func matchesTheAgentName() {
        #expect(SessionList.matches(session, query: "claude"))
    }

    @Test func keepsWhatMatchesAndAParentForItsMatchingChild() {
        func node(_ id: String, _ title: String, _ children: [SessionNode] = []) -> SessionNode {
            SessionNode(session: s(id, "/p", "", title: title), children: children)
        }
        let tree = [
            node("a", "deploy"), node("b", "other", [node("c", "deploy helper"), node("d", "noise")]),
            node("e", "noise"),
        ]
        let kept = SessionList.matching(tree, query: "deploy")
        #expect(ids(kept) == ["a", "b"])
        #expect(ids(kept[1].children) == ["c"])
        #expect(SessionList.matching(tree, query: "  ") == tree)
    }

    @Test func splitsMatchesFromPlainText() {
        #expect(
            SearchSnippet.parts("…the [[picker]] uses a [[portal]].") == [
                SnippetPart(text: "…the ", match: false),
                SnippetPart(text: "picker", match: true),
                SnippetPart(text: " uses a ", match: false),
                SnippetPart(text: "portal", match: true),
                SnippetPart(text: ".", match: false),
            ])
        #expect(SearchSnippet.parts("[[a]]") == [SnippetPart(text: "a", match: true)])
        #expect(SearchSnippet.parts("plain") == [SnippetPart(text: "plain", match: false)])
        #expect(SearchSnippet.parts("") == [])
        #expect(SearchSnippet.parts("open [[never closed") == [SnippetPart(text: "open [[never closed", match: false)])
    }
}

@Suite struct Titles {
    @Test func usesTheTitleOrNamesTheAgent() {
        #expect(SessionList.title(of: s("x", "/p", "", title: "Fix it")) == "Fix it")
        #expect(SessionList.title(of: s("x", "/p", "")) == "New Claude session")
        #expect(SessionList.title(of: s("x", "/p", "", agent: .codex)) == "New Codex session")
        #expect(SessionList.title(of: s("x", "/p", "", agent: .opencode)) == "New OpenCode session")
        #expect(SessionList.title(of: s("x", "/p", "", agent: .native)) == "New Native session")
        #expect(SessionList.title(of: s("x", "/p", "", agent: .unknown("gemini"))) == "New gemini session")
    }
}

@Suite struct Archive {
    let sessions = [
        s("kept", "/p/alpha", "2026-09-24T10:00:00Z"),
        s("away", "/p/alpha", "2026-09-23T10:00:00Z", archivedAt: "2026-09-25T08:00:00Z"),
        s("sub", "/p/alpha", "2026-09-23T10:30:00Z", parentId: "away"),
        s("subsub", "/p/alpha", "2026-09-23T10:40:00Z", parentId: "sub"),
        s("later", "/p/beta", "2026-09-20T10:00:00Z", archivedAt: "2026-09-25T09:00:00Z"),
        s("alone", "/p/gamma", "2026-09-20T10:00:00Z", archivedAt: "2026-09-24T09:00:00Z"),
    ]

    @Test func leavesArchivedSessionsAndTheirSubagentsOutOfTheGroups() {
        let groups = SessionList.groups(sessions)
        #expect(groups.map(\.cwd) == ["/p/alpha"])
        #expect(ids(groups[0].nodes) == ["kept"])
        #expect(groups[0].count == 1)
    }

    @Test func listsArchivedSessionsNewestArchivedFirstWithTheirSubagents() {
        let nodes = SessionList.archived(sessions)
        #expect(ids(nodes) == ["later", "away", "alone"])
        #expect(ids(nodes[1].children) == ["sub"])
        #expect(ids(nodes[1].children[0].children) == ["subsub"])
    }

    @Test func survivesAParentCycle() {
        let loop = [s("x", "/p", "", parentId: "y"), s("y", "/p", "", parentId: "x")]
        #expect(SessionList.archived(loop).isEmpty)
        #expect(SessionList.groups(loop).map(\.count) == [0])
    }

    @Test func hasNothingArchivedWhenNothingIs() {
        #expect(SessionList.archived([s("a", "/p", "")]).isEmpty)
    }
}

@Suite struct Worktrees {
    func wt(_ id: String, _ branch: String, _ at: String) -> SessionSnapshot {
        let path = "/data/worktrees/app/\(branch)"
        return s(
            id, path, at, worktree: Worktree(repo: "/p/app", path: path, branch: "chamber/\(branch)", base: "main"))
    }

    @Test func groupUnderTheirRepositoryWithTheirSubagents() {
        let groups = SessionList.groups([
            s("main", "/p/app", "2026-09-20T10:00:00Z"),
            wt("fix", "fix-readme", "2026-09-24T10:00:00Z"),
            s("helper", "/data/worktrees/app/fix-readme", "2026-09-24T10:30:00Z", parentId: "fix"),
        ])
        #expect(groups.map(\.cwd) == ["/p/app"])
        #expect(ids(groups[0].nodes) == ["fix", "main"])
        #expect(ids(groups[0].nodes[0].children) == ["helper"])
    }

    @Test func areFoundByTheirBranch() {
        #expect(SessionList.matches(wt("fix", "fix-readme", ""), query: "readme"))
    }
}

@Suite struct RecentProjects {
    @Test func listsProjectsNewestFirstArchivedIncludedWorktreesAsTheirRepository() {
        let x = Worktree(repo: "/p/alpha", path: "/data/worktrees/alpha/x", branch: "chamber/x", base: "main")
        let projects = SessionList.recentProjects(
            [
                s("a", "/p/alpha", "2026-09-20T10:00:00Z"),
                s("gone", "/p/beta", "2026-09-23T10:00:00Z", archivedAt: "2026-09-24T10:00:00Z"),
                s("w", "/data/worktrees/alpha/x", "2026-09-25T10:00:00Z", worktree: x),
                s("sub", "/p/sub", "2026-09-26T10:00:00Z", parentId: "a"),
                s("c", "/p/gamma", "2026-09-21T10:00:00Z"),
            ], limit: 2)
        #expect(projects == [Project(cwd: "/p/alpha", name: "alpha"), Project(cwd: "/p/beta", name: "beta")])
    }

    @Test func countsAForkMadeInARemovedWorktreeAsTheRepository() {
        let gone = Worktree(
            repo: "/p/alpha", path: "/data/worktrees/alpha/x", branch: "chamber/x", base: "main", removed: true)
        let projects = SessionList.recentProjects(
            [
                s("w", gone.path, "2026-09-25T10:00:00Z", worktree: gone),
                s("f", gone.path, "2026-09-26T10:00:00Z"),
            ], limit: 4)
        #expect(projects == [Project(cwd: "/p/alpha", name: "alpha")])
    }

    @Test func leavesOutAFolderThatIsGone() {
        let projects = SessionList.recentProjects(
            [
                s("a", "/p/alpha", "2026-09-25T10:00:00Z"),
                s("b", "/p/beta", "2026-09-26T10:00:00Z", folderGone: true),
                s("c", "/p/beta", "2026-09-24T10:00:00Z"),
            ], limit: 4)
        #expect(projects == [Project(cwd: "/p/alpha", name: "alpha")])
    }
}
