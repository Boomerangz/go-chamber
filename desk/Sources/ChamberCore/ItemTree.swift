import ChamberWire

/// A transcript item with what happened under it: a subagent's own items,
/// a tool's nested calls.
public struct ItemNode: Equatable, Sendable {
    public var item: Item
    public var children: [ItemNode]
    /// The tool lines folded into this one row, when it stands for a run.
    public var group: [ItemNode]?

    public init(item: Item, children: [ItemNode] = [], group: [ItemNode]? = nil) {
        self.item = item
        self.children = children
        self.group = group
    }
}

/// How much of the hooks the transcript shows: those that stopped the agent
/// or failed, every run, or only the failed.
public enum HookVisibility: Sendable {
    case none, objected, all
}

public enum ItemTree {
    /// Nests items by their parent, keeping the order. An item whose parent
    /// is not there stands at the top, so a transcript loaded in part still
    /// shows everything it has.
    public static func nodes(order: [ItemID], items: [ItemID: Item]) -> [ItemNode] {
        let present = order.compactMap { items[$0] }
        let listed = Set(present.map(\.id))
        var childrenOf: [ItemID: [Item]] = [:]
        var roots: [Item] = []
        for item in present {
            if let parent = item.parentItemId, listed.contains(parent), parent != item.id {
                childrenOf[parent, default: []].append(item)
            } else {
                roots.append(item)
            }
        }
        func node(_ item: Item) -> ItemNode {
            ItemNode(item: item, children: (childrenOf[item.id] ?? []).map(node))
        }
        return roots.map(node)
    }

    /// Drops the nodes keep refuses, at every depth, with what is under them.
    public static func prune(_ nodes: [ItemNode], keep: (Item) -> Bool) -> [ItemNode] {
        nodes.compactMap { node in
            guard keep(node.item) else { return nil }
            var kept = node
            kept.children = prune(node.children, keep: keep)
            return kept
        }
    }

    /// Whether the transcript shows an item under the hooks setting.
    public static func shows(_ item: Item, hooks: HookVisibility) -> Bool {
        guard item.kind == .hook else { return !item.isBlank }
        let failed = item.outcome == .error || item.status == .failed
        switch hooks {
        case .all: return true
        case .objected: return failed || item.outcome == .blocked
        case .none: return failed
        }
    }

    /// The first row at or after id in order: a mark set on an item the
    /// transcript hides lands on the row that follows it.
    public static func shownFrom(_ id: ItemID?, order: [ItemID], rows: [ItemNode]) -> ItemID? {
        guard let id, let start = order.firstIndex(of: id) else { return nil }
        let shown = Set(rows.map(\.item.id))
        return order[start...].first(where: shown.contains)
    }

    /// Tools that ask the owner a question: the request card asks it and the
    /// decision record keeps the answer, so the tool line only repeats them.
    private static let questionTools: Set<String> = ["AskUserQuestion"]

    /// Drops a question tool line once a decision record follows it in the
    /// same turn.
    public static func withoutAnsweredQuestions(_ nodes: [ItemNode]) -> [ItemNode] {
        var hidden: Set<Int> = []
        var asked: [Int] = []
        for (index, node) in nodes.enumerated() {
            switch node.item.kind {
            case .userMessage:
                asked = []
            case .decision:
                hidden.formUnion(asked)
                asked = []
            case .toolCall where node.item.name.map(questionTools.contains) == true:
                asked.append(index)
            default:
                break
            }
        }
        guard !hidden.isEmpty else { return nodes }
        return nodes.enumerated().filter { !hidden.contains($0.offset) }.map(\.element)
    }
}
