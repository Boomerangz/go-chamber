import AppKit
import SpikeMarkdown

/// Variant A: an NSTableView with one reused row per block; each text row
/// holds its own TextKit 2 text view. Selection stays inside one row —
/// selecting across rows would need our own selection model.
@MainActor public final class RowTranscript: NSObject, Transcript, NSTableViewDataSource, NSTableViewDelegate {
    public let scrollView = NSScrollView()
    public let tableView = NSTableView()
    let theme: Theme
    var blocks: [RenderedBlock] = []
    var heights: [CGFloat?] = []
    var heightWidth: CGFloat = 0
    var stream: StreamingMarkdown?
    var liveFirstRow = 0
    var liveRowCount = 0
    var codeColors: [Int: [ColorSpan]] = [:]
    /// Row range a test "selected" (rows only: no cross-row text selection).
    var selectedRows: ClosedRange<Int>?
    public private(set) var heightComputations = 0
    static let inset: CGFloat = 16

    public init(theme: Theme = .standard) {
        self.theme = theme
        super.init()
        let column = NSTableColumn(identifier: .init("block"))
        column.resizingMask = .autoresizingMask
        tableView.addTableColumn(column)
        tableView.headerView = nil
        tableView.intercellSpacing = NSSize(width: 0, height: 0)
        tableView.selectionHighlightStyle = .none
        tableView.backgroundColor = .clear
        tableView.columnAutoresizingStyle = .uniformColumnAutoresizingStyle
        tableView.style = .plain
        tableView.dataSource = self
        tableView.delegate = self
        scrollView.documentView = tableView
        scrollView.hasVerticalScroller = true
        scrollView.drawsBackground = false
        NotificationCenter.default.addObserver(
            self, selector: #selector(resized), name: NSView.frameDidChangeNotification, object: scrollView.contentView)
        scrollView.contentView.postsFrameChangedNotifications = true
    }

    @objc nonisolated func resized(_ note: Notification) {
        MainActor.assumeIsolated {
            let width = scrollView.contentView.bounds.width
            if abs(width - heightWidth) > 0.5 {
                heights = Array(repeating: nil, count: blocks.count)
                tableView.noteHeightOfRows(withIndexesChanged: IndexSet(integersIn: 0..<blocks.count))
            }
        }
    }

    public func load(_ blocks: [RenderedBlock]) {
        self.blocks = blocks
        heights = Array(repeating: nil, count: blocks.count)
        tableView.reloadData()
    }

    public func numberOfRows(in tableView: NSTableView) -> Int { blocks.count }

    var textWidth: CGFloat { max(scrollView.contentView.bounds.width - 2 * Self.inset, 100) }

    public func tableView(_ tableView: NSTableView, heightOfRow row: Int) -> CGFloat {
        let width = textWidth
        if width != heightWidth {
            heightWidth = width
            heights = Array(repeating: nil, count: blocks.count)
        }
        if let h = heights[row] { return h }
        heightComputations += 1
        let h: CGFloat
        switch blocks[row].content {
        case .table(let model): h = TableGridView.height(model, theme: theme) + 10
        case .text(let s), .code(_, _, let s): h = Self.measure(s, width: width) + 6
        }
        heights[row] = h
        return h
    }

    static func measure(_ text: NSAttributedString, width: CGFloat) -> CGFloat {
        let rect = text.boundingRect(
            with: NSSize(width: width, height: .greatestFiniteMagnitude), options: [.usesLineFragmentOrigin, .usesFontLeading])
        return ceil(rect.height)
    }

    public func tableView(_ tableView: NSTableView, viewFor tableColumn: NSTableColumn?, row: Int) -> NSView? {
        let block = blocks[row]
        switch block.content {
        case .table(let model):
            let cell = NSView()
            let grid = TableGridView.scrolling(model, width: textWidth, theme: theme)
            grid.frame.origin = NSPoint(x: Self.inset, y: 4)
            grid.autoresizingMask = [.width]
            cell.addSubview(grid)
            return cell
        case .text(let s), .code(_, _, let s):
            let cell = tableView.makeView(withIdentifier: BlockCell.id, owner: nil) as? BlockCell ?? BlockCell()
            let text = NSMutableAttributedString(attributedString: s)
            if let spans = codeColors[row] {
                for span in spans where span.location + span.length <= text.length {
                    text.addAttribute(.foregroundColor, value: span.color, range: span.range)
                }
            }
            cell.textView.textStorage?.setAttributedString(text)
            if let rows = selectedRows, rows.contains(row) {
                cell.textView.setSelectedRange(NSRange(location: 0, length: text.length))
            }
            return cell
        }
    }

    public func beginLive() {
        stream = StreamingMarkdown(theme: theme)
        liveFirstRow = blocks.count
        liveRowCount = 0
    }

    public func appendLive(_ delta: String) {
        guard var s = stream else { return }
        let follow = isAtBottom
        let frozenBefore = s.frozen.count
        s.append(delta)
        stream = s
        let live = Array(s.frozen[frozenBefore...]) + (s.tail.map { [$0] } ?? [])
        // Rows for the live message: frozen ones stay, the tail row changes.
        let firstChanged = liveFirstRow + frozenBefore
        let oldCount = blocks.count
        blocks.replaceSubrange(firstChanged..<blocks.count, with: live)
        heights.replaceSubrange(firstChanged..<heights.count, with: Array(repeating: nil, count: live.count))
        let newCount = blocks.count
        tableView.beginUpdates()
        if newCount > oldCount {
            tableView.insertRows(at: IndexSet(integersIn: oldCount..<newCount), withAnimation: [])
        } else if newCount < oldCount {
            tableView.removeRows(at: IndexSet(integersIn: newCount..<oldCount), withAnimation: [])
        }
        let changed = IndexSet(integersIn: firstChanged..<min(oldCount, newCount))
        tableView.noteHeightOfRows(withIndexesChanged: IndexSet(integersIn: firstChanged..<newCount))
        tableView.reloadData(forRowIndexes: changed, columnIndexes: [0])
        tableView.endUpdates()
        if follow { tableView.scrollRowToVisible(newCount - 1) }
    }

    public func endLive() {
        stream?.finish()
        stream = nil
    }

    public func highlightCode(using highlighter: CodeHighlighter) {
        let dark = tableView.effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
        for (row, block) in blocks.enumerated() {
            guard case .code(let language, let code, _) = block.content else { continue }
            Task { @MainActor [weak self] in
                let spans = await highlighter.spans(code: code, language: language, dark: dark)
                guard let self, row < self.blocks.count else { return }
                self.codeColors[row] = spans
                if let cell = self.tableView.view(atColumn: 0, row: row, makeIfNecessary: false) as? BlockCell,
                    let storage = cell.textView.textStorage
                {
                    storage.beginEditing()
                    for span in spans where span.location + span.length <= storage.length {
                        storage.addAttribute(.foregroundColor, value: span.color, range: span.range)
                    }
                    storage.endEditing()
                }
            }
        }
    }

    /// Cross-row copy has to be assembled from the model, not the views.
    public func copySelection() -> String? {
        guard let rows = selectedRows else { return nil }
        return rows.map { blocks[$0].attributed(theme: theme).string }.joined()
            .replacingOccurrences(of: "\u{2028}", with: "\n")
    }

    public func selectBlocks(_ from: Int, _ to: Int) {
        selectedRows = from...to
        tableView.reloadData(forRowIndexes: IndexSet(integersIn: from...to), columnIndexes: [0])
    }
}

/// A reusable row: one non-editable TextKit 2 text view.
final class BlockCell: NSTableCellView {
    static let id = NSUserInterfaceItemIdentifier("BlockCell")
    let textView = NSTextView(usingTextLayoutManager: true)

    init() {
        super.init(frame: .zero)
        identifier = Self.id
        textView.isEditable = false
        textView.isSelectable = true
        textView.drawsBackground = false
        textView.textContainerInset = .zero
        textView.textContainer?.lineFragmentPadding = 0
        textView.translatesAutoresizingMaskIntoConstraints = false
        addSubview(textView)
        NSLayoutConstraint.activate([
            textView.leadingAnchor.constraint(equalTo: leadingAnchor, constant: RowTranscript.inset),
            textView.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -RowTranscript.inset),
            textView.topAnchor.constraint(equalTo: topAnchor, constant: 3),
            textView.bottomAnchor.constraint(equalTo: bottomAnchor),
        ])
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }
}
