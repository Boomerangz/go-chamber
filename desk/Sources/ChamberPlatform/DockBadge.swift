import AppKit

@MainActor public struct DockBadge {
    private let apply: (String?) -> Void

    public init(apply: @escaping (String?) -> Void = { NSApp.dockTile.badgeLabel = $0 }) {
        self.apply = apply
    }

    public func show(waiting: Int) { apply(waiting > 0 ? String(waiting) : nil) }
}
