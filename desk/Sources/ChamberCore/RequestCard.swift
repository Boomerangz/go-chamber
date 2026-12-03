import ChamberWire
import Foundation

/// A request of an agent as the card that asks the owner shows it: a
/// permission to grant, questions to answer, or a form to fill.
public struct RequestCard: Equatable, Sendable, Identifiable {
    public enum Body: Equatable, Sendable {
        case permission(Permission)
        case questions([Question])
        /// An MCP server's form, with what it says beyond the title.
        case form(message: String?, fields: [Field])
    }

    /// What the agent wants to do. A command reads as the command, a plan
    /// as the plan, an edit names its file; raw is the whole input for
    /// whoever wants to see it.
    public struct Permission: Equatable, Sendable {
        public var tool: String?
        public var plan: String?
        public var command: String?
        /// What the agent says the command is for.
        public var note: String?
        public var path: String?
        public var raw: String?
        /// "Allow for session" means something here.
        public var perSession: Bool
        /// What allowing for the session adds.
        public var grants: [String]
    }

    public struct Option: Equatable, Sendable {
        public var label: String
        public var description: String?
        public var preview: String?

        public init(label: String, description: String? = nil, preview: String? = nil) {
            self.label = label
            self.description = description
            self.preview = preview
        }
    }

    public struct Question: Equatable, Sendable {
        public var text: String
        public var header: String?
        /// Several options can be taken at once.
        public var multi: Bool
        /// An answer of the owner's own is welcome.
        public var custom: Bool
        public var options: [Option]
    }

    public struct Field: Equatable, Sendable {
        public enum Kind: Equatable, Sendable {
            case text, number, flag
            case choice([String])
        }

        public var name: String
        public var label: String
        public var kind: Kind
        public var required: Bool
        public var description: String?
    }

    public var id: RequestID
    public var sessionID: SessionID
    /// What kind of thing waits: "Requires approval", "Requires answer",
    /// "Requires input".
    public var keyword: String
    public var title: String
    public var prompt: String?
    public var body: Body

    /// agent is the session's: Codex and the native agent can always
    /// allow for the session.
    public init(_ request: Request, agent: AgentKind?) {
        id = request.id
        sessionID = request.sessionId
        let payload = request.payload
        let input = payload["input"]
        let title = Self.words(request.title)
        let prompt = Self.words(request.prompt)
        switch request.kind {
        case .question:
            keyword = "Requires answer"
            self.title = title ?? "Question"
            self.prompt = prompt
            body = .questions(Self.questions(in: input))
        case .elicitation:
            keyword = "Requires input"
            self.title = title ?? "Input requested"
            self.prompt = nil
            let message = Self.words(payload["message"].text)
            body = .form(message: message == title ? nil : message, fields: Self.fields(in: payload["requestedSchema"]))
        default:
            let tool = Self.words(payload["toolName"].text)
            keyword = "Requires approval"
            self.title = title ?? tool ?? "Permission required"
            let command = input["command"].text
            self.prompt = prompt.flatMap { Self.repeats($0, command: command) ? nil : $0 }
            let suggestions = payload["suggestions"]
            body = .permission(
                Self.permission(
                    tool: tool, input: input,
                    perSession: suggestions != nil && suggestions != .null || agent == .codex || agent == .native,
                    grants: Self.grants(of: suggestions)))
        }
    }

    /// The requests of a session in the order they were opened; one
    /// without a time comes last.
    public static func inOrder(_ requests: [Request]) -> [Request] {
        requests.sorted { a, b in
            switch (a.openedAt, b.openedAt) {
            case (let x?, let y?) where x != y: x < y
            case (.some, nil): true
            case (nil, .some): false
            default: a.id < b.id
            }
        }
    }

    // MARK: - Reading the payload

    private static let editTools: Set<String> = ["Edit", "MultiEdit", "Write", "NotebookEdit"]

    private static func permission(tool: String?, input: JSONValue?, perSession: Bool, grants: [String]) -> Permission {
        var permission = Permission(tool: tool, perSession: perSession, grants: grants)
        // ExitPlanMode asks to leave plan mode; its plan reads better as text.
        if tool == "ExitPlanMode", let plan = input["plan"].text {
            permission.plan = plan
            return permission
        }
        permission.raw = ToolText.input(input)
        if let command = input["command"].text {
            permission.command = command
            permission.note = words(input["description"].text)
        } else if let tool, editTools.contains(tool) {
            permission.path = ["file_path", "notebook_path", "path"].lazy.compactMap { input[$0].text }.first
        }
        return permission
    }

    /// The prompt is only "<agent> wants to run: <command>", and the block
    /// under it shows the command anyway.
    private static func repeats(_ prompt: String, command: String?) -> Bool {
        func flat(_ text: String) -> String {
            text.split(whereSeparator: \.isWhitespace).joined(separator: " ")
        }
        guard let command, case let command = flat(command), !command.isEmpty else { return false }
        let said = flat(prompt)
        guard said.hasSuffix(command) else { return false }
        var lead = said.dropLast(command.count).lowercased()[...]
        while lead.last == " " { lead.removeLast() }
        if lead.last == ":" { lead.removeLast() }
        while lead.last == " " { lead.removeLast() }
        let words = lead.split(separator: " ")
        guard words.count == 3 || words.count == 4, let verb = words.last, verb == "run" || verb == "execute" else {
            return false
        }
        return words.dropLast().suffix(2).elementsEqual(["wants", "to"])
    }

    private static func questions(in input: JSONValue?) -> [Question] {
        input["questions"].list.compactMap { question in
            guard let text = question["question"].text else { return nil }
            return Question(
                text: text, header: words(question["header"].text), multi: question["multiSelect"] == .bool(true),
                custom: question["custom"] != .bool(false),
                options: question["options"].list.compactMap { option in
                    guard let label = option["label"].text else { return nil }
                    return Option(
                        label: label, description: words(option["description"].text),
                        preview: words(option["preview"].text))
                })
        }
    }

    private static func fields(in schema: JSONValue?) -> [Field] {
        guard case .object(let properties)? = schema["properties"] else { return [] }
        let required = Set(schema["required"].list.compactMap(\.text))
        let fields = properties.map { name, schema in
            let field: JSONValue? = schema
            let kind: Field.Kind
            let options = field["enum"].list.compactMap(\.text)
            switch field["type"].text {
            case "boolean": kind = .flag
            case _ where !options.isEmpty: kind = .choice(options)
            case "number", "integer": kind = .number
            default: kind = .text
            }
            return Field(
                name: name, label: words(field["title"].text) ?? name, kind: kind, required: required.contains(name),
                description: words(field["description"].text))
        }
        // A JSON object keeps no order: what must be filled first, then
        // by name.
        return fields.sorted { ($0.required ? 0 : 1, $0.name) < ($1.required ? 0 : 1, $1.name) }
    }

    /// What "Allow for session" would add, from the suggestions Claude
    /// sends: rules such as Bash(npm test:*), a mode, more directories.
    private static func grants(of suggestions: JSONValue?) -> [String] {
        suggestions.list.compactMap { suggestion in
            switch suggestion["type"].text {
            case "addRules", "replaceRules":
                let names = suggestion["rules"].list.compactMap { rule -> String? in
                    guard let tool = words(rule["toolName"].text) else { return nil }
                    return words(rule["ruleContent"].text).map { "\(tool)(\($0))" } ?? tool
                }
                return names.isEmpty
                    ? nil : "\(names.count == 1 ? "adds rule" : "adds rules"): \(names.joined(separator: ", "))"
            case "setMode":
                return suggestion["mode"].text.map { "sets mode: \($0)" }
            case "addDirectories":
                let folders = suggestion["directories"].list.compactMap(\.text)
                return folders.isEmpty
                    ? nil
                    : "\(folders.count == 1 ? "adds directory" : "adds directories"): \(folders.joined(separator: ", "))"
            default:
                return nil
            }
        }
    }

    /// A text with something in it, trimmed.
    private static func words(_ text: String?) -> String? {
        guard let trimmed = text?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else { return nil }
        return trimmed
    }
}

extension RequestCard.Permission {
    fileprivate init(tool: String?, perSession: Bool, grants: [String]) {
        self.init(
            tool: tool, plan: nil, command: nil, note: nil, path: nil, raw: nil, perSession: perSession, grants: grants)
    }
}

// MARK: - Answers

extension RespondRequest {
    public static let allow = RespondRequest(behavior: Wire.behaviorAllow, message: "", allowForSession: false)
    public static let allowForSession = RespondRequest(
        behavior: Wire.behaviorAllow, message: "", allowForSession: true)

    /// A refusal, with the reason for the agent to read.
    public static func deny(_ reason: String = "") -> RespondRequest {
        RespondRequest(
            behavior: Wire.behaviorDeny, message: reason.trimmingCharacters(in: .whitespacesAndNewlines),
            allowForSession: false)
    }
}

/// The owner's answers to a card of questions while they are being made.
public struct QuestionAnswers: Equatable, Sendable {
    private var picked: [String: [String]] = [:]
    private var other: [String: String] = [:]

    public init() {}

    /// Takes an option, or lets it go. A question with one answer keeps
    /// the last option taken and drops what was typed.
    public mutating func toggle(_ label: String, in question: RequestCard.Question) {
        guard question.multi else {
            picked[question.text] = [label]
            other[question.text] = nil
            return
        }
        var labels = picked[question.text] ?? []
        if let at = labels.firstIndex(of: label) { labels.remove(at: at) } else { labels.append(label) }
        picked[question.text] = labels
    }

    /// An answer of the owner's own. For a question with one answer it
    /// takes the place of the option.
    public mutating func type(_ text: String, in question: RequestCard.Question) {
        other[question.text] = text
        if !question.multi, !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            picked[question.text] = nil
        }
    }

    public func isPicked(_ label: String, in question: RequestCard.Question) -> Bool {
        picked[question.text]?.contains(label) == true
    }

    public func typed(in question: RequestCard.Question) -> String {
        other[question.text] ?? ""
    }

    /// What the question is answered with.
    public func labels(for question: RequestCard.Question) -> [String] {
        let typed = typed(in: question).trimmingCharacters(in: .whitespacesAndNewlines)
        let options = picked[question.text] ?? []
        if question.multi { return options + (typed.isEmpty ? [] : [typed]) }
        return typed.isEmpty ? Array(options.prefix(1)) : [typed]
    }

    public func answered(of questions: [RequestCard.Question]) -> Int {
        questions.count { !labels(for: $0).isEmpty }
    }

    /// The answer to send, once every question has one.
    public func answer(to questions: [RequestCard.Question]) -> RespondRequest? {
        guard answered(of: questions) == questions.count else { return nil }
        var answer = RespondRequest.allow
        answer.answers = Dictionary(questions.map { ($0.text, labels(for: $0)) }) { first, _ in first }
        return answer
    }
}

/// What the owner filled into a form.
public struct FormValues: Equatable, Sendable {
    private var texts: [String: String] = [:]
    private var flags: [String: Bool] = [:]

    public init() {}

    public mutating func set(_ text: String, for name: String) { texts[name] = text }
    public mutating func set(_ flag: Bool, for name: String) { flags[name] = flag }
    public func text(of name: String) -> String { texts[name] ?? "" }
    public func flag(of name: String) -> Bool { flags[name] ?? false }

    /// Everything that must be filled is.
    public func isComplete(for fields: [RequestCard.Field]) -> Bool {
        fields.allSatisfy { field in
            !field.required || field.kind == .flag
                || !text(of: field.name).trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        }
    }

    /// The form as the server takes it: numbers as numbers, a field left
    /// empty left out.
    public func answer(to fields: [RequestCard.Field]) -> RespondRequest {
        var content: [String: JSONValue] = [:]
        for field in fields {
            let text = text(of: field.name)
            switch field.kind {
            case .flag: content[field.name] = .bool(flag(of: field.name))
            case _ where text.isEmpty: continue
            case .number: content[field.name] = Double(text).map(JSONValue.number) ?? .string(text)
            case .text, .choice: content[field.name] = .string(text)
            }
        }
        var answer = RespondRequest.allow
        answer.content = .object(content)
        return answer
    }
}

// MARK: - JSON, read leniently

extension JSONValue? {
    /// A field of an object; nil for anything else.
    fileprivate subscript(key: String) -> JSONValue? {
        guard case .object(let fields)? = self else { return nil }
        return fields[key]
    }

    fileprivate var text: String? {
        guard case .string(let text)? = self else { return nil }
        return text
    }

    fileprivate var list: [JSONValue?] {
        guard case .array(let items)? = self else { return [] }
        return items
    }
}
