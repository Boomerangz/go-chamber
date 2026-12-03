import AppKit
import ChamberCore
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

/// Tells whether the owner sees the window and is at it, each time that
/// changes. A window is the owner's while the app is in front and it is the
/// main one: a menu or a popover of its own takes the keys, not the owner.
struct WindowAttention: NSViewRepresentable {
    let report: (Attention) -> Void

    func makeNSView(context: Context) -> Watcher {
        let view = Watcher()
        view.report = report
        return view
    }

    func updateNSView(_ view: Watcher, context: Context) {
        view.report = report
    }

    final class Watcher: NSView {
        var report: ((Attention) -> Void)?
        private var watched: [any NSObjectProtocol] = []
        private var told: Attention?

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            let centre = NotificationCenter.default
            for token in watched { centre.removeObserver(token) }
            watched = []
            guard let window else { return }
            let ofWindow: [Notification.Name] = [
                NSWindow.didBecomeMainNotification, NSWindow.didResignMainNotification,
                NSWindow.didChangeOcclusionStateNotification,
            ]
            let ofApp: [Notification.Name] = [
                NSApplication.didBecomeActiveNotification, NSApplication.didResignActiveNotification,
            ]
            for (names, object) in [(ofWindow, window as AnyObject), (ofApp, NSApp as AnyObject)] {
                for name in names {
                    watched.append(
                        centre.addObserver(forName: name, object: object, queue: .main) { [weak self] _ in
                            MainActor.assumeIsolated { self?.look() }
                        })
                }
            }
            look()
        }

        private func look() {
            guard let window else { return }
            let now = Attention(
                visible: window.occlusionState.contains(.visible), focused: NSApp.isActive && window.isMainWindow)
            guard now != told else { return }
            told = now
            report?(now)
        }
    }
}
