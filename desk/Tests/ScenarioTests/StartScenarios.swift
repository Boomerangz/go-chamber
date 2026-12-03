import ChamberClient
import ChamberCore
import ChamberVM
import ChamberWire
import Foundation
import Testing

// Starting a session against a real server: the agents it has, the folder
// it starts in, the folders it lets the owner walk.

@MainActor
private func eventually(_ what: String, within seconds: Double = 10, _ condition: @MainActor () -> Bool) async throws {
    let deadline = ContinuousClock.now + .seconds(seconds)
    while ContinuousClock.now < deadline {
        if condition() { return }
        try await Task.sleep(for: .milliseconds(10))
    }
    Issue.record("never happened: \(what)")
    throw CancellationError()
}

/// A window on the server with nothing open in it.
@MainActor
private func window(
    on server: ChamberServer, _ body: @MainActor (WorkspaceModel, StartModel) async throws -> Void
) async throws {
    let client = APIClient(address: server.address)
    let model = WorkspaceModel(
        sidebar: SidebarModel(sessions: client, events: EventSocket(address: server.address)), history: client,
        actions: client, answers: client, starter: client, settings: client)
    let running = Task { await model.run() }
    defer { running.cancel() }
    try await eventually("online") { model.sidebar.connection == .online && model.sidebar.isLoaded }
    try await body(model, model.start)
}

@MainActor @Test func aSessionIsStartedFromTheWindow() async throws {
    try await withServer { server in
        try await window(on: server) { model, start in
            try await eventually("the agents are known") { !start.form.agents.isEmpty }
            #expect(start.agent == .claude)
            #expect(start.folder == "")
            let folder = try server.folder("alpha")
            start.isOpen = true
            start.folder = folder
            start.submit()
            #expect(start.isStarting)
            try await eventually("the new session is open") {
                model.sidebar.open != nil && model.transcript?.phase == .ready
            }
            let session = try #require(model.sidebar.open)
            #expect(session.agent == .claude)
            #expect(session.cwd == folder)
            // The form folds once a session starts, and offers the same
            // folder for the next one.
            #expect(!start.isOpen)
            #expect(!start.isStarting)
            #expect(start.folder == folder)
            #expect(start.recent.map(\.cwd) == [folder])

            // It is a session like any other: a word to it becomes a turn.
            let composer = try #require(model.composer)
            composer.text = "hello"
            model.submit()
            try await eventually("the answer") {
                model.transcript?.chat.items.values.contains { $0.text == "echo: hello" } == true
            }
        }
    }
}

@MainActor @Test func aFolderThatIsNotThereIsSaidAtTheField() async throws {
    try await withServer { server in
        try await window(on: server) { model, start in
            start.isOpen = true
            start.folder = "/nowhere/at/all"
            start.submit()
            try await eventually("the refusal") { start.folderProblem != nil }
            #expect(start.folderProblem?.contains("/nowhere/at/all") == true)
            #expect(start.failure == nil)
            #expect(start.isOpen)
            #expect(!start.isStarting)
            #expect(model.sidebar.open == nil)
            // Typing takes the complaint away.
            start.folder = "/nowhere"
            #expect(start.folderProblem == nil)

            start.folder = "  "
            start.submit()
            #expect(start.folderProblem == "Choose a folder first")
            #expect(!start.isStarting)
        }
    }
}

@MainActor @Test func theServersFoldersAreWalked() async throws {
    try await withServer { server in
        try await window(on: server) { _, start in
            let alpha = try server.folder("alpha")
            _ = try server.folder("beta")
            _ = try server.folder(".hidden")
            _ = try server.folder("alpha/inner")
            let projects = URL(filePath: alpha).deletingLastPathComponent().path()
                .trimmingCharacters(in: CharacterSet(charactersIn: "/"))
            let browser = start.browser
            browser.open(at: "/" + projects)
            try await eventually("the listing") { browser.listing?.folders?.isEmpty == false }
            #expect(browser.listing?.folders?.map(\.name) == ["alpha", "beta"])

            browser.showsHidden = true
            try await eventually("the hidden one") { browser.listing?.folders?.count == 3 }
            #expect(browser.listing?.folders?.first?.name == ".hidden")

            let into = try #require(browser.listing?.folders?.first { $0.name == "alpha" })
            browser.enter(into)
            try await eventually("inside alpha") { browser.listing?.folders?.map(\.name) == ["inner"] }
            #expect(browser.listing?.path == alpha)

            browser.up()
            try await eventually("back up") { browser.listing?.path == "/" + projects }

            browser.open(at: "/nowhere/at/all")
            try await eventually("the refusal") { browser.failure != nil }
            // What was listed stays to walk on from.
            #expect(browser.listing?.path == "/" + projects)

            browser.enter(into)
            try await eventually("inside alpha again") { browser.listing?.path == alpha }
            start.take(browser)
            #expect(start.folder == alpha)
        }
    }
}
