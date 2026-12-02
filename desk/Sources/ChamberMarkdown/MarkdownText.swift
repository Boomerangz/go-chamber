import Markdown

/// A run of text inside a block.
public indirect enum MarkdownInline: Equatable, Sendable {
    case text(String)
    case code(String)
    case emphasis([MarkdownInline])
    case strong([MarkdownInline])
    case strikethrough([MarkdownInline])
    case link(destination: String, [MarkdownInline])
    case image(source: String, alt: String)
    /// A line end the writer asked for.
    case lineBreak
    /// A line end of the source: a space when the text is set.
    case softBreak
}

public struct MarkdownItem: Equatable, Sendable {
    /// A task's box: done, not done, or no box at all.
    public var checked: Bool?
    public var blocks: [MarkdownBlock]

    public init(checked: Bool? = nil, blocks: [MarkdownBlock]) {
        self.checked = checked
        self.blocks = blocks
    }
}

public struct MarkdownTable: Equatable, Sendable {
    public enum Alignment: Equatable, Sendable {
        case left, center, right
    }

    /// One per column; nil where the table does not say.
    public var alignments: [Alignment?]
    public var header: [[MarkdownInline]]
    public var rows: [[[MarkdownInline]]]

    public init(alignments: [Alignment?], header: [[MarkdownInline]], rows: [[[MarkdownInline]]]) {
        self.alignments = alignments
        self.header = header
        self.rows = rows
    }
}

/// A block of a markdown text.
public indirect enum MarkdownBlock: Equatable, Sendable {
    case paragraph([MarkdownInline])
    case heading(level: Int, [MarkdownInline])
    case code(language: String?, text: String)
    case quote([MarkdownBlock])
    /// A list; start is the first number of a numbered one.
    case list(start: Int?, items: [MarkdownItem])
    case table(MarkdownTable)
    case rule
    /// HTML, kept as written: the transcript shows it, never runs it.
    case html(String)
}

/// Reads markdown as blocks of our own, so nothing above this module knows
/// the parser.
public enum MarkdownText {
    public static func blocks(of text: String) -> [MarkdownBlock] {
        Document(parsing: text).children.compactMap(block)
    }

    /// What inlines say, without their marks.
    public static func plain(_ inlines: [MarkdownInline]) -> String {
        inlines.map { inline -> String in
            switch inline {
            case .text(let text), .code(let text): text
            case .emphasis(let inner), .strong(let inner), .strikethrough(let inner), .link(_, let inner): plain(inner)
            case .image(_, let alt): alt
            case .lineBreak: "\n"
            case .softBreak: " "
            }
        }.joined()
    }

    private static func block(_ markup: any Markup) -> MarkdownBlock? {
        switch markup {
        case let paragraph as Paragraph:
            return .paragraph(inlines(paragraph.children))
        case let heading as Heading:
            return .heading(level: heading.level, inlines(heading.children))
        case let code as CodeBlock:
            let language = code.language.flatMap { $0.isEmpty ? nil : $0 }
            return .code(language: language, text: code.code.hasSuffix("\n") ? String(code.code.dropLast()) : code.code)
        case let quote as BlockQuote:
            return .quote(quote.children.compactMap(block))
        case let list as UnorderedList:
            return .list(start: nil, items: list.listItems.map(item))
        case let list as OrderedList:
            return .list(start: Int(list.startIndex), items: list.listItems.map(item))
        case let table as Markdown.Table:
            return .table(
                MarkdownTable(
                    alignments: table.columnAlignments.map { alignment in
                        switch alignment {
                        case .left?: .left
                        case .center?: .center
                        case .right?: .right
                        case nil: nil
                        }
                    },
                    header: table.head.cells.map { inlines($0.children) },
                    rows: table.body.rows.map { row in row.cells.map { inlines($0.children) } }))
        case is ThematicBreak:
            return .rule
        case let html as HTMLBlock:
            return .html(html.rawHTML.hasSuffix("\n") ? String(html.rawHTML.dropLast()) : html.rawHTML)
        default:
            // A block this reader does not know reads as its source.
            let source = markup.format()
            return source.isEmpty ? nil : .html(source)
        }
    }

    private static func item(_ item: ListItem) -> MarkdownItem {
        let checked: Bool? =
            switch item.checkbox {
            case .checked?: true
            case .unchecked?: false
            case nil: nil
            }
        return MarkdownItem(checked: checked, blocks: item.children.compactMap(block))
    }

    private static func inlines(_ children: MarkupChildren) -> [MarkdownInline] {
        children.map { markup -> MarkdownInline in
            switch markup {
            case let text as Markdown.Text: .text(text.string)
            case let code as InlineCode: .code(code.code)
            case let emphasis as Emphasis: .emphasis(inlines(emphasis.children))
            case let strong as Strong: .strong(inlines(strong.children))
            case let struck as Strikethrough: .strikethrough(inlines(struck.children))
            case let link as Markdown.Link: .link(destination: link.destination ?? "", inlines(link.children))
            case let image as Markdown.Image: .image(source: image.source ?? "", alt: plain(inlines(image.children)))
            case is LineBreak: .lineBreak
            case is SoftBreak: .softBreak
            case let html as InlineHTML: .text(html.rawHTML)
            default: .text(markup.format())
            }
        }
    }
}
