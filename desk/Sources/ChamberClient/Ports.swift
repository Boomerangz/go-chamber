import ChamberCore
import ChamberVM
import ChamberWire
import Foundation

// The view models read the server through their own protocols; these are
// the real server behind them.

extension APIClient: SessionsSource {}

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
}

extension APIClient: RequestAnswers {}

extension EventSocket: EventsSource {
    public func open() -> AsyncThrowingStream<SocketFrame, any Error> {
        connect().frames
    }
}
