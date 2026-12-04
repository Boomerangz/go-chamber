import AppKit
import SwiftUI
import Testing

@testable import ChamberUI

/// A view of AppKit's among SwiftUI's own, at the interface's zoom.
@MainActor @Suite struct AViewOfAppKitsUnderZoom {
    /// What the row said of its label while it was laid out.
    private final class Seen {
        var baseline: CGFloat = 0
    }

    private func field(in view: NSView) -> NSTextField? {
        if let field = view as? NSTextField { return field }
        return view.subviews.lazy.compactMap { self.field(in: $0) }.first
    }

    // Wrapped for the zoom, the field had no line of text to be set by: it
    // sank under the words beside it in the heading being named.
    @Test(arguments: [1, 1.5, 2] as [CGFloat])
    func aFieldStandsOnTheLineOfTheWordsBesideIt(zoom: CGFloat) throws {
        let seen = Seen()
        let row = HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text("Name").font(.system(size: 40))
                .alignmentGuide(.firstTextBaseline) { sizes in
                    seen.baseline = sizes[.firstTextBaseline]
                    return sizes[.firstTextBaseline]
                }
            LineField(label: "Words", text: .constant("pty"), font: .systemFont(ofSize: 12))
                .sharp()
                .frame(width: 120)
        }
        .zoomed(zoom)
        .frame(width: 800, height: 300, alignment: .topLeading)
        let hosting = NSHostingView(rootView: row)
        hosting.frame = NSRect(x: 0, y: 0, width: 800, height: 300)
        hosting.layoutSubtreeIfNeeded()

        let field = try #require(field(in: hosting))
        let room = try #require(field.superview)
        let aligned = field.alignmentRect(forFrame: field.frame)
        let line = room.convert(
            CGPoint(x: aligned.minX, y: aligned.minY + field.firstBaselineOffsetFromTop), to: hosting)
        #expect(seen.baseline > 30)
        #expect(
            abs(line.y - seen.baseline * zoom) <= 1,
            "the field's line is at \(line.y), the words' at \(seen.baseline * zoom)")
    }

    // The line SwiftUI is told of is the one AppKit draws the text on.
    @Test func theLineAFieldIsSetByIsTheOneItsTextIsDrawnOn() {
        let faces: [NSFont] = [
            Theme.Paint.sans(Theme.Size.small), Theme.Paint.sans(Theme.Size.body, .semibold), Theme.Paint.mono(),
            Theme.Paint.mono(13), .systemFont(ofSize: 17),
        ]
        for font in faces {
            let field = NSTextField()
            field.isBordered = false
            field.isBezeled = false
            field.font = font
            field.frame = NSRect(x: 0, y: 0, width: 200, height: LineField.height(of: font))
            #expect(LineField.baseline(of: font) == field.firstBaselineOffsetFromTop)
        }
    }
}
