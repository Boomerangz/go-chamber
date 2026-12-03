import AppKit
import SwiftUI
import Testing

@testable import ChamberUI

/// The one-line field of the forms, without a window.
@MainActor @Suite struct ALineToEdit {
    /// What the field writes into.
    private final class Words {
        var text = ""
        var submitted = 0
    }

    private let faces: [NSFont] = [Theme.Paint.sans(Theme.Size.small), Theme.Paint.mono(), Theme.Paint.mono(13)]

    private func host(_ field: LineField, width: CGFloat = 240) -> NSHostingView<AnyView> {
        let hosting = NSHostingView(rootView: AnyView(field.frame(width: width)))
        hosting.frame = NSRect(x: 0, y: 0, width: width, height: 40)
        hosting.layoutSubtreeIfNeeded()
        return hosting
    }

    private func field(in view: NSView) -> NSTextField? {
        if let field = view as? NSTextField { return field }
        return view.subviews.lazy.compactMap { self.field(in: $0) }.first
    }

    private func line(_ words: Words, font: NSFont, prompt: String = "", secret: Bool = false) -> LineField {
        LineField(
            label: "Words", text: Binding(get: { words.text }, set: { words.text = $0 }), prompt: prompt, font: font,
            secret: secret
        ) { words.submitted += 1 }
    }

    // SwiftUI's own field now and then came out at the height of another
    // field's font, a point or two short, and cut its descenders off.
    @Test func isAsTallAsItsOwnFontsLineAmongFieldsOfOtherFaces() throws {
        for _ in 0..<20 {
            for font in faces {
                let hosting = host(line(Words(), font: font, prompt: "Model or provider…"))
                let field = try #require(field(in: hosting))
                #expect(field.frame.height == LineField.height(of: font))
                // AppKit keeps a margin of its own around the frame it is laid out by.
                #expect(field.alignmentRect(forFrame: field.frame).width == 240)
                // Nothing of a line is cut off.
                #expect(field.intrinsicContentSize.height <= field.frame.height)
            }
        }
    }

    @Test func showsWhatTheModelHoldsAndWhatItAsksFor() throws {
        let words = Words()
        words.text = "claude-opus"
        let hosting = host(line(words, font: faces[0], prompt: "Model or provider…"))
        let field = try #require(field(in: hosting))
        #expect(field.stringValue == "claude-opus")
        #expect(field.placeholderAttributedString?.string == "Model or provider…")
        #expect(field.font == faces[0])
        #expect(field.accessibilityLabel() == "Words")
        #expect(!(field is NSSecureTextField))
        // A field on the paper of its form, not a system one.
        #expect(!field.isBezeled)
        #expect(!field.drawsBackground)

        words.text = "gpt"
        hosting.rootView = AnyView(line(words, font: faces[0], prompt: "Model or provider…").frame(width: 240))
        hosting.layoutSubtreeIfNeeded()
        #expect(field.stringValue == "gpt")
    }

    @Test func whatIsTypedReachesTheModelAndReturnSubmitsIt() throws {
        let words = Words()
        let hosting = host(line(words, font: faces[0]))
        let field = try #require(field(in: hosting))
        field.stringValue = "haiku"
        field.delegate?.controlTextDidChange?(Notification(name: NSControl.textDidChangeNotification, object: field))
        #expect(words.text == "haiku")
        #expect(words.submitted == 0)

        #expect(field.sendAction(field.action, to: field.target))
        #expect(words.submitted == 1)
        // Leaving the field is not submitting it.
        #expect((field.cell as? NSTextFieldCell)?.sendsActionOnEndEditing == false)
    }

    // A path or a token copied with its line end is still one line.
    @Test func whatIsPastedInSeveralLinesBecomesOne() throws {
        let words = Words()
        let hosting = host(line(words, font: faces[0]))
        let field = try #require(field(in: hosting))
        field.stringValue = "/Users/me/Develop\n"
        field.delegate?.controlTextDidChange?(Notification(name: NSControl.textDidChangeNotification, object: field))
        #expect(words.text == "/Users/me/Develop")
        #expect(field.stringValue == "/Users/me/Develop")

        field.stringValue = "one\r\ntwo\nthree"
        field.delegate?.controlTextDidChange?(Notification(name: NSControl.textDidChangeNotification, object: field))
        #expect(words.text == "one two three")
        #expect(field.stringValue == "one two three")
    }

    @Test func aSecretIsNotShown() throws {
        let words = Words()
        words.text = "token"
        let hosting = host(line(words, font: faces[0], secret: true))
        let field = try #require(field(in: hosting))
        #expect(field is NSSecureTextField)
        #expect(field.stringValue == "token")
        #expect(field.frame.height == LineField.height(of: faces[0]))
    }

    /// Escape gives up what is typed, where the form has a way to.
    @Test func escapeIsHandedToTheFormThatAsksForIt() throws {
        let words = Words()
        var gaveUp = 0
        var field = line(words, font: faces[0])
        field.cancel = { gaveUp += 1 }
        let hosting = host(field)
        let shown = try #require(self.field(in: hosting))
        let delegate = try #require(shown.delegate)
        let editor = NSTextView()
        #expect(
            delegate.control?(shown, textView: editor, doCommandBy: #selector(NSResponder.cancelOperation(_:))) == true)
        #expect(gaveUp == 1)
        // Any other key is the field's own.
        #expect(
            delegate.control?(shown, textView: editor, doCommandBy: #selector(NSResponder.moveLeft(_:))) == false)
        #expect(gaveUp == 1)
    }

    @Test func aFormWithNoWayToGiveUpLeavesEscapeToTheWindow() throws {
        let hosting = host(line(Words(), font: faces[0]))
        let shown = try #require(self.field(in: hosting))
        let delegate = try #require(shown.delegate)
        #expect(
            delegate.control?(shown, textView: NSTextView(), doCommandBy: #selector(NSResponder.cancelOperation(_:)))
                == false)
    }
}
