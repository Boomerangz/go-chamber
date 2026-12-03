import AppKit
import Testing

/// What a snapshot must not depend on.
@MainActor @Suite(.enabled(if: Snapshot.canRender)) struct HowSnapshotsAreDrawn {
    // With a mouse plugged in the system gives scrollers a gutter of their
    // own, 17pt off the width of everything that scrolls.
    @Test func scrollersTakeNoRoomWhateverIsPluggedIntoTheMac() {
        let scroll = NSScrollView(frame: NSRect(x: 0, y: 0, width: 200, height: 200))
        scroll.hasVerticalScroller = true
        _ = Snapshot.render(scroll, size: scroll.frame.size, appearance: .aqua)
        // The system makes up its mind about the mouse a moment after the
        // process starts.
        RunLoop.main.run(until: Date().addingTimeInterval(0.3))
        _ = Snapshot.render(scroll, size: scroll.frame.size, appearance: .aqua)
        #expect(UserDefaults.standard.string(forKey: "AppleShowScrollBars") == "WhenScrolling")
        #expect(NSScroller.preferredScrollerStyle == .overlay)
        #expect(scroll.scrollerStyle == .overlay)
        #expect(scroll.contentSize.width == 200)
    }
}
