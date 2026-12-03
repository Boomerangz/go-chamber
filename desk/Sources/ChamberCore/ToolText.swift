import ChamberWire
import Foundation

/// What a tool line says: the words read out of an item's input.
public enum ToolText {
    /// The input fields that best say what a tool works on, most telling first.
    private static let keys = [
        "file_path", "path", "notebook_path", "pattern", "url", "query", "command", "description", "prompt",
    ]
    private static let pathKeys: Set<String> = ["file_path", "path", "notebook_path"]
    /// A fallback field longer than this is content (a body, a patch), not a name.
    private static let short = 200

    /// The one line after a tool's name: the file it reads, the pattern it
    /// searches for, the command it runs.
    public static func summary(of item: Item) -> String? {
        // A plan is read in its request card; on the line it is just a plan.
        if item.name == "ExitPlanMode" { return "plan" }
        guard case .object(let fields)? = item.input else { return nil }
        if let key = telling(fields) { return oneLine(fields[key]) }
        // A JSON object keeps no order here: the first by name, every time.
        for key in fields.keys.sorted() {
            guard case .string(let value)? = fields[key] else { continue }
            // Text of several lines is content (a body, a plan), not a name.
            if value.trimmingCharacters(in: .whitespacesAndNewlines).contains("\n") { continue }
            if let line = oneLine(fields[key]), line.count <= short { return line }
        }
        return nil
    }

    /// The path summary(of:) shows, when what it shows is a path (Read's
    /// file, Glob's folder), so the line can write it as one.
    public static func path(of item: Item) -> String? {
        guard item.name != "ExitPlanMode", case .object(let fields)? = item.input else { return nil }
        guard let key = telling(fields), pathKeys.contains(key) else { return nil }
        return oneLine(fields[key])
    }

    /// A command item's command line.
    public static func command(of item: Item) -> String {
        guard case .object(let fields)? = item.input, let command = fields["command"] else {
            return item.name ?? "command"
        }
        if case .string(let text) = command { return text }
        return input(command) ?? ""
    }

    /// The question texts an AskUserQuestion input carries.
    public static func questions(in input: JSONValue?) -> [String] {
        guard case .object(let fields)? = input, case .array(let list)? = fields["questions"] else { return [] }
        return list.compactMap { string("question", in: $0) }
    }

    /// A named field of the input, when it is text with something in it.
    public static func string(_ key: String, in input: JSONValue?) -> String? {
        guard case .object(let fields)? = input, case .string(let value)? = fields[key] else { return nil }
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    /// The whole input, for the fold under a tool line: JSON indented by
    /// two, its keys in order.
    public static func input(_ input: JSONValue?) -> String? {
        switch input {
        case nil, .null?: return nil
        case .object(let fields)? where fields.isEmpty: return nil
        case .some(let value): return printed(value, indent: "")
        }
    }

    /// A path inside the session's folder, written from that folder:
    /// "src/a.go" rather than a long absolute path whose start says nothing.
    /// A path elsewhere stays as it is.
    public static func relative(_ path: String, to folder: String?) -> String {
        guard var folder, folder.count > 1 else { return path }
        while folder.count > 1, folder.hasSuffix("/") { folder.removeLast() }
        if path == folder { return "." }
        return path.hasPrefix(folder + "/") ? String(path.dropFirst(folder.count + 1)) : path
    }

    /// A number with its thousands apart: "12,001".
    public static func count(_ number: Int) -> String {
        let digits = String(number.magnitude)
        var out = ""
        for (offset, digit) in digits.enumerated() {
            if offset > 0, (digits.count - offset) % 3 == 0 { out.append(",") }
            out.append(digit)
        }
        return number < 0 ? "-" + out : out
    }

    /// How long a file is: "1 byte", "1.5 KB", "8.6 MB".
    public static func size(_ bytes: Int) -> String {
        guard bytes >= 1024 else { return "\(count(bytes)) \(bytes == 1 ? "byte" : "bytes")" }
        var amount = Double(bytes) / 1024
        var unit = "KB"
        // What would be written as a thousand of a unit is said in the next.
        if amount >= 1023.5 {
            amount /= 1024
            unit = "MB"
        }
        let tenths = Int((amount * 10).rounded())
        guard tenths < 100 else { return "\(count(Int(amount.rounded()))) \(unit)" }
        return tenths % 10 == 0 ? "\(tenths / 10) \(unit)" : "\(tenths / 10).\(tenths % 10) \(unit)"
    }

    /// How many lines a text has: "1 line", "12,001 lines".
    public static func lineCount(of text: String) -> String {
        let lines = lines(of: text).count
        return "\(count(lines)) \(lines == 1 ? "line" : "lines")"
    }

    /// A text's lines, the newline that ends it aside.
    static func lines(of text: String) -> [Substring] {
        (text.hasSuffix("\n") ? text.dropLast() : text[...]).split(separator: "\n", omittingEmptySubsequences: false)
    }

    private static func telling(_ fields: [String: JSONValue]) -> String? {
        keys.first { oneLine(fields[$0]) != nil }
    }

    private static func oneLine(_ value: JSONValue?) -> String? {
        guard case .string(let text)? = value else { return nil }
        let line = text.split(whereSeparator: \.isWhitespace).joined(separator: " ")
        return line.isEmpty ? nil : line
    }

    private static func printed(_ value: JSONValue, indent: String) -> String {
        let inner = indent + "  "
        switch value {
        case .null: return "null"
        case .bool(let flag): return flag ? "true" : "false"
        case .number(let number): return printed(number)
        case .string(let text): return quoted(text)
        case .array(let items):
            if items.isEmpty { return "[]" }
            let lines = items.map { inner + printed($0, indent: inner) }
            return "[\n" + lines.joined(separator: ",\n") + "\n" + indent + "]"
        case .object(let fields):
            if fields.isEmpty { return "{}" }
            let lines = fields.keys.sorted().map { key in
                inner + quoted(key) + ": " + printed(fields[key] ?? .null, indent: inner)
            }
            return "{\n" + lines.joined(separator: ",\n") + "\n" + indent + "}"
        }
    }

    /// A number as JavaScript prints it: whole numbers without a fraction.
    private static func printed(_ number: Double) -> String {
        if number.magnitude < 1e21, number == number.rounded(), let whole = Int(exactly: number) { return "\(whole)" }
        let text = "\(number)"
        return text.contains("e+") || !text.contains("e") ? text : text.replacingOccurrences(of: "e", with: "e+")
    }

    private static func quoted(_ text: String) -> String {
        var out = "\""
        for scalar in text.unicodeScalars {
            switch scalar {
            case "\"": out += "\\\""
            case "\\": out += "\\\\"
            case "\n": out += "\\n"
            case "\r": out += "\\r"
            case "\t": out += "\\t"
            case _ where scalar.value < 0x20:
                let hex = String(scalar.value, radix: 16)
                out += "\\u" + String(repeating: "0", count: 4 - hex.count) + hex
            default: out.unicodeScalars.append(scalar)
            }
        }
        return out + "\""
    }
}
