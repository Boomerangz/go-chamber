import Markdown

/// Retains finished top-level blocks while the assistant appends to one answer.
public struct MarkdownStream {
    private var previous = ""
    private var frozen: [MarkdownBlock] = []
    private var offset = 0
    public private(set) var endsInOpenFence = false
    private(set) var reparsedBytes = 0

    public init() {}

    public mutating func update(_ source: String) -> [MarkdownBlock] {
        // A definition can resolve links anywhere in the document. A server
        // can also replace a streamed draft with a different final answer.
        let hasReferences = source.contains("]:")
        if hasReferences || !source.utf8.starts(with: previous.utf8) {
            offset = 0
            frozen.removeAll(keepingCapacity: true)
        }
        previous = source
        let tail = String(decoding: source.utf8.dropFirst(offset), as: UTF8.self)
        reparsedBytes = tail.utf8.count
        let nodes = Array(Document(parsing: tail).children)
        var last = nodes.last
        while let node = last, node.childCount > 0 { last = node.child(at: node.childCount - 1) }
        if let code = last as? CodeBlock, let range = code.range, code.language != nil {
            // cmark includes the closing fence in its source range, and
            // normalizes each line of the body to one LF.
            endsInOpenFence = range.upperBound.line - range.lowerBound.line <= code.code.utf8.count { $0 == 10 }
        } else {
            endsInOpenFence = false
        }
        let blocks = nodes.map(MarkdownText.block)
        let result = frozen + blocks.compactMap { $0 }
        guard !hasReferences, nodes.count > 1 else { return result }

        // Use the parser's top-level ranges. A blank line inside a list or
        // a fence is not a boundary. The next block's first line must be
        // complete so that another fragment cannot join it to its neighbour.
        let lines = tail.split(omittingEmptySubsequences: false) { $0 == "\n" || $0 == "\r\n" || $0 == "\r" }
        for index in nodes.indices.dropFirst().reversed() {
            guard let line = nodes[index].range?.lowerBound.line, line >= 2, line < lines.count,
                lines[line - 2].utf8.allSatisfy({ $0 == 32 || $0 == 9 })
            else { continue }
            offset += tail.utf8.distance(from: tail.utf8.startIndex, to: lines[line - 1].startIndex)
            frozen.append(contentsOf: blocks[..<index].compactMap { $0 })
            break
        }
        return result
    }
}
