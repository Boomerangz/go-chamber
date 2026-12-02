import AppKit
import SpikeMarkdown

/// A GFM table drawn as a grid; wide tables scroll horizontally inside
/// `TableGridView.scrolling(_:)` instead of wrapping.
public final class TableGridView: NSView {
    public let model: TableModel
    let font: NSFont
    let bold: NSFont
    let widths: [CGFloat]
    let rowHeight: CGFloat
    static let padX: CGFloat = 8
    static let padY: CGFloat = 4

    public init(model: TableModel, theme: Theme = .standard) {
        self.model = model
        font = theme.body
        bold = NSFont.systemFont(ofSize: theme.body.pointSize, weight: .semibold)
        let columns = max(model.header.count, model.rows.map(\.count).max() ?? 0)
        var widths = [CGFloat](repeating: 0, count: columns)
        for (r, row) in ([model.header] + model.rows).enumerated() {
            for (c, cell) in row.enumerated() where c < columns {
                let w = (cell as NSString).size(withAttributes: [.font: r == 0 ? bold : font]).width
                widths[c] = max(widths[c], min(ceil(w), 320) + 2 * Self.padX)
            }
        }
        self.widths = widths
        rowHeight = ceil(font.ascender - font.descender + font.leading) + 2 * Self.padY + 2
        super.init(frame: NSRect(x: 0, y: 0, width: widths.reduce(0, +) + 1, height: rowHeight * CGFloat(model.rows.count + 1) + 1))
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    public override var isFlipped: Bool { true }
    public override var intrinsicContentSize: NSSize { frame.size }

    public override func draw(_ dirtyRect: NSRect) {
        NSColor.quaternaryLabelColor.withAlphaComponent(0.06).setFill()
        NSRect(x: 0, y: 0, width: bounds.width, height: rowHeight).fill()
        let grid = NSBezierPath()
        var x: CGFloat = 0.5
        for w in widths {
            grid.move(to: NSPoint(x: x, y: 0))
            grid.line(to: NSPoint(x: x, y: bounds.height))
            x += w
        }
        grid.move(to: NSPoint(x: x, y: 0))
        grid.line(to: NSPoint(x: x, y: bounds.height))
        for r in 0...(model.rows.count + 1) {
            let y = CGFloat(r) * rowHeight + 0.5
            grid.move(to: NSPoint(x: 0, y: y))
            grid.line(to: NSPoint(x: bounds.width, y: y))
        }
        NSColor.separatorColor.setStroke()
        grid.lineWidth = 1
        grid.stroke()
        for (r, row) in ([model.header] + model.rows).enumerated() {
            var x: CGFloat = 0
            for (c, cell) in row.enumerated() where c < widths.count {
                let rect = NSRect(x: x + Self.padX, y: CGFloat(r) * rowHeight + Self.padY, width: widths[c] - 2 * Self.padX, height: rowHeight)
                (cell as NSString).draw(
                    with: rect, options: [.usesLineFragmentOrigin, .truncatesLastVisibleLine],
                    attributes: [.font: r == 0 ? bold : font, .foregroundColor: NSColor.labelColor])
                x += widths[c]
            }
        }
    }

    /// The grid in a horizontal scroller `width` wide; returns it and its height.
    public static func scrolling(_ model: TableModel, width: CGFloat, theme: Theme = .standard) -> NSScrollView {
        let grid = TableGridView(model: model, theme: theme)
        let scroll = NSScrollView(frame: NSRect(x: 0, y: 0, width: width, height: grid.frame.height + 14))
        scroll.hasHorizontalScroller = true
        scroll.hasVerticalScroller = false
        scroll.autohidesScrollers = true
        scroll.drawsBackground = false
        scroll.horizontalScrollElasticity = .allowed
        scroll.verticalScrollElasticity = .none
        scroll.documentView = grid
        return scroll
    }

    public static func height(_ model: TableModel, theme: Theme = .standard) -> CGFloat {
        TableGridView(model: model, theme: theme).frame.height + 14
    }
}
