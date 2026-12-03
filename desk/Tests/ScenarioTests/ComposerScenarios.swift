import ChamberClient
import ChamberCore
import ChamberVM
import ChamberWire
import Foundation
import Testing

// The composer against a real server: what the owner types becomes a turn,
// a word to a running turn is steered, a turn is stopped and gone on with.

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

/// A window on the server with a new session open in it.
@MainActor
private func desk(
    on server: ChamberServer, _ body: @MainActor (WorkspaceModel, ComposerModel) async throws -> Void
) async throws {
    let client = APIClient(address: server.address)
    let model = WorkspaceModel(
        sidebar: SidebarModel(sessions: client, events: EventSocket(address: server.address)), history: client,
        actions: client, answers: client, starter: client, settings: client, completions: client,
        pictures: client)
    let running = Task { await model.run() }
    defer { running.cancel() }
    try await eventually("online") { model.sidebar.connection == .online && model.sidebar.isLoaded }
    let session = try await client.createSession(agent: .claude, cwd: try server.folder("alpha"))
    // A session says nothing until its first turn: the list is asked.
    await model.sidebar.reload()
    model.open(session.id)
    try await eventually("the empty transcript") { model.transcript?.phase == .ready }
    try await body(model, try #require(model.composer))
}

/// What the owner and the agent said, top to bottom.
@MainActor
private func said(_ model: WorkspaceModel) -> [String] {
    guard let chat = model.transcript?.chat else { return [] }
    return chat.order.compactMap { chat.items[$0] }
        .filter { $0.kind == .userMessage || $0.kind == .assistantMessage }
        .map { "\($0.kind.rawValue): \($0.text ?? "")" }
}

@MainActor @Test func whatTheOwnerTypesBecomesATurn() async throws {
    try await withServer { server in
        try await desk(on: server) { model, composer in
            #expect(!composer.isBusy)
            #expect(composer.sendLabel == "Send")
            composer.text = "  hello there \n"
            model.submit()
            // The field is free at once, and the message shows before the
            // server has said anything.
            #expect(composer.text == "")
            #expect(model.pending.map(\.shown) == ["hello there"])
            try await eventually("the turn") {
                said(model) == ["user_message: hello there", "assistant_message: echo: hello there"]
                    && model.transcript?.chat.status == .idle
            }
            #expect(model.pending.isEmpty)
            #expect(composer.failure == nil)
            try await eventually("the composer is free again") { !composer.isBusy }

            // The next one follows in the same session.
            composer.text = "and again"
            model.submit()
            try await eventually("the second turn") {
                said(model).suffix(2) == ["user_message: and again", "assistant_message: echo: and again"]
                    && model.transcript?.chat.status == .idle
            }
            #expect(model.pending.isEmpty)
        }
    }
}

/// What was said is taken whole to the pasteboard as it was written: the
/// owner's message and the agent's reply, markdown and all.
@MainActor @Test func whatWasSaidIsCopiedAsItWasWritten() async throws {
    try await withServer { server in
        try await desk(on: server) { model, composer in
            composer.text = "list **two** things"
            model.submit()
            try await eventually("the turn") { said(model).count == 2 && model.transcript?.chat.status == .idle }
            let chat = try #require(model.transcript?.chat)
            let offers = TranscriptRows.rows(of: chat, options: .init()).compactMap(\.copy)
            #expect(
                offers == [
                    CopyOffer(title: "Copy Message", text: "list **two** things"),
                    CopyOffer(title: "Copy Reply", text: "echo: list **two** things"),
                ])
        }
    }
}

@MainActor @Test func aWordToARunningTurnIsSteered() async throws {
    try await withServer { server in
        try await desk(on: server) { model, composer in
            // A turn that waits on a permission keeps running.
            composer.text = "ask for permission"
            model.submit()
            try await eventually("the turn runs") {
                composer.status == .running && model.transcript?.chat.requests.count == 1
            }
            #expect(composer.sendLabel == "Steer")

            composer.text = "never mind that"
            model.submit()
            try await eventually("the word is taken") {
                composer.outbox.entries.contains { $0.value == "never mind that" && $0.state == .sent && $0.steer }
            }
            #expect(composer.failure == nil)
            try await eventually("the word is in the transcript") {
                said(model).contains("user_message: never mind that") && model.pending.isEmpty
            }
        }
    }
}

@MainActor @Test func aRunningTurnIsStopped() async throws {
    try await withServer { server in
        try await desk(on: server) { model, composer in
            composer.text = "ask for permission"
            model.submit()
            try await eventually("the turn runs") {
                composer.status == .running && model.transcript?.chat.requests.count == 1
            }
            composer.stop()
            #expect(composer.isStopping)
            try await eventually("the turn stops") { composer.status != .running && !composer.isStopping }
            #expect(composer.failure == nil)
            #expect(model.transcript?.chat.requests.isEmpty == true)
        }
    }
}

@MainActor @Test func aTurnCutShortIsGoneOnWith() async throws {
    try await withServer { server in
        try await desk(on: server) { model, composer in
            composer.text = "crash now"
            model.submit()
            try await eventually("the turn is cut short") { composer.status == .interrupted }
            #expect(composer.canContinue)

            composer.resume()
            #expect(composer.isContinuing)
            try await eventually("the session goes on") { composer.status == .idle && !composer.isContinuing }
            #expect(composer.failure == nil)
            #expect(said(model).count > 2)
        }
    }
}

@MainActor @Test func aRefusedMessageComesBackToBeSentAgain() async throws {
    try await withServer { server in
        try await desk(on: server) { model, composer in
            // The session is removed behind the window's back.
            let gone = composer.sessionID
            var request = URLRequest(url: server.address.baseURL.appending(path: "api/sessions/\(gone)"))
            request.httpMethod = "DELETE"
            request.setValue("Bearer \(server.address.token)", forHTTPHeaderField: "Authorization")
            _ = try await URLSession.shared.data(for: request)

            composer.text = "anyone there?"
            model.submit()
            try await eventually("the refusal") { composer.failure != nil }
            #expect(composer.text == "anyone there?")
            #expect(composer.outbox.entries.isEmpty)
            #expect(model.pending.isEmpty)
        }
    }
}

// MARK: - Requests

@MainActor @Test func aPermissionIsAllowedAndTheTurnGoesOn() async throws {
    try await withServer { server in
        try await desk(on: server) { model, composer in
            composer.text = "permission to list files"
            model.submit()
            try await eventually("the request waits") { model.requests.count == 1 }
            let request = try #require(model.requests.first)
            #expect(request.card.keyword == "Requires approval")
            #expect(request.card.title == "Run command")
            guard case .permission(let permission) = request.card.body else {
                Issue.record("not a permission")
                return
            }
            #expect(permission.tool == "Bash")
            #expect(permission.command == "permission to list files")
            #expect(permission.perSession)
            #expect(model.sidebar.waitingCount == 1)

            request.allow()
            #expect(request.acting == .allow)
            try await eventually("the turn goes on to its end") {
                model.requests.isEmpty && composer.status == .idle
            }
            #expect(request.failure == nil)
            #expect(model.sidebar.waitingCount == 0)
        }
    }
}

@MainActor @Test func aPermissionIsDeniedWithAReason() async throws {
    try await withServer { server in
        try await desk(on: server) { model, composer in
            composer.text = "permission to drop the table"
            model.submit()
            try await eventually("the request waits") { model.requests.count == 1 }
            let request = try #require(model.requests.first)
            request.denying = true
            request.reason = "not in production"
            request.deny()
            try await eventually("the turn ends") { model.requests.isEmpty && composer.status == .idle }
            #expect(request.failure == nil)
            // What was decided is in the transcript.
            let decided = model.transcript?.chat.items.values.contains { $0.decision != nil }
            #expect(decided == true)
        }
    }
}

@MainActor @Test func aQuestionIsAnsweredWithAnOption() async throws {
    try await withServer { server in
        try await desk(on: server) { model, composer in
            composer.text = "ask me which one"
            model.submit()
            try await eventually("the question waits") { model.requests.count == 1 }
            let request = try #require(model.requests.first)
            #expect(request.card.keyword == "Requires answer")
            guard case .questions(let questions) = request.card.body else {
                Issue.record("not a question")
                return
            }
            #expect(questions.map(\.text) == ["Which option should we use?"])
            #expect(questions.first?.options.map(\.label) == ["Alpha", "Beta"])
            #expect(!request.canSubmit)
            request.answers.toggle("Beta", in: questions[0])
            request.submit()
            try await eventually("the turn ends") { model.requests.isEmpty && composer.status == .idle }
            #expect(request.failure == nil)
        }
    }
}

@MainActor @Test func aPlanWaitsForApproval() async throws {
    try await withServer { server in
        try await desk(on: server) { model, composer in
            composer.text = "make a plan"
            model.submit()
            try await eventually("the plan waits") { model.requests.count == 1 }
            guard case .permission(let permission)? = model.requests.first?.card.body else {
                Issue.record("not a permission")
                return
            }
            #expect(permission.tool == "ExitPlanMode")
            #expect(permission.plan?.hasPrefix("## Plan") == true)
            model.requests.first?.decline()
            try await eventually("the turn ends") { model.requests.isEmpty && composer.status != .running }
        }
    }
}

/// Types as the field does: the text, then where the caret is.
@MainActor
private func type(_ text: String, into composer: ComposerModel) {
    composer.text = text
    composer.caret(at: text.utf16.count, in: text)
}

@MainActor @Test func aMentionAndACommandAreCompletedAsTheOwnerTypes() async throws {
    try await withServer { server in
        let folder = URL(filePath: try server.folder("alpha"))
        try FileManager.default.createDirectory(at: folder.appending(path: "docs"), withIntermediateDirectories: true)
        try Data("package main\n".utf8).write(to: folder.appending(path: "main.go"))
        try Data("# Notes\n".utf8).write(to: folder.appending(path: "docs/notes.md"))

        try await desk(on: server) { model, composer in
            // A file of the session's folder, by a piece of its name.
            type("read @not", into: composer)
            try await eventually("the files") { composer.completion.isOpen && !composer.completion.isStale }
            #expect(composer.completion.options.map(\.label) == ["docs/notes.md"])
            #expect(composer.steer(.accept))
            #expect(composer.text == "read @docs/notes.md ")
            #expect(composer.caretAsked == 20)
            #expect(!composer.completion.isOpen)

            // A folder stays open for what is in it.
            type("@doc", into: composer)
            try await eventually("the folder") {
                !composer.completion.isStale && composer.completion.options.first?.label == "docs/"
            }
            #expect(composer.steer(.accept))
            #expect(composer.text == "@docs/")
            composer.caret(at: 6, in: composer.text)
            try await eventually("what is in the folder") {
                !composer.completion.isStale && composer.completion.options.contains { $0.label == "docs/notes.md" }
            }
            #expect(composer.steer(.dismiss))

            // Nothing by that name.
            type("@zzzz", into: composer)
            try await eventually("no matches") { composer.completion.note == "no matches" }

            // The agent's own commands, at the start of the message.
            type("/rev", into: composer)
            try await eventually("the commands", within: 20) {
                composer.completion.isOpen && !composer.completion.isStale
            }
            #expect(composer.completion.options.map(\.insert) == ["/review-mr"])
            #expect(composer.completion.options.first?.detail == "Review a merge request (user)")
            #expect(composer.steer(.accept))
            #expect(composer.text == "/review-mr ")
            #expect(model.pending.isEmpty)
        }
    }
}

/// A 1x1 transparent PNG.
private let dot = Data(
    base64Encoded: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==")!

@MainActor @Test func aPictureGoesWithTheMessage() async throws {
    try await withServer { server in
        try await desk(on: server) { model, composer in
            composer.attach([
                PickedFile(name: "dot.png", data: dot, isImage: true),
                // Not a picture, whatever it is called: the server looks at the bytes.
                PickedFile(name: "fake.png", data: Data("just words".utf8), isImage: true),
            ])
            try await eventually("the uploads") { !composer.attachments.isUploading }
            #expect(composer.attachments.pictures.map(\.name) == ["dot.png"])
            #expect(
                composer.attachments.failed.map(\.line)
                    == ["fake.png: only png, jpeg, gif and webp images are accepted"])

            composer.text = "describe"
            model.submit()
            try await eventually("the turn") {
                said(model).contains { $0.hasPrefix("assistant_message: ") && $0.contains("describe") }
                    && composer.status == .idle
            }
            // The agent got the picture's bytes, and the message keeps it.
            let answer = try #require(said(model).last)
            #expect(answer.contains("[image image/png \(dot.count) bytes]"))
            let chat = try #require(model.transcript?.chat)
            let mine = chat.order.compactMap { chat.items[$0] }.first { $0.kind == .userMessage }
            #expect(mine?.images?.count == 1)
            // Nothing is left in the tray, or on its way.
            #expect(composer.attachments.pictures.isEmpty)
            #expect(model.pending.isEmpty)
        }
    }
}

/// A picture sent with a message is shown under it, small, and opens whole
/// beside the talk.
@MainActor @Test func aSentPictureIsShownUnderItsMessage() async throws {
    try await withServer { server in
        try await desk(on: server) { model, composer in
            composer.attach([PickedFile(name: "dot.png", data: dot, isImage: true)])
            try await eventually("the upload") { !composer.attachments.isUploading }
            composer.text = "describe"
            model.submit()
            try await eventually("the turn") { said(model).count == 2 && composer.status == .idle }

            let chat = try #require(model.transcript?.chat)
            let id = try #require(chat.pictures.first)
            #expect(chat.pictures.count == 1)
            try await eventually("the picture") { model.pictures.states[id] == .ready }
            #expect(model.pictures.thumb(id) == dot)
            let shown = TranscriptRows.rows(of: chat, options: .init(pictures: model.pictures.states))
                .compactMap { row -> [TranscriptPicture]? in
                    if case .user(_, let images, _, _) = row.content { images } else { nil }
                }
            #expect(shown == [[TranscriptPicture(id: id, state: .ready)]])

            model.openPicture(id)
            let viewer = try #require(model.viewer)
            try await eventually("the whole picture") { viewer.phase != .loading }
            #expect(viewer.phase == .image(dot))
            #expect(viewer.title == "attached image")
        }
    }
}
