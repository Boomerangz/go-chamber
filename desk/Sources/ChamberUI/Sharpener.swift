import AppKit
import SwiftUI

/// Has what SwiftUI draws shown as sharp under a zoom as at its own size.
///
/// SwiftUI draws words and shapes into layers with the screen's dots to a
/// point, and a scale effect enlarges the picture: at 200 % every dot of it
/// covers four of the screen's. Here each such layer is drawn anew with as
/// many dots as it is shown by, whatever scales stand over it.
@MainActor enum Sharpener {
    /// The most dots along a side a layer is drawn with for a zoom.
    static let side: CGFloat = 4096

    /// A layer SwiftUI draws into, and draws again when asked to. Told by a
    /// name of SwiftUI's own: a layer it gives a finished picture to has
    /// another, and loses the picture if asked to draw.
    static func isDrawn(_ layer: CALayer) -> Bool {
        NSStringFromClass(type(of: layer)).contains("CGDrawingLayer")
    }

    /// How many dots to a point a layer is to be drawn with: the screen's,
    /// times the scale it is shown at under `root`, in quarters.
    static func dots(for layer: CALayer, under root: CALayer, screen dots: CGFloat) -> CGFloat? {
        let from = layer.convert(CGPoint.zero, to: root)
        let along = layer.convert(CGPoint(x: 1, y: 0), to: root)
        let scale = hypot(along.x - from.x, along.y - from.y)
        guard scale.isFinite, scale > 0.01 else { return nil }
        let asked = (dots * scale * 4 - 0.001).rounded(.up) / 4
        let longest = max(layer.bounds.width, layer.bounds.height, 1)
        // A page of a layer is kept within what memory allows, and never
        // has fewer dots than SwiftUI gave it itself.
        return max(min(dots, asked), min(asked, side / longest))
    }

    /// Goes through the layers under `root` and has each drawn one whose
    /// dots are not those it is shown by drawn anew. Says how many were.
    @discardableResult static func sharpen(_ root: CALayer, dots: CGFloat) -> Int {
        var redrawn = 0
        var waiting = [root]
        while let layer = waiting.popLast() {
            if isDrawn(layer), let wanted = Self.dots(for: layer, under: root, screen: dots),
                abs(layer.contentsScale - wanted) > 0.01
            {
                layer.contentsScale = wanted
                layer.setNeedsDisplay()
                redrawn += 1
            }
            if let below = layer.sublayers { waiting.append(contentsOf: below) }
        }
        return redrawn
    }
}

/// Has SwiftUI make its pictures (a symbol, an image) with `zoom` times the
/// screen's dots to a point, and set what it lays out by them: enlarged
/// that many times, a dot of the picture is a dot of the screen.
struct Dense: ViewModifier {
    let zoom: CGFloat
    @Environment(\.displayScale) private var dots

    func body(content: Content) -> some View {
        content.environment(\.displayScale, dots * zoom)
    }
}

/// Keeps what SwiftUI draws in the window it is in sharp while a zoom is on.
struct WindowSharpening: NSViewRepresentable {
    let on: Bool

    func makeNSView(context: Context) -> SharpeningView { SharpeningView() }

    func updateNSView(_ view: SharpeningView, context: Context) {
        view.on = on
    }
}

/// Looks the layers of its window over each time the app has done what it
/// had to do and before the screen is given the result.
final class SharpeningView: NSView {
    /// After the views have been laid out and drawn, before Core Animation
    /// sends the layers off (its own place in the order is 2 000 000).
    private static let order: CFIndex = 1_999_990

    /// How many more times the layers are looked over once the zoom is off:
    /// SwiftUI takes its scale off them a turn later than it says so.
    private static let lingering = 4

    var on = false {
        didSet {
            if on != oldValue {
                left = Self.lingering
                arrange()
            }
        }
    }

    private var watch: CFRunLoopObserver?
    private var left = 0

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        arrange()
    }

    private func arrange() {
        guard window != nil, on || watch != nil else {
            stop()
            return
        }
        guard watch == nil else { return }
        let watch = CFRunLoopObserverCreateWithHandler(
            kCFAllocatorDefault, CFRunLoopActivity.beforeWaiting.rawValue, true, Self.order
        ) { [weak self] watch, _ in
            MainActor.assumeIsolated {
                guard let self else {
                    CFRunLoopObserverInvalidate(watch)
                    return
                }
                self.look()
            }
        }
        CFRunLoopAddObserver(CFRunLoopGetMain(), watch, .commonModes)
        self.watch = watch
    }

    private func stop() {
        if let watch { CFRunLoopObserverInvalidate(watch) }
        watch = nil
    }

    private func look() {
        guard let window, let root = window.contentView?.layer else {
            stop()
            return
        }
        Sharpener.sharpen(root, dots: window.backingScaleFactor)
        if !on {
            left -= 1
            if left <= 0 { stop() }
        }
    }
}
