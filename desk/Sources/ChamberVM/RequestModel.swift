import ChamberCore
import ChamberWire
import Foundation
import Observation

/// Where the owner's answer to a request goes. A call throws when the
/// server did not take it; the error's description says why.
public protocol RequestAnswers: Sendable {
    func respond(_ answer: RespondRequest, to request: RequestID, in session: SessionID) async throws
}

/// One request waiting for the owner: its card, the answer being made and
/// the sending of it. It lives as long as the request is open, so a
/// half-made answer survives a look at another session.
@MainActor @Observable
public final class RequestModel: Identifiable {
    /// The control that sent the answer: only it reads "…ing".
    public enum Action: Equatable, Sendable {
        case allow, session, deny, submit, decline
    }

    /// How long a sent answer keeps the card busy while the request stays.
    public static let holding: Duration = .seconds(10)

    public let card: RequestCard
    /// The owner asked to deny and is giving the reason.
    public var denying = false
    public var reason = ""
    public var answers = QuestionAnswers()
    public var values = FormValues()
    public private(set) var acting: Action?
    /// Why the answer did not get through, until the next try.
    public private(set) var failure: String?

    @ObservationIgnored private let server: any RequestAnswers
    @ObservationIgnored private let sleep: @MainActor (Duration) async -> Void

    public init(
        _ card: RequestCard, answers server: any RequestAnswers,
        sleep: @escaping @MainActor (Duration) async -> Void = { try? await Task.sleep(for: $0) }
    ) {
        self.card = card
        self.server = server
        self.sleep = sleep
    }

    public nonisolated var id: RequestID { card.id }

    public func allow() { send(.allow, as: .allow) }

    public func allowForSession() { send(.allowForSession, as: .session) }

    /// Refuses, with the reason typed.
    public func deny() { send(.deny(reason), as: .deny) }

    /// Skips a question, declines a form.
    public func decline() { send(.deny(), as: .decline) }

    /// Every question has an answer; everything a form requires is filled.
    public var canSubmit: Bool {
        switch card.body {
        case .permission: false
        case .questions(let questions): answers.answered(of: questions) == questions.count
        case .form(_, let fields): values.isComplete(for: fields)
        }
    }

    /// How far the answers to several questions got, while some are open.
    public var progress: String? {
        guard case .questions(let questions) = card.body, !canSubmit else { return nil }
        return "\(answers.answered(of: questions)) of \(questions.count) answered"
    }

    /// Sends the answers to the questions, or the filled form.
    public func submit() {
        switch card.body {
        case .permission:
            return
        case .questions(let questions):
            if let answer = answers.answer(to: questions) { send(answer, as: .submit) }
        case .form(_, let fields):
            if values.isComplete(for: fields) { send(values.answer(to: fields), as: .submit) }
        }
    }

    private func send(_ answer: RespondRequest, as action: Action) {
        guard acting == nil else { return }
        acting = action
        failure = nil
        Task { [server, card] in
            do {
                try await server.respond(answer, to: card.id, in: card.sessionID)
            } catch {
                failure = "Couldn't send the answer: \(error)"
                acting = nil
                return
            }
            // Taken: the request leaves with the server's next word. If
            // it does not, the card is not left dead.
            await sleep(Self.holding)
            acting = nil
        }
    }
}
