import AppKit
import ChamberVM
import SwiftUI

/// The composer's text: a field that grows with what is typed, up to
/// tallest, and scrolls from there. Return sends, Shift+Return starts a
/// line; while an input method is composing, Return belongs to it.
struct ComposerField: NSViewRepresentable {
    @Binding var text: String
    var placeholder: String
    var submit: () -> Void
    var escape: () -> Void = {}
    /// Told when the field takes or loses the keyboard.
    var focus: (Bool) -> Void = { _ in }
    /// Takes the keyboard when it comes on screen.
    var focusOnAppear = false
    /// Called with a key the field does not use itself while the list of
    /// completions is up; true when the list took it.
    var steer: (CompletionKey) -> Bool = { _ in false }
    /// Told where the caret is and in what text, whenever either changes.
    var caret: (Int, String) -> Void = { _, _ in }
    /// Where the caret is to go, once: after a completion was taken.
    var place: Int?
    var placed: () -> Void = {}
    /// Given the files and pictures pasted or dropped into the field.
    var files: ([PickedFile]) -> Void = { _ in }
    /// Told while something the field would take is dragged over it.
    var dragging: (Bool) -> Void = { _ in }

    static let font = Theme.Paint.sans(Theme.Size.body)
    /// One line of text with the space above and below it.
    nonisolated static let lineHeight: CGFloat = 20
    nonisolated static let inset = NSSize(width: 0, height: 6)
    nonisolated static var oneLine: CGFloat { lineHeight + inset.height * 2 }
    /// The tallest the text grows before it scrolls.
    static let tallest: CGFloat = 280

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    func makeNSView(context: Context) -> ZoomHost<NSScrollView> {
        let view = ComposerTextView(usingTextLayoutManager: true)
        view.delegate = context.coordinator
        view.isRichText = false
        view.allowsUndo = true
        view.drawsBackground = false
        view.isAutomaticQuoteSubstitutionEnabled = false
        view.isAutomaticDashSubstitutionEnabled = false
        view.isAutomaticTextReplacementEnabled = false
        view.isAutomaticSpellingCorrectionEnabled = false
        view.font = Self.font
        view.textColor = Theme.Paint.ink
        view.insertionPointColor = Theme.Paint.act
        view.textContainerInset = Self.inset
        view.textContainer?.lineFragmentPadding = 0
        view.textContainer?.widthTracksTextView = true
        view.isVerticallyResizable = true
        view.isHorizontallyResizable = false
        view.autoresizingMask = [.width]
        view.minSize = .zero
        view.maxSize = NSSize(width: CGFloat.greatestFiniteMagnitude, height: .greatestFiniteMagnitude)
        let style = NSMutableParagraphStyle()
        style.minimumLineHeight = Self.lineHeight
        style.maximumLineHeight = Self.lineHeight
        view.defaultParagraphStyle = style
        view.typingAttributes = [.font: Self.font, .foregroundColor: Theme.Paint.ink, .paragraphStyle: style]

        let scroll = ComposerScrollView()
        scroll.drawsBackground = false
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true
        scroll.documentView = view
        apply(to: view, in: scroll, by: context.coordinator)
        return ZoomHost(scroll)
    }

    /// As tall as the text is at the width on offer.
    func sizeThatFits(_ proposal: ProposedViewSize, nsView host: ZoomHost<NSScrollView>, context: Context)
        -> CGSize?
    {
        let zoom = context.environment.hostZoom
        guard let view = host.content.documentView as? ComposerTextView, let width = proposal.width,
            width.isFinite, width > 0
        else { return nil }
        return CGSize(width: width, height: min(view.height(at: width / zoom), Self.tallest) * zoom)
    }

    func updateNSView(_ host: ZoomHost<NSScrollView>, context: Context) {
        host.zoom = context.environment.hostZoom
        let scroll = host.content
        guard let view = scroll.documentView as? ComposerTextView else { return }
        context.coordinator.field = self
        apply(to: view, in: scroll, by: context.coordinator)
    }

    private func apply(to view: ComposerTextView, in scroll: NSScrollView, by coordinator: Coordinator) {
        // What changes here is told once the views are done updating.
        coordinator.applying = true
        defer { coordinator.applying = false }
        view.onSubmit = submit
        view.onEscape = escape
        view.onSteer = steer
        view.onFocus = focus
        view.onFiles = files
        view.onDragging = dragging
        view.wantsFocus = focusOnAppear
        if view.placeholder != placeholder {
            view.placeholder = placeholder
            view.needsDisplay = true
        }
        // What the owner types comes back through the binding: only a
        // change from outside (a sent message, a draft) replaces the text.
        if view.string != text {
            view.string = text
            view.needsDisplay = true
            scroll.superview?.invalidateIntrinsicContentSize()
        }
        if let place {
            let end = (view.string as NSString).length
            view.setSelectedRange(NSRange(location: min(max(place, 0), end), length: 0))
            view.scrollRangeToVisible(view.selectedRange())
            let placed = placed
            Task { @MainActor in placed() }
        }
    }

    @MainActor
    final class Coordinator: NSObject, NSTextViewDelegate {
        var field: ComposerField
        /// The field is being brought in line with the model.
        var applying = false

        init(_ field: ComposerField) { self.field = field }

        func textDidChange(_ notification: Notification) {
            guard let view = notification.object as? ComposerTextView else { return }
            if field.text != view.string { field.text = view.string }
            view.needsDisplay = true
            view.enclosingScrollView?.superview?.invalidateIntrinsicContentSize()
            report(view)
        }

        func textViewDidChangeSelection(_ notification: Notification) {
            guard let view = notification.object as? ComposerTextView else { return }
            report(view)
        }

        /// Says where the caret is. A word an input method is still
        /// composing is not a word yet.
        private func report(_ view: ComposerTextView) {
            guard !view.hasMarkedText() else { return }
            let caret = view.selectedRange().location
            let text = view.string
            if applying {
                Task { @MainActor [weak self] in self?.field.caret(caret, text) }
            } else {
                field.caret(caret, text)
            }
        }
    }
}

/// Keeps the text as wide as the room the field was given, whatever it
/// was before: the text is laid out by its own width.
final class ComposerScrollView: NSScrollView {
    override func tile() {
        super.tile()
        guard let text = documentView, abs(text.frame.width - contentSize.width) > 0.5 else { return }
        text.setFrameSize(NSSize(width: contentSize.width, height: text.frame.height))
    }
}

/// The text view under the composer.
final class ComposerTextView: NSTextView {
    var onSubmit: () -> Void = {}
    var onEscape: () -> Void = {}
    /// The keys the completion list takes while it is up.
    var onSteer: (CompletionKey) -> Bool = { _ in false }
    var onFocus: (Bool) -> Void = { _ in }
    var onFiles: ([PickedFile]) -> Void = { _ in }
    var onDragging: (Bool) -> Void = { _ in }
    var wantsFocus = false
    var placeholder = ""

    /// Lays the same text out a second time, only to measure it: SwiftUI
    /// asks how tall the field would be at widths it never gives it, and
    /// the field itself must not move for the asking.
    private lazy var measure: NSTextLayoutManager? = {
        guard let storage = textContentStorage else { return nil }
        let container = NSTextContainer(size: NSSize(width: 0, height: CGFloat.greatestFiniteMagnitude))
        container.lineFragmentPadding = 0
        let layout = NSTextLayoutManager()
        layout.textContainer = container
        storage.addTextLayoutManager(layout)
        return layout
    }()

    /// The height of the text with its insets when the field is this
    /// wide, at least one line.
    func height(at width: CGFloat) -> CGFloat {
        guard !string.isEmpty, let layout = measure, let container = layout.textContainer else {
            return ComposerField.oneLine
        }
        if abs(container.size.width - width) > 0.5 {
            container.size = NSSize(width: width, height: .greatestFiniteMagnitude)
        }
        layout.ensureLayout(for: layout.documentRange)
        let used = layout.usageBoundsForTextContainer.height
        return max(ComposerField.lineHeight, used.rounded(.up)) + textContainerInset.height * 2
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        guard wantsFocus, let window else { return }
        // Once the window has laid the view out.
        DispatchQueue.main.async { [weak self] in
            guard let self, self.window === window else { return }
            window.makeFirstResponder(self)
        }
    }

    override func becomeFirstResponder() -> Bool {
        let took = super.becomeFirstResponder()
        if took { onFocus(true) }
        return took
    }

    override func resignFirstResponder() -> Bool {
        let gave = super.resignFirstResponder()
        if gave { onFocus(false) }
        return gave
    }

    override func keyDown(with event: NSEvent) {
        // An input method in the middle of a word owns every key.
        guard !hasMarkedText() else { return super.keyDown(with: event) }
        let flags = event.modifierFlags.intersection([.shift, .option, .control, .command])
        switch event.keyCode {
        case 36, 76:  // Return, Enter
            if flags.isEmpty {
                if !onSteer(.accept) { onSubmit() }
            } else if flags == .command {
                onSubmit()
            } else {
                insertNewline(nil)
            }
        case 48 where flags.isEmpty:  // Tab
            if !onSteer(.accept) { super.keyDown(with: event) }
        case 53:  // Escape
            if !onSteer(.dismiss) { onEscape() }
        case 126 where flags.isEmpty:  // Up
            if !onSteer(.up) { super.keyDown(with: event) }
        case 125 where flags.isEmpty:  // Down
            if !onSteer(.down) { super.keyDown(with: event) }
        default:
            super.keyDown(with: event)
        }
    }

    // MARK: Pictures

    // A field of plain text reads no pictures by itself: with only a
    // screenshot on the pasteboard, Paste would be off.
    override var readablePasteboardTypes: [NSPasteboard.PasteboardType] {
        super.readablePasteboardTypes + PickedFiles.carried
    }

    override var acceptableDragTypes: [NSPasteboard.PasteboardType] {
        super.acceptableDragTypes + PickedFiles.carried
    }

    override func paste(_ sender: Any?) {
        let pasteboard = NSPasteboard.general
        let files = PickedFiles.read(pasteboard)
        if !files.isEmpty { onFiles(files) }
        // Words copied with a picture still go into the field; a copied
        // file's name does not.
        if files.isEmpty || pasteboard.availableType(from: [.fileURL]) == nil { super.paste(sender) }
    }

    override func draggingEntered(_ sender: any NSDraggingInfo) -> NSDragOperation {
        guard PickedFiles.has(sender.draggingPasteboard) else { return super.draggingEntered(sender) }
        onDragging(true)
        return .copy
    }

    override func draggingUpdated(_ sender: any NSDraggingInfo) -> NSDragOperation {
        PickedFiles.has(sender.draggingPasteboard) ? .copy : super.draggingUpdated(sender)
    }

    override func draggingExited(_ sender: (any NSDraggingInfo)?) {
        onDragging(false)
        super.draggingExited(sender)
    }

    override func draggingEnded(_ sender: any NSDraggingInfo) {
        onDragging(false)
        super.draggingEnded(sender)
    }

    override func performDragOperation(_ sender: any NSDraggingInfo) -> Bool {
        let files = PickedFiles.read(sender.draggingPasteboard)
        guard !files.isEmpty else { return super.performDragOperation(sender) }
        onDragging(false)
        onFiles(files)
        return true
    }

    override func draw(_ dirtyRect: NSRect) {
        super.draw(dirtyRect)
        guard string.isEmpty, !hasMarkedText(), !placeholder.isEmpty else { return }
        let style = NSMutableParagraphStyle()
        style.minimumLineHeight = ComposerField.lineHeight
        style.maximumLineHeight = ComposerField.lineHeight
        style.lineBreakMode = .byTruncatingTail
        let origin = textContainerOrigin
        NSAttributedString(
            string: placeholder,
            attributes: [.font: ComposerField.font, .foregroundColor: Theme.Paint.ink3, .paragraphStyle: style]
        ).draw(
            in: NSRect(x: origin.x, y: origin.y, width: bounds.width - origin.x * 2, height: ComposerField.lineHeight))
    }
}
