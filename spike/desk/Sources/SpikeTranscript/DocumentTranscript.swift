import AppKit
import SpikeMarkdown

/// Variant B: the whole transcript is one TextKit 2 document in one
/// NSTextView. Tables are attachments hosting a horizontally scrolling
/// grid. Selection, Cmd+A and Cmd+F are the text view's own.
@MainActor public final class DocumentTranscript: NSObject, Transcript {
    public let scrollView: NSScrollView
    public let textView: TranscriptTextView
    let theme: Theme
    /// Where each block starts in the storage, and the code blocks to colour.
    public private(set) var blockStarts: [Int] = []
    var codeBlocks: [(start: Int, code: String, language: String?)] = []
    var stream: StreamingMarkdown?
    var liveStart = 0
    var liveFrozenLength = 0
    /// Set if AppKit dropped TextKit 2 for TextKit 1 (it does so silently).
    public private(set) var fellBackToTextKit1 = false

    public init(theme: Theme = .standard) {
        self.theme = theme
        textView = TranscriptTextView(usingTextLayoutManager: true)
        scrollView = NSScrollView()
        super.init()
        textView.isEditable = false
        textView.isSelectable = true
        textView.isRichText = true
        textView.drawsBackground = false
        textView.usesFindBar = true
        textView.isIncrementalSearchingEnabled = true
        textView.textContainerInset = NSSize(width: 16, height: 12)
        textView.isVerticallyResizable = true
        textView.isHorizontallyResizable = false
        textView.autoresizingMask = [.width]
        textView.textContainer?.widthTracksTextView = true
        textView.textContainer?.lineFragmentPadding = 0
        textView.minSize = .zero
        textView.maxSize = NSSize(width: CGFloat.greatestFiniteMagnitude, height: .greatestFiniteMagnitude)
        scrollView.hasVerticalScroller = true
        scrollView.drawsBackground = false
        scrollView.documentView = textView
        NotificationCenter.default.addObserver(
            self, selector: #selector(switchedToTextKit1), name: NSTextView.willSwitchToNSLayoutManagerNotification,
            object: textView)
    }

    @objc nonisolated func switchedToTextKit1(_ note: Notification) {
        MainActor.assumeIsolated { fellBackToTextKit1 = true }
    }

    func string(for block: RenderedBlock) -> NSAttributedString {
        switch block.content {
        case .text(let s), .code(_, _, let s): return s
        case .table(let model):
            let attachment = TableAttachment(model: model, height: TableGridView.height(model, theme: theme))
            let s = NSMutableAttributedString(attachment: attachment)
            s.append(NSAttributedString(string: "\n", attributes: [.font: theme.body]))
            s.addAttribute(.paragraphStyle, value: MarkdownRenderer.paragraph(spacing: 10), range: NSRange(location: 0, length: s.length))
            return s
        }
    }

    public func load(_ blocks: [RenderedBlock]) {
        let all = NSMutableAttributedString()
        blockStarts = []
        codeBlocks = []
        for block in blocks {
            blockStarts.append(all.length)
            if case .code(let language, let code, _) = block.content {
                codeBlocks.append((all.length, code, language))
            }
            all.append(string(for: block))
        }
        textView.textStorage?.setAttributedString(all)
    }

    public func beginLive() {
        stream = StreamingMarkdown(theme: theme)
        liveStart = textView.textStorage?.length ?? 0
        liveFrozenLength = 0
    }

    public func appendLive(_ delta: String) {
        guard var s = stream, let storage = textView.textStorage else { return }
        let follow = isAtBottom
        let before = s.frozen.count
        s.append(delta)
        stream = s
        let replacement = NSMutableAttributedString()
        for block in s.frozen[before...] {
            blockStarts.append(liveStart + liveFrozenLength + replacement.length)
            replacement.append(string(for: block))
        }
        let frozenAdded = replacement.length
        if let tail = s.tail { replacement.append(string(for: tail)) }
        let from = liveStart + liveFrozenLength
        storage.beginEditing()
        storage.replaceCharacters(in: NSRange(location: from, length: storage.length - from), with: replacement)
        storage.endEditing()
        liveFrozenLength += frozenAdded
        if follow { scrollToBottom() }
    }

    public func endLive() {
        stream?.finish()
        stream = nil
    }

    public func scrollToBottom() {
        guard let tlm = textView.textLayoutManager else { return }
        // Lay out only the end of the document, then scroll there.
        tlm.ensureLayout(for: NSTextRange(location: tlm.documentRange.endLocation))
        textView.scrollToEndOfDocument(nil)
    }

    public func highlightCode(using highlighter: CodeHighlighter) {
        let dark = textView.effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
        for block in codeBlocks {
            Task { @MainActor [weak self] in
                let spans = await highlighter.spans(code: block.code, language: block.language, dark: dark)
                guard let storage = self?.textView.textStorage else { return }
                storage.beginEditing()
                for span in spans where block.start + span.location + span.length <= storage.length {
                    storage.addAttribute(
                        .foregroundColor, value: span.color,
                        range: NSRange(location: block.start + span.location, length: span.length))
                }
                storage.endEditing()
            }
        }
    }

    public func copySelection() -> String? {
        let pb = NSPasteboard(name: NSPasteboard.Name("spike.copy.\(UUID().uuidString)"))
        guard textView.writeSelection(to: pb, type: .string) else { return nil }
        return pb.string(forType: .string)
    }

    public func selectBlocks(_ from: Int, _ to: Int) {
        let start = blockStarts[from]
        let end = to + 1 < blockStarts.count ? blockStarts[to + 1] : (textView.textStorage?.length ?? 0)
        textView.setSelectedRange(NSRange(location: start, length: end - start))
    }
}

/// The text view of variant B: copies tables as TSV instead of U+FFFC.
public final class TranscriptTextView: NSTextView {
    public override func writeSelection(to pboard: NSPasteboard, type: NSPasteboard.PasteboardType) -> Bool {
        guard type == .string, let storage = textStorage else { return super.writeSelection(to: pboard, type: type) }
        var text = ""
        for value in selectedRanges {
            let range = value.rangeValue
            storage.enumerateAttribute(.attachment, in: range) { attachment, sub, _ in
                if let table = attachment as? TableAttachment {
                    text += table.model.tsv
                } else {
                    text += (storage.string as NSString).substring(with: sub)
                }
            }
        }
        pboard.clearContents()
        return pboard.setString(text.replacingOccurrences(of: "\u{2028}", with: "\n"), forType: .string)
    }

    public override func writeSelection(to pboard: NSPasteboard, types: [NSPasteboard.PasteboardType]) -> Bool {
        writeSelection(to: pboard, type: .string)
    }
}

/// A table inside the document: TextKit 2 hosts its grid view.
final class TableAttachment: NSTextAttachment {
    let model: TableModel
    let height: CGFloat

    init(model: TableModel, height: CGFloat) {
        self.model = model
        self.height = height
        super.init(data: nil, ofType: nil)
        allowsTextAttachmentView = true
        // Without an image AppKit also draws its generic document icon
        // beside the hosted view (seen in offscreen snapshots).
        image = NSImage(size: NSSize(width: 1, height: 1))
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    override func viewProvider(
        for parentView: NSView?, location: any NSTextLocation, textContainer: NSTextContainer?
    ) -> NSTextAttachmentViewProvider? {
        let provider = TableViewProvider(
            textAttachment: self, parentView: parentView, textLayoutManager: textContainer?.textLayoutManager,
            location: location)
        provider.tracksTextAttachmentViewBounds = true
        return provider
    }
}

final class TableViewProvider: NSTextAttachmentViewProvider {
    override func loadView() {
        guard let a = textAttachment as? TableAttachment else { return }
        let width = (textLayoutManager?.textContainer?.size.width ?? 600)
        let model = a.model
        view = MainActor.assumeIsolated { TableGridView.scrolling(model, width: width) }
    }

    override func attachmentBounds(
        for attributes: [NSAttributedString.Key: Any], location: any NSTextLocation, textContainer: NSTextContainer?,
        proposedLineFragment: CGRect, position: CGPoint
    ) -> CGRect {
        let height = (textAttachment as? TableAttachment)?.height ?? 40
        return CGRect(x: 0, y: 0, width: max(proposedLineFragment.width - 4, 100), height: height)
    }
}
