import AppKit
import ChamberVM
import Observation
import SwiftTerm
import SwiftUI

private final class AccessibleTerminalView: TerminalView {
    override func accessibilityValue() -> Any? {
        visibleRowsText(0..<terminalDimensions.rows).joined(separator: "\n")
            .trimmingCharacters(in: .newlines)
    }
}

@MainActor @Observable final class TerminalScreenHost: NSObject, TerminalViewDelegate {
    let view: TerminalView
    var pane: (any TerminalPane)?
    /// What the shell is doing, or the note over it.
    var status: String { passingNote ?? standing }
    private var standing = "Connecting…"
    /// A note that goes with the next output.
    private var passingNote: String?
    var canTakeControl = false
    /// The shell ended: the list of shells is stale.
    var ended: (() -> Void)?
    private var windowGrid: (cols: Int, rows: Int)?
    private var applyingGrid = false
    private var replaying = true

    override init() {
        view = AccessibleTerminalView(
            frame: NSRect(x: 0, y: 0, width: 640, height: 300),
            font: .monospacedSystemFont(ofSize: 13, weight: .regular))
        super.init()
        view.setAccessibilityElement(true)
        view.setAccessibilityRole(.textArea)
        view.setAccessibilityLabel("Terminal output")
        view.terminalDelegate = self
        view.nativeBackgroundColor = Theme.Paint.paper
        view.nativeForegroundColor = Theme.Paint.ink
    }

    func apply(_ event: TerminalPaneEvent) {
        switch event {
        case .reset(let cols, let rows):
            replaying = true
            if windowGrid == nil {
                let grid = view.terminalDimensions
                windowGrid = (grid.cols, grid.rows)
            }
            view.resetToInitialState()
            if let cols, let rows { setGrid(cols: Int(cols), rows: Int(rows)) }
        case .bytes(let data):
            view.feed(byteArray: Array(data)[...])
            // The shell goes on: a passing note has been read.
            passingNote = nil
        case .ready(let owner):
            if owner, let windowGrid {
                setGrid(cols: windowGrid.cols, rows: windowGrid.rows)
                pane?.resize(cols: UInt16(clamping: windowGrid.cols), rows: UInt16(clamping: windowGrid.rows))
            }
            replaying = false
            note(owner ? "" : "Viewing")
            canTakeControl = !owner
        case .exited(let code):
            end("Exited (\(code))")
        case .closed:
            end("Closed")
        case .reconnecting(let why):
            replaying = true
            canTakeControl = false
            note("Reconnecting · \(why)")
        case .problem(let why):
            passingNote = why
        case .uncertain(let why):
            note(why)
            canTakeControl = true
        }
    }

    private func note(_ words: String) {
        standing = words
        passingNote = nil
    }

    private func end(_ words: String) {
        replaying = true
        canTakeControl = false
        note(words)
        ended?()
    }

    private func setGrid(cols: Int, rows: Int) {
        let grid = view.terminalDimensions
        guard grid.cols != cols || grid.rows != rows else { return }
        applyingGrid = true
        view.resize(cols: cols, rows: rows, softReset: false)
        applyingGrid = false
    }

    func sizeChanged(source: TerminalView, newCols: Int, newRows: Int) {
        guard !applyingGrid else { return }
        windowGrid = (newCols, newRows)
        guard !replaying else { return }
        pane?.resize(cols: UInt16(clamping: newCols), rows: UInt16(clamping: newRows))
    }

    func send(source: TerminalView, data: ArraySlice<UInt8>) {
        guard !replaying else { return }
        pane?.write(Data(data))
    }

    func setTerminalTitle(source: TerminalView, title: String) {}
    func hostCurrentDirectoryUpdate(source: TerminalView, directory: String?) {}
    func scrolled(source: TerminalView, position: Double) {}
    func rangeChanged(source: TerminalView, startY: Int, endY: Int) {}
    func clipboardCopy(source: TerminalView, content: Data) {}
}

struct TerminalCanvas: NSViewRepresentable {
    let host: TerminalScreenHost
    func makeNSView(context: Context) -> ZoomHost<TerminalView> { ZoomHost(host.view) }
    func updateNSView(_ room: ZoomHost<TerminalView>, context: Context) {
        room.zoom = context.environment.hostZoom
    }
    func sizeThatFits(_ proposal: ProposedViewSize, nsView: ZoomHost<TerminalView>, context: Context) -> CGSize? {
        proposal.replacingUnspecifiedDimensions()
    }
}
