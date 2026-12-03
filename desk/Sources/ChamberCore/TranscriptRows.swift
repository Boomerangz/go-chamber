import ChamberWire
import Foundation

/// One line of an item that is a line: a tool, a command, a file, a hook, a
/// subagent's head, a folded run, or the "+" line of something folded.
public struct TranscriptLine: Equatable, Sendable {
    public enum Icon: Equatable, Sendable {
        case tool, command, file, hook, subagent, run
        /// No icon: the line only opens what is folded under it.
        case fold
    }

    public enum State: Equatable, Sendable {
        case settled
        /// Pending or streaming: not settled yet.
        case live
        case failed
        case stopped
    }

    /// A bracketed note on the line: an exit code, a hook's outcome.
    public struct Tag: Equatable, Sendable {
        public enum Tone: Equatable, Sendable {
            case quiet, bad, struck
        }

        public var text: String
        public var tone: Tone

        public init(_ text: String, _ tone: Tone = .quiet) {
            self.text = text
            self.tone = tone
        }
    }

    public var icon: Icon
    /// What a machine reads: the command, the tool's name, the path.
    public var code: String?
    /// What the line says in words.
    public var words: String?
    /// More of the same, cut where the line ends.
    public var preview: String?
    public var tags: [Tag] = []
    public var state: State = .settled
    /// Whether what is folded under the line shows; nil when nothing is.
    public var open: Bool?
}

/// A row of the transcript, top to bottom, ready to be drawn.
public struct TranscriptRow: Equatable, Identifiable, Sendable {
    /// The line at the left of rows that sit under something.
    public enum Rail: Equatable, Sendable {
        case none, solid
        /// Under a subagent still at work.
        case dashed
    }

    public enum Content: Equatable, Sendable {
        /// The owner's words. folded is nil for a short message, else
        /// whether the long one is cut.
        case user(text: String, images: [TranscriptPicture], viaMCP: Bool, folded: Bool?)
        /// The owner's words on their way to the server, and how far they
        /// got.
        case outgoing(text: String, note: String)
        case assistant(text: String, streaming: Bool)
        case plan(text: String)
        /// Reasoning behind its fold: where the thought started or, while it
        /// streams, its newest line.
        case thought(label: String, preview: String?, streaming: Bool, open: Bool)
        /// Reasoning, opened.
        case thinking(text: String)
        case line(TranscriptLine)
        /// Plain output: what a command printed, a tool's input. A long one
        /// shows its end: earlier counts the lines cut before it, 0 once
        /// the owner asked for all of it, nil when it was never long.
        case block(label: String?, text: String, earlier: Int?)
        /// A question its cut-off turn never got answered.
        case question(String)
        case error(keyword: String, text: String)
        /// What was decided on a request. name is nil when the answer is
        /// the record.
        case decision(keyword: String, name: String?, denied: Bool, viaMCP: Bool, text: String?)
        /// What a finished turn cost, or how it was cut short.
        case foot(keyword: String?, text: String)
        /// What follows came while the owner was away.
        case newMark
    }

    public var id: String
    /// How deep the row sits under subagents and opened runs.
    public var depth: Int
    public var rail: Rail
    /// The turn's number, on the row that opens it.
    public var turn: Int?
    public var content: Content

    public init(id: String, depth: Int = 0, rail: Rail = .none, turn: Int? = nil, content: Content) {
        self.id = id
        self.depth = depth
        self.rail = rail
        self.turn = turn
        self.content = content
    }

    /// The id to toggle when the row is pressed: lines that fold something,
    /// thoughts and long messages of the owner.
    public var toggles: String? {
        switch content {
        case .line(let line): line.open == nil ? nil : id
        case .thought: id
        case .user(_, _, _, let folded): folded == nil ? nil : id
        case .block(_, _, let earlier): earlier == nil ? nil : id
        default: nil
        }
    }
}

public enum TranscriptRows {
    public struct Options: Equatable, Sendable {
        public var hooks: HookVisibility
        /// The session's folder: paths inside it are written from it.
        public var folder: String?
        /// The rows the owner opened that start closed, and closed that
        /// start open.
        public var toggled: Set<String>
        /// How far the pictures of the owner's messages got. One nobody
        /// has asked for yet is on its way.
        public var pictures: [String: PictureState]
        /// The first item that came while the owner was away.
        public var firstNew: ItemID?

        public init(
            hooks: HookVisibility = .objected, folder: String? = nil, toggled: Set<String> = [],
            pictures: [String: PictureState] = [:], firstNew: ItemID? = nil
        ) {
            self.hooks = hooks
            self.folder = folder
            self.toggled = toggled
            self.pictures = pictures
            self.firstNew = firstNew
        }
    }

    /// A message of the owner's this long folds behind "show more": a
    /// pasted log should not push the answer off screen.
    static let longLines = 20
    static let longCharacters = 2000
    /// Output longer than this shows its last lines until asked for whole:
    /// what a command ended with says the most.
    static let blockLines = 40

    /// The start of a long message: what is read while it stays folded.
    static func head(of text: String) -> String {
        let lines = text.split(separator: "\n", omittingEmptySubsequences: false)
        return String(lines.prefix(longLines).joined(separator: "\n").prefix(longCharacters))
    }

    /// The transcript as rows.
    public static func rows(of chat: ChatState, options: Options = Options()) -> [TranscriptRow] {
        var order = chat.order
        var items = chat.items
        if !chat.unknownEvents.isEmpty {
            let events = Dictionary(grouping: chat.unknownEvents, by: \.after)
            order = []
            func appendEvents(after item: ItemID?) {
                for event in events[item] ?? [] {
                    let id = "server-event-\(event.seq)"
                    items[id] = Item(
                        id: id, sessionId: "", kind: .unknown(event.name), status: .completed, name: event.name)
                    order.append(id)
                }
            }
            appendEvents(after: nil)
            for id in chat.order {
                order.append(id)
                appendEvents(after: id)
            }
        }
        let shown = ItemTree.prune(ItemTree.nodes(order: order, items: items)) {
            ItemTree.shows($0, hooks: options.hooks)
        }
        var builder = Builder(options: options)
        var turn = 0
        let listed = ItemTree.withoutAnsweredQuestions(shown)
        // The mark stands before a row: the first one shown from the item
        // that is new, which starts a run of tool lines of its own.
        let new = firstShown(from: options.firstNew, in: chat.order, among: listed)
        for node in ToolGroups.fold(listed, split: new) {
            if node.item.id == new { builder.rows.append(TranscriptRow(id: "new", content: .newMark)) }
            let first = builder.rows.count
            if let run = node.group {
                builder.run(run, id: node.item.id)
            } else {
                builder.item(node, depth: 0, rail: .none)
            }
            if node.group == nil, node.item.kind == .userMessage, builder.rows.count > first {
                turn += 1
                builder.rows[first].turn = turn
            }
            if let result = chat.turnResults[node.lastItemID], let foot = foot(of: result) {
                builder.rows.append(TranscriptRow(id: node.lastItemID + "#foot", content: foot))
            }
        }
        return builder.rows
    }

    /// The first item at or after id, in the transcript's order, that has
    /// a row of its own.
    static func firstShown(from id: ItemID?, in order: [ItemID], among rows: [ItemNode]) -> ItemID? {
        guard let id, let start = order.firstIndex(of: id) else { return nil }
        let shown = Set(rows.map(\.item.id))
        return order[start...].first(where: shown.contains)
    }

    /// The messages the transcript does not have yet, as the rows that
    /// follow it.
    public static func outgoing(_ pending: [Outgoing], offline: Bool) -> [TranscriptRow] {
        pending.map {
            TranscriptRow(
                id: "out:\($0.key)",
                content: .outgoing(text: $0.shown, note: Composer.note(for: $0, offline: offline)))
        }
    }

    /// Why a turn ended before it was done, after its keyword.
    private static func cutOff(_ reason: ExitReason) -> String? {
        switch reason {
        case .crashed: "the agent exited"
        case .serverRestart: "go-chamber restarted"
        case .quota: "the subscription limit was reached"
        default: nil
        }
    }

    /// Closes a finished turn with what its result says it cost, and records
    /// a turn the owner stopped or one that was cut off.
    static func foot(of result: TurnResult) -> TranscriptRow.Content? {
        var parts: [String] = []
        if let tokens = result.inputTokens, tokens != 0 { parts.append("\(ToolText.count(tokens)) in") }
        if let tokens = result.outputTokens, tokens != 0 { parts.append("\(ToolText.count(tokens)) out") }
        if let cost = result.costUsd, cost != 0 {
            parts.append(
                "$" + cost.formatted(.number.precision(.fractionLength(4)).locale(Locale(identifier: "en_US_POSIX"))))
        }
        let stopped = result.stopped == true
        let cut = stopped ? nil : result.interruptionReason
        let keyword = stopped ? "turn stopped" : cut != nil ? "turn interrupted" : nil
        if let cut, let why = cutOff(cut) { parts.insert(why, at: 0) }
        guard keyword != nil || !parts.isEmpty else { return nil }
        return .foot(keyword: keyword, text: parts.joined(separator: " · "))
    }
}

private struct Builder {
    let options: TranscriptRows.Options
    var rows: [TranscriptRow] = []

    /// A request without a name of its own; its record says what was decided.
    private static let genericRequests: Set<String> = ["", "Question", "Request", "AskUserQuestion"]
    /// Questions: declining one skips it, which is no refusal of anything.
    private static let questions: Set<String> = ["Question", "AskUserQuestion"]

    private func isOpen(_ id: String, byDefault: Bool = false) -> Bool {
        byDefault != options.toggled.contains(id)
    }

    private mutating func add(_ id: String, _ depth: Int, _ rail: TranscriptRow.Rail, _ content: TranscriptRow.Content)
    {
        rows.append(TranscriptRow(id: id, depth: depth, rail: rail, content: content))
    }

    /// A run of finished tool lines: one line saying what they did and,
    /// opened, the lines as they were.
    mutating func run(_ members: [ItemNode], id: ItemID) {
        let key = "run:" + id
        let failures = ToolGroups.failures(in: members)
        var line = TranscriptLine(icon: .run, words: ToolGroups.summary(of: members))
        if failures > 0 { line.tags = [.init("\(failures) failed", .bad)] }
        line.open = isOpen(key)
        add(key, 0, .none, .line(line))
        guard line.open == true else { return }
        for member in members { item(member, depth: 1, rail: .solid) }
    }

    mutating func item(_ node: ItemNode, depth: Int, rail: TranscriptRow.Rail) {
        let item = node.item
        let text = item.text ?? ""
        switch item.kind {
        case .userMessage:
            let long =
                text.split(separator: "\n", omittingEmptySubsequences: false).count > TranscriptRows.longLines
                || text.count > TranscriptRows.longCharacters
            let folded = long ? !isOpen(item.id) : nil
            add(
                item.id, depth, rail,
                .user(
                    text: folded == true ? TranscriptRows.head(of: text) : text,
                    images: (item.images ?? []).map {
                        TranscriptPicture(id: $0, state: options.pictures[$0] ?? .waiting)
                    },
                    viaMCP: item.origin == .mcp, folded: folded))
        case .assistantMessage:
            add(item.id, depth, rail, .assistant(text: text, streaming: item.isLive))
        case .plan:
            add(item.id, depth, rail, .plan(text: text))
        case .reasoning:
            thought(item, depth, rail)
        case .error:
            let said = text.trimmingCharacters(in: .whitespacesAndNewlines)
            add(
                item.id, depth, rail,
                .error(
                    keyword: item.name == ChatState.turnFailed ? "turn failed" : "error",
                    text: said.isEmpty ? "Something went wrong." : said))
        case .command:
            command(item, depth, rail)
        case .fileChange:
            fileChange(item, depth, rail)
        case .hook:
            hook(item, depth, rail)
        case .decision:
            decision(item, depth, rail)
        case .subagent:
            subagent(node, depth, rail)
        default:
            tool(item, depth, rail)
        }
    }

    private mutating func thought(_ item: Item, _ depth: Int, _ rail: TranscriptRow.Rail) {
        let text = item.text ?? ""
        let open = isOpen(item.id)
        var preview: String?
        if !open {
            // The thought's lines without their markdown marks.
            let lines = text.split(separator: "\n").compactMap { line -> String? in
                let plain = line.filter { !"*_`#>".contains($0) }.trimmingCharacters(in: .whitespaces)
                return plain.isEmpty ? nil : plain
            }
            preview = item.isLive ? lines.last : lines.first
        }
        add(
            item.id, depth, rail,
            .thought(label: item.isLive ? "Thinking…" : "Thought", preview: preview, streaming: item.isLive, open: open)
        )
        if open { add(item.id + "#body", depth, rail, .thinking(text: text)) }
    }

    private mutating func command(_ item: Item, _ depth: Int, _ rail: TranscriptRow.Rail) {
        var line = TranscriptLine(icon: .command, code: ToolText.command(of: item), state: item.lineState)
        if let code = item.exitCode {
            // A clean exit says nothing: only a failing code is tagged.
            if code != 0 { line.tags = [.init("exit \(code)", .bad)] }
        } else if item.status == .stopped {
            line.tags = [.init("stopped")]
        } else if item.status == .completed {
            // Finished without an exit code: refused before it ran.
            line.tags = [.init("not run")]
        }
        folded(item.id, depth, rail, line, opensItself: item.status == .failed, blocks: [(nil, item.text)])
    }

    private mutating func fileChange(_ item: Item, _ depth: Int, _ rail: TranscriptRow.Rail) {
        let code = item.path.map { ToolText.relative($0, to: options.folder) } ?? item.name
        let line = TranscriptLine(icon: .file, code: code, state: item.lineState)
        let body: (String?, String?) = item.diff.map { ("Diff", $0) } ?? ("Input", ToolText.input(item.input))
        folded(item.id, depth, rail, line, opensItself: item.status == .failed, blocks: [body])
    }

    private mutating func hook(_ item: Item, _ depth: Int, _ rail: TranscriptRow.Rail) {
        var line = TranscriptLine(icon: .hook, words: "\(item.name ?? "") hook".trimmingCharacters(in: .whitespaces))
        switch item.outcome {
        case .blocked?:
            line.tags = [.init("blocked", .struck)]
        case .error?:
            line.tags = [.init("error", .bad)]
            line.state = .failed
        case .success?:
            line.tags = [.init("ok")]
        case .some(let other):
            line.tags = [.init(other.rawValue)]
        case nil:
            line.tags = [.init(item.isLive ? "running" : "ok")]
            if item.isLive { line.state = .live }
        }
        line.preview = item.text.flatMap { $0.split(whereSeparator: \.isNewline).first.map(String.init) }
        folded(item.id, depth, rail, line, opensItself: false, blocks: [(nil, item.text)])
    }

    private mutating func decision(_ item: Item, _ depth: Int, _ rail: TranscriptRow.Rail) {
        let name = (item.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let skipped = item.decision == .denied && Self.questions.contains(name)
        let keyword = skipped ? "skipped" : item.decision?.rawValue ?? "answered"
        let named = !Self.genericRequests.contains(name)
        // A question has no name worth naming: its record is the answer.
        let answer = !named && keyword == "answered"
        let text = item.text.flatMap { $0.isEmpty ? nil : $0 }
        add(
            item.id, depth, rail,
            .decision(
                keyword: keyword, name: answer || skipped ? nil : (name.isEmpty ? "Request" : name),
                denied: keyword == "denied", viaMCP: item.origin == .mcp, text: text))
    }

    private mutating func tool(_ item: Item, _ depth: Int, _ rail: TranscriptRow.Rail) {
        var line = TranscriptLine(icon: .tool, code: ToolGroups.label(of: item.name), state: item.lineState)
        line.words =
            ToolText.path(of: item).map { ToolText.relative($0, to: options.folder) } ?? ToolText.summary(of: item)
        if item.status == .stopped { line.tags = [.init("stopped")] }
        // A question left unanswered keeps its words in view; its raw input
        // says nothing more.
        let asked = item.name.map(Self.questions.contains) == true ? ToolText.questions(in: item.input) : []
        let input = asked.isEmpty ? ToolText.input(item.input) : nil
        let output = item.text.flatMap { $0.isEmpty ? nil : $0 }
        let both = input != nil && output != nil
        folded(
            item.id, depth, rail, line, opensItself: item.status == .failed && output != nil,
            blocks: [(both ? "Input" : nil, input), (both ? "Output" : nil, output)])
        for (index, question) in asked.enumerated() {
            add("\(item.id)#q\(index)", depth, rail, .question(question))
        }
    }

    private mutating func subagent(_ node: ItemNode, _ depth: Int, _ rail: TranscriptRow.Rail) {
        let item = node.item
        let type = ToolText.string("subagent_type", in: item.input)
        let summary = ToolText.summary(of: item)
        // A subagent without a type or a tool name (Codex's "agent") is
        // named by what it was asked.
        let named = item.name.flatMap { $0.isEmpty || $0 == "agent" ? nil : $0 }
        let name = type ?? named ?? summary ?? "agent"
        var head = TranscriptLine(icon: .subagent, words: "subagent: \(name)", state: item.lineState)
        head.preview = summary == name ? nil : summary
        if item.status == .stopped { head.tags = [.init("stopped")] }
        add(item.id, depth, rail, .line(head))

        if let text = item.text, !text.isEmpty {
            let fold = TranscriptLine(icon: .fold, words: "Output · \(ToolText.lineCount(of: text))")
            folded(item.id + "#output", depth, rail, fold, opensItself: item.status == .failed, blocks: [(nil, text)])
        }
        guard !node.children.isEmpty else { return }
        let finished = item.status == .completed || item.status == .failed || item.status == .stopped
        if finished {
            // A finished subagent folds its steps away; a running one shows them.
            let key = item.id + "#steps"
            let count = node.children.count
            var fold = TranscriptLine(icon: .fold, words: "\(count) \(count == 1 ? "step" : "steps")")
            fold.preview = node.children.last.map { "last: " + step($0.item) }
            fold.open = isOpen(key)
            add(key, depth, rail, .line(fold))
            guard fold.open == true else { return }
        }
        for child in node.children { self.item(child, depth: depth + 1, rail: finished ? .solid : .dashed) }
    }

    /// One line for what a subagent's step was.
    private func step(_ item: Item) -> String {
        switch item.kind {
        case .assistantMessage, .plan, .reasoning, .error:
            let first = (item.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                .split(whereSeparator: \.isNewline).first?.trimmingCharacters(in: .whitespaces)
            return first.flatMap { $0.isEmpty ? nil : $0 } ?? item.kind.rawValue
        case .command:
            return ToolText.command(of: item)
        case .fileChange:
            let target = item.path.map { ToolText.relative($0, to: options.folder) } ?? item.name ?? ""
            return "edit \(target)".trimmingCharacters(in: .whitespaces)
        default:
            let label = ToolGroups.label(of: item.name)
            return ToolText.summary(of: item).map { "\(label) \($0)" } ?? label
        }
    }

    /// A line and, when it is open, the blocks folded behind it. With no
    /// block to show the line folds nothing.
    private mutating func folded(
        _ id: String, _ depth: Int, _ rail: TranscriptRow.Rail, _ line: TranscriptLine, opensItself: Bool,
        blocks: [(label: String?, text: String?)]
    ) {
        let bodies = blocks.compactMap { block in
            block.text.flatMap { $0.isEmpty ? nil : (label: block.label, text: $0) }
        }
        var line = line
        line.open = bodies.isEmpty ? nil : isOpen(id, byDefault: opensItself)
        add(id, depth, rail, .line(line))
        guard line.open == true else { return }
        for (index, body) in bodies.enumerated() {
            let key = "\(id)#block\(index)"
            let lines = ToolText.lines(of: body.text)
            let extra = lines.count - TranscriptRows.blockLines
            if extra <= 0 {
                add(key, depth, rail, .block(label: body.label, text: body.text, earlier: nil))
            } else if isOpen(key) {
                add(key, depth, rail, .block(label: body.label, text: body.text, earlier: 0))
            } else {
                let end = lines.suffix(TranscriptRows.blockLines).joined(separator: "\n")
                add(key, depth, rail, .block(label: body.label, text: end, earlier: extra))
            }
        }
    }
}

extension Item {
    /// Still on its way.
    var isLive: Bool { status == .streaming || status == .pending }

    fileprivate var lineState: TranscriptLine.State {
        switch status {
        case .failed: .failed
        case .stopped: .stopped
        case .pending, .streaming: .live
        default: .settled
        }
    }
}
