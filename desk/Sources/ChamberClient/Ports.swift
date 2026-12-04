import ChamberCore
import ChamberVM
import ChamberWire
import Foundation

// The view models read the server through their own protocols; these are
// the real server behind them.

extension APIClient: SessionsSource {}
extension APIClient: MessageSearch {}
extension APIClient: QuotaSource {}
extension APIClient: AccountSource {}

extension APIClient: HistorySource {
    public func latest(of session: SessionID) async throws -> HistoryPage {
        try await told { try await history(of: session) }
    }

    public func older(of session: SessionID, before: Int) async throws -> HistoryPage {
        try await told { try await history(of: session, before: before) }
    }

    public func events(of session: SessionID, after seq: Int) async throws -> [Event] {
        try await told { try await events(of: session, since: seq) }
    }

    /// Puts a failed call the way the transcript reads it.
    private func told<Answer>(_ call: () async throws -> Answer) async throws -> Answer {
        do {
            return try await call()
        } catch let error as APIError {
            var notFound = false
            if case .refused(status: 404, _, _) = error { notFound = true }
            throw HistoryUnavailable(reason: error.description, notFound: notFound)
        }
    }
}

extension APIClient: SessionActions {
    public func send(_ text: String, images: [String], to session: SessionID) async throws {
        try await sendMessage(text, images: images.isEmpty ? nil : images, to: session)
    }

    public func attach(_ image: Data, to session: SessionID) async throws -> String {
        try await uploadImage(image, to: session).id
    }
}

extension APIClient: RequestAnswers {}

extension APIClient: SessionKeeper {}

extension APIClient: SeenReporter {}

extension APIClient: SessionStarter {
    public func startWorktree(_ agent: AgentKind, in folder: String, branch: String, continuing: Bool) async throws
        -> SessionSnapshot
    {
        do {
            return try await createWorktree(agent: agent, cwd: folder, branch: branch, continuing: continuing)
        } catch APIError.refused(_, let message, Wire.codeBranchExists) {
            throw StartRefusal.existingBranch(message)
        } catch APIError.refused(_, let message, Wire.codeFolderGone) {
            throw StartRefusal.folder(message)
        } catch let error as APIError {
            throw StartRefusal.other(error.description)
        }
    }

    public func start(_ agent: AgentKind, in folder: String) async throws -> SessionSnapshot {
        do {
            return try await createSession(agent: agent, cwd: folder)
        } catch APIError.refused(_, let message, Wire.codeFolderGone) {
            throw StartRefusal.folder(message)
        } catch let error as APIError {
            throw StartRefusal.other(error.description)
        }
    }

    public func folders(at path: String, hidden: Bool) async throws -> FolderListing {
        do {
            return try await folders(under: path, hidden: hidden)
        } catch let error as APIError {
            throw StartRefusal.other(error.description)
        }
    }
}

extension APIClient: SessionSettings {
    public func choose(_ choice: ModelChoice, for session: SessionID) async throws -> SessionSnapshot {
        try await setModel(choice.model, effort: choice.effort, of: session)
    }

    public func setMode(_ mode: String, of session: SessionID) async throws -> SessionSnapshot {
        try await setPermissionMode(mode, of: session)
    }
}

extension APIClient: CompletionSource {}

extension APIClient: PictureSource {
    public func picture(_ id: String, of session: SessionID) async throws -> Data {
        try await image(id, of: session)
    }
}

extension APIClient: FileSource {
    public func file(_ path: String, in session: SessionID, upTo limit: Int) async throws -> FileHead {
        do {
            return try await fileHead(path, in: session, upTo: limit)
        } catch APIError.refused(status: 403, _, _) {
            throw FileUnavailable(reason: "this file is outside the session's folder")
        } catch APIError.refused(status: 404, _, _) {
            throw FileUnavailable(reason: "there is no such file")
        } catch let error as APIError {
            throw FileUnavailable(reason: error.description)
        }
    }
}

extension EventSocket: EventsSource {
    public func open() -> EventLine {
        let connection = connect()
        return EventLine(frames: connection.frames) { word in
            // A socket that cannot take a word is one the reader is about to
            // find broken.
            try? await connection.send(word)
        }
    }
}
extension APIClient: TerminalService {}

extension APIClient: ChangesSource {
    public func removeFolder(of session: SessionID, force: Bool) async throws -> SessionSnapshot {
        do {
            return try await removeWorktree(of: session, force: force)
        } catch APIError.refused(409, let message, _) where message.hasPrefix("worktree has uncommitted changes") {
            throw RemovalRefusal.dirty
        }
    }
}

extension APIClient: ExternalHistorySource {}

extension APIClient: ServerReportsSource {}
