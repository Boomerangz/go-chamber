import Foundation
import Markdown

/// A message whose text arrives in deltas. Finished blocks are rendered once
/// and frozen; only the source of the last, unfinished block is re-parsed
/// on each delta.
public struct StreamingMarkdown {
    public private(set) var frozen: [RenderedBlock] = []
    public private(set) var tail: RenderedBlock?
    public private(set) var tailSource = ""
    /// How many characters were parsed in total: proves the cost is the tail's.
    public private(set) var parsedBytes = 0
    let theme: Theme

    public init(theme: Theme = .standard) { self.theme = theme }

    /// What one delta changed.
    public struct Change: Equatable {
        /// Blocks moved from the tail into `frozen` (the newest at the end).
        public var newlyFrozen: Int
    }

    @discardableResult
    public mutating func append(_ delta: String) -> Change {
        tailSource += delta
        parsedBytes += tailSource.utf8.count
        let doc = Document(parsing: tailSource)
        let children = Array(doc.children)
        guard let last = children.last else {
            tail = nil
            return Change(newlyFrozen: 0)
        }
        var frozenCount = 0
        if children.count > 1, let start = last.range?.lowerBound {
            // Everything before the last block's first line is finished.
            let offset = Self.utf8Offset(ofLine: start.line, in: tailSource)
            let finished = String(tailSource.utf8.prefix(offset))!
            for child in children.dropLast() {
                frozen.append(MarkdownRenderer.render(child, source: child.format(), theme: theme))
                frozenCount += 1
            }
            tailSource = String(tailSource.utf8.dropFirst(offset))!
            _ = finished
        }
        tail = MarkdownRenderer.render(last, source: tailSource, theme: theme)
        return Change(newlyFrozen: frozenCount)
    }

    /// The message ended: the tail is final.
    public mutating func finish() {
        if let tail { frozen.append(tail) }
        tail = nil
        tailSource = ""
    }

    static func utf8Offset(ofLine line: Int, in text: String) -> Int {
        var current = 1
        var offset = 0
        for byte in text.utf8 {
            if current == line { return offset }
            offset += 1
            if byte == UInt8(ascii: "\n") { current += 1 }
        }
        return offset
    }
}
