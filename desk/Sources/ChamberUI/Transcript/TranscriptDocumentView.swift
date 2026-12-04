import AppKit
import ChamberCore
import ChamberMarkdown

/// The transcript as one document: every row is a run of paragraphs in one
/// text view, so selection, copy and find run across the whole session.
@MainActor
final class TranscriptDocumentView: NSView {
    /// The margin and the measure of the text: 56 + 650.
    static let column: CGFloat = 706

    /// The same for a transcript that runs wide or does not.
    static func column(wide: Bool) -> CGFloat {
        TranscriptRenderer.margin + TranscriptRenderer.fullMeasure(wide: wide)
    }
    /// The least space left of and right of the column.
    static let side: CGFloat = 20
    /// How close to an end of the document counts as being at it.
    static let near: CGFloat = 24
    /// Older history is asked for this far from the top.
    static let reach: CGFloat = 600
    /// The space left above the mark of what is new when the view opens
    /// at it.
    static let markRoom: CGFloat = 12

    let scrollView = NSScrollView()
    let textView = TranscriptTextView(usingTextLayoutManager: true)
    private let decor = DecorLayout()
    private let links = LinkFollower()

    let colours = TranscriptColours()
    private struct RenderedAnswer {
        let blocks: [MarkdownBlock]
        let lastBlockStart: Int
    }
    private var renderedAnswers: [String: RenderedAnswer] = [:]
    private var streams: [String: MarkdownStream] = [:]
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
    /// The mark of what is new came while the reader was at the end, and
    /// the view has not been taken to it yet: it had no size.
    private var landing = false
    /// The end of what is said came on screen, or left it.
    var onEnd: ((Bool) -> Void)?
    private var endTold: Bool?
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
    /// The small picture of a message by its name, once it is here.
    var pictures: (String) -> NSImage? = { _ in nil }
    /// A picture of a message was pressed.
    var onPicture: ((String) -> Void)? {
        get { textView.onPicture }
        set { textView.onPicture = newValue }
    }

    override init(frame: NSRect) {
        super.init(frame: frame)
        textView.setAccessibilityLabel("Session transcript")
        textView.setAccessibilityCustomActions(
            TranscriptAction.allCases.map { action in
                NSAccessibilityCustomAction(name: action.rawValue) { [weak textView] in
                    textView?.navigate(action) ?? false
                }
            })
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
        if measure(for: renderer) != renderer.measure, !rows.isEmpty { show(rows, renderer: renderer) }
        if landing {
            land()
        } else if follows, !rows.isEmpty {
            settleAtEnd()
        }
        tellEnd()
    }

    /// How wide a line of the column is in this view: all of it, or what a
    /// narrow window leaves.
    private func measure(for renderer: TranscriptRenderer) -> CGFloat {
        let whole = bounds.width - 2 * renderer.padding - TranscriptRenderer.margin
        return min(
            TranscriptRenderer.fullMeasure(wide: renderer.wide) + 2 * (Self.side - renderer.padding),
            max(120, whole.rounded(.down)))
    }

    /// Puts the column in the middle of the view.
    private func centre() {
        let column = Self.column(wide: renderer.wide)
        let side = max(0, ((bounds.width - column) / 2).rounded(.down) - Self.side) + renderer.padding
        let inset = NSSize(width: side, height: renderer.padding)
        if textView.textContainerInset != inset { textView.textContainerInset = inset }
    }

    // MARK: - Rows

    private var revealTask: Task<Void, Never>?
    private var revealTarget: [TranscriptRow]?
    private var revealRenderer: TranscriptRenderer?

    func waitForReveal() async { await revealTask?.value }

    func stopRevealing() {
        revealTask?.cancel()
        revealTask = nil
        revealTarget = nil
        revealRenderer = nil
    }

    /// Pace only newly appended text. History, corrections and the final
    /// reply are immediately available to selection, search and copy.
    func present(_ next: [TranscriptRow], renderer: TranscriptRenderer, animate: Bool) {
        if animate, revealTarget == next, revealRenderer == renderer { return }
        stopRevealing()
        guard animate, !rows.isEmpty,
            let index = next.lastIndex(where: {
                if case .assistant(_, true) = $0.content { return true }
                return false
            }),
            case .assistant(let target, _) = next[index].content
        else {
            show(next, renderer: renderer)
            return
        }

        let visible: String
        if let old = rows.last(where: { $0.id == next[index].id }) {
            guard case .assistant(let text, true) = old.content, target.utf8.starts(with: text.utf8) else {
                show(next, renderer: renderer)
                return
            }
            visible = text
        } else {
            visible = ""
        }

        let byte = target.utf8.index(target.utf8.startIndex, offsetBy: visible.utf8.count)
        guard var cursor = byte.samePosition(in: target) else {
            show(next, renderer: renderer)
            return
        }
        let remaining = target[cursor...].count
        guard remaining > 1 else {
            show(next, renderer: renderer)
            return
        }
        // A burst catches up in at most eight frames. Advance in whole
        // grapheme clusters so accents and joined emoji never come apart.
        let step = (remaining + 7) / 8
        var frame = next
        func advance(frames: Int = 1) {
            cursor = target.index(cursor, offsetBy: step * frames, limitedBy: target.endIndex) ?? target.endIndex
            frame[index].content = .assistant(text: String(target[..<cursor]), streaming: true)
        }
        advance()
        show(frame, renderer: renderer)
        revealTarget = next
        revealRenderer = renderer
        let cadence = Duration.milliseconds(16)
        let start = ContinuousClock.now
        revealTask = Task { [weak self] in
            var frameNumber = 1
            while cursor < target.endIndex {
                let deadline = start + cadence * frameNumber
                do { try await Task.sleep(until: deadline, clock: .continuous) } catch { return }
                guard let self, !Task.isCancelled else { return }
                let due = min(8, max(frameNumber, Int((ContinuousClock.now - start) / cadence)))
                advance(frames: due - frameNumber + 1)
                frameNumber = due + 1
                show(frame, renderer: renderer)
            }
            self?.stopRevealing()
        }
    }

    /// Shows these rows: what stayed the same at the start and at the end
    /// of the document is left alone, the rest is set again.
    func show(_ next: [TranscriptRow], renderer: TranscriptRenderer = TranscriptRenderer()) {
        guard let storage = textView.textStorage else { return }
        let hadMark = rows.contains { $0.content == .newMark }
        var renderer = renderer
        renderer.measure = measure(for: renderer)
        if renderer != self.renderer {
            self.renderer = renderer
            centre()
            for row in rows { colours.cancel(row.id) }
            renderedAnswers.removeAll()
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

        // Only the first replaced row can retain text in place. If its
        // colouring is still in flight, redraw it whole and reschedule.
        var previousAnswer: RenderedAnswer?
        if head < old.count - tail, head < next.count - tail, old[head].id == next[head].id,
            old[head].depth == next[head].depth, old[head].rail == next[head].rail,
            !colours.isPending(old[head].id)
        {
            previousAnswer = renderedAnswers[old[head].id]
        }
        for row in old[head..<old.count - tail] {
            renderedAnswers[row.id] = nil
            colours.cancel(row.id)
        }
        var preserved = 0
        let fresh = NSMutableAttributedString()
        var freshLengths: [Int] = []
        for index in head..<next.count - tail {
            let row = next[index]
            var blocks: [MarkdownBlock]?
            if case .assistant(let text, let streaming) = row.content {
                if streaming {
                    blocks = streams[row.id, default: MarkdownStream()].update(text)
                } else if var finished = streams.removeValue(forKey: row.id) {
                    blocks = finished.update(text)
                }
            }
            var body = blocks
            var retained = 0
            if case .assistant(_, true) = row.content, let blocks {
                if index == head, let previousAnswer, previousAnswer.lastBlockStart > 0 {
                    let count = previousAnswer.blocks.count - 1
                    if blocks.count > count, blocks.prefix(count).elementsEqual(previousAnswer.blocks.prefix(count)) {
                        retained = previousAnswer.lastBlockStart
                        preserved = retained
                        body = Array(blocks.dropFirst(count))
                    }
                }
            }
            let rowOffset = retained
            let text = renderer.attributed(
                row, first: index == 0, gap: gap(next, index), assistantBlocks: body,
                endsInOpenFence: streams[row.id]?.endsInOpenFence == true,
                startsInsideAnswer: retained > 0,
                lastBlockStarts: { location in
                    if case .assistant(_, true) = row.content, let blocks {
                        renderedAnswers[row.id] = RenderedAnswer(blocks: blocks, lastBlockStart: rowOffset + location)
                    }
                },
                code: { blocks in
                    colours.schedule(blocks, for: row.id) { [weak self] spans in
                        guard let self, let index = rows.firstIndex(where: { $0.id == row.id }),
                            let storage = textView.textStorage
                        else { return }
                        storage.beginEditing()
                        Theme.Paint.colour(storage, by: spans, offset: rowOffset + lengths[..<index].reduce(0, +))
                        storage.endEditing()
                    }
                }, pictures: pictures)
            freshLengths.append(rowOffset + text.length)
            fresh.append(text)
        }
        let start = lengths[..<head].reduce(0, +) + preserved
        let replaced = lengths[head..<old.count - tail].reduce(0, +) - preserved

        // Text set above what is read must not move it.
        let anchor = follows ? nil : self.anchor(after: start + replaced)
        adjusting = true
        storage.beginEditing()
        storage.replaceCharacters(in: NSRange(location: start, length: replaced), with: fresh)
        storage.endEditing()
        if !streams.isEmpty {
            let shown = Set(
                next.compactMap { row -> String? in
                    if case .assistant(_, true) = row.content { return row.id }
                    return nil
                })
            streams = streams.filter { shown.contains($0.key) }
        }
        rows = next
        lengths.replaceSubrange(head..<old.count - tail, with: freshLengths)
        // News that came to a reader at the end is read from its start.
        if follows, keepsToEnd, !hadMark, next.contains(where: { $0.content == .newMark }) { landing = true }
        if landing, clip.bounds.height > 0 {
            land()
        } else if follows {
            settleAtEnd()
        } else if let anchor {
            restore(anchor, shiftedBy: fresh.length - replaced)
        }
        adjusting = false
        reachForOlder()
        tellEnd()
    }

    /// What the document says, for tests and for looking at it.
    var string: String { textView.string }

    // MARK: - Scrolling

    private var clip: NSClipView { scrollView.contentView }

    private var distanceFromEnd: CGFloat {
        textView.frame.height - clip.bounds.maxY
    }

    /// Takes the reader to the end of what is said.
    func scrollToEnd() {
        settleAtEnd()
        tellEnd()
    }

    /// Says whether the end is on screen, when that changed. A view with
    /// nothing in it, or with no size, shows no end.
    private func tellEnd() {
        let inView = follows && !rows.isEmpty && clip.bounds.height > 0
        guard inView != endTold, inView || endTold != nil else { return }
        endTold = inView
        onEnd?(inView)
    }

    /// Shows the mark of what is new at the top of the view, when what is
    /// new takes more than the view holds; news that fits leaves the end
    /// in view.
    private func land() {
        guard clip.bounds.height > 0 else { return }
        landing = false
        settleAtEnd()
        guard let index = rows.firstIndex(where: { $0.content == .newMark }),
            let layout = textView.textLayoutManager,
            let location = layout.location(layout.documentRange.location, offsetBy: lengths[..<index].reduce(0, +))
        else { return }
        let was = adjusting
        adjusting = true
        defer { adjusting = was }
        // What comes into view is measured only then, and the mark moves
        // with it: another pass settles it.
        for _ in 0..<3 {
            layout.ensureLayout(for: NSTextRange(location: location))
            guard let fragment = layout.textLayoutFragment(for: location) else { return }
            let top = fragment.layoutFragmentFrame.minY + textView.textContainerOrigin.y - Self.markRoom
            let end = textView.frame.height - clip.bounds.height
            guard top < end - Self.near else {
                if !follows { settleAtEnd() }
                return
            }
            follows = false
            if abs(clip.bounds.minY - top) < 1 { break }
            clip.scroll(to: CGPoint(x: clip.bounds.minX, y: max(0, top)))
            scrollView.reflectScrolledClipView(clip)
            layout.textViewportLayoutController.layoutViewport()
            textView.sizeToFit()
        }
    }

    private func settleAtEnd() {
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
        tellEnd()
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
    @discardableResult func navigate(_ action: TranscriptAction) -> Bool {
        guard let storage = textStorage, storage.length > 0 else { return false }
        let cursor = min(selectedRange().location, storage.length)
        if action == .copyReply {
            guard
                let offer = storage.attribute(
                    .rowCopy, at: min(cursor, storage.length - 1),
                    effectiveRange: nil) as? CopyOffer, offer.title == "Copy Reply"
            else { return false }
            take(offer.text)
            return true
        }
        let backward = action == .previousTurn || action == .previousHeading || action == .previousReply
        let key: NSAttributedString.Key
        switch action {
        case .nextHeading, .previousHeading: key = .headingStart
        case .nextTurn, .previousTurn: key = .turnStart
        default: key = .replyStart
        }
        // A step starts from what the last one chose, while that is in
        // view. Otherwise from the top of what is read: the caret of a text
        // nobody types into is not seen, and stands where the last piece
        // of the talk was put in.
        let chosen = selectedRange()
        let stepping = chosen.length > 0 && isInView(chosen.location)
        let from = stepping ? chosen.location : firstInView()
        var target: NSRange?
        storage.enumerateAttribute(
            key, in: NSRange(location: 0, length: storage.length),
            options: backward ? [.reverse] : []
        ) { value, range, stop in
            let ahead = stepping ? range.location > from : range.location >= from
            if value != nil && (backward ? range.location < from : ahead) {
                target = (storage.string as NSString).paragraphRange(for: NSRange(location: range.location, length: 0))
                stop.pointee = true
            }
        }
        guard let target else { return false }
        window?.makeFirstResponder(self)
        setSelectedRange(target)
        scrollRangeToVisible(target)
        return true
    }

    /// Where in the text the first paragraph in view starts.
    private func firstInView() -> Int {
        guard let layout = textLayoutManager else { return 0 }
        let top = CGPoint(x: 0, y: max(0, visibleRect.minY - textContainerOrigin.y))
        guard let fragment = layout.textLayoutFragment(for: top) else { return 0 }
        return layout.offset(from: layout.documentRange.location, to: fragment.rangeInElement.location)
    }

    /// The paragraph a place in the text is in can be seen, or some of it.
    private func isInView(_ offset: Int) -> Bool {
        guard let layout = textLayoutManager,
            let location = layout.location(layout.documentRange.location, offsetBy: offset),
            let fragment = layout.textLayoutFragment(for: location)
        else { return false }
        return fragment.layoutFragmentFrame.offsetBy(dx: 0, dy: textContainerOrigin.y).intersects(visibleRect)
    }

    /// Called with the id a pressed paragraph toggles.
    var pressed: ((String) -> Void)?
    /// Called with the name of a pressed picture.
    var onPicture: ((String) -> Void)?

    /// Where what is copied goes: the system's pasteboard, or a test's own.
    var pasteboard = NSPasteboard.general
    /// How long a pressed "Copy" says that it did.
    static let saysCopied: Duration = .milliseconds(1500)

    /// The paragraph under a point of the view: its fragment, where it
    /// starts in the text, and the point as the text container counts.
    private func paragraph(at point: CGPoint) -> (fragment: NSTextLayoutFragment, offset: Int, inside: CGPoint)? {
        guard let layout = textLayoutManager, let storage = textStorage else { return nil }
        let origin = textContainerOrigin
        let inside = CGPoint(x: point.x - origin.x, y: point.y - origin.y)
        guard let fragment = layout.textLayoutFragment(for: inside),
            fragment.layoutFragmentFrame.minY <= inside.y, inside.y < fragment.layoutFragmentFrame.maxY
        else { return nil }
        let offset = layout.offset(from: layout.documentRange.location, to: fragment.rangeInElement.location)
        return offset < storage.length ? (fragment, offset, inside) : nil
    }

    /// The id toggled by a press at this point of the view, if any.
    func toggle(at point: CGPoint) -> String? {
        guard let found = paragraph(at: point) else { return nil }
        return textStorage?.attribute(.rowToggle, at: found.offset, effectiveRange: nil) as? String
    }

    /// The "Copy" of a block of code under a point: the decor that draws
    /// it and the code it takes.
    private func action(at point: CGPoint) -> (decor: RowDecor, code: String)? {
        guard let found = paragraph(at: point), let storage = textStorage,
            (found.fragment as? DecoratedFragment)?.actionFrame?.contains(found.inside) == true,
            let decor = storage.attribute(.rowDecor, at: found.offset, effectiveRange: nil) as? RowDecor,
            let code = storage.attribute(.codeCopy, at: found.offset, effectiveRange: nil) as? String
        else { return nil }
        return (decor, code)
    }

    /// The picture of a message under a point of the view.
    private func shot(at point: CGPoint) -> String? {
        guard let found = paragraph(at: point) else { return nil }
        return (found.fragment as? DecoratedFragment)?.shot(at: found.inside)
    }

    /// Presses what a point holds besides text. True when it held something.
    @discardableResult func press(at point: CGPoint) -> Bool {
        if let picture = shot(at: point) {
            onPicture?(picture)
            return true
        }
        guard let (decor, code) = action(at: point) else { return false }
        take(code)
        decor.acted = true
        redraw(decor)
        Task { [weak self, weak decor] in
            try? await Task.sleep(for: Self.saysCopied)
            if let decor { self?.settle(decor) }
        }
        return true
    }

    /// Puts the word of a pressed action back.
    func settle(_ decor: RowDecor) {
        guard decor.acted else { return }
        decor.acted = false
        redraw(decor)
    }

    /// Has the paragraph of a decor drawn again. What it draws is not text
    /// and the decor is the same object as before, so the text system is
    /// told that the attributes of the paragraph changed: marking its
    /// layout or the view as stale leaves the old drawing in a live window.
    private func redraw(_ decor: RowDecor) {
        guard let storage = textStorage else { return }
        var held: NSRange?
        storage.enumerateAttribute(.rowDecor, in: NSRange(location: 0, length: storage.length)) { value, range, stop in
            guard value as? RowDecor === decor else { return }
            held = range
            stop.pointee = true
        }
        guard let held else { return }
        storage.beginEditing()
        storage.edited(.editedAttributes, range: held, changeInLength: 0)
        storage.endEditing()
    }

    private func take(_ text: String) {
        pasteboard.clearContents()
        pasteboard.setString(text, forType: .string)
    }

    // MARK: - The menu

    /// What can be taken whole at a point: the block of code under it, then
    /// the row it is part of.
    func offers(at point: CGPoint) -> [CopyOffer] {
        guard let found = paragraph(at: point), let storage = textStorage else { return [] }
        var all: [CopyOffer] = []
        if let code = storage.attribute(.codeCopy, at: found.offset, effectiveRange: nil) as? String {
            all.append(CopyOffer(title: "Copy Code", text: code))
        }
        if let row = storage.attribute(.rowCopy, at: found.offset, effectiveRange: nil) as? CopyOffer {
            all.append(row)
        }
        return all
    }

    func copyItems(at point: CGPoint) -> [NSMenuItem] {
        offers(at: point).map { offer in
            let item = NSMenuItem(title: offer.title, action: #selector(copyOffered(_:)), keyEquivalent: "")
            item.target = self
            item.representedObject = offer.text
            return item
        }
    }

    @objc func copyOffered(_ sender: NSMenuItem) {
        if let text = sender.representedObject as? String { take(text) }
    }

    override func validateMenuItem(_ menuItem: NSMenuItem) -> Bool {
        menuItem.action == #selector(copyOffered(_:)) || super.validateMenuItem(menuItem)
    }

    override func menu(for event: NSEvent) -> NSMenu? {
        let menu = super.menu(for: event) ?? NSMenu()
        let items = copyItems(at: convert(event.locationInWindow, from: nil))
        guard !items.isEmpty else { return menu }
        for (index, item) in (items + [NSMenuItem.separator()]).enumerated() { menu.insertItem(item, at: index) }
        return menu
    }

    // MARK: - The mouse

    override func mouseMoved(with event: NSEvent) {
        // What is drawn is not text: the text view knows no cursor for it.
        let point = convert(event.locationInWindow, from: nil)
        if action(at: point) != nil || shot(at: point) != nil {
            NSCursor.pointingHand.set()
        } else {
            super.mouseMoved(with: event)
        }
    }

    override func mouseDown(with event: NSEvent) {
        let point = convert(event.locationInWindow, from: nil)
        if press(at: point) { return }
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
