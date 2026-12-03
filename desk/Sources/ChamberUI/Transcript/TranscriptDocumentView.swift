import AppKit
import ChamberCore

/// The transcript as one document: every row is a run of paragraphs in one
/// text view, so selection, copy and find run across the whole session.
@MainActor
final class TranscriptDocumentView: NSView {
    /// The margin and the measure of the text: 56 + 650.
    static let column: CGFloat = 706
    /// The least space left of and right of the column.
    static let side: CGFloat = 20
    /// How close to an end of the document counts as being at it.
    static let near: CGFloat = 24
    /// Older history is asked for this far from the top.
    static let reach: CGFloat = 600

    let scrollView = NSScrollView()
    let textView = TranscriptTextView(usingTextLayoutManager: true)
    private let decor = DecorLayout()
    private let links = LinkFollower()

    private var rows: [TranscriptRow] = []
    /// How many characters each row takes in the storage.
    private var lengths: [Int] = []
    private var renderer = TranscriptRenderer()
    /// The reader stays at the end while new text arrives, until they
    /// scroll away from it.
    private(set) var follows = true
    /// A talk is read from its end and kept there; a file is read from its
    /// start and left where the reader put it.
    var keepsToEnd = true {
        didSet { if !keepsToEnd { follows = false } }
    }
    /// Scrolling of our own is not the reader's.
    private var adjusting = false
    private var laidOut: NSSize = .zero

    /// A row was pressed that folds or unfolds.
    var onToggle: ((String) -> Void)?
    /// The reader is near the start of what is loaded.
    var onNearTop: (() -> Void)?
    /// A link was pressed: called with what it says.
    var onLink: ((String) -> Void)? {
        get { links.follow }
        set { links.follow = newValue }
    }

    override init(frame: NSRect) {
        super.init(frame: frame)
        textView.isEditable = false
        textView.isSelectable = true
        textView.isRichText = true
        textView.drawsBackground = false
        textView.usesFindBar = true
        textView.isIncrementalSearchingEnabled = true
        textView.isVerticallyResizable = true
        textView.isHorizontallyResizable = false
        textView.autoresizingMask = [.width]
        textView.textContainer?.widthTracksTextView = true
        textView.textContainer?.lineFragmentPadding = 0
        textView.minSize = .zero
        textView.maxSize = NSSize(width: CGFloat.greatestFiniteMagnitude, height: .greatestFiniteMagnitude)
        textView.linkTextAttributes = [
            .foregroundColor: Theme.Paint.act, .underlineStyle: NSUnderlineStyle.single.rawValue,
            .cursor: NSCursor.pointingHand,
        ]
        textView.textLayoutManager?.delegate = decor
        textView.delegate = links
        textView.pressed = { [weak self] id in self?.onToggle?(id) }

        scrollView.hasVerticalScroller = true
        // With a mouse plugged in a scroller keeps a track of its own: not
        // for a talk that fits.
        scrollView.autohidesScrollers = true
        scrollView.drawsBackground = false
        scrollView.documentView = textView
        scrollView.autoresizingMask = [.width, .height]
        scrollView.frame = bounds
        addSubview(scrollView)
        scrollView.contentView.postsBoundsChangedNotifications = true
        NotificationCenter.default.addObserver(
            self, selector: #selector(scrolled), name: NSView.boundsDidChangeNotification,
            object: scrollView.contentView)
        centre()
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError("not coded") }

    override func layout() {
        super.layout()
        centre()
        // A new width moves every line, and a new height shows more or
        // less of them: stay at the end if the reader was.
        guard bounds.size != laidOut else { return }
        laidOut = bounds.size
        // What was cut to the old width (a table) is set again.
        if measure != renderer.measure, !rows.isEmpty { show(rows, renderer: renderer) }
        if follows, !rows.isEmpty { scrollToEnd() }
    }

    /// How wide a line of the column is in this view: all of it, or what a
    /// narrow window leaves.
    private var measure: CGFloat {
        let whole = bounds.width - 2 * Self.side - TranscriptRenderer.margin
        return min(TranscriptRenderer.fullMeasure, max(120, whole.rounded(.down)))
    }

    /// Puts the column in the middle of the view.
    private func centre() {
        let side = max(Self.side, ((bounds.width - Self.column) / 2).rounded(.down))
        let inset = NSSize(width: side, height: 20)
        if textView.textContainerInset != inset { textView.textContainerInset = inset }
    }

    // MARK: - Rows

    /// Shows these rows: what stayed the same at the start and at the end
    /// of the document is left alone, the rest is set again.
    func show(_ next: [TranscriptRow], renderer: TranscriptRenderer = TranscriptRenderer()) {
        guard let storage = textView.textStorage else { return }
        var renderer = renderer
        renderer.measure = measure
        if renderer != self.renderer {
            self.renderer = renderer
            rows = []
            lengths = []
            storage.setAttributedString(NSAttributedString())
        }
        let old = rows
        func gap(_ rows: [TranscriptRow], _ index: Int) -> CGFloat {
            TranscriptRenderer.gap(after: rows[index], before: index + 1 < rows.count ? rows[index + 1] : nil)
        }
        // A row that opens the document has no rule above it, and the space
        // under a row depends on what follows: the same row in another
        // place is not the same text.
        func same(_ before: Int, _ after: Int) -> Bool {
            old[before] == next[after] && (before == 0) == (after == 0) && gap(old, before) == gap(next, after)
        }
        var head = 0
        while head < old.count, head < next.count, same(head, head) { head += 1 }
        var tail = 0
        while tail < old.count - head, tail < next.count - head, same(old.count - 1 - tail, next.count - 1 - tail) {
            tail += 1
        }
        guard head < old.count - tail || head < next.count - tail else { return }

        let fresh = NSMutableAttributedString()
        var freshLengths: [Int] = []
        for index in head..<next.count - tail {
            let text = renderer.attributed(next[index], first: index == 0, gap: gap(next, index))
            freshLengths.append(text.length)
            fresh.append(text)
        }
        let start = lengths[..<head].reduce(0, +)
        let replaced = lengths[head..<old.count - tail].reduce(0, +)

        // Text set above what is read must not move it.
        let anchor = follows ? nil : self.anchor(after: start + replaced)
        adjusting = true
        storage.beginEditing()
        storage.replaceCharacters(in: NSRange(location: start, length: replaced), with: fresh)
        storage.endEditing()
        rows = next
        lengths.replaceSubrange(head..<old.count - tail, with: freshLengths)
        if follows {
            scrollToEnd()
        } else if let anchor {
            restore(anchor, shiftedBy: fresh.length - replaced)
        }
        adjusting = false
        reachForOlder()
    }

    /// What the document says, for tests and for looking at it.
    var string: String { textView.string }

    // MARK: - Scrolling

    private var clip: NSClipView { scrollView.contentView }

    private var distanceFromEnd: CGFloat {
        textView.frame.height - clip.bounds.maxY
    }

    func scrollToEnd() {
        guard let layout = textView.textLayoutManager else { return }
        let was = adjusting
        adjusting = true
        // Only the end of the document is laid out, then shown: the foot of
        // the sheet itself, which the text view's own scrolling to the end
        // stops short of. Lines that come into view are measured only
        // then, and the end moves with them: another pass settles it.
        for _ in 0..<3 {
            layout.ensureLayout(for: NSTextRange(location: layout.documentRange.endLocation))
            textView.sizeToFit()
            clip.scroll(to: CGPoint(x: clip.bounds.minX, y: max(0, textView.frame.height - clip.bounds.height)))
            scrollView.reflectScrolledClipView(clip)
            layout.textViewportLayoutController.layoutViewport()
            textView.sizeToFit()
            if distanceFromEnd < 1 { break }
        }
        // The scroller's knob stands where the sheet ended up.
        scrollView.reflectScrolledClipView(clip)
        adjusting = was
        follows = true
    }

    @objc private func scrolled() {
        guard !adjusting else { return }
        follows = keepsToEnd && distanceFromEnd <= Self.near
        reachForOlder()
    }

    private func reachForOlder() {
        guard !rows.isEmpty, clip.bounds.height > 0, clip.bounds.minY < Self.reach else { return }
        onNearTop?()
    }

    private struct Anchor {
        /// A character at the top of what is seen, and where it sits in
        /// the window.
        var offset: Int
        var top: CGFloat
    }

    /// The first paragraph in view that starts at or after the edit: it
    /// keeps its place when the text above it changes.
    private func anchor(after edit: Int) -> Anchor? {
        guard let layout = textView.textLayoutManager else { return nil }
        let origin = textView.textContainerOrigin
        let point = CGPoint(x: 0, y: max(0, clip.bounds.minY - origin.y))
        guard let fragment = layout.textLayoutFragment(for: point) else { return nil }
        let offset = layout.offset(from: layout.documentRange.location, to: fragment.rangeInElement.location)
        guard offset >= edit else { return nil }
        return Anchor(offset: offset, top: fragment.layoutFragmentFrame.minY + origin.y - clip.bounds.minY)
    }

    private func restore(_ anchor: Anchor, shiftedBy shift: Int) {
        guard let layout = textView.textLayoutManager,
            let location = layout.location(layout.documentRange.location, offsetBy: anchor.offset + shift)
        else { return }
        layout.ensureLayout(for: NSTextRange(location: location))
        guard let fragment = layout.textLayoutFragment(for: location) else { return }
        let y = fragment.layoutFragmentFrame.minY + textView.textContainerOrigin.y - anchor.top
        clip.scroll(to: CGPoint(x: clip.bounds.minX, y: max(0, y)))
        scrollView.reflectScrolledClipView(clip)
    }
}

/// The transcript's text view: presses on a folding line toggle it, and
/// what is copied has plain line ends.
final class TranscriptTextView: NSTextView {
    /// Called with the id a pressed paragraph toggles.
    var pressed: ((String) -> Void)?

    /// The id toggled by a press at this point of the view, if any.
    func toggle(at point: CGPoint) -> String? {
        guard let layout = textLayoutManager, let storage = textStorage else { return nil }
        let origin = textContainerOrigin
        let inside = CGPoint(x: point.x - origin.x, y: point.y - origin.y)
        guard let fragment = layout.textLayoutFragment(for: inside),
            fragment.layoutFragmentFrame.minY <= inside.y, inside.y < fragment.layoutFragmentFrame.maxY
        else { return nil }
        let offset = layout.offset(from: layout.documentRange.location, to: fragment.rangeInElement.location)
        guard offset < storage.length else { return nil }
        return storage.attribute(.rowToggle, at: offset, effectiveRange: nil) as? String
    }

    override func mouseDown(with event: NSEvent) {
        let point = convert(event.locationInWindow, from: nil)
        // Tracks the mouse until it is let go.
        super.mouseDown(with: event)
        // A drag selected text: that was not a press.
        guard selectedRange().length == 0, let id = toggle(at: point) else { return }
        pressed?(id)
    }

    override func writeSelection(to pboard: NSPasteboard, type: NSPasteboard.PasteboardType) -> Bool {
        guard type == .string, let storage = textStorage else { return super.writeSelection(to: pboard, type: type) }
        let text = selectedRanges.map { (storage.string as NSString).substring(with: $0.rangeValue) }.joined()
        pboard.clearContents()
        // A break inside a paragraph is kept as a line separator.
        return pboard.setString(text.replacingOccurrences(of: "\u{2028}", with: "\n"), forType: .string)
    }

    override func writeSelection(to pboard: NSPasteboard, types: [NSPasteboard.PasteboardType]) -> Bool {
        writeSelection(to: pboard, type: .string)
    }
}
