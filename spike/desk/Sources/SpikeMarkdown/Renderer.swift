import AppKit
import Markdown

/// Fonts and colours of the transcript: system font for prose, the system
/// monospace (SF Mono) for code, semantic colours for light and dark.
public struct Theme {
    public var body: NSFont
    public var mono: NSFont
    public var text: NSColor
    public var secondary: NSColor
    public var codeBackground: NSColor
    public var link: NSColor

    public static var standard: Theme {
        Theme(
            body: .systemFont(ofSize: 13),
            mono: .monospacedSystemFont(ofSize: 12, weight: .regular),
            text: .labelColor,
            secondary: .secondaryLabelColor,
            codeBackground: NSColor.quaternaryLabelColor.withAlphaComponent(0.08),
            link: .linkColor)
    }
}

public struct TableModel: Equatable, Sendable {
    public var header: [String]
    public var rows: [[String]]

    /// Tab-separated text: what Cmd+C puts on the pasteboard for a table.
    public var tsv: String {
        ([header] + rows).map { $0.joined(separator: "\t") }.joined(separator: "\n")
    }
}

public enum BlockContent {
    case text(NSAttributedString)
    case code(language: String?, code: String, text: NSAttributedString)
    case table(TableModel)
}

/// One top-level markdown block, rendered, with its source.
public struct RenderedBlock {
    public var source: String
    public var content: BlockContent

    /// The block as attributed text (a table as its TSV in monospace).
    public func attributed(theme: Theme = .standard) -> NSAttributedString {
        switch content {
        case .text(let s), .code(_, _, let s): s
        case .table(let t):
            NSAttributedString(string: t.tsv + "\n", attributes: [.font: theme.mono, .foregroundColor: theme.text])
        }
    }
}

/// Renders swift-markdown blocks into `NSAttributedString`. Every block
/// ends with a newline so blocks concatenate into one document.
public enum MarkdownRenderer {
    public static func document(_ text: String, theme: Theme = .standard) -> [RenderedBlock] {
        let doc = Document(parsing: text, options: [.parseBlockDirectives])
        return doc.children.map { render($0, source: $0.format(), theme: theme) }
    }

    public static func render(_ block: Markup, source: String, theme: Theme = .standard) -> RenderedBlock {
        if let table = block as? Markdown.Table {
            let header = table.head.cells.map { $0.plainText }
            let rows = table.body.rows.map { row in Array(row.cells.map { $0.plainText }) }
            return RenderedBlock(source: source, content: .table(TableModel(header: Array(header), rows: Array(rows))))
        }
        if let code = block as? CodeBlock {
            var body = code.code
            if body.hasSuffix("\n") { body.removeLast() }
            let text = NSMutableAttributedString(
                string: body + "\n",
                attributes: [
                    .font: theme.mono, .foregroundColor: theme.text, .backgroundColor: theme.codeBackground,
                    .paragraphStyle: paragraph(indent: 8, spacing: 10),
                ])
            return RenderedBlock(source: source, content: .code(language: code.language, code: body, text: text))
        }
        let out = NSMutableAttributedString()
        appendBlock(block, to: out, depth: 0, theme: theme)
        return RenderedBlock(source: source, content: .text(out))
    }

    public static func paragraph(indent: CGFloat = 0, head: CGFloat? = nil, spacing: CGFloat = 8) -> NSParagraphStyle {
        let p = NSMutableParagraphStyle()
        p.firstLineHeadIndent = indent
        p.headIndent = head ?? indent
        p.paragraphSpacing = spacing
        p.lineHeightMultiple = 1.1
        return p
    }

    static func appendBlock(_ block: Markup, to out: NSMutableAttributedString, depth: Int, theme: Theme) {
        let indent = CGFloat(depth) * 18
        switch block {
        case let h as Heading:
            let size: CGFloat = [20, 17, 15, 13, 13, 13][min(h.level, 6) - 1]
            let font = NSFont.systemFont(ofSize: size, weight: .semibold)
            appendInlines(h.children, to: out, base: [.font: font, .foregroundColor: theme.text], theme: theme)
            out.append(NSAttributedString(string: "\n", attributes: [.paragraphStyle: paragraph(spacing: 6)]))
            out.addAttribute(.paragraphStyle, value: paragraph(spacing: 6), range: NSRange(location: 0, length: out.length))
        case let p as Paragraph:
            let start = out.length
            appendInlines(p.children, to: out, base: [.font: theme.body, .foregroundColor: theme.text], theme: theme)
            out.append(NSAttributedString(string: "\n"))
            out.addAttribute(
                .paragraphStyle, value: paragraph(indent: indent),
                range: NSRange(location: start, length: out.length - start))
        case let list as UnorderedList:
            for item in list.listItems { appendItem(item, marker: "•", to: out, depth: depth, theme: theme) }
        case let list as OrderedList:
            for (i, item) in list.listItems.enumerated() {
                appendItem(item, marker: "\(Int(list.startIndex) + i).", to: out, depth: depth, theme: theme)
            }
        case let quote as BlockQuote:
            let start = out.length
            for child in quote.children { appendBlock(child, to: out, depth: depth + 1, theme: theme) }
            out.addAttribute(.foregroundColor, value: theme.secondary, range: NSRange(location: start, length: out.length - start))
        case let code as CodeBlock:
            var body = code.code
            if body.hasSuffix("\n") { body.removeLast() }
            out.append(
                NSAttributedString(
                    string: body + "\n",
                    attributes: [
                        .font: theme.mono, .foregroundColor: theme.text, .backgroundColor: theme.codeBackground,
                        .paragraphStyle: paragraph(indent: indent + 8),
                    ]))
        case is ThematicBreak:
            out.append(
                NSAttributedString(
                    string: String(repeating: "\u{2500}", count: 24) + "\n",
                    attributes: [.font: theme.body, .foregroundColor: theme.secondary]))
        case let table as Markdown.Table:
            let model = TableModel(
                header: Array(table.head.cells.map { $0.plainText }),
                rows: Array(table.body.rows.map { Array($0.cells.map { $0.plainText }) }))
            out.append(NSAttributedString(string: model.tsv + "\n", attributes: [.font: theme.mono]))
        default:
            out.append(
                NSAttributedString(
                    string: block.format() + "\n", attributes: [.font: theme.mono, .foregroundColor: theme.text]))
        }
    }

    static func appendItem(_ item: ListItem, marker: String, to out: NSMutableAttributedString, depth: Int, theme: Theme) {
        let indent = CGFloat(depth) * 18
        let start = out.length
        out.append(NSAttributedString(string: marker + "\t", attributes: [.font: theme.body, .foregroundColor: theme.secondary]))
        var first = true
        for child in item.children {
            if let p = child as? Paragraph {
                if !first { out.append(NSAttributedString(string: "\t")) }
                appendInlines(p.children, to: out, base: [.font: theme.body, .foregroundColor: theme.text], theme: theme)
                out.append(NSAttributedString(string: "\n"))
                first = false
            } else {
                // Nested lists and code: their own paragraphs, one level deeper.
                let mark = out.length
                appendBlock(child, to: out, depth: depth + 1, theme: theme)
                _ = mark
            }
        }
        let style = NSMutableParagraphStyle()
        style.firstLineHeadIndent = indent
        style.headIndent = indent + 18
        style.tabStops = [NSTextTab(textAlignment: .left, location: indent + 18)]
        style.paragraphSpacing = 3
        style.lineHeightMultiple = 1.1
        // Only the item's own lines; nested blocks keep their deeper style.
        out.enumerateAttribute(.paragraphStyle, in: NSRange(location: start, length: out.length - start)) { v, r, _ in
            if v == nil { out.addAttribute(.paragraphStyle, value: style, range: r) }
        }
    }

    static func appendInlines(
        _ inlines: some Sequence<Markup>, to out: NSMutableAttributedString, base: [NSAttributedString.Key: Any], theme: Theme
    ) {
        for inline in inlines {
            switch inline {
            case let t as Markdown.Text:
                out.append(NSAttributedString(string: t.string, attributes: base))
            case is SoftBreak:
                out.append(NSAttributedString(string: " ", attributes: base))
            case is LineBreak:
                out.append(NSAttributedString(string: "\u{2028}", attributes: base))
            case let s as Strong:
                appendInlines(s.children, to: out, base: with(base, trait: .bold), theme: theme)
            case let e as Emphasis:
                appendInlines(e.children, to: out, base: with(base, trait: .italic), theme: theme)
            case let s as Strikethrough:
                var attrs = base
                attrs[.strikethroughStyle] = NSUnderlineStyle.single.rawValue
                appendInlines(s.children, to: out, base: attrs, theme: theme)
            case let c as InlineCode:
                var attrs = base
                attrs[.font] = theme.mono
                attrs[.backgroundColor] = theme.codeBackground
                out.append(NSAttributedString(string: c.code, attributes: attrs))
            case let l as Markdown.Link:
                var attrs = base
                if let dest = l.destination, let url = URL(string: dest) { attrs[.link] = url }
                attrs[.foregroundColor] = theme.link
                appendInlines(l.children, to: out, base: attrs, theme: theme)
            default:
                out.append(NSAttributedString(string: inline.format(), attributes: base))
            }
        }
    }

    static func with(_ base: [NSAttributedString.Key: Any], trait: NSFontDescriptor.SymbolicTraits) -> [NSAttributedString.Key: Any] {
        var attrs = base
        let font = (base[.font] as? NSFont) ?? .systemFont(ofSize: 13)
        let descriptor = font.fontDescriptor.withSymbolicTraits(font.fontDescriptor.symbolicTraits.union(trait))
        attrs[.font] = NSFont(descriptor: descriptor, size: font.pointSize) ?? font
        return attrs
    }
}
