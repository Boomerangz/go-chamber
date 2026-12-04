import AppKit
import SwiftUI

/// One line of text to edit: AppKit's field on the paper of a form.
///
/// SwiftUI's own TextField is measured through something its fields share:
/// now and then one comes out at the height of another field's font, a
/// point or two short, with its descenders cut off. This one is as tall as
/// the line of its own font, whatever else is on the sheet.
struct LineField: NSViewRepresentable {
    let label: String
    @Binding var text: String
    var prompt = ""
    var font: NSFont
    /// What is typed is shown as dots.
    var secret = false
    /// Takes the keyboard when it comes into a window.
    var focusOnAppear = false
    /// Return was pressed in it.
    var submit: () -> Void = {}
    /// Told when it takes the keyboard and when it gives it up.
    var focus: (Bool) -> Void = { _ in }
    /// Escape was pressed in it. Without one, Escape is the window's.
    var cancel: (() -> Void)?
    /// It is called to the keyboard: it takes it and says so with took.
    var called = false
    var took: () -> Void = {}
    /// The down (1) or up (-1) arrow was pressed in it: for a field over a
    /// list. Without one, the arrows are the field's own.
    var move: ((Int) -> Void)?

    static func height(of font: NSFont) -> CGFloat {
        ceil(NSLayoutManager().defaultLineHeight(for: font))
    }

    /// How far under its top the field's line of text stands.
    static func baseline(of font: NSFont) -> CGFloat {
        NSLayoutManager().defaultBaselineOffset(for: font)
    }

    /// Sharp at any zoom, and on the line of the words beside it: SwiftUI
    /// takes that line from a field of AppKit's, and not from the room this
    /// one is held in.
    func sharp() -> some View {
        modifier(Sharp())
            .alignmentGuide(.firstTextBaseline) { _ in Self.baseline(of: font) }
            .alignmentGuide(.lastTextBaseline) { _ in Self.baseline(of: font) }
    }

    func makeCoordinator() -> Coordinator {
        Coordinator(self)
    }

    func makeNSView(context: Context) -> ZoomHost<NSTextField> {
        let field: NSTextField = secret ? SecretLine() : PlainLine()
        field.isBordered = false
        field.isBezeled = false
        field.drawsBackground = false
        field.focusRingType = .none
        field.lineBreakMode = .byClipping
        if let cell = field.cell as? NSTextFieldCell {
            cell.isScrollable = true
            cell.wraps = false
            // Leaving the field is not submitting it.
            cell.sendsActionOnEndEditing = false
        }
        field.delegate = context.coordinator
        field.target = context.coordinator
        field.action = #selector(Coordinator.submitted)
        return ZoomHost(field)
    }

    func updateNSView(_ host: ZoomHost<NSTextField>, context: Context) {
        host.zoom = context.environment.hostZoom
        let field = host.content
        context.coordinator.parent = self
        if field.stringValue != text { field.stringValue = text }
        if field.font != font { field.font = font }
        field.textColor = Theme.Paint.ink
        if field.placeholderAttributedString?.string != prompt {
            field.placeholderAttributedString = NSAttributedString(
                string: prompt, attributes: [.font: font, .foregroundColor: Theme.Paint.ink3])
        }
        field.setAccessibilityLabel(label)
        if let line = field as? any KeyboardTaking {
            line.onFocus = focus
            line.wantsFocus = focusOnAppear
        }
        if called, !context.coordinator.answering {
            // Once the view is laid out, and not while it is being updated.
            context.coordinator.answering = true
            DispatchQueue.main.async { [coordinator = context.coordinator] in
                coordinator.answering = false
                field.window?.makeFirstResponder(field)
                coordinator.parent.took()
            }
        }
    }

    func sizeThatFits(_ proposal: ProposedViewSize, nsView: ZoomHost<NSTextField>, context: Context) -> CGSize? {
        let zoom = context.environment.hostZoom
        return CGSize(width: proposal.width ?? 200 * zoom, height: Self.height(of: font) * zoom)
    }

    @MainActor
    final class Coordinator: NSObject, NSTextFieldDelegate {
        var parent: LineField
        /// A call to the keyboard is being answered.
        var answering = false

        init(_ parent: LineField) {
            self.parent = parent
        }

        func controlTextDidChange(_ notification: Notification) {
            guard let field = notification.object as? NSTextField else { return }
            // A path or a token copied with its line end is still one line.
            let line = field.stringValue.split(whereSeparator: \.isNewline).joined(separator: " ")
            if line != field.stringValue { field.stringValue = line }
            if parent.text != line { parent.text = line }
        }

        @objc func submitted() {
            parent.submit()
        }

        func control(_ control: NSControl, textView: NSTextView, doCommandBy selector: Selector) -> Bool {
            switch selector {
            case #selector(NSResponder.cancelOperation(_:)):
                guard let cancel = parent.cancel else { return false }
                cancel()
            case #selector(NSResponder.moveDown(_:)):
                guard let move = parent.move else { return false }
                move(1)
            case #selector(NSResponder.moveUp(_:)):
                guard let move = parent.move else { return false }
                move(-1)
            default:
                return false
            }
            return true
        }
    }
}

/// A field that says when it has the keyboard, and takes it when asked to.
@MainActor
private protocol KeyboardTaking: NSTextField {
    var onFocus: (Bool) -> Void { get set }
    var wantsFocus: Bool { get set }
}

extension KeyboardTaking {
    fileprivate func takeKeyboardIfAsked() {
        guard wantsFocus, let window else { return }
        // Once the window has laid the field out.
        DispatchQueue.main.async { [weak self] in
            guard let self, self.window === window else { return }
            window.makeFirstResponder(self)
        }
    }
}

private final class PlainLine: NSTextField, KeyboardTaking {
    var onFocus: (Bool) -> Void = { _ in }
    var wantsFocus = false

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        takeKeyboardIfAsked()
    }

    override func becomeFirstResponder() -> Bool {
        let took = super.becomeFirstResponder()
        if took { onFocus(true) }
        return took
    }

    override func textDidEndEditing(_ notification: Notification) {
        super.textDidEndEditing(notification)
        onFocus(false)
    }
}

private final class SecretLine: NSSecureTextField, KeyboardTaking {
    var onFocus: (Bool) -> Void = { _ in }
    var wantsFocus = false

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        takeKeyboardIfAsked()
    }

    override func becomeFirstResponder() -> Bool {
        let took = super.becomeFirstResponder()
        if took { onFocus(true) }
        return took
    }

    override func textDidEndEditing(_ notification: Notification) {
        super.textDidEndEditing(notification)
        onFocus(false)
    }
}
