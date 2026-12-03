import AppKit
import ChamberVM
import SwiftUI
import Testing

@testable import ChamberUI

@MainActor @Suite(.enabled(if: Snapshot.canRender)) struct TerminalPanelTests {
    @Test func shellOutputReachesTheNativeScreen() throws {
        let screen = TerminalScreenHost()
        screen.apply(.reset(cols: 50, rows: 12))
        screen.apply(.bytes(Data("Привет 世界".utf8)))
        screen.apply(.ready(owner: false))
        #expect(screen.view.terminalStateSnapshot().cursor.col == 11)
        #expect(screen.canTakeControl)
        let snapshot = try Snapshot.verify(
            TerminalCanvas(host: screen), named: "terminal-output", size: CGSize(width: 420, height: 210))
        #expect(snapshot.matched, "\(snapshot)")
    }

    @Test func ownerReturnsToItsWindowSizeAfterReplayingAnotherGrid() {
        let screen = TerminalScreenHost()
        let fit = screen.view.terminalDimensions
        screen.apply(.reset(cols: 32, rows: 7))
        #expect(screen.view.terminalDimensions.cols == 32)
        screen.apply(.ready(owner: true))
        #expect(screen.view.terminalDimensions.cols == fit.cols)
        #expect(screen.view.terminalDimensions.rows == fit.rows)
    }
}
