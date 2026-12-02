import AppKit
import SpikeMarkdown

/// What the benchmark and the demo need from a transcript variant.
@MainActor public protocol Transcript: AnyObject {
    var scrollView: NSScrollView { get }
    /// Replaces the content with finished blocks.
    func load(_ blocks: [RenderedBlock])
    /// Starts a live message at the end.
    func beginLive()
    /// Appends a delta to the live message.
    func appendLive(_ delta: String)
    /// Ends the live message: its tail block is final.
    func endLive()
    /// Applies syntax colours to finished code blocks as they arrive.
    func highlightCode(using highlighter: CodeHighlighter)
    /// Plain text of the current selection as Cmd+C copies it.
    func copySelection() -> String?
    /// Selects everything from block `from` through block `to`, for tests.
    func selectBlocks(_ from: Int, _ to: Int)
}

extension Transcript {
    /// Whether the view is scrolled to (within a line of) the bottom.
    public var isAtBottom: Bool {
        guard let doc = scrollView.documentView else { return true }
        let visible = scrollView.contentView.bounds
        return visible.maxY >= doc.frame.height - 20
    }
}
