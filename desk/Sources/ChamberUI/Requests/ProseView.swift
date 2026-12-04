import AppKit
import ChamberCore
import SwiftUI

/// Markdown set as the transcript sets it, as tall as it is: a plan inside
/// a request. It does not scroll; what holds it does.
struct ProseView: NSViewRepresentable {
    let markdown: String
    /// A link in it was pressed.
    var link: (String) -> Void = { _ in }

    func makeNSView(context: Context) -> ZoomHost<ProseHolder> { ZoomHost(ProseHolder()) }

    func updateNSView(_ host: ZoomHost<ProseHolder>, context: Context) {
        host.zoom = context.environment.hostZoom
        host.content.onLink = link
        host.content.show(markdown)
    }

    func sizeThatFits(_ proposal: ProposedViewSize, nsView: ZoomHost<ProseHolder>, context: Context) -> CGSize? {
        let zoom = context.environment.hostZoom
        guard let width = proposal.width, width.isFinite, width > 0 else { return nil }
        return CGSize(width: width, height: nsView.content.height(at: width / zoom) * zoom)
    }
}

/// A text view over the transcript's own layout, shifted left by the
/// margin the transcript keeps for turn numbers.
@MainActor
final class ProseHolder: NSView {
    /// The transcript's own: what it draws over code is pressed the same way.
    let textView = TranscriptTextView(usingTextLayoutManager: true)
    private let decor = DecorLayout()
    private let links = LinkFollower()
    let colours = TranscriptColours()
    private var shown: String?

    /// A link was pressed: called with what it says.
    var onLink: ((String) -> Void)? {
        get { links.follow }
        set { links.follow = newValue }
    }

    override init(frame: NSRect) {
        super.init(frame: frame)
        clipsToBounds = true
        textView.isEditable = false
        textView.isSelectable = true
        textView.drawsBackground = false
        textView.isVerticallyResizable = false
        textView.isHorizontallyResizable = false
        textView.textContainerInset = .zero
        textView.textContainer?.lineFragmentPadding = 0
        textView.textContainer?.widthTracksTextView = false
        textView.linkTextAttributes = [
            .foregroundColor: Theme.Paint.act, .underlineStyle: NSUnderlineStyle.single.rawValue,
            .cursor: NSCursor.pointingHand,
        ]
        textView.textLayoutManager?.delegate = decor
        textView.delegate = links
        addSubview(textView)
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError("not coded") }

    override var isFlipped: Bool { true }

    func show(_ markdown: String) {
        guard markdown != shown else { return }
        shown = markdown
        let row = TranscriptRow(id: "prose", content: .plan(text: markdown))
        textView.textStorage?.setAttributedString(
            TranscriptRenderer().attributed(
                row, first: true, gap: 0,
                code: { blocks in
                    colours.schedule(blocks, for: row.id) { [weak self] spans in
                        guard let storage = self?.textView.textStorage else { return }
                        storage.beginEditing()
                        Theme.Paint.colour(storage, by: spans)
                        storage.endEditing()
                    }
                }))
        superview?.invalidateIntrinsicContentSize()
        needsLayout = true
    }

    /// How tall the text is in a view this wide.
    func height(at width: CGFloat) -> CGFloat {
        guard let layout = textView.textLayoutManager, let container = layout.textContainer else { return 0 }
        let whole = width + TranscriptRenderer.margin
        if abs(container.size.width - whole) > 0.5 {
            container.size = NSSize(width: whole, height: .greatestFiniteMagnitude)
        }
        layout.ensureLayout(for: layout.documentRange)
        return layout.usageBoundsForTextContainer.maxY.rounded(.up)
    }

    override func layout() {
        super.layout()
        let height = height(at: bounds.width)
        textView.frame = NSRect(
            x: -TranscriptRenderer.margin, y: 0, width: bounds.width + TranscriptRenderer.margin, height: height)
    }
}
