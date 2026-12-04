// The server returns one file's unified diff per request.
public enum UnifiedDiff {
    public enum Kind: Sendable { case hunk, context, deletion, addition, note }

    public struct Row: Sendable {
        public let kind: Kind
        public let oldLine: Int?
        public let newLine: Int?
        public let text: Substring
    }

    public static func rows(_ diff: String) -> [Row] {
        var rows: [Row] = []
        var oldLine = 0
        var newLine = 0
        var inHunk = false
        let header = /^@@ -([0-9]+)(?:,[0-9]+)? \+([0-9]+)(?:,[0-9]+)? @@/
        var lines = diff.split(omittingEmptySubsequences: false, whereSeparator: { $0 == "\n" || $0 == "\r\n" })
        // What follows the last line break is no line.
        if lines.last?.isEmpty == true { lines.removeLast() }
        for line in lines {
            // Git can write a blank line of the file with nothing in it, not
            // even the space: it is a line of both sides all the same.
            if line.isEmpty {
                guard inHunk else { continue }
                rows.append(Row(kind: .context, oldLine: oldLine, newLine: newLine, text: line))
                if oldLine < Int.max { oldLine += 1 }
                if newLine < Int.max { newLine += 1 }
                continue
            }
            if let match = line.prefixMatch(of: header),
                let old = Int(match.1), let new = Int(match.2)
            {
                inHunk = true
                oldLine = old
                newLine = new
                rows.append(Row(kind: .hunk, oldLine: nil, newLine: nil, text: line))
                continue
            }
            if !inHunk
                && (line.hasPrefix("diff --git ") || line.hasPrefix("index ")
                    || line.hasPrefix("--- ") || line.hasPrefix("+++ "))
            {
                continue
            }
            let kind: Kind
            switch (inHunk, line.first) {
            case (true, "+"): kind = .addition
            case (true, "-"): kind = .deletion
            case (true, " "): kind = .context
            default: kind = .note
            }
            let usesOld = kind == .deletion || kind == .context
            let usesNew = kind == .addition || kind == .context
            rows.append(
                Row(
                    kind: kind, oldLine: usesOld ? oldLine : nil, newLine: usesNew ? newLine : nil,
                    text: kind == .note ? line : line.dropFirst()))
            if usesOld && oldLine < Int.max { oldLine += 1 }
            if usesNew && newLine < Int.max { newLine += 1 }
        }
        return rows
    }
}
