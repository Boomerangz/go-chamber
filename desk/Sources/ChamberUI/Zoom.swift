import AppKit
import SwiftUI

private struct ZoomKey: EnvironmentKey {
    static let defaultValue: CGFloat = 1
}

extension EnvironmentValues {
    /// How much larger than its own points this part of the window is
    /// drawn: the interface zoom, where a view above has applied it.
    var zoom: CGFloat {
        get { self[ZoomKey.self] }
        set { self[ZoomKey.self] = newValue }
    }
}

/// Lays its one view out in a room `scale` times smaller and takes `scale`
/// times its size: the layout half of drawing a view larger. The drawing
/// half is a scale effect from the top left corner.
struct ScaledLayout: Layout {
    let scale: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let size = subviews[0].sizeThatFits(Self.scaled(proposal, by: 1 / scale))
        return CGSize(width: size.width * scale, height: size.height * scale)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        subviews[0].place(
            at: bounds.origin, anchor: .topLeading,
            proposal: ProposedViewSize(width: bounds.width / scale, height: bounds.height / scale))
    }

    static func scaled(_ proposal: ProposedViewSize, by factor: CGFloat) -> ProposedViewSize {
        ProposedViewSize(width: proposal.width.map { $0 * factor }, height: proposal.height.map { $0 * factor })
    }
}

extension View {
    /// Draws the view `zoom` times larger, in a room that many times
    /// smaller, and tells what is inside.
    func zoomed(_ zoom: CGFloat) -> some View {
        ScaledLayout(scale: zoom) {
            enlarged(zoom)
        }
    }

    /// The drawing half of a zoom: the view `zoom` times larger from its
    /// top left corner, and as sharp as at its own size.
    func enlarged(_ zoom: CGFloat) -> some View {
        modifier(Dense(zoom: zoom))
            .scaleEffect(zoom, anchor: .topLeading)
            .environment(\.zoom, zoom)
            .background(WindowSharpening(on: zoom != 1))
    }

    /// For a view AppKit draws. Scaled by SwiftUI it would be a picture of
    /// itself, stretched: instead it is given its real size on screen with
    /// no scale left on it, and its ZoomHost draws it larger in AppKit's
    /// own way, as sharp as at any size.
    func sharp() -> some View { modifier(Sharp()) }
}

struct Sharp: ViewModifier {
    @Environment(\.zoom) private var zoom

    func body(content: Content) -> some View {
        ScaledLayout(scale: 1 / zoom) {
            // Nothing of SwiftUI's scale is left on what is inside.
            content.scaleEffect(1 / zoom, anchor: .topLeading).environment(\.zoom, 1)
        }
        .environment(\.hostZoom, zoom)
    }
}

private struct HostZoomKey: EnvironmentKey {
    static let defaultValue: CGFloat = 1
}

extension EnvironmentValues {
    /// The zoom a ZoomHost is to draw at: set by sharp(), which has taken
    /// SwiftUI's own scale off the view.
    var hostZoom: CGFloat {
        get { self[HostZoomKey.self] }
        set { self[HostZoomKey.self] = newValue }
    }
}

/// Holds an AppKit view in a room measured in the interface's points while
/// the room itself is `zoom` times larger on screen: the view lays itself
/// out as at 100 % and AppKit draws it at the size it is seen at.
final class ZoomHost<Content: NSView>: NSView {
    let content: Content

    var zoom: CGFloat = 1 {
        didSet { if zoom != oldValue { fit() } }
    }

    init(_ content: Content) {
        self.content = content
        super.init(frame: content.frame)
        addSubview(content)
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError("made in code") }

    override var isFlipped: Bool { true }

    override func setFrameSize(_ newSize: NSSize) {
        super.setFrameSize(newSize)
        fit()
    }

    /// The size of the room in the content's own points.
    static func room(_ size: NSSize, zoom: CGFloat) -> NSSize {
        NSSize(width: size.width / zoom, height: size.height / zoom)
    }

    private func fit() {
        let room = Self.room(frame.size, zoom: zoom)
        if bounds.size != room { setBoundsSize(room) }
        if bounds.origin != .zero { setBoundsOrigin(.zero) }
        // Placed as SwiftUI places a view of AppKit's: by the rectangle it
        // is aligned by, which a text field keeps inside its frame.
        let frame = content.frame(forAlignmentRect: bounds)
        if content.frame != frame { content.frame = frame }
    }
}

/// The room a sheet takes. A sheet is a window of its own: it is drawn in
/// the zoom of the window it came from, and never larger than the screen.
enum SheetRoom {
    /// The size of a sheet in its own points: what it asks for, or what
    /// the screen has room for at this zoom.
    static func fit(_ ideal: CGSize, zoom: CGFloat, screen: CGSize?) -> CGSize {
        guard let screen else { return ideal }
        return CGSize(
            width: min(ideal.width, max(480, (screen.width - 80) / zoom)),
            height: min(ideal.height, max(300, (screen.height - 160) / zoom)))
    }
}

private struct SheetSurface: ViewModifier {
    let ideal: CGSize
    @Environment(\.zoom) private var zoom

    func body(content: Content) -> some View {
        let size = SheetRoom.fit(ideal, zoom: zoom, screen: NSScreen.main?.visibleFrame.size)
        content.frame(width: size.width, height: size.height).zoomed(zoom)
    }
}

private struct PopoverSurface: ViewModifier {
    @Environment(\.zoom) private var zoom

    func body(content: Content) -> some View { content.zoomed(zoom) }
}

extension View {
    /// The whole of a sheet: this large when the screen has the room, in
    /// the zoom of the window under it.
    func sheetRoom(_ ideal: CGSize) -> some View { modifier(SheetSurface(ideal: ideal)) }

    /// The whole of a popover, in the zoom of the window it points into.
    func popoverRoom() -> some View { modifier(PopoverSurface()) }
}

/// Asks for no more than `width` when left to choose and takes what it is
/// given: a name beside controls. Measured for whether a row fits, a long
/// name counts as a short one, since it can be cut and the controls cannot.
struct IdealUpTo: Layout {
    let width: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        subviews[0].sizeThatFits(ProposedViewSize(width: proposal.width ?? width, height: proposal.height))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        subviews[0].place(at: bounds.origin, anchor: .topLeading, proposal: ProposedViewSize(bounds.size))
    }
}
