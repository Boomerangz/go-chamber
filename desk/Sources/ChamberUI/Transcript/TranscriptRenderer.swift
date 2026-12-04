import AppKit
import ChamberCore
import ChamberMarkdown

/// Sets the rows of a transcript as text: one attributed string per row,
/// each paragraph carrying its own indent, spacing and decor.
@MainActor
struct TranscriptRenderer: Equatable {
    /// The size the transcript is read at, in points.
    var readSize: CGFloat = 15
    var family = ""
    var lineSpacing: CGFloat = 0
    var padding: CGFloat = 20
    /// How wide a line of the column is, the margin left out: less in a
    /// window too narrow for the whole column. Text wraps to the window by
    /// itself; a table is cut to its columns here and has to be told.
    var measure: CGFloat = TranscriptRenderer.fullMeasure
    /// The column runs past the reading measure.
    var wide = false

    /// The measure of the column in a window wide enough for it.
    static let fullMeasure: CGFloat = 650
    /// The same for a transcript the owner asked to run wide: 120
    /// characters where the reading measure has 72.
    static let wideMeasure: CGFloat = 1080

    static func fullMeasure(wide: Bool) -> CGFloat {
        wide ? wideMeasure : fullMeasure
    }

    /// The margin left of the column, where turn numbers hang.
    static let margin: CGFloat = 56
    /// How far a level under a subagent or an opened run is set in.
    static let step: CGFloat = 20
    /// The space between rows, before a row that sits under something,
    /// and before what a row itself unfolds into.
    static let gap: CGFloat = 14
    static let innerGap: CGFloat = 10
    static let ownGap: CGFloat = 6
    /// The space between the pictures of a message, and above them.
    static let shotGap: CGFloat = 6

    private typealias Paint = Theme.Paint

    /// The space under a row, given what follows it.
    static func gap(after row: TranscriptRow, before next: TranscriptRow?) -> CGFloat {
        // Nothing follows the last row: the sheet ends where it does.
        guard let next else { return 0 }
        if next.id.hasPrefix(row.id + "#"), !next.id.hasSuffix("#foot") { return ownGap }
        return next.depth > 0 ? innerGap : gap
    }

    /// first: the row opens the document, so it needs no rule above it.
    /// gap: the space left under the row.
    /// pictures: the small picture of a message by its name, once it is
    /// here.
    func attributed(
        _ row: TranscriptRow, first: Bool, gap: CGFloat = TranscriptRenderer.gap,
        assistantBlocks: [MarkdownBlock]? = nil, endsInOpenFence: Bool = false,
        startsInsideAnswer: Bool = false, lastBlockStarts: (Int) -> Void = { _ in },
        code: ([FencedCode]) -> Void = { _ in }, pictures: (String) -> NSImage? = { _ in nil }
    ) -> NSAttributedString {
        let sheet = Sheet(row: row, measure: measure)
        sheet.endsInOpenFence = endsInOpenFence
        switch row.content {
        case .user(let text, let images, let viaMCP, let folded):
            let lines = shotLines(images, on: sheet, pictures)
            user(text, pictures: lines, viaMCP: viaMCP, folded: folded, turn: row.turn, first: first, on: sheet)
        case .outgoing(let text, let note):
            outgoing(text, note: note, first: first, on: sheet)
        case .assistant(let text, let streaming):
            prose(on: sheet).set(
                assistantBlocks ?? MarkdownText.blocks(of: text), caret: streaming,
                startsInsideAnswer: startsInsideAnswer, lastBlockStarts: lastBlockStarts)
        case .plan(let text):
            prose(on: sheet).set(MarkdownText.blocks(of: text))
        case .thought(let label, let preview, let streaming, let open):
            thought(label, preview: preview, streaming: streaming, open: open, on: sheet)
        case .thinking(let text):
            var prose = Prose(sheet: sheet, size: Theme.Size.small, color: Paint.ink3, lineHeight: 20, indent: 12)
            prose.edge = RowDecor.Edge(x: sheet.base, color: Paint.ruleStrong, dashed: true, reach: .row)
            prose.set(MarkdownText.blocks(of: text))
        case .line(let line):
            self.line(line, on: sheet)
        case .block(let label, let text, let earlier):
            block(label, text, earlier: earlier, on: sheet)
        case .question(let text):
            sheet.paragraph(run(text, Paint.sans(Theme.Size.body), Paint.ink), lineHeight: 21)
        case .error(let keyword, let text):
            let words = NSMutableAttributedString()
            words.append(run(keyword, Paint.sans(Theme.Size.label), Paint.bad))
            words.append(run("  " + text, Paint.sans(Theme.Size.small), Paint.ink))
            sheet.paragraph(words, lineHeight: 20)
        case .decision(let keyword, let name, let denied, let viaMCP, let text):
            decision(keyword, name: name, denied: denied, viaMCP: viaMCP, text: text, on: sheet)
        case .newMark:
            let words = run("new since you left", Paint.sans(Theme.Size.label), Paint.ink)
            let from = sheet.base + words.size().width.rounded(.up) + 10
            sheet.paragraph(words, lineHeight: 17) { $0.tail = RowDecor.Tail(x: from, color: Paint.ink) }
        case .foot(let keyword, let text):
            let words = NSMutableAttributedString()
            if let keyword { words.append(run(keyword, Paint.sans(Theme.Size.label), Paint.ink)) }
            if keyword != nil, !text.isEmpty { words.append(run(" · ", Paint.sans(Theme.Size.label), Paint.ink3)) }
            words.append(run(text, Paint.sans(Theme.Size.label), Paint.ink3))
            sheet.paragraph(words, lineHeight: 17)
        }
        code(sheet.code)
        return sheet.finish(gap: gap, startsInsideAnswer: startsInsideAnswer)
    }

    // MARK: - Rows

    private func prose(on sheet: Sheet) -> Prose {
        Prose(
            sheet: sheet, size: readSize, color: Paint.ink, lineHeight: (readSize * 1.6).rounded() + lineSpacing,
            indent: 0, family: family, lineSpacing: lineSpacing)
    }

    /// The owner's turn: a rule across the column, the turn's number in the
    /// margin, and the words beside a vertical ink rule. No bubble.
    private func user(
        _ text: String, pictures: [ShotLine], viaMCP: Bool, folded: Bool?, turn: Int?, first: Bool, on sheet: Sheet
    ) {
        let font = Paint.readingFont(family, size: readSize)
        let lineHeight = (readSize * 1.55).rounded() + lineSpacing
        var paragraphs: [NSAttributedString] = []
        if viaMCP { paragraphs.append(tag("via MCP", .quiet)) }
        // A message of pictures alone has no line of words.
        if !text.isEmpty || pictures.isEmpty {
            paragraphs += text.split(separator: "\n", omittingEmptySubsequences: false).map {
                run(String($0), font, Paint.ink)
            }
        }
        if let folded { paragraphs.append(link(folded ? "show more" : "show less")) }
        let opens = !first && sheet.row.depth == 0
        func dress(_ decor: RowDecor, leads: Bool) {
            decor.edges.append(RowDecor.Edge(x: sheet.base - 13, color: Paint.ink))
            guard leads else { return }
            if opens {
                decor.clearAbove = 17
                decor.ruleTop = 7
                decor.ruleX = Self.margin
            }
            if let turn {
                decor.margin = self.run("\(turn).", Paint.sans(Theme.Size.small), Paint.ink3)
                decor.marginRight = 34
                decor.marginHeight = lineHeight
            }
        }
        for (index, words) in paragraphs.enumerated() {
            sheet.paragraph(words, lineHeight: lineHeight, before: index == 0 && opens ? 17 : 0) {
                dress($0, leads: index == 0)
            }
        }
        if folded != nil { sheet.toggleLast() }
        // The pictures are drawn in lines of their own, as tall as they
        // are: a selection passes them as empty lines.
        for (index, line) in pictures.enumerated() {
            let leads = paragraphs.isEmpty && index == 0
            sheet.paragraph(
                NSAttributedString(), lineHeight: line.height, before: leads && opens ? 17 : 0,
                padAbove: leads ? 0 : Self.shotGap
            ) { decor in
                dress(decor, leads: leads)
                decor.shots = line.shots
            }
        }
    }

    private struct ShotLine {
        var height: CGFloat = 0
        var shots: [RowDecor.Shot] = []
    }

    /// The pictures of a message in lines: each in its box, six apart, as
    /// many to a line as the row is wide.
    private func shotLines(
        _ images: [TranscriptPicture], on sheet: Sheet, _ pictures: (String) -> NSImage?
    ) -> [ShotLine] {
        var lines: [ShotLine] = []
        var x: CGFloat = 0
        for picture in images {
            let image = picture.state == .ready ? pictures(picture.id) : nil
            let box =
                image.map { PictureFrame.thumb(width: $0.size.width, height: $0.size.height) } ?? PictureFrame.waiting
            let size = CGSize(width: box.width, height: box.height)
            if lines.isEmpty || x + size.width > sheet.width {
                lines.append(ShotLine())
                x = 0
            }
            lines[lines.count - 1].shots.append(
                RowDecor.Shot(
                    id: picture.id, image: image,
                    // Said to be here and not, it is as one that never came.
                    failed: image == nil && picture.state != .waiting,
                    frame: CGRect(origin: CGPoint(x: sheet.base + x, y: 0), size: size)))
            lines[lines.count - 1].height = max(lines[lines.count - 1].height, size.height)
            x += size.width + Self.shotGap
        }
        return lines
    }

    /// The owner's words the server has not echoed yet: set like a turn
    /// of theirs, paler, beside a dashed rule, with how far they got.
    private func outgoing(_ text: String, note: String, first: Bool, on sheet: Sheet) {
        let lineHeight = (readSize * 1.55).rounded() + lineSpacing
        var paragraphs = text.split(separator: "\n", omittingEmptySubsequences: false).map {
            run(String($0), Paint.readingFont(family, size: readSize), Paint.ink2)
        }
        paragraphs.append(run(note, Paint.sans(Theme.Size.label), Paint.ink3))
        for (index, words) in paragraphs.enumerated() {
            let last = index == paragraphs.count - 1
            sheet.paragraph(
                words, lineHeight: last ? 17 : lineHeight, before: index == 0 && !first ? 17 : 0
            ) { decor in
                decor.edges.append(RowDecor.Edge(x: sheet.base - 13, color: Paint.ink3, dashed: true))
                guard index == 0, !first else { return }
                decor.clearAbove = 17
                decor.ruleTop = 7
                decor.ruleX = Self.margin
            }
        }
    }

    private func thought(_ label: String, preview: String?, streaming: Bool, open: Bool, on sheet: Sheet) {
        let font = Paint.sans(Theme.Size.meta)
        let words = NSMutableAttributedString()
        words.append(run(open ? "−  " : "+  ", font, Paint.ink3))
        words.append(run(label, font, Paint.ink3, streaming ? Self.unsettled : [:]))
        if let preview {
            words.append(run("  " + preview, Self.italic(font), Paint.ink3))
        }
        sheet.paragraph(words, lineHeight: 18, truncates: true)
        sheet.toggleLast()
    }

    private func line(_ line: TranscriptLine, on sheet: Sheet) {
        let small = Paint.sans(Theme.Size.meta)
        let failed = line.state == .failed
        let words = NSMutableAttributedString()
        let folds = line.icon == .run || line.icon == .fold
        if folds, let open = line.open { words.append(run(open ? "−  " : "+  ", small, Paint.ink3)) }
        if let code = line.code {
            // One line: a command of several reads as one, cut where the
            // column ends; with tags to follow it is cut short of them.
            var text = code.split(whereSeparator: \.isNewline).joined(separator: " ")
            if !line.tags.isEmpty, text.count > 64 { text = text.prefix(63) + "…" }
            words.append(
                run(
                    text, Paint.mono(Theme.Size.small), failed ? Paint.bad : Paint.ink,
                    line.state == .live ? Self.unsettled : [:]))
        }
        if let said = line.words {
            if words.length > 0, !folds || line.code != nil { words.append(run("  ", small, Paint.ink2)) }
            words.append(
                run(said, small, line.icon == .hook && line.tags.first?.tone != .quiet ? Paint.ink : Paint.ink2))
        }
        for tag in line.tags {
            words.append(run("  ", small, Paint.ink3))
            words.append(self.tag(tag.text, tag.tone))
        }
        if let preview = line.preview, line.open != true {
            words.append(run("  " + preview, small, Paint.ink3))
        }
        let icon = LineIcons.image(line.icon)
        sheet.paragraph(words, indent: icon == nil ? 0 : 21, lineHeight: 20, truncates: true) { decor in
            decor.icon = icon
            decor.iconX = sheet.base
            decor.iconColor = failed ? Paint.bad : line.state == .live ? Paint.ink : Paint.ink3
        }
        if line.open != nil { sheet.toggleLast() }
    }

    /// Plain output on pressed paper with a strong rule at its left.
    private func block(_ label: String?, _ text: String, earlier: Int?, on sheet: Sheet) {
        let mono = Paint.mono(Theme.Size.meta)
        var lines: [(words: NSAttributedString, toggles: Bool)] = []
        if let label { lines.append((run(label, Paint.sans(Theme.Size.label), Paint.ink3), false)) }
        if let earlier, earlier > 0 {
            let count = "\(ToolText.count(earlier)) earlier \(earlier == 1 ? "line" : "lines")"
            lines.append((link("\(count) · show all"), true))
        }
        let body = text.hasSuffix("\n") ? String(text.dropLast()) : text
        lines += body.split(separator: "\n", omittingEmptySubsequences: false).map {
            (run(String($0), mono, Paint.ink2), false)
        }
        if earlier == 0 { lines.append((link("show less"), true)) }
        for (index, line) in lines.enumerated() {
            let top = index == 0
            let bottom = index == lines.count - 1
            sheet.paragraph(
                line.words, indent: 12, lineHeight: 18, padAbove: top ? 8 : 0, padBelow: bottom ? 8 : 0
            ) { decor in
                decor.fill = Paint.paper2
                decor.fillX = sheet.base
                decor.edges.append(RowDecor.Edge(x: sheet.base, color: Paint.ruleStrong))
            }
            if line.toggles { sheet.toggleLast() }
        }
    }

    private func decision(
        _ keyword: String, name: String?, denied: Bool, viaMCP: Bool, text: String?, on sheet: Sheet
    ) {
        let words = NSMutableAttributedString()
        words.append(run(keyword, Paint.sans(Theme.Size.meta), denied ? Paint.bad : Paint.ink))
        if let name {
            var struck: [NSAttributedString.Key: Any] = [:]
            if denied {
                struck[.strikethroughStyle] = NSUnderlineStyle.single.rawValue
                struck[.strikethroughColor] = Paint.ink3
            }
            words.append(run("  ", Paint.sans(Theme.Size.small), Paint.ink3))
            words.append(run(name, Paint.sans(Theme.Size.small), Paint.ink3, struck))
        }
        if viaMCP {
            words.append(run("  ", Paint.sans(Theme.Size.label), Paint.ink3))
            words.append(tag("via MCP", .quiet))
        }
        // An answer is the record itself: it reads on the keyword's line.
        if let text, name == nil {
            words.append(run("  " + text, Paint.sans(Theme.Size.small), Paint.ink2))
            sheet.paragraph(words, indent: 0, lineHeight: 20)
            return
        }
        sheet.paragraph(words, lineHeight: 20)
        if let text {
            for said in text.split(separator: "\n", omittingEmptySubsequences: false) {
                sheet.paragraph(run(String(said), Paint.sans(Theme.Size.meta), Paint.ink3), lineHeight: 18)
            }
        }
    }

    // MARK: - Pieces

    /// The dashed underline of what has not settled yet.
    private static var unsettled: [NSAttributedString.Key: Any] {
        [
            .underlineStyle: NSUnderlineStyle.single.rawValue | NSUnderlineStyle.patternDash.rawValue,
            .underlineColor: Theme.Paint.ruleStrong,
        ]
    }

    static func italic(_ font: NSFont) -> NSFont {
        NSFont(descriptor: font.fontDescriptor.withSymbolicTraits(.italic), size: font.pointSize) ?? font
    }

    private func run(
        _ text: String, _ font: NSFont, _ color: NSColor, _ extra: [NSAttributedString.Key: Any] = [:]
    ) -> NSAttributedString {
        var attributes = extra
        attributes[.font] = font
        attributes[.foregroundColor] = color
        return NSAttributedString(string: text, attributes: attributes)
    }

    /// A note in square brackets: an exit code, a hook's outcome.
    private func tag(_ text: String, _ tone: TranscriptLine.Tag.Tone) -> NSAttributedString {
        var extra: [NSAttributedString.Key: Any] = [:]
        if tone == .struck { extra[.strikethroughStyle] = NSUnderlineStyle.single.rawValue }
        let color = tone == .bad ? Paint.bad : tone == .struck ? Paint.ink : Paint.ink3
        return run("[\(text)]", Paint.sans(Theme.Size.label), color, extra)
    }

    /// Words that can be pressed.
    private func link(_ text: String) -> NSAttributedString {
        run(
            text, Paint.sans(Theme.Size.meta), Paint.act,
            [.underlineStyle: NSUnderlineStyle.single.rawValue, .underlineColor: Paint.act])
    }
}

/// The pictures before tool lines.
@MainActor
enum LineIcons {
    private static var cache: [TranscriptLine.Icon: NSImage] = [:]

    static func image(_ icon: TranscriptLine.Icon) -> NSImage? {
        if let cached = cache[icon] { return cached }
        let names: [String]
        switch icon {
        case .tool: names = ["wrench.adjustable", "wrench"]
        case .command: names = ["terminal", "chevron.right.square"]
        case .file: names = ["square.and.pencil"]
        case .hook: names = ["link"]
        case .subagent: names = ["arrow.triangle.branch"]
        case .run, .fold: return nil
        }
        let configuration = NSImage.SymbolConfiguration(pointSize: 11, weight: .regular)
        for name in names {
            if let image = NSImage(systemSymbolName: name, accessibilityDescription: nil)?
                .withSymbolConfiguration(configuration)
            {
                cache[icon] = image
                return image
            }
        }
        return nil
    }
}

/// One row being set: collects its paragraphs and gives each its style.
@MainActor
final class Sheet {
    let row: TranscriptRow
    var code: [FencedCode] = []
    var endsInOpenFence = false
    /// Where the row's text starts, from the left of the column.
    let base: CGFloat
    /// How wide a line of the row is, from where its text starts.
    let width: CGFloat
    private let out = NSMutableAttributedString()
    private let rails: [RowDecor.Edge]
    private var last: (range: NSRange, style: NSMutableParagraphStyle, decor: RowDecor?, pad: CGFloat)?

    init(row: TranscriptRow, measure: CGFloat = TranscriptRenderer.fullMeasure) {
        self.row = row
        base = TranscriptRenderer.margin + CGFloat(row.depth) * TranscriptRenderer.step
        width = measure - CGFloat(row.depth) * TranscriptRenderer.step
        guard row.depth > 0, row.rail != .none else {
            rails = []
            return
        }
        // The rail of the level the row sits under.
        let x = TranscriptRenderer.margin + CGFloat(row.depth - 1) * TranscriptRenderer.step + 6
        rails = [
            RowDecor.Edge(
                x: x, color: row.rail == .dashed ? Theme.Paint.ruleStrong : Theme.Paint.rule,
                dashed: row.rail == .dashed, reach: .rail)
        ]
    }

    /// Adds a paragraph. indent is measured from the row's start; padAbove
    /// and padBelow are space that belongs to the paragraph's own paper,
    /// before and after are the sheet's.
    func paragraph(
        _ words: NSAttributedString, indent: CGFloat = 0, firstIndent: CGFloat? = nil, lineHeight: CGFloat,
        before: CGFloat = 0, after: CGFloat = 0, padAbove: CGFloat = 0, padBelow: CGFloat = 0,
        truncates: Bool = false, tabs: [CGFloat] = [], aligned: [NSTextAlignment] = [],
        decorate: ((RowDecor) -> Void)? = nil
    ) {
        let style = NSMutableParagraphStyle()
        style.headIndent = base + indent
        style.firstLineHeadIndent = base + (firstIndent ?? indent)
        style.minimumLineHeight = lineHeight
        style.maximumLineHeight = lineHeight
        style.paragraphSpacingBefore = before + padAbove
        style.paragraphSpacing = after + padBelow
        style.lineBreakMode = truncates ? .byTruncatingTail : .byWordWrapping
        // Past the stops asked for, a tab is four letters of mono wide.
        // aligned says how the text at each stop sits against it: left of
        // it, around it, or (said for none) right of it.
        style.tabStops = tabs.enumerated().map { index, stop in
            NSTextTab(textAlignment: index < aligned.count ? aligned[index] : .left, location: base + stop)
        }
        style.defaultTabInterval = 29

        // Every paragraph has a decor: it is what draws the letters in
        // the middle of a line taller than they are.
        let decor = RowDecor()
        decor.edges = rails
        decor.clearAbove = before
        decor.clearBelow = after
        decorate?(decor)
        let font = (words.length > 0 ? words.attribute(.font, at: 0, effectiveRange: nil) as? NSFont : nil)
        if let font {
            decor.lift = max(0, ((lineHeight - (font.ascender - font.descender + font.leading)) / 2).rounded(.down))
        }

        let start = out.length
        out.append(words)
        // The paragraph's end carries the look of its last letter.
        let ending = words.length > 0 ? words.attributes(at: words.length - 1, effectiveRange: nil) : [:]
        out.append(NSAttributedString(string: "\n", attributes: [.font: ending[.font] ?? Theme.Paint.sans(12)]))
        let range = NSRange(location: start, length: out.length - start)
        out.addAttribute(.paragraphStyle, value: style, range: range)
        out.addAttribute(.rowDecor, value: decor, range: range)
        last = (range, style, decor, padBelow)
    }

    /// How much of the row is set so far.
    var length: Int { out.length }

    /// Lays an attribute over everything set since a point: what a press
    /// or a menu anywhere in a block acts on.
    func mark(_ key: NSAttributedString.Key, _ value: Any, from start: Int) {
        out.addAttribute(key, value: value, range: NSRange(location: start, length: out.length - start))
    }

    /// Makes the last paragraph a thing to press: it toggles the row.
    func toggleLast() {
        guard let last else { return }
        out.addAttribute(.rowToggle, value: row.id, range: last.range)
        out.addAttribute(.cursor, value: NSCursor.pointingHand, range: last.range)
    }

    /// The row's text; its last paragraph is followed by the gap to the
    /// next row.
    func finish(gap: CGFloat, startsInsideAnswer: Bool = false) -> NSAttributedString {
        if let last {
            // A style is never changed once it is in the text: equal
            // paragraphs share their attributes, so a change would reach
            // another paragraph, or none. The last one gets a style of its
            // own, over all of it.
            let style = NSMutableParagraphStyle()
            style.setParagraphStyle(last.style)
            style.paragraphSpacing += gap
            out.addAttribute(.paragraphStyle, value: style, range: last.range)
            last.decor?.clearBelow += gap
            last.decor?.rowGap = gap
        }
        if out.length > 0 {
            let first = NSRange(location: 0, length: 1)
            switch row.content {
            case .user: out.addAttribute(.turnStart, value: row.id, range: first)
            case .assistant where !startsInsideAnswer: out.addAttribute(.replyStart, value: row.id, range: first)
            default: break
            }
        }
        if let copy = row.copy { mark(.rowCopy, copy, from: 0) }
        return out
    }
}

/// Markdown set as paragraphs.
@MainActor
struct Prose {
    let sheet: Sheet
    var size: CGFloat
    var color: NSColor
    var lineHeight: CGFloat
    /// From the row's start.
    var indent: CGFloat
    /// The rule beside everything set: a quote's, a thought's.
    var edge: RowDecor.Edge?
    var family = ""
    var lineSpacing: CGFloat = 0

    private typealias Paint = Theme.Paint

    private struct Face {
        var bold = false
        var italic = false
        var struck = false
        var link: String?
    }

    /// The space between two blocks.
    static let between: CGFloat = 10

    /// trailing is the space left under the last block.
    func set(
        _ blocks: [MarkdownBlock], trailing: CGFloat = 0, caret: Bool = false,
        startsInsideAnswer: Bool = false, lastBlockStarts: (Int) -> Void = { _ in }
    ) {
        if blocks.isEmpty {
            // Nothing said yet: the caret alone, so the row has a line.
            if caret { paragraph(NSMutableAttributedString(), caret: true) }
            return
        }
        for (index, block) in blocks.enumerated() {
            let last = index == blocks.count - 1
            if last { lastBlockStarts(sheet.length) }
            set(
                block, first: index == 0 && !startsInsideAnswer, after: last ? trailing : Self.between,
                caret: caret && last)
        }
    }

    private func decorate(_ decor: RowDecor) {
        if let edge { decor.edges.append(edge) }
    }

    /// The decor of a plain paragraph: none unless a rule runs beside it.
    private var edging: ((RowDecor) -> Void)? {
        guard let edge else { return nil }
        return { $0.edges.append(edge) }
    }

    private func paragraph(
        _ words: NSMutableAttributedString, caret: Bool = false, indent extra: CGFloat = 0,
        firstIndent: CGFloat? = nil, lineHeight: CGFloat? = nil, before: CGFloat = 0, after: CGFloat = 0,
        tabs: [CGFloat] = []
    ) {
        if caret {
            words.append(
                NSAttributedString(
                    string: words.length == 0 ? "▍" : " ▍",
                    attributes: [.font: Paint.sans(size), .foregroundColor: Paint.act]))
        }
        sheet.paragraph(
            words, indent: indent + extra, firstIndent: firstIndent.map { indent + $0 },
            lineHeight: lineHeight ?? self.lineHeight, before: before, after: after, tabs: tabs.map { indent + $0 },
            decorate: edging)
    }

    private func set(_ block: MarkdownBlock, first: Bool, after: CGFloat, caret: Bool) {
        switch block {
        case .paragraph(let inlines):
            paragraph(text(inlines), caret: caret, after: after)
        case .heading(let level, let inlines):
            let scale: CGFloat = level == 1 ? 1.33 : level == 2 ? 1.15 : 1
            let start = sheet.length
            var heading = self
            heading.size = (size * scale).rounded()
            heading.paragraph(
                heading.text(inlines, face: Face(bold: true)), caret: caret,
                lineHeight: (size * scale * 1.35).rounded() + lineSpacing, before: first ? 0 : 8, after: min(after, 6))
            sheet.mark(.headingStart, start, from: start)
        case .code(let language, let code):
            self.code(language, code, after: after, highlight: !(caret && sheet.endsInOpenFence))
        case .quote(let blocks):
            var quote = self
            quote.indent += 12
            quote.color = Paint.ink2
            quote.edge = RowDecor.Edge(x: sheet.base + indent, color: Paint.ruleStrong, reach: .row)
            quote.set(blocks, caret: caret)
            if after > 0 { spacer(after) }
        case .list(let start, let items):
            for (index, item) in items.enumerated() {
                let marker: String
                if let checked = item.checked {
                    marker = checked ? "☑" : "☐"
                } else if let start {
                    marker = "\(start + index)."
                } else {
                    marker = "•"
                }
                let ends = index == items.count - 1
                self.item(item, marker: marker, after: ends ? after : 2, caret: caret && ends)
            }
        case .table(let table):
            self.table(table, after: after)
        case .rule:
            sheet.paragraph(
                NSAttributedString(), indent: indent, lineHeight: 1, before: 12, after: after == 0 ? 0 : 12
            ) { decor in
                decorate(decor)
                decor.ruleTop = 12
                decor.ruleX = sheet.base + indent
            }
        case .html(let source):
            for line in source.split(separator: "\n", omittingEmptySubsequences: false) {
                paragraph(
                    NSMutableAttributedString(
                        string: String(line),
                        attributes: [.font: Paint.mono(size * 0.87), .foregroundColor: Paint.ink2]))
            }
            if after > 0 { spacer(after) }
        }
    }

    /// Space after a block made of several paragraphs.
    private func spacer(_ height: CGFloat) {
        sheet.paragraph(NSAttributedString(), indent: indent, lineHeight: height, decorate: edging)
    }

    /// after is the space under the item: little between items, a block's
    /// worth under the list's last.
    private func item(_ item: MarkdownItem, marker: String, after: CGFloat, caret: Bool) {
        let width: CGFloat = 22
        for (index, block) in item.blocks.enumerated() {
            let ends = index == item.blocks.count - 1
            if index == 0, case .paragraph(let inlines) = block {
                let words = NSMutableAttributedString(
                    string: marker + "\t", attributes: [.font: Paint.sans(size), .foregroundColor: Paint.ink3])
                words.append(text(inlines))
                paragraph(
                    words, caret: caret && ends, indent: width, firstIndent: 0,
                    after: ends ? after : 4, tabs: [width])
            } else {
                var inner = self
                inner.indent += width
                inner.set(block, first: index == 0, after: ends ? after : 4, caret: caret && ends)
            }
        }
    }

    /// A fenced block: mono on pressed paper, its language named above it.
    private func code(_ language: String?, _ written: String, after: CGFloat, highlight: Bool) {
        let mono = Paint.mono((size * 13 / 15).rounded())
        // A line end is one letter, so the lines counted here are the ones
        // the colours were counted in.
        let code = written.replacingOccurrences(of: "\r\n", with: "\n")

        // The bar of the block: what it is written in and, at its other
        // end, the word that takes it. A block in no language says "text",
        // as the web client does.
        var lines: [NSAttributedString] = [
            NSAttributedString(
                string: language ?? "text",
                attributes: [.font: Paint.sans(Theme.Size.label), .foregroundColor: Paint.ink3])
        ]
        for line in code.split(separator: "\n", omittingEmptySubsequences: false) {
            let set = NSMutableAttributedString(
                string: String(line), attributes: [.font: mono, .foregroundColor: Paint.ink])
            lines.append(set)
        }
        let left = sheet.base + indent
        let start = sheet.length
        if highlight, let language, let known = CodePaint.language(language) {
            sheet.code.append(FencedCode(text: code, language: known, offset: start + lines[0].length + 1))
        }
        defer { sheet.mark(.codeCopy, code, from: start) }
        for (index, line) in lines.enumerated() {
            let bottom = index == lines.count - 1
            sheet.paragraph(
                line, indent: indent + 12, lineHeight: (size * 19 / 15).rounded() + lineSpacing,
                after: bottom ? after : 0, padAbove: index == 0 ? 8 : 0,
                padBelow: bottom ? 8 : 0
            ) { decor in
                decorate(decor)
                decor.fill = Paint.paper2
                decor.fillX = left
                decor.edges.append(RowDecor.Edge(x: left, color: Paint.ruleStrong))
                if index == 0 { decor.action = "Copy" }
            }
        }
    }

    /// The space between two columns of a table.
    static let columnGap: CGFloat = 20

    /// A table as lines with its columns at tab stops. A table too wide for
    /// the line wraps inside its cells: every cell is cut into lines of its
    /// column's width, and the row is set as that many lines, each with one
    /// line of every cell. The layout never wraps a line of a table itself;
    /// it would not know of the columns.
    private func table(_ table: MarkdownTable, after: CGFloat) {
        let rows = [table.header] + table.rows
        let count = rows.map(\.count).max() ?? 0
        guard count > 0 else { return }
        var small = self
        small.size = (size * 13 / 15).rounded()
        let font = Paint.readingFont(family, size: small.size)
        let cells: [[NSAttributedString]] = rows.enumerated().map { index, row in
            (0..<count).map { column in
                column < row.count ? small.text(row[column], face: Face(bold: index == 0)) : NSAttributedString()
            }
        }
        var natural = [Double](repeating: 0, count: count)
        var least = [Double](repeating: 0, count: count)
        for row in cells {
            for (column, cell) in row.enumerated() {
                natural[column] = max(natural[column], Double(cell.size().width.rounded(.up)))
                least[column] = max(least[column], Double(Self.longestWord(of: cell).rounded(.up)))
            }
        }
        // A column is kept wide enough for a short word; a very long one
        // (a path, an address) is broken rather than left to take the line.
        let room = max(0, sheet.width - indent - Self.columnGap * CGFloat(count - 1))
        let widths = TableColumns.widths(
            natural: natural, least: least.map { min(max($0, 36), 200) }, room: Double(room)
        ).map { CGFloat($0.rounded(.down)) }

        // Where each column's text is tied: a column set to the left starts
        // at a stop, one set to the right ends at it, a centred one sits
        // around it. The first column, set to the left, needs none.
        var stops: [CGFloat] = []
        var aligned: [NSTextAlignment] = []
        var tabbed: [Bool] = []
        var left: CGFloat = 0
        for column in 0..<count {
            switch column < table.alignments.count ? table.alignments[column] : nil {
            case .right?:
                stops.append(left + widths[column])
                aligned.append(.right)
                tabbed.append(true)
            case .center?:
                stops.append(left + widths[column] / 2)
                aligned.append(.center)
                tabbed.append(true)
            case .left?, nil:
                if column > 0 {
                    stops.append(left)
                    aligned.append(.left)
                }
                tabbed.append(column > 0)
            }
            left += widths[column] + Self.columnGap
        }

        let tab = NSAttributedString(string: "\t", attributes: [.font: font])
        let turn = NSAttributedString(string: "\u{2028}", attributes: [.font: font])
        for (index, row) in cells.enumerated() {
            let cut = row.enumerated().map { column, cell in
                Double(cell.size().width.rounded(.up)) > Double(widths[column])
                    ? Self.wrap(cell, to: widths[column]) : [cell]
            }
            let words = NSMutableAttributedString()
            for line in 0..<(cut.map(\.count).max() ?? 1) {
                if line > 0 { words.append(turn) }
                // Nothing is set after the last cell that has this line.
                let filled = cut.lastIndex { line < $0.count && $0[line].length > 0 } ?? -1
                for column in 0..<max(filled + 1, 0) {
                    if tabbed[column] { words.append(tab) }
                    if line < cut[column].count { words.append(cut[column][line]) }
                }
            }
            let ends = index == cells.count - 1
            sheet.paragraph(
                words, indent: indent, lineHeight: (size * 18 / 15).rounded() + lineSpacing, after: ends ? after : 0,
                padAbove: 2, padBelow: 2,
                tabs: stops.map { indent + $0 }, aligned: aligned
            ) { decor in
                decorate(decor)
                // A hairline under the head and between the rows.
                guard index > 0 else { return }
                decor.ruleTop = 0
                decor.ruleX = sheet.base + indent
            }
        }
    }

    /// The text cut into lines no wider than width, the spaces it was cut
    /// at left out. A word wider than the line is cut inside.
    static func wrap(_ text: NSAttributedString, to width: CGFloat) -> [NSAttributedString] {
        let setter = CTTypesetterCreateWithAttributedString(text)
        var lines: [NSAttributedString] = []
        var start = 0
        while start < text.length {
            let count = max(1, CTTypesetterSuggestLineBreak(setter, start, Double(max(width, 1))))
            let piece = NSMutableAttributedString(
                attributedString: text.attributedSubstring(from: NSRange(location: start, length: count)))
            while let last = piece.string.unicodeScalars.last, CharacterSet.whitespacesAndNewlines.contains(last) {
                piece.deleteCharacters(in: NSRange(location: piece.length - 1, length: 1))
            }
            if piece.length > 0 { lines.append(piece) }
            start += count
        }
        return lines.isEmpty ? [text] : lines
    }

    /// The width of the longest piece of the text a line is not broken
    /// inside: a word, or a part of a path up to its slash.
    static func longestWord(of text: NSAttributedString) -> CGFloat {
        let said = text.string as NSString
        var longest: CGFloat = 0
        var start = 0
        func measure(to end: Int) {
            guard end > start else { return }
            longest = max(
                longest, text.attributedSubstring(from: NSRange(location: start, length: end - start)).size().width)
        }
        for index in 0..<said.length {
            let unit = said.character(at: index)
            if let scalar = Unicode.Scalar(unit), CharacterSet.whitespacesAndNewlines.contains(scalar) {
                measure(to: index)
                start = index + 1
            } else if unit == 0x2F {
                measure(to: index + 1)
                start = index + 1
            }
        }
        measure(to: said.length)
        return longest
    }

    private func text(_ inlines: [MarkdownInline], face: Face = Face()) -> NSMutableAttributedString {
        let out = NSMutableAttributedString()
        for inline in inlines { append(inline, face, to: out) }
        return out
    }

    private func attributes(_ face: Face) -> [NSAttributedString.Key: Any] {
        var font = Paint.readingFont(family, size: size, bold: face.bold)
        if face.italic { font = TranscriptRenderer.italic(font) }
        var attributes: [NSAttributedString.Key: Any] = [.font: font, .foregroundColor: color]
        if face.struck { attributes[.strikethroughStyle] = NSUnderlineStyle.single.rawValue }
        // As written: the view follows a link itself, and a path is no address.
        if let link = face.link { attributes[.link] = link }
        return attributes
    }

    private func append(_ inline: MarkdownInline, _ face: Face, to out: NSMutableAttributedString) {
        func with(_ change: (inout Face) -> Void) -> Face {
            var next = face
            change(&next)
            return next
        }
        switch inline {
        case .text(let text):
            out.append(NSAttributedString(string: text, attributes: attributes(face)))
        case .code(let code):
            var look = attributes(face)
            look[.font] = Paint.mono((size * 0.9).rounded())
            look[.backgroundColor] = Paint.paper2
            out.append(NSAttributedString(string: code, attributes: look))
        case .emphasis(let inner):
            for piece in inner { append(piece, with { $0.italic = true }, to: out) }
        case .strong(let inner):
            for piece in inner { append(piece, with { $0.bold = true }, to: out) }
        case .strikethrough(let inner):
            for piece in inner { append(piece, with { $0.struck = true }, to: out) }
        case .link(let destination, let inner):
            for piece in inner { append(piece, with { $0.link = destination }, to: out) }
        case .image(let source, let alt):
            let words = alt.isEmpty ? "image" : "image: \(alt)"
            out.append(NSAttributedString(string: "[\(words)]", attributes: attributes(with { $0.link = source })))
        case .lineBreak:
            out.append(NSAttributedString(string: "\u{2028}", attributes: attributes(face)))
        case .softBreak:
            out.append(NSAttributedString(string: " ", attributes: attributes(face)))
        }
    }
}
