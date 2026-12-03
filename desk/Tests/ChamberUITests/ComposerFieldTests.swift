import AppKit
import SwiftUI
import Testing

@testable import ChamberUI

/// The composer's text field, without a window.
@MainActor @Suite struct TheComposersField {
    private final class Words {
        var text = ""
    }

    private let long = "a long steering line that should stay on one line because the tray is wide enough for it"

    private func field(_ words: Words, width: CGFloat) -> AnyView {
        AnyView(
            ComposerField(
                text: Binding(get: { words.text }, set: { words.text = $0 }), placeholder: "Message the agent…",
                submit: {}
            )
            .frame(width: width))
    }

    private func host(_ words: Words, width: CGFloat) -> NSHostingView<AnyView> {
        _ = Snapshot.scrollersOverlaid
        let hosting = NSHostingView(rootView: field(words, width: width))
        hosting.frame = NSRect(x: 0, y: 0, width: width, height: 300)
        hosting.layoutSubtreeIfNeeded()
        return hosting
    }

    private func text(in view: NSView) -> ComposerTextView? {
        if let text = view as? ComposerTextView { return text }
        return view.subviews.lazy.compactMap { self.text(in: $0) }.first
    }

    // SwiftUI asks how tall the field would be at widths it never gives
    // it. The answer used to be found by narrowing the field itself, and
    // it stayed that narrow: a line broke in the middle of a wide tray.
    @Test func askingHowTallItWouldBeAtAnotherWidthDoesNotNarrowIt() throws {
        let words = Words()
        words.text = long
        let hosting = host(words, width: 700)
        let view = try #require(text(in: hosting))
        #expect(view.frame.width == 700)
        #expect(view.height(at: 700) == ComposerField.oneLine)

        #expect(view.height(at: 200) > ComposerField.oneLine)
        #expect(view.frame.width == 700)
        #expect(view.textContainer?.size.width == 700)
        #expect(view.height(at: 700) == ComposerField.oneLine)
    }

    @Test func isAsWideAsTheRoomItIsGiven() throws {
        let words = Words()
        words.text = long
        let hosting = host(words, width: 700)
        let view = try #require(text(in: hosting))
        #expect(view.frame.width == 700)

        hosting.rootView = field(words, width: 400)
        hosting.frame = NSRect(x: 0, y: 0, width: 400, height: 300)
        hosting.layoutSubtreeIfNeeded()
        #expect(view.frame.width == 400)
        #expect(view.textContainer?.size.width == 400)
    }

    @Test func growsByALineForEveryLineOfTheDraft() throws {
        let words = Words()
        let hosting = host(words, width: 700)
        let view = try #require(text(in: hosting))
        #expect(view.height(at: 700) == ComposerField.oneLine)

        words.text = "one\ntwo"
        hosting.rootView = field(words, width: 700)
        hosting.layoutSubtreeIfNeeded()
        #expect(view.height(at: 700) == ComposerField.oneLine + ComposerField.lineHeight)

        // A line just started is a line already.
        words.text = "one\ntwo\n"
        hosting.rootView = field(words, width: 700)
        hosting.layoutSubtreeIfNeeded()
        #expect(view.height(at: 700) == ComposerField.oneLine + ComposerField.lineHeight * 2)
    }
}
