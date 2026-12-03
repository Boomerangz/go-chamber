import ChamberWire

/// What the composer offers for the word under the caret: "@" for files of
/// the session's folder, "/" at the start of a message for the agent's
/// commands and, for Codex, "$" for its skills.
///
/// Places in the text are counted in UTF-16 units, as the text view counts
/// them.
public enum Completion {
    public enum Kind: Equatable, Sendable {
        case file, command
    }

    /// The word being completed: start..<end is all of it, query its text
    /// up to the caret without the trigger.
    public struct Token: Equatable, Sendable {
        public var kind: Kind
        public var query: String
        public var start: Int
        public var end: Int

        public init(kind: Kind, query: String, start: Int, end: Int) {
            self.kind = kind
            self.query = query
            self.start = start
            self.end = end
        }
    }

    /// One thing to take.
    public struct Option: Equatable, Sendable, Identifiable {
        public var id: String
        public var label: String
        public var detail: String?
        /// What takes the word's place.
        public var insert: String
        /// A folder: the word stays open for what is inside it.
        public var dir: Bool
    }

    /// How many commands are offered at once.
    public static let most = 50

    public static func token(in text: String, caret: Int, agent: AgentKind?) -> Token? {
        let units = Array(text.utf16)
        guard caret >= 0 else { return nil }
        let caret = min(caret, units.count)
        var start = caret
        while start > 0, !isSpace(units[start - 1]) { start -= 1 }
        var end = caret
        while end < units.count, !isSpace(units[end]) { end += 1 }
        guard caret > start else { return nil }
        let query = String(decoding: units[(start + 1)..<caret], as: UTF16.self)
        switch units[start] {
        case 0x40:  // @
            return Token(kind: .file, query: query, start: start, end: end)
        case 0x2F where units[..<start].allSatisfy(isSpace):  // /
            return Token(kind: .command, query: query, start: start, end: end)
        case 0x24 where agent == .codex:  // $
            return Token(kind: .command, query: query, start: start, end: end)
        default:
            return nil
        }
    }

    /// Swaps the word for what was taken. A folder stays open for more
    /// typing; anything else is followed by a space.
    public static func apply(
        _ insert: String, dir: Bool, to text: String, at token: Token
    ) -> (text: String, caret: Int) {
        let units = Array(text.utf16)
        let tail = String(decoding: units[min(token.end, units.count)...], as: UTF16.self)
        let spaced = tail.hasPrefix(" ")
        let head =
            String(decoding: units[..<min(token.start, units.count)], as: UTF16.self) + insert
            + (dir || spaced ? "" : " ")
        let caret = head.utf16.count + (!dir && spaced ? 1 : 0)
        return (head + tail, caret)
    }

    /// The commands a query finds: those that start with it, then those
    /// that hold it.
    public static func options(commands: [Command], query: String) -> [Option] {
        let query = query.lowercased()
        let starts = commands.filter { $0.name.lowercased().hasPrefix(query) }
        let holds = commands.filter {
            let name = $0.name.lowercased()
            return !name.hasPrefix(query) && name.contains(query)
        }
        return (starts + holds).prefix(most).map { command in
            Option(
                id: command.name,
                label: command.insert + (command.argumentHint.flatMap { $0.isEmpty ? nil : " " + $0 } ?? ""),
                detail: command.description.flatMap { $0.isEmpty ? nil : $0 }, insert: command.insert, dir: false)
        }
    }

    public static func options(files: [FileMatch]) -> [Option] {
        files.map { Option(id: $0.path, label: $0.path, detail: nil, insert: "@" + $0.path, dir: $0.dir == true) }
    }

    private static func isSpace(_ unit: UInt16) -> Bool {
        Unicode.Scalar(unit)?.properties.isWhitespace ?? false
    }
}
