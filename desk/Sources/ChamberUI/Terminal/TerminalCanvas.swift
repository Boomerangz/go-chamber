import AppKit
import ChamberVM
import Observation
import SwiftTerm
import SwiftUI

@MainActor @Observable final class TerminalScreenHost: NSObject, TerminalViewDelegate {
    let view: TerminalView
    var pane: (any TerminalPane)?
    var status = "Connecting…"
    var canTakeControl = false
    private var windowGrid: (cols: Int, rows: Int)?
    private var applyingGrid = false
    private var replaying = true

    override init() {
        view = TerminalView(
            frame: NSRect(x: 0, y: 0, width: 640, height: 300),
            font: .monospacedSystemFont(ofSize: 13, weight: .regular))
        super.init()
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
        case .ready(let owner):
            if owner, let windowGrid {
                setGrid(cols: windowGrid.cols, rows: windowGrid.rows)
                pane?.resize(cols: UInt16(clamping: windowGrid.cols), rows: UInt16(clamping: windowGrid.rows))
            }
            replaying = false
            status = owner ? "" : "Viewing"
            canTakeControl = !owner
        case .exited(let code):
            replaying = true
            canTakeControl = false
            status = "Exited (\(code))"
        case .reconnecting(let why):
            replaying = true
            canTakeControl = false
            status = "Reconnecting · \(why)"
        case .problem(let why):
            status = why
            canTakeControl = true
        }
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
    func makeNSView(context: Context) -> TerminalView { host.view }
    func updateNSView(_ nsView: TerminalView, context: Context) {}
    func sizeThatFits(_ proposal: ProposedViewSize, nsView: TerminalView, context: Context) -> CGSize? {
        proposal.replacingUnspecifiedDimensions()
    }
}
