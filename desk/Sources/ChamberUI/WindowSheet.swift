import AppKit
import SwiftUI

/// Makes the window one sheet: the title bar takes the paper's colour
/// instead of standing over it as a second surface.
struct WindowSheet: NSViewRepresentable {
    func makeNSView(context: Context) -> NSView {
        let view = Probe()
        view.onWindow = { window in
            window.titlebarAppearsTransparent = true
            window.backgroundColor = NSColor(Theme.paper)
        }
        return view
    }

    func updateNSView(_ view: NSView, context: Context) {}

    /// A view that reports the window it lands in.
    private final class Probe: NSView {
        var onWindow: ((NSWindow) -> Void)?

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            if let window { onWindow?(window) }
        }
    }
}
