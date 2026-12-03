import ChamberCore
import ChamberWire
import Foundation
import Testing

@testable import ChamberVM

// MARK: - Fakes

/// A server whose every answer to an answer waits for the test.
@MainActor
final class ScriptedAnswers: RequestAnswers {
    struct Sent: Equatable {
        var answer: RespondRequest
        var request: RequestID
        var session: SessionID
    }

    struct Refusal: Error, CustomStringConvertible {
        var description: String
    }

    private(set) var sent: [Sent] = []
    private var waiting: [CheckedContinuation<Void, any Error>] = []

    func respond(_ answer: RespondRequest, to request: RequestID, in session: SessionID) async throws {
        sent.append(Sent(answer: answer, request: request, session: session))
        try await withCheckedThrowingContinuation { waiting.append($0) }
    }

    var pending: Int { waiting.count }
    func accept() { waiting.removeFirst().resume() }
    func refuse(_ reason: String) { waiting.removeFirst().resume(throwing: Refusal(description: reason)) }
}

func permission(_ id: String = "r1", session: String = "s1", command: String = "make check") -> Request {
    Request(
        id: id, sessionId: session, kind: .permission, title: "Run command",
        payload: .object([
            "toolName": .string("Bash"), "input": .object(["command": .string(command)]), "suggestions": .array([]),
        ]), state: .pending)
}

func question(_ id: String = "q1", session: String = "s1") -> Request {
    func option(_ label: String) -> JSONValue { .object(["label": .string(label)]) }
    return Request(
        id: id, sessionId: session, kind: .question, title: "Question",
        payload: .object([
            "toolName": .string("AskUserQuestion"),
            "input": .object([
                "questions": .array([
                    .object([
                        "question": .string("Which option?"), "options": .array([option("Alpha"), option("Beta")]),
                    ]),
                    .object([
                        "question": .string("Which checks?"), "multiSelect": .bool(true),
                        "options": .array([option("lint"), option("tests")]),
                    ]),
                ])
            ]),
        ]), state: .pending)
}

private func form() -> Request {
    Request(
        id: "e1", sessionId: "s1", kind: .elicitation, title: "Deploy where?",
        payload: .object([
            "requestedSchema": .object([
                "required": .array([.string("env")]),
                "properties": .object(["env": .object(["type": .string("string")])]),
            ])
        ]), state: .pending)
}

@MainActor
struct Desk2 {
    let server = ScriptedAnswers()
    let sleep = ManualSleep()
    let model: RequestModel

    init(_ request: Request) {
        let sleep = sleep
        model = RequestModel(RequestCard(request, agent: .claude), answers: server) { await sleep.sleep($0) }
    }

    func sent() async throws {
        try await eventually("the answer goes out") { server.pending == 1 }
    }
}

// MARK: - Answering

@MainActor @Suite struct AnsweringPermissions {
    @Test func allowingSendsTheAnswerAndHoldsTheCard() async throws {
        let desk = Desk2(permission())
        #expect(desk.model.id == "r1")
        desk.model.allow()
        #expect(desk.model.acting == .allow)
        try await desk.sent()
        #expect(desk.server.sent == [.init(answer: .allow, request: "r1", session: "s1")])
        // A second press while the first is on its way does nothing.
        desk.model.allowForSession()
        desk.model.deny()
        desk.server.accept()
        try await eventually("the hold begins") { desk.sleep.asked == [RequestModel.holding] }
        // Taken: the card stays busy until the request leaves.
        #expect(desk.model.acting == .allow)
        #expect(desk.model.failure == nil)
        #expect(desk.server.sent.count == 1)
    }

    @Test func aCardNobodyTookAwayComesBackToLife() async throws {
        let desk = Desk2(permission())
        desk.model.allowForSession()
        #expect(desk.model.acting == .session)
        try await desk.sent()
        #expect(desk.server.sent.first?.answer == .allowForSession)
        desk.server.accept()
        try await eventually("the hold begins") { desk.sleep.asked == [RequestModel.holding] }
        desk.sleep.wake()
        try await eventually("the hold ends") { desk.model.acting == nil }
    }

    @Test func denyingTakesAReason() async throws {
        let desk = Desk2(permission())
        desk.model.denying = true
        desk.model.reason = " not on main "
        desk.model.deny()
        #expect(desk.model.acting == .deny)
        try await desk.sent()
        #expect(desk.server.sent.first?.answer == .deny("not on main"))
    }

    @Test func anAnswerThatDidNotGetThroughSaysWhy() async throws {
        let desk = Desk2(permission())
        desk.model.allow()
        try await desk.sent()
        desk.server.refuse("request not found")
        try await eventually("the refusal is taken") { desk.model.acting == nil }
        #expect(desk.model.failure == "Couldn't send the answer: request not found")
        // The next try starts clean.
        desk.model.allow()
        #expect(desk.model.failure == nil)
        try await eventually("it goes out again") { desk.server.sent.count == 2 }
    }
}

@MainActor @Suite struct AnsweringQuestions {
    @Test func theAnswerGoesOutOnceEveryQuestionHasOne() async throws {
        let desk = Desk2(question())
        guard case .questions(let questions) = desk.model.card.body else {
            Issue.record("not questions")
            return
        }
        #expect(!desk.model.canSubmit)
        #expect(desk.model.progress == "0 of 2 answered")
        desk.model.submit()
        #expect(desk.model.acting == nil)
        desk.model.answers.toggle("Beta", in: questions[0])
        #expect(desk.model.progress == "1 of 2 answered")
        desk.model.answers.toggle("lint", in: questions[1])
        #expect(desk.model.canSubmit)
        #expect(desk.model.progress == nil)
        desk.model.submit()
        #expect(desk.model.acting == .submit)
        try await desk.sent()
        #expect(desk.server.sent.first?.answer.answers == ["Which option?": ["Beta"], "Which checks?": ["lint"]])
        #expect(desk.server.sent.first?.answer.behavior == "allow")
    }

    @Test func aQuestionCanBeSkipped() async throws {
        let desk = Desk2(question())
        desk.model.decline()
        #expect(desk.model.acting == .decline)
        try await desk.sent()
        #expect(desk.server.sent.first?.answer == .deny())
    }
}

@MainActor @Suite struct AnsweringForms {
    @Test func theFormGoesOutOnceWhatIsRequiredIsFilled() async throws {
        let desk = Desk2(form())
        #expect(!desk.model.canSubmit)
        #expect(desk.model.progress == nil)
        desk.model.submit()
        #expect(desk.model.acting == nil)
        desk.model.values.set("prod", for: "env")
        #expect(desk.model.canSubmit)
        desk.model.submit()
        try await desk.sent()
        #expect(desk.server.sent.first?.answer.content == .object(["env": .string("prod")]))
    }

    @Test func aPermissionHasNothingToSubmit() {
        let desk = Desk2(permission())
        #expect(!desk.model.canSubmit)
        desk.model.submit()
        #expect(desk.model.acting == nil)
    }
}
