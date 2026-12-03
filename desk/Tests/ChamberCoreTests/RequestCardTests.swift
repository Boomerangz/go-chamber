import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

private func json(_ text: String) -> JSONValue {
    // swift-format-ignore: NeverForceUnwrap
    try! WireCoding.decoder.decode(JSONValue.self, from: Data(text.utf8))
}

private func request(
    _ kind: RequestKind = .permission, title: String? = nil, prompt: String? = nil, payload: String? = nil
) -> Request {
    Request(
        id: "r1", sessionId: "s1", kind: kind, title: title, prompt: prompt, payload: payload.map(json),
        state: .pending)
}

@Suite struct PermissionCards {
    @Test func aCommandIsShownAsTheCommand() throws {
        let card = RequestCard(
            request(
                title: "Run command", prompt: "Claude wants to run: make  check",
                payload: """
                    {"toolName":"Bash","input":{"command":"make check","description":"Run the checks"},
                     "suggestions":[{"type":"addRules","rules":[{"toolName":"Bash","ruleContent":"make:*"}]}]}
                    """), agent: .claude)
        #expect(card.id == "r1")
        #expect(card.sessionID == "s1")
        #expect(card.keyword == "Requires approval")
        #expect(card.title == "Run command")
        // The prompt only repeats the command the block shows anyway.
        #expect(card.prompt == nil)
        guard case .permission(let permission) = card.body else {
            Issue.record("not a permission")
            return
        }
        #expect(permission.tool == "Bash")
        #expect(permission.command == "make check")
        #expect(permission.note == "Run the checks")
        #expect(permission.plan == nil)
        #expect(permission.path == nil)
        #expect(permission.raw?.contains("\"command\": \"make check\"") == true)
        #expect(permission.perSession)
        #expect(permission.grants == ["adds rule: Bash(make:*)"])
    }

    @Test func aPromptThatSaysMoreIsKept() {
        let payload = #"{"toolName":"Bash","input":{"command":"rm -rf build"}}"#
        #expect(
            RequestCard(request(prompt: "Removes the build folder", payload: payload), agent: .claude).prompt
                == "Removes the build folder")
        #expect(
            RequestCard(request(prompt: "wants to execute rm -rf build", payload: payload), agent: .claude).prompt
                == nil)
        #expect(
            RequestCard(request(prompt: "Claude wants to run:\nrm  -rf build", payload: payload), agent: .claude)
                .prompt == nil)
        #expect(
            RequestCard(request(prompt: "Someone else wants to run: rm -rf build", payload: payload), agent: .claude)
                .prompt == "Someone else wants to run: rm -rf build")
        #expect(RequestCard(request(prompt: "  ", payload: payload), agent: .claude).prompt == nil)
    }

    @Test func theTitleFallsBackToTheToolThenToWords() {
        #expect(RequestCard(request(payload: #"{"toolName":"WebFetch"}"#), agent: .claude).title == "WebFetch")
        #expect(RequestCard(request(), agent: .claude).title == "Permission required")
        #expect(RequestCard(request(title: " "), agent: .claude).title == "Permission required")
    }

    @Test func aPlanIsShownAsThePlan() {
        let card = RequestCard(
            request(
                title: "Ready to code?",
                payload: ###"{"toolName":"ExitPlanMode","input":{"plan":"## Plan\n\n1. Read"}}"###), agent: .claude)
        guard case .permission(let permission) = card.body else {
            Issue.record("not a permission")
            return
        }
        #expect(permission.plan == "## Plan\n\n1. Read")
        #expect(permission.command == nil)
        #expect(permission.raw == nil)
        // Only ExitPlanMode's plan is one.
        let other = RequestCard(request(payload: #"{"toolName":"Bash","input":{"plan":"x"}}"#), agent: .claude)
        guard case .permission(let plain) = other.body else { return }
        #expect(plain.plan == nil)
        #expect(plain.raw != nil)
    }

    @Test func anEditNamesItsFile() {
        for key in ["file_path", "notebook_path", "path"] {
            let card = RequestCard(
                request(payload: #"{"toolName":"Edit","input":{"\#(key)":"/p/a.go","old_string":"a"}}"#),
                agent: .claude)
            guard case .permission(let permission) = card.body else { continue }
            #expect(permission.path == "/p/a.go")
            #expect(permission.command == nil)
            #expect(permission.raw != nil)
        }
    }

    @Test func anythingElseShowsItsInputAsItIs() {
        let card = RequestCard(
            request(payload: #"{"toolName":"WebFetch","input":{"url":"https://x"}}"#), agent: .claude)
        guard case .permission(let permission) = card.body else { return }
        #expect(permission.raw == "{\n  \"url\": \"https://x\"\n}")
        #expect(permission.command == nil)
        #expect(permission.path == nil)
        let bare = RequestCard(request(payload: #"{"toolName":"WebFetch"}"#), agent: .claude)
        guard case .permission(let nothing) = bare.body else { return }
        #expect(nothing.raw == nil)
    }

    @Test func allowingForTheSessionIsOfferedWhereItMeansSomething() {
        func perSession(_ payload: String, _ agent: AgentKind?) -> Bool {
            guard case .permission(let permission) = RequestCard(request(payload: payload), agent: agent).body else {
                return false
            }
            return permission.perSession
        }
        #expect(!perSession(#"{"toolName":"Bash"}"#, .claude))
        #expect(!perSession(#"{"toolName":"Bash","suggestions":null}"#, .claude))
        #expect(perSession(#"{"toolName":"Bash","suggestions":[]}"#, .claude))
        #expect(perSession(#"{"toolName":"command"}"#, .codex))
        #expect(perSession(#"{"toolName":"command"}"#, .native))
        #expect(!perSession(#"{"toolName":"command"}"#, nil))
    }

    @Test func whatAllowingForTheSessionAddsIsSpelledOut() {
        func grants(_ suggestions: String) -> [String] {
            let payload = #"{"toolName":"Bash","suggestions":\#(suggestions)}"#
            guard case .permission(let permission) = RequestCard(request(payload: payload), agent: .claude).body
            else { return [] }
            return permission.grants
        }
        #expect(
            grants(
                #"[{"type":"addRules","rules":[{"toolName":"Bash","ruleContent":"npm test:*"},{"toolName":"Read"},{"ruleContent":"x"},7]}]"#
            ) == ["adds rules: Bash(npm test:*), Read"])
        #expect(
            grants(#"[{"type":"replaceRules","rules":[{"toolName":"Edit","ruleContent":""}]}]"#) == ["adds rule: Edit"])
        #expect(grants(#"[{"type":"setMode","mode":"acceptEdits"}]"#) == ["sets mode: acceptEdits"])
        #expect(grants(#"[{"type":"addDirectories","directories":["/a"]}]"#) == ["adds directory: /a"])
        #expect(
            grants(#"[{"type":"addDirectories","directories":["/a","/b",3]},{"type":"setMode","mode":"plan"}]"#)
                == ["adds directories: /a, /b", "sets mode: plan"])
        #expect(
            grants(
                #"[{"type":"addRules","rules":[]},{"type":"mystery"},"x",{"type":"addDirectories","directories":[]}]"#
            ).isEmpty)
        #expect(grants("{}").isEmpty)
    }
}

@Suite struct QuestionCards {
    private let asked = RequestCard(
        request(
            .question, title: "Question", prompt: "Claude has a question",
            payload: """
                {"toolName":"AskUserQuestion","input":{"questions":[
                  {"question":"Which option?","header":"Choice","multiSelect":false,
                   "options":[{"label":"Alpha","description":"first"},{"label":"Beta","preview":"b()"},{"nolabel":1}]},
                  {"question":"Which checks?","multiSelect":true,"custom":false,
                   "options":[{"label":"lint"},{"label":"tests"}]},
                  {"noquestion":true}
                ]}}
                """), agent: .claude)

    private var questions: [RequestCard.Question] {
        guard case .questions(let questions) = asked.body else { return [] }
        return questions
    }

    @Test func eachQuestionComesWithItsOptions() {
        #expect(asked.keyword == "Requires answer")
        #expect(asked.title == "Question")
        #expect(asked.prompt == "Claude has a question")
        #expect(questions.map(\.text) == ["Which option?", "Which checks?"])
        #expect(questions.map(\.header) == ["Choice", nil])
        #expect(questions.map(\.multi) == [false, true])
        #expect(questions.map(\.custom) == [true, false])
        #expect(
            questions[0].options == [
                .init(label: "Alpha", description: "first"), .init(label: "Beta", preview: "b()"),
            ])
        #expect(RequestCard(request(.question), agent: .claude).title == "Question")
        guard case .questions(let none) = RequestCard(request(.question), agent: .claude).body else { return }
        #expect(none.isEmpty)
    }

    @Test func oneChoiceReplacesTheOther() {
        var answers = QuestionAnswers()
        answers.toggle("Alpha", in: questions[0])
        answers.toggle("Beta", in: questions[0])
        #expect(answers.labels(for: questions[0]) == ["Beta"])
        #expect(answers.isPicked("Beta", in: questions[0]))
        #expect(!answers.isPicked("Alpha", in: questions[0]))
    }

    @Test func severalChoicesAddUpAndComeOffAgain() {
        var answers = QuestionAnswers()
        answers.toggle("tests", in: questions[1])
        answers.toggle("lint", in: questions[1])
        #expect(answers.labels(for: questions[1]) == ["tests", "lint"])
        answers.toggle("tests", in: questions[1])
        #expect(answers.labels(for: questions[1]) == ["lint"])
    }

    @Test func aTypedAnswerTakesTheSingleChoice() {
        var answers = QuestionAnswers()
        answers.toggle("Alpha", in: questions[0])
        answers.type("  Gamma ", in: questions[0])
        #expect(answers.labels(for: questions[0]) == ["Gamma"])
        #expect(!answers.isPicked("Alpha", in: questions[0]))
        #expect(answers.typed(in: questions[0]) == "  Gamma ")
        // Picking an option after all clears what was typed.
        answers.toggle("Beta", in: questions[0])
        #expect(answers.labels(for: questions[0]) == ["Beta"])
        #expect(answers.typed(in: questions[0]) == "")
        // Blank text is no answer and takes nothing away.
        answers.type("  ", in: questions[0])
        #expect(answers.labels(for: questions[0]) == ["Beta"])
    }

    @Test func aTypedAnswerJoinsSeveralChoices() {
        var answers = QuestionAnswers()
        answers.toggle("lint", in: questions[1])
        answers.type("vet", in: questions[1])
        #expect(answers.labels(for: questions[1]) == ["lint", "vet"])
    }

    @Test func theAnswerGoesOutOnlyWhenEveryQuestionHasOne() {
        var answers = QuestionAnswers()
        #expect(answers.answered(of: questions) == 0)
        #expect(answers.answer(to: questions) == nil)
        answers.toggle("Alpha", in: questions[0])
        #expect(answers.answered(of: questions) == 1)
        #expect(answers.answer(to: questions) == nil)
        answers.toggle("lint", in: questions[1])
        answers.toggle("tests", in: questions[1])
        #expect(
            answers.answer(to: questions)
                == RespondRequest(
                    behavior: "allow", message: "", allowForSession: false,
                    answers: ["Which option?": ["Alpha"], "Which checks?": ["lint", "tests"]]))
        // No questions: nothing to wait for.
        #expect(QuestionAnswers().answer(to: [])?.answers == [:])
    }
}

@Suite struct InputCards {
    private let asked = RequestCard(
        request(
            .elicitation, title: "Deploy where?",
            payload: """
                {"message":"Deploy where?","requestedSchema":{"required":["env"],"properties":{
                  "env":{"type":"string","title":"Environment","enum":["staging","prod"]},
                  "replicas":{"type":"integer","description":"How many"},
                  "ratio":{"type":"number"},
                  "dry":{"type":"boolean","title":"Dry run"},
                  "note":{"type":"string"},
                  "odd":7
                }}}
                """), agent: .codex)

    private var fields: [RequestCard.Field] {
        guard case .form(_, let fields) = asked.body else { return [] }
        return fields
    }

    @Test func theFormAsksForWhatTheSchemaNames() {
        #expect(asked.keyword == "Requires input")
        #expect(asked.title == "Deploy where?")
        // The message is the title: said once.
        guard case .form(let message, _) = asked.body else {
            Issue.record("not a form")
            return
        }
        #expect(message == nil)
        // What must be filled comes first, then by name.
        #expect(fields.map(\.name) == ["env", "dry", "note", "odd", "ratio", "replicas"])
        #expect(fields.map(\.label) == ["Environment", "Dry run", "note", "odd", "ratio", "replicas"])
        #expect(
            fields.map(\.kind) == [.choice(["staging", "prod"]), .flag, .text, .text, .number, .number])
        #expect(fields.map(\.required) == [true, false, false, false, false, false])
        #expect(fields.last?.description == "How many")
    }

    @Test func aMessageThatSaysMoreThanTheTitleIsShown() {
        let card = RequestCard(
            request(.elicitation, title: "github", payload: #"{"message":"Pick a repository"}"#), agent: .codex)
        guard case .form(let message, let fields) = card.body else { return }
        #expect(message == "Pick a repository")
        #expect(fields.isEmpty)
        #expect(RequestCard(request(.elicitation), agent: .codex).title == "Input requested")
    }

    @Test func whatWasFilledGoesOutTyped() {
        var values = FormValues()
        values.set("staging", for: "env")
        values.set("3", for: "replicas")
        values.set("0.5", for: "ratio")
        values.set("", for: "note")
        #expect(values.text(of: "env") == "staging")
        #expect(values.text(of: "note") == "")
        #expect(!values.flag(of: "dry"))
        #expect(
            values.answer(to: fields)
                == RespondRequest(
                    behavior: "allow", message: "", allowForSession: false,
                    content: .object([
                        "env": .string("staging"), "replicas": .number(3), "ratio": .number(0.5),
                        "dry": .bool(false),
                    ])))
        values.set(true, for: "dry")
        #expect(values.flag(of: "dry"))
        values.set("many", for: "replicas")
        guard case .object(let content)? = values.answer(to: fields).content else { return }
        #expect(content["dry"] == .bool(true))
        // Not a number: left for the server to refuse, as typed.
        #expect(content["replicas"] == .string("many"))
    }

    @Test func whatMustBeFilledHoldsTheAnswerBack() {
        var values = FormValues()
        #expect(!values.isComplete(for: fields))
        values.set(" ", for: "env")
        #expect(!values.isComplete(for: fields))
        values.set("prod", for: "env")
        #expect(values.isComplete(for: fields))
    }
}

@Suite struct Answers {
    @Test func theShortAnswers() {
        #expect(RespondRequest.allow == RespondRequest(behavior: "allow", message: "", allowForSession: false))
        #expect(
            RespondRequest.allowForSession == RespondRequest(behavior: "allow", message: "", allowForSession: true))
        #expect(
            RespondRequest.deny(" not now ")
                == RespondRequest(behavior: "deny", message: "not now", allowForSession: false))
        #expect(RespondRequest.deny() == RespondRequest(behavior: "deny", message: "", allowForSession: false))
    }

    @Test func requestsWaitInTheOrderTheyWereOpened() {
        let early = Date(timeIntervalSince1970: 100)
        func at(_ id: String, _ date: Date?) -> Request {
            Request(id: id, sessionId: "s1", kind: .permission, state: .pending, openedAt: date)
        }
        let sorted = RequestCard.inOrder([
            at("c", nil), at("b", early.addingTimeInterval(5)), at("a", early.addingTimeInterval(5)), at("z", early),
        ])
        #expect(sorted.map(\.id) == ["z", "a", "b", "c"])
    }
}
