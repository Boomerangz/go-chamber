import ChamberWire

/// Folds runs of finished tool lines into one row that says what they did.
public enum ToolGroups {
    /// A run of this many finished tool lines folds into one row.
    public static let minimum = 3
    /// A run that only read and searched folds from this many.
    static let lookMinimum = 2

    /// Tools that edit a file: their diff is what the owner reviews, so they
    /// keep a line of their own.
    private static let edits: Set<String> = ["Edit", "MultiEdit", "Write", "NotebookEdit"]
    private static let reads: Set<String> = ["Read", "NotebookRead", "read_file"]
    private static let searches: Set<String> = ["Grep", "Glob", "LS", "grep", "glob", "search"]

    /// Folds each run of consecutive finished tool lines of one turn into a
    /// group node standing on the run's first item. split names an item that
    /// must start a row of its own (the "new since you left" mark).
    public static func fold(_ nodes: [ItemNode], split: ItemID? = nil) -> [ItemNode] {
        var out: [ItemNode] = []
        var run: [ItemNode] = []
        func flush() {
            guard let first = run.first else { return }
            let tools = run.filter { !isThought($0) }
            if tools.count >= minimum || (tools.count >= lookMinimum && tools.allSatisfy(onlyLooks)) {
                out.append(ItemNode(item: first.item, group: run))
            } else {
                out.append(contentsOf: run)
            }
            run = []
        }
        for node in nodes {
            guard isGroupable(node) || isThought(node) else {
                flush()
                out.append(node)
                continue
            }
            if let first = run.first, node.item.id == split || node.item.turnId != first.item.turnId { flush() }
            run.append(node)
        }
        flush()
        return out
    }

    /// How many of a group's tool lines went wrong.
    public static func failures(in group: [ItemNode]) -> Int {
        group.count { node in
            let item = node.item
            guard item.kind != .reasoning else { return false }
            return item.status == .failed || (item.kind == .command && item.exitCode != 0)
        }
    }

    /// What a group of tool lines did, in the order it did it:
    /// "Read 12 files · searched 3 patterns · TodoWrite ×2".
    public static func summary(of group: [ItemNode]) -> String {
        var tallies: [Tally] = []
        for node in group where node.item.kind != .reasoning {
            let category = category(of: node.item)
            let index =
                tallies.firstIndex { $0.category == category }
                ?? {
                    tallies.append(Tally(category: category))
                    return tallies.count - 1
                }()
            tallies[index].calls += 1
            tallies[index].targets.insert(target(of: node.item))
        }
        let text = tallies.map(\.text).joined(separator: " · ")
        return text.prefix(1).uppercased() + text.dropFirst()
    }

    /// A tool's name as the transcript prints it: mcp__server__tool reads
    /// "server · tool".
    public static func label(of name: String?) -> String {
        guard let name, !name.isEmpty else { return "tool" }
        let parts = name.components(separatedBy: "__")
        guard parts[0] == "mcp", parts.count >= 3 else { return name }
        return parts[1] + " · " + parts[2...].joined(separator: "__")
    }

    /// A finished tool line. Edits and anything still running stay out; a
    /// failure folds in too and the group's row counts it.
    private static func isGroupable(_ node: ItemNode) -> Bool {
        let item = node.item
        guard item.kind == .toolCall || item.kind == .command else { return false }
        if let name = item.name, edits.contains(name) { return false }
        guard item.status == .completed || item.status == .failed, node.children.isEmpty else { return false }
        // A command without an exit code never ran (it was denied).
        return item.kind == .command ? item.exitCode != nil : true
    }

    /// A finished thought between tool lines rides along with them.
    private static func isThought(_ node: ItemNode) -> Bool {
        node.item.kind == .reasoning && node.item.status == .completed
    }

    /// A tool that only reads or searches, so a pair of them says nothing
    /// worth a line each.
    private static func onlyLooks(_ node: ItemNode) -> Bool {
        let name = node.item.name ?? ""
        return node.item.kind == .toolCall && (reads.contains(name) || searches.contains(name))
    }

    private enum Category: Equatable {
        case ran, read, searched, fetched, web
        case tool(String)
    }

    private struct Tally {
        var category: Category
        var calls = 0
        /// The files the lines touched: reads count these, not calls.
        var targets: Set<String> = []

        var text: String {
            switch category {
            case .ran: return counted(calls, "ran", "command", "commands")
            case .read: return counted(targets.count, "read", "file", "files")
            case .searched: return counted(calls, "searched", "pattern", "patterns")
            case .fetched: return counted(calls, "fetched", "page", "pages")
            case .web: return counted(calls, "ran", "web search", "web searches")
            case .tool(let label): return calls > 1 ? "\(label) ×\(calls)" : label
            }
        }

        private func counted(_ count: Int, _ verb: String, _ one: String, _ many: String) -> String {
            "\(verb) \(count) \(count == 1 ? one : many)"
        }
    }

    /// What a tool line did: read, searched, ran.
    private static func category(of item: Item) -> Category {
        if item.kind == .command { return .ran }
        let name = item.name ?? ""
        if reads.contains(name) { return .read }
        if searches.contains(name) { return .searched }
        switch name {
        case "WebFetch": return .fetched
        case "WebSearch", "webSearch": return .web
        default: return .tool(label(of: item.name))
        }
    }

    /// The file a tool line touched, or the line itself when it names none.
    private static func target(of item: Item) -> String {
        guard case .object(let input)? = item.input else { return item.id }
        let named = ["file_path", "path", "notebook_path"].lazy.compactMap { input[$0] }.first { $0 != .null }
        if case .string(let path)? = named, !path.isEmpty { return path }
        return item.id
    }
}

extension ItemNode {
    /// The last item the row shows.
    public var lastItemID: ItemID {
        group?.last?.item.id ?? item.id
    }
}
