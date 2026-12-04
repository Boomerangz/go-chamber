import AppKit
import ChamberCore
import SwiftUI

/// A text file as a sheet of numbered lines. A line too long for the sheet
/// goes on under itself: nothing here scrolls sideways. The numbers hang in
/// the margin and are no part of the text, so what is copied is the file's.
@MainActor
final class CodeSheetView: NSView {
    static let lineHeight: CGFloat = 18
    /// The space left of the numbers and right of the text.
    static let pad: CGFloat = 16

    let scrollView = NSScrollView()
    let textView = TranscriptTextView(usingTextLayoutManager: true)
    private let decor = DecorLayout()

    private var text: String?
    private var language: String?
    private var marked: Int?
    /// Where each line starts in the text.
    private var starts: [Int] = []
    /// The line to bring into view once the sheet has a size.
    private var awaited: Int?
    /// Whether the sheet takes the keyboard when it comes on screen, so
    /// its text scrolls, copies and is searched without a click first.
    var takesFocus = false
    private weak var hadFocus: NSView?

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
        textView.textContainerInset = NSSize(width: 0, height: 12)
        textView.minSize = .zero
        textView.maxSize = NSSize(width: CGFloat.greatestFiniteMagnitude, height: .greatestFiniteMagnitude)
        textView.textLayoutManager?.delegate = decor

        scrollView.hasVerticalScroller = true
        scrollView.autohidesScrollers = true
        scrollView.drawsBackground = false
        scrollView.documentView = textView
        scrollView.autoresizingMask = [.width, .height]
        scrollView.frame = bounds
        addSubview(scrollView)
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError("not coded") }

    /// What the sheet says, for tests and for looking at it.
    var string: String { textView.string }

    private static var advance: CGFloat {
        ("0" as NSString).size(withAttributes: [.font: Theme.Paint.mono()]).width
    }

    /// Where the numbers end: every number of the file fits before it.
    private static func numbersEnd(lines: Int) -> CGFloat {
        pad + CGFloat(max(2, String(max(lines, 1)).count)) * advance
    }

    /// Where a line's text starts, from the left of the sheet.
    static func textStart(lines: Int) -> CGFloat {
        (numbersEnd(lines: lines) + 18).rounded(.up)
    }

    /// Shows a file's text, with the line a link pointed at marked and in
    /// the middle of the sheet. language: what the file is written in, for
    /// its colours.
    func show(_ text: String, marked: Int?, language: String? = nil) {
        guard text != self.text || marked != self.marked || language != self.language else { return }
        self.text = text
        self.marked = marked
        self.language = language
        let set = Self.set(text, marked: marked, language: language)
        starts = set.starts
        textView.textStorage?.setAttributedString(set.text)
        scrollView.contentView.scroll(to: .zero)
        scrollView.reflectScrolledClipView(scrollView.contentView)
        awaited = marked.flatMap { starts.indices.contains($0 - 1) ? $0 : nil }
        bringAwaited()
    }

    /// Shows the marked line once the sheet has a size to show it in.
    private func bringAwaited() {
        guard let line = awaited, bounds.height > 0 else { return }
        // The scroll view lays itself out after this view does: the line
        // is brought into what it will show.
        scrollView.tile()
        guard scrollView.contentView.bounds.height > 0 else { return }
        awaited = nil
        reveal(line)
    }

    /// The text with every line's number hung beside it, and where each
    /// line starts.
    static func set(
        _ text: String, marked: Int?, language: String? = nil
    ) -> (text: NSAttributedString, starts: [Int]) {
        // A line end is one letter, whatever system wrote the file; the one
        // that ends the file opens no line.
        var body = text.replacingOccurrences(of: "\r\n", with: "\n")
        if body.hasSuffix("\n") { body.removeLast() }
        let plain = body as NSString
        var count = 0
        plain.enumerateSubstrings(
            in: NSRange(location: 0, length: plain.length), options: [.byParagraphs, .substringNotRequired]
        ) { _, _, _, _ in count += 1 }
        let start = textStart(lines: count)
        let numbersEnd = numbersEnd(lines: count)

        let font = Theme.Paint.mono()
        let style = NSMutableParagraphStyle()
        style.headIndent = start
        style.firstLineHeadIndent = start
        style.tailIndent = -pad
        style.minimumLineHeight = lineHeight
        style.maximumLineHeight = lineHeight
        style.lineBreakMode = .byWordWrapping
        // A tab is four letters wide, counted from where the text starts.
        style.tabStops = (1...40).map { NSTextTab(textAlignment: .left, location: start + CGFloat($0) * 4 * advance) }
        style.defaultTabInterval = 4 * advance
        let out = NSMutableAttributedString(
            string: body, attributes: [.font: font, .foregroundColor: Theme.Paint.ink, .paragraphStyle: style])
        if let spans = language.flatMap({ CodePaint.spans(of: body, in: $0) }) { Theme.Paint.colour(out, by: spans) }
        // Letters are drawn in the middle of a line taller than they are.
        let lift = max(0, ((lineHeight - (font.ascender - font.descender + font.leading)) / 2).rounded(.down))

        let number: [NSAttributedString.Key: Any] = [.font: font, .foregroundColor: Theme.Paint.ink3]
        let rule = RowDecor.Edge(x: numbersEnd + 8, color: Theme.Paint.rule, reach: .rail)
        var starts: [Int] = []
        var at = 0
        while at < plain.length {
            let range = plain.paragraphRange(for: NSRange(location: at, length: 0))
            starts.append(range.location)
            let decor = RowDecor()
            decor.margin = NSAttributedString(string: "\(starts.count)", attributes: number)
            decor.marginRight = numbersEnd
            decor.edges = [rule]
            decor.lift = lift
            if starts.count == marked {
                decor.fill = Theme.Paint.paper3
                decor.edges.append(RowDecor.Edge(x: 0, color: Theme.Paint.ink))
            }
            out.addAttribute(.rowDecor, value: decor, range: range)
            at = range.upperBound
        }
        return (out, starts)
    }

    // MARK: - Scrolling

    override func layout() {
        super.layout()
        bringAwaited()
    }

    /// Brings a line to the middle of the sheet, or as near to it as the
    /// ends of the file allow.
    func reveal(_ line: Int) {
        guard let layout = textView.textLayoutManager, starts.indices.contains(line - 1),
            let location = layout.location(layout.documentRange.location, offsetBy: starts[line - 1])
        else { return }
        let clip = scrollView.contentView
        // Lines are measured as they come into view, and the line moves
        // with them: another pass settles it. The first one only finds out
        // how tall the sheet is.
        for pass in 0..<5 {
            let line = NSTextRange(location: location, end: layout.location(location, offsetBy: 1))
            layout.ensureLayout(for: line ?? NSTextRange(location: location))
            textView.sizeToFit()
            guard let fragment = layout.textLayoutFragment(for: location) else { return }
            let middle = fragment.layoutFragmentFrame.midY + textView.textContainerOrigin.y
            let last = max(0, textView.frame.height - clip.bounds.height)
            let top = min(max(0, (middle - clip.bounds.height / 2).rounded()), last)
            let moved = abs(top - clip.bounds.minY)
            clip.scroll(to: CGPoint(x: 0, y: top))
            scrollView.reflectScrolledClipView(clip)
            layout.textViewportLayoutController.layoutViewport()
            textView.sizeToFit()
            if pass > 0, moved < 1 { break }
        }
    }

    // MARK: - The keyboard

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        guard takesFocus, let window else { return }
        hadFocus = window.firstResponder as? NSView
        window.makeFirstResponder(textView)
    }

    override func viewWillMove(toWindow newWindow: NSWindow?) {
        // What had the keyboard before the file was opened gets it back.
        if newWindow == nil, let window, window.firstResponder === textView, let hadFocus, hadFocus.window === window {
            window.makeFirstResponder(hadFocus)
        }
        super.viewWillMove(toWindow: newWindow)
    }
}

/// The sheet inside SwiftUI.
struct CodeSheet: NSViewRepresentable {
    let text: String
    var line: Int?
    var language: String?
    var takesFocus = false

    func makeCoordinator() -> FindHold { FindHold() }

    func makeNSView(context: Context) -> ZoomHost<CodeSheetView> {
        let view = CodeSheetView(frame: .zero)
        view.takesFocus = takesFocus
        context.coordinator.hold(view.textView, in: context.environment.findTargets, asFile: true)
        return ZoomHost(view)
    }

    static func dismantleNSView(_ host: ZoomHost<CodeSheetView>, coordinator: FindHold) {
        coordinator.letGo()
    }

    func updateNSView(_ host: ZoomHost<CodeSheetView>, context: Context) {
        host.zoom = context.environment.hostZoom
        host.content.show(text, marked: line, language: language)
    }
}
