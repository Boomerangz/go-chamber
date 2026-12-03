import ChamberCore
import ChamberWire
import Foundation
import Testing

@testable import ChamberVM

/// A server whose every answer to the start form waits for the test.
@MainActor
final class ScriptedStarter: SessionStarter {
    enum Call: Equatable {
        case agents
        case worktree(AgentKind, String, String, Bool)
        case start(AgentKind, String)
        case folders(String, hidden: Bool)
    }

    private(set) var calls: [Call] = []
    var clis: [CLIStatus] = []
    private var starts: [CheckedContinuation<SessionSnapshot, any Error>] = []
    private var listings: [CheckedContinuation<FolderListing, any Error>] = []

    func agents() async throws -> [CLIStatus] {
        calls.append(.agents)
        return clis
    }

    func start(_ agent: AgentKind, in folder: String) async throws -> SessionSnapshot {
        calls.append(.start(agent, folder))
        return try await withCheckedThrowingContinuation { starts.append($0) }
    }

    func startWorktree(_ agent: AgentKind, in folder: String, branch: String, continuing: Bool) async throws
        -> SessionSnapshot
    {
        calls.append(.worktree(agent, folder, branch, continuing))
        return try await withCheckedThrowingContinuation { starts.append($0) }
    }

    func folders(at path: String, hidden: Bool) async throws -> FolderListing {
        calls.append(.folders(path, hidden: hidden))
        return try await withCheckedThrowingContinuation { listings.append($0) }
    }

    var startsAsked: Int { starts.count }
    var listingsAsked: Int { listings.count }

    func started(_ session: SessionSnapshot) { starts.removeFirst().resume(returning: session) }
    func refuse(_ refusal: any Error) { starts.removeFirst().resume(throwing: refusal) }
    func list(_ listing: FolderListing) { listings.removeFirst().resume(returning: listing) }
    func refuseListing(_ why: String) { listings.removeFirst().resume(throwing: StartRefusal.other(why)) }
    /// Answers the listing asked last before the ones asked earlier.
    func listLast(_ listing: FolderListing) { listings.removeLast().resume(returning: listing) }
}

private func cli(_ agent: AgentKind, found: Bool = true) -> CLIStatus {
    let none = AgentCapabilities(
        steer: false, images: false, fork: false, subagents: false, permissionModes: false, approvalReviewer: false,
        login: false, quotas: false, historyImport: false)
    return CLIStatus(agent: agent, capabilities: none, found: found)
}

private func listing(_ path: String, parent: String? = nil, _ names: String...) -> FolderListing {
    FolderListing(
        path: path, parent: parent, home: "/Users/me",
        folders: names.map { Folder(name: $0, path: path + "/" + $0) })
}

/// The start form on a sidebar that has listed some sessions.
@MainActor
struct StartBench {
    let starter = ScriptedStarter()
    let keeper = MemoryStart()
    let server = FakeServer()
    let events = ScriptedEvents()
    let sidebar: SidebarModel
    let model: StartModel
    let begun = Begun()

    @MainActor
    final class Begun {
        var sessions: [SessionID] = []
    }

    init(listed: [SessionSnapshot] = [], lastAgent: AgentKind? = nil, lastFolder: String = "") async {
        server.listed = listed
        keeper.lastAgent = lastAgent
        keeper.lastFolder = lastFolder
        sidebar = SidebarModel(sessions: server, events: events) { _ in }
        await sidebar.reload()
        model = StartModel(starter: starter, keeper: keeper, sidebar: sidebar)
        let begun = begun
        model.started = { begun.sessions.append($0.id) }
    }
}

private func snapshot(_ id: String, in cwd: String) -> SessionSnapshot {
    SessionSnapshot(id: id, agent: .claude, cwd: cwd, status: .idle)
}

@MainActor @Suite struct StartingASession {
    @Test func theAgentsComeFromTheServer() async {
        let bench = await StartBench(lastAgent: .codex)
        #expect(bench.model.agent == .codex)
        bench.starter.clis = [cli(.claude), cli(.codex, found: false)]
        await bench.model.load()
        #expect(bench.model.form.agents.map(\.agent) == [.claude, .codex])
        // Codex has no CLI here: Claude starts instead.
        #expect(bench.model.agent == .claude)
    }

    @Test func aChosenAgentIsRemembered() async {
        let bench = await StartBench()
        bench.model.pick(.codex)
        #expect(bench.model.agent == .codex)
        #expect(bench.keeper.lastAgent == .codex)
    }

    @Test func theFolderOfferedIsTheOpenSessionsThenTheLastOne() async {
        let bench = await StartBench(listed: [snapshot("s1", in: "/open")], lastFolder: "/last")
        #expect(bench.model.folder == "/last")
        bench.sidebar.activeID = "s1"
        #expect(bench.model.folder == "/open")
        bench.model.folder = "/typed"
        #expect(bench.model.folder == "/typed")
        #expect(bench.model.recent.map(\.cwd) == ["/open"])
    }

    @Test func aSessionStartsAndTheFormFolds() async throws {
        let bench = await StartBench()
        bench.model.isOpen = true
        bench.model.folder = " /work "
        bench.model.submit()
        #expect(bench.model.isStarting)
        #expect(bench.model.startingIn == nil)
        // A second press while it starts asks nothing more.
        bench.model.submit()
        try await eventually("the server is asked") { bench.starter.startsAsked == 1 }
        #expect(bench.starter.calls == [.start(.claude, "/work")])

        bench.starter.started(snapshot("new", in: "/work"))
        try await eventually("it is handed on") { bench.begun.sessions == ["new"] }
        try await eventually("the form is free") { !bench.model.isStarting }
        #expect(!bench.model.isOpen)
        #expect(bench.keeper.lastFolder == "/work")
        // The next one is offered the same folder, not what was typed.
        #expect(bench.model.folder == "/work")
        #expect(bench.model.folderProblem == nil)
        #expect(bench.model.failure == nil)
    }

    @Test func existingBranchNeedsAnExplicitContinuation() async throws {
        let bench = await StartBench(lastFolder: "/repo")
        let model = bench.model
        model.usesWorktree = true
        model.branch = "feature"
        model.submit()
        try await eventually("branch requested") { bench.starter.startsAsked == 1 }
        #expect(bench.starter.calls.last == .worktree(.claude, "/repo", "feature", false))
        bench.starter.refuse(StartRefusal.existingBranch("branch exists"))
        try await eventually("continuation offered") { model.canContinueBranch }
        model.continueBranch()
        try await eventually("continued branch requested") { bench.starter.startsAsked == 1 }
        #expect(bench.starter.calls.last == .worktree(.claude, "/repo", "feature", true))
        bench.starter.started(snapshot("tree", in: "/tree"))
        try await eventually("worktree session opened") { bench.begun.sessions == ["tree"] }
        #expect(!model.canContinueBranch)
        #expect(!model.usesWorktree)
    }

    @Test func anEmptyFolderAsksNothing() async {
        let bench = await StartBench()
        bench.model.submit()
        #expect(bench.model.folderProblem == "Choose a folder first")
        #expect(!bench.model.isStarting)
        #expect(bench.starter.calls.isEmpty)
        bench.model.folder = "/work"
        #expect(bench.model.folderProblem == nil)
    }

    @Test func aRefusedFolderIsSaidAtTheField() async throws {
        let bench = await StartBench()
        bench.model.folder = "/gone"
        bench.model.submit()
        try await eventually("the server is asked") { bench.starter.startsAsked == 1 }
        bench.starter.refuse(StartRefusal.folder("folder not found: /gone"))
        try await eventually("the form is free") { !bench.model.isStarting }
        #expect(bench.model.folderProblem == "folder not found: /gone")
        #expect(bench.model.failure == nil)
        #expect(bench.model.isOpen)
        #expect(bench.begun.sessions.isEmpty)
        #expect(bench.keeper.lastFolder == "")
    }

    @Test func anyOtherRefusalIsSaidUnderTheForm() async throws {
        let bench = await StartBench()
        bench.model.folder = "/work"
        bench.model.submit()
        try await eventually("the server is asked") { bench.starter.startsAsked == 1 }
        bench.starter.refuse(StartRefusal.other("the Claude CLI is not installed"))
        try await eventually("the form is free") { !bench.model.isStarting }
        #expect(bench.model.failure == "Couldn't start the session: the Claude CLI is not installed")
        #expect(bench.model.folderProblem == nil)
        // Choosing another agent takes the complaint away.
        bench.model.pick(.codex)
        #expect(bench.model.failure == nil)

        bench.model.submit()
        try await eventually("the server is asked again") { bench.starter.startsAsked == 1 }
        struct Odd: Error, CustomStringConvertible { var description = "odd" }
        bench.starter.refuse(Odd())
        try await eventually("the form is free") { !bench.model.isStarting }
        #expect(bench.model.failure == "Couldn't start the session: odd")
    }

    @Test func aProjectStartsOneMoreInItsFolder() async throws {
        let bench = await StartBench(lastAgent: .codex)
        bench.model.folder = "/typed"
        bench.model.start(in: "/project")
        #expect(bench.model.startingIn == "/project")
        bench.model.start(in: "/other")
        try await eventually("the server is asked") { bench.starter.startsAsked == 1 }
        #expect(bench.starter.calls == [.start(.codex, "/project")])
        bench.starter.refuse(StartRefusal.folder("folder not found: /project"))
        try await eventually("the form is free") { !bench.model.isStarting }
        // Nobody typed that folder: it is not the field's complaint.
        #expect(bench.model.folderProblem == nil)
        #expect(bench.model.failure == "Couldn't start the session: folder not found: /project")
        #expect(bench.model.startingIn == nil)
        #expect(!bench.model.isOpen)
    }
}

@MainActor @Suite struct WalkingTheServersFolders {
    @Test func browsingStartsFromTheFolderInTheField() async throws {
        let bench = await StartBench(lastFolder: "/Users/me/Develop")
        bench.model.browse()
        #expect(bench.model.browser.isLoading)
        try await eventually("asked") { bench.starter.listingsAsked == 1 }
        #expect(bench.starter.calls == [.folders("/Users/me/Develop", hidden: false)])
        bench.starter.list(listing("/Users/me/Develop", parent: "/Users/me", "a", "b"))
        try await eventually("listed") { !bench.model.browser.isLoading }
        #expect(bench.model.browser.listing?.folders?.map(\.name) == ["a", "b"])
        #expect(bench.model.browser.failure == nil)
    }

    @Test func foldersAreEnteredLeftAndTaken() async throws {
        let bench = await StartBench()
        let browser = bench.model.browser
        browser.home()
        try await eventually("asked") { bench.starter.listingsAsked == 1 }
        bench.starter.list(listing("/Users/me", parent: "/Users", "Develop"))
        try await eventually("listed") { browser.listing != nil }

        browser.enter(try #require(browser.listing?.folders?.first))
        try await eventually("asked") { bench.starter.listingsAsked == 1 }
        bench.starter.list(listing("/Users/me/Develop", parent: "/Users/me"))
        try await eventually("listed") { browser.listing?.path == "/Users/me/Develop" }

        browser.up()
        try await eventually("asked") { bench.starter.listingsAsked == 1 }
        bench.starter.list(listing("/Users/me", parent: "/Users", "Develop"))
        try await eventually("listed") { browser.listing?.path == "/Users/me" }
        #expect(
            bench.starter.calls == [
                .folders("", hidden: false), .folders("/Users/me/Develop", hidden: false),
                .folders("/Users/me", hidden: false),
            ])

        bench.model.take(browser)
        #expect(bench.model.folder == "/Users/me")
    }

    @Test func theRootHasNothingAboveIt() async throws {
        let bench = await StartBench()
        let browser = bench.model.browser
        browser.up()
        browser.open(at: "/")
        try await eventually("asked") { bench.starter.listingsAsked == 1 }
        bench.starter.list(listing("/", "Users"))
        try await eventually("listed") { browser.listing != nil }
        browser.up()
        #expect(bench.starter.calls == [.folders("/", hidden: false)])
        // Nothing was listed to take before: the field keeps what it had.
        let fresh = await StartBench(lastFolder: "/kept")
        fresh.model.take(fresh.model.browser)
        #expect(fresh.model.folder == "/kept")
    }

    @Test func hiddenFoldersAreAskedForInPlace() async throws {
        let bench = await StartBench()
        let browser = bench.model.browser
        // Nothing is listed yet: there is nothing to ask again.
        browser.showsHidden = true
        browser.showsHidden = false
        #expect(bench.starter.calls.isEmpty)
        browser.open(at: "/work")
        try await eventually("asked") { bench.starter.listingsAsked == 1 }
        bench.starter.list(listing("/work", parent: "/", "src"))
        try await eventually("listed") { browser.listing != nil }
        browser.showsHidden = true
        try await eventually("asked") { bench.starter.listingsAsked == 1 }
        #expect(bench.starter.calls.last == .folders("/work", hidden: true))
        bench.starter.list(listing("/work", parent: "/", ".git", "src"))
        try await eventually("listed") { browser.listing?.folders?.count == 2 }
    }

    @Test func aFolderThatCannotBeListedLeavesTheLastOne() async throws {
        let bench = await StartBench()
        let browser = bench.model.browser
        browser.open(at: "/work")
        try await eventually("asked") { bench.starter.listingsAsked == 1 }
        bench.starter.list(listing("/work", parent: "/", "src"))
        try await eventually("listed") { browser.listing != nil }
        browser.open(at: "/secret")
        try await eventually("asked") { bench.starter.listingsAsked == 1 }
        bench.starter.refuseListing("permission denied")
        try await eventually("refused") { browser.failure != nil }
        #expect(browser.failure == "Couldn't list the folder: permission denied")
        #expect(browser.listing?.path == "/work")
        #expect(!browser.isLoading)
    }

    @Test func aFirstFolderThatCannotBeListedGivesWayToHome() async throws {
        let bench = await StartBench(lastFolder: "/gone")
        let browser = bench.model.browser
        bench.model.browse()
        try await eventually("asked") { bench.starter.listingsAsked == 1 }
        bench.starter.refuseListing("folder not found: /gone")
        try await eventually("home is asked for") { bench.starter.calls.last == .folders("", hidden: false) }
        #expect(browser.isLoading)
        try await eventually("asked") { bench.starter.listingsAsked == 1 }
        bench.starter.list(listing("/Users/me", parent: "/Users", "Develop"))
        try await eventually("listed") { browser.listing?.path == "/Users/me" }
        #expect(browser.failure == "Couldn't list the folder: folder not found: /gone")
        #expect(!browser.isLoading)
        // The next listing takes the complaint away.
        browser.up()
        try await eventually("asked") { bench.starter.listingsAsked == 1 }
        bench.starter.list(listing("/Users", parent: "/", "me"))
        try await eventually("listed") { browser.listing?.path == "/Users" }
        #expect(browser.failure == nil)
    }

    @Test func aHomeThatCannotBeListedIsNotAskedAgain() async throws {
        let bench = await StartBench()
        let browser = bench.model.browser
        browser.home()
        try await eventually("asked") { bench.starter.listingsAsked == 1 }
        bench.starter.refuseListing("the server does not answer")
        try await eventually("refused") { !browser.isLoading }
        #expect(browser.failure == "Couldn't list the folder: the server does not answer")
        #expect(bench.starter.calls == [.folders("", hidden: false)])

        // Home failing after another folder failed leaves the first complaint.
        browser.open(at: "/gone")
        try await eventually("asked") { bench.starter.listingsAsked == 1 }
        bench.starter.refuseListing("folder not found: /gone")
        try await eventually("home is asked for") { bench.starter.calls.count == 3 }
        try await eventually("asked") { bench.starter.listingsAsked == 1 }
        bench.starter.refuseListing("the server does not answer")
        try await eventually("refused") { !browser.isLoading }
        #expect(browser.failure == "Couldn't list the folder: folder not found: /gone")
        #expect(browser.listing == nil)
    }

    @Test func onlyTheLastQuestionIsAnswered() async throws {
        let bench = await StartBench()
        let browser = bench.model.browser
        browser.open(at: "/slow")
        browser.open(at: "/fast")
        try await eventually("asked") { bench.starter.listingsAsked == 2 }
        bench.starter.listLast(listing("/fast"))
        try await eventually("listed") { browser.listing?.path == "/fast" }
        bench.starter.list(listing("/slow"))
        try await Task.sleep(for: .milliseconds(20))
        #expect(browser.listing?.path == "/fast")
        #expect(!browser.isLoading)

        browser.open(at: "/slow")
        browser.open(at: "/fast")
        try await eventually("asked") { bench.starter.listingsAsked == 2 }
        bench.starter.listLast(listing("/fast"))
        try await eventually("listed") { !browser.isLoading }
        bench.starter.refuseListing("too late")
        try await Task.sleep(for: .milliseconds(20))
        #expect(browser.failure == nil)
    }
}
