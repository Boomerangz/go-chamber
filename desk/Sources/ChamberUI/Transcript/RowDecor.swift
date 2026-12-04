import AppKit
import ChamberCore

extension NSAttributedString.Key {
    /// What is drawn around a paragraph besides its text: a RowDecor.
    static let rowDecor = NSAttributedString.Key("chamber.rowDecor")
    /// The id the transcript toggles when the text is pressed.
    static let rowToggle = NSAttributedString.Key("chamber.rowToggle")
    /// What the row gives whole to the pasteboard: a CopyOffer, over all
    /// of the row.
    static let headingStart = NSAttributedString.Key("chamber.headingStart")
    static let turnStart = NSAttributedString.Key("chamber.turnStart")
    static let replyStart = NSAttributedString.Key("chamber.replyStart")
    static let rowCopy = NSAttributedString.Key("chamber.rowCopy")
    /// The code of the block a paragraph is part of: a String, over all of
    /// the block.
    static let codeCopy = NSAttributedString.Key("chamber.codeCopy")
}

/// What a paragraph of the transcript carries besides its text: the paper
/// behind output, the rules at its left, the turn number in the margin.
/// All x are measured from the left of the text container.
final class RowDecor: NSObject {
    struct Edge {
        /// How far along the paragraph an edge runs.
        enum Reach {
            /// Beside the paragraph's own paper only.
            case paper
            /// Through the space between paragraphs of one row too: the
            /// rule of a quote.
            case row
            /// Through everything, the gap to the next row included: the
            /// rail of what sits under a subagent.
            case rail
        }

        var x: CGFloat
        var color: NSColor
        var dashed = false
        var reach = Reach.paper
    }

    /// Paper behind the paragraph, from fillX to the column's right edge.
    var fill: NSColor?
    var fillX: CGFloat = 0
    /// The space above and below the paragraph that stays the sheet's:
    /// the fill stops short of it.
    var clearAbove: CGFloat = 0
    var clearBelow: CGFloat = 0
    /// Vertical rules beside the paragraph: the edge of output, the rule of
    /// the owner's turn, the rails of what sits under a subagent.
    var edges: [Edge] = []
    /// The gap to the next row, when this paragraph ends its row.
    var rowGap: CGFloat = 0
    /// A hairline across the column, this far below the top of the
    /// paragraph's own space (the spacing before it included).
    var ruleTop: CGFloat?
    var ruleX: CGFloat = 0
    /// A dashed rule from x to the column's right edge, through the
    /// middle of the first line: what follows the words of a mark.
    struct Tail {
        var x: CGFloat
        var color: NSColor
    }

    var tail: Tail?
    /// Hung in the margin beside the first line, ending at marginRight.
    var margin: NSAttributedString?
    var marginRight: CGFloat = 0
    /// The margin stands in the middle of this much of the top of the
    /// first line: of all of it when nil. A line of pictures is far taller
    /// than the number beside it.
    var marginHeight: CGFloat?
    /// A picture drawn in the paragraph's line, not set in its text.
    struct Shot {
        var id: String
        /// nil while it is on its way, and when it never came.
        var image: NSImage?
        var failed = false
        /// x from the left of the text container, y from the top of the
        /// line.
        var frame: CGRect
    }

    /// The pictures of the owner's message that stand in this line.
    var shots: [Shot] = []
    static let shotCorner: CGFloat = 3
    /// A small picture before the first line.
    var icon: NSImage?
    var iconX: CGFloat = 0
    var iconColor: NSColor = Theme.Paint.ink3
    /// How far above its place in the line the text is drawn. A line
    /// taller than its letters keeps them at its bottom, and a baseline
    /// offset in the text makes the line shorter instead of moving them:
    /// the lift is in the drawing alone.
    var lift: CGFloat = 0
    /// A word at the right end of the first line that a press acts on:
    /// "Copy" over a block of code. It is drawn, not set, so a selection
    /// does not take it along.
    var action: String?
    /// What the word says for a moment once it was pressed.
    var actionDone = "Copied"
    var acted = false
    /// How far the word ends before the column's right edge.
    static let actionInset: CGFloat = 12

    var actionWords: NSAttributedString? {
        action.map {
            NSAttributedString(
                string: acted ? actionDone : $0,
                attributes: [
                    .font: Theme.Paint.sans(Theme.Size.label),
                    .foregroundColor: acted ? Theme.Paint.ink : Theme.Paint.ink3,
                ])
        }
    }
}

/// Draws a paragraph's decor under its text.
final class DecoratedFragment: NSTextLayoutFragment {
    private let decor: RowDecor

    init(textElement: NSTextElement, range: NSTextRange?, decor: RowDecor) {
        self.decor = decor
        super.init(textElement: textElement, range: range)
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError("not coded") }

    private var columnWidth: CGFloat {
        textLayoutManager?.textContainer?.size.width ?? layoutFragmentFrame.maxX
    }

    /// The paragraph with the spacing around it, in the fragment's own
    /// coordinates; x runs over the whole column.
    private var band: CGRect {
        let frame = layoutFragmentFrame
        return CGRect(
            x: -frame.minX, y: -topMargin, width: max(columnWidth, frame.maxX),
            height: frame.height - blankEnd + topMargin + bottomMargin)
    }

    /// The empty line the layout adds after the document's last line
    /// break: it belongs to the last paragraph's frame, not to its row.
    private var blankEnd: CGFloat {
        guard textLineFragments.count > 1, let last = textLineFragments.last, last.characterRange.length == 0
        else { return 0 }
        return last.typographicBounds.height
    }

    override var renderingSurfaceBounds: CGRect {
        super.renderingSurfaceBounds.union(band)
    }

    private var firstLine: CGRect {
        textLineFragments.first?.typographicBounds ?? CGRect(origin: .zero, size: layoutFragmentFrame.size)
    }

    /// Where the paragraph's action word stands, in the fragment's own
    /// coordinates.
    private var actionBox: CGRect? {
        guard let words = decor.actionWords else { return nil }
        let size = words.size()
        let band = band
        return CGRect(
            x: band.maxX - RowDecor.actionInset - size.width, y: firstLine.midY - size.height / 2, width: size.width,
            height: size.height)
    }

    /// What a press on the action word must hit, as the text container
    /// counts: the word with some room around it, over the whole height of
    /// its line.
    var actionFrame: CGRect? {
        guard let box = actionBox else { return nil }
        let frame = layoutFragmentFrame
        return CGRect(
            x: frame.minX + box.minX - 6, y: frame.minY + firstLine.minY, width: box.width + 12,
            height: firstLine.height)
    }

    private var lineTop: CGFloat { layoutFragmentFrame.minY + firstLine.minY }

    /// Where a picture of the paragraph stands, as the text container
    /// counts.
    func shotFrame(_ id: String) -> CGRect? {
        decor.shots.first { $0.id == id }?.frame.offsetBy(dx: 0, dy: lineTop)
    }

    /// The picture at a point of the text container.
    func shot(at point: CGPoint) -> String? {
        let top = lineTop
        return decor.shots.first { $0.frame.offsetBy(dx: 0, dy: top).contains(point) }?.id
    }

    override func draw(at point: CGPoint, in context: CGContext) {
        context.saveGState()
        // Fragment coordinates, x from the left of the column.
        context.translateBy(x: point.x, y: point.y)
        let band = band
        let left = band.minX
        let painted = CGRect(
            x: left, y: band.minY + decor.clearAbove, width: band.width,
            height: band.height - decor.clearAbove - decor.clearBelow)
        if let fill = decor.fill {
            context.setFillColor(fill.cgColor)
            context.fill(
                CGRect(x: left + decor.fillX, y: painted.minY, width: band.width - decor.fillX, height: painted.height))
        }
        for edge in decor.edges {
            let span: CGRect
            switch edge.reach {
            case .paper: span = painted
            case .row: span = CGRect(x: band.minX, y: band.minY, width: band.width, height: band.height - decor.rowGap)
            case .rail: span = band
            }
            context.setStrokeColor(edge.color.cgColor)
            context.setLineWidth(1)
            context.setLineDash(phase: 0, lengths: edge.dashed ? [3, 3] : [])
            let x = (left + edge.x).rounded() + 0.5
            context.move(to: CGPoint(x: x, y: span.minY))
            context.addLine(to: CGPoint(x: x, y: span.maxY))
            context.strokePath()
        }
        context.setLineDash(phase: 0, lengths: [])
        if let top = decor.ruleTop {
            context.setFillColor(Theme.Paint.rule.cgColor)
            context.fill(CGRect(x: left + decor.ruleX, y: band.minY + top, width: band.width - decor.ruleX, height: 1))
        }
        let firstLine = firstLine
        if let tail = decor.tail, left + tail.x < band.maxX {
            context.setStrokeColor(tail.color.cgColor)
            context.setLineWidth(1)
            context.setLineDash(phase: 0, lengths: [3, 3])
            // Through the middle of small letters, not of the line.
            let y = firstLine.midY.rounded(.down) + 1.5
            context.move(to: CGPoint(x: (left + tail.x).rounded(), y: y))
            context.addLine(to: CGPoint(x: band.maxX, y: y))
            context.strokePath()
            context.setLineDash(phase: 0, lengths: [])
        }
        for shot in decor.shots {
            draw(shot, in: shot.frame.offsetBy(dx: left, dy: firstLine.minY), context: context)
        }
        if let words = decor.actionWords, let box = actionBox {
            NSGraphicsContext.saveGraphicsState()
            NSGraphicsContext.current = NSGraphicsContext(cgContext: context, flipped: true)
            words.draw(at: box.origin)
            NSGraphicsContext.restoreGraphicsState()
        }
        if let icon = decor.icon {
            let size = icon.size
            let rect = CGRect(
                x: left + decor.iconX, y: firstLine.midY - size.height / 2, width: size.width, height: size.height)
            draw(icon, tinted: decor.iconColor, in: rect, context: context)
        }
        if let margin = decor.margin {
            let size = margin.size()
            let middle = decor.marginHeight.map { firstLine.minY + $0 / 2 } ?? firstLine.midY
            let origin = CGPoint(x: left + decor.marginRight - size.width, y: middle - size.height / 2)
            let graphics = NSGraphicsContext(cgContext: context, flipped: true)
            NSGraphicsContext.saveGraphicsState()
            NSGraphicsContext.current = graphics
            margin.draw(at: origin)
            NSGraphicsContext.restoreGraphicsState()
        }
        context.restoreGState()
        super.draw(at: CGPoint(x: point.x, y: point.y - decor.lift), in: context)
    }

    /// A picture of a message in its box: filling it and cut to it, as
    /// the web client's object-fit: cover. One that is not here is an empty
    /// dashed box, the form of what is not settled yet.
    private func draw(_ shot: RowDecor.Shot, in rect: CGRect, context: CGContext) {
        let corner = RowDecor.shotCorner
        context.saveGState()
        defer { context.restoreGState() }
        NSGraphicsContext.saveGraphicsState()
        NSGraphicsContext.current = NSGraphicsContext(cgContext: context, flipped: true)
        if let image = shot.image, image.size.width > 0, image.size.height > 0 {
            context.saveGState()
            context.addPath(CGPath(roundedRect: rect, cornerWidth: corner, cornerHeight: corner, transform: nil))
            context.clip()
            let scale = max(rect.width / image.size.width, rect.height / image.size.height)
            let size = CGSize(width: image.size.width * scale, height: image.size.height * scale)
            let whole = CGRect(
                x: rect.midX - size.width / 2, y: rect.midY - size.height / 2, width: size.width, height: size.height)
            image.draw(
                in: whole, from: .zero, operation: .sourceOver, fraction: 1, respectFlipped: true,
                hints: [.interpolation: NSImageInterpolation.high.rawValue])
            context.restoreGState()
        } else if shot.failed {
            let words = NSAttributedString(
                string: "no picture",
                attributes: [.font: Theme.Paint.sans(Theme.Size.label), .foregroundColor: Theme.Paint.ink3])
            let size = words.size()
            words.draw(at: CGPoint(x: rect.midX - size.width / 2, y: rect.midY - size.height / 2))
        }
        NSGraphicsContext.restoreGraphicsState()
        let edge = rect.insetBy(dx: 0.5, dy: 0.5)
        context.setStrokeColor(Theme.Paint.ruleStrong.cgColor)
        context.setLineWidth(1)
        context.setLineDash(phase: 0, lengths: shot.image == nil ? [3, 3] : [])
        context.addPath(CGPath(roundedRect: edge, cornerWidth: corner, cornerHeight: corner, transform: nil))
        context.strokePath()
    }

    /// A template picture in one colour.
    private func draw(_ image: NSImage, tinted color: NSColor, in rect: CGRect, context: CGContext) {
        // Tinted when drawn, so the colour is the one of the sheet in use.
        let tinted = NSImage(size: rect.size, flipped: false) { box in
            image.draw(in: box)
            color.set()
            box.fill(using: .sourceAtop)
            return true
        }
        NSGraphicsContext.saveGraphicsState()
        NSGraphicsContext.current = NSGraphicsContext(cgContext: context, flipped: true)
        tinted.draw(in: rect, from: .zero, operation: .sourceOver, fraction: 1, respectFlipped: true, hints: nil)
        NSGraphicsContext.restoreGraphicsState()
    }
}

/// Hands the layout a decorated fragment for every paragraph that has decor.
final class DecorLayout: NSObject, NSTextLayoutManagerDelegate {
    func textLayoutManager(
        _ textLayoutManager: NSTextLayoutManager, textLayoutFragmentFor location: any NSTextLocation,
        in textElement: NSTextElement
    ) -> NSTextLayoutFragment {
        if let paragraph = textElement as? NSTextParagraph, paragraph.attributedString.length > 0,
            let decor = paragraph.attributedString.attribute(.rowDecor, at: 0, effectiveRange: nil) as? RowDecor
        {
            return DecoratedFragment(textElement: textElement, range: textElement.elementRange, decor: decor)
        }
        return NSTextLayoutFragment(textElement: textElement, range: textElement.elementRange)
    }
}
