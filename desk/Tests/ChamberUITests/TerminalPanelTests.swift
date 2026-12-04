import AppKit
import ChamberVM
import ChamberWire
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
        #expect(screen.view.isAccessibilityElement())
        #expect(screen.view.accessibilityLabel() == "Terminal output")
        #expect((screen.view.accessibilityValue() as? String)?.contains("Привет 世界") == true)
        #expect(screen.canTakeControl)
        let snapshot = try Snapshot.verify(
            TerminalCanvas(host: screen), named: "terminal-output", size: CGSize(width: 420, height: 210))
        #expect(snapshot.matched, "\(snapshot)")
    }

    @Test func aPassingProblemNeitherOffersControlNorOutstaysTheNextOutput() {
        let screen = TerminalScreenHost()
        screen.apply(.reset(cols: 50, rows: 12))
        screen.apply(.ready(owner: true))
        screen.apply(.problem("Terminal input buffer is full"))
        #expect(screen.status == "Terminal input buffer is full")
        #expect(!screen.canTakeControl, "the owner already has control")
        screen.apply(.bytes(Data("ok".utf8)))
        #expect(screen.status.isEmpty)

        screen.apply(.uncertain("Input is uncertain. Take control to continue."))
        #expect(screen.canTakeControl)
        screen.apply(.bytes(Data("more".utf8)))
        #expect(screen.status == "Input is uncertain. Take control to continue.", "it stays until control is taken")
        screen.apply(.ready(owner: true))
        #expect(screen.status.isEmpty)
        #expect(!screen.canTakeControl)
    }

    @Test func aShellThatEndedSaysSoAndAsksForAFreshList() {
        for (event, words) in [(TerminalPaneEvent.exited(3), "Exited (3)"), (.closed, "Closed")] {
            let screen = TerminalScreenHost()
            var ended = 0
            screen.ended = { ended += 1 }
            screen.apply(.reset(cols: 50, rows: 12))
            screen.apply(.ready(owner: false))
            screen.apply(event)
            #expect(screen.status == words)
            #expect(!screen.canTakeControl, "nothing is left to take control of")
            #expect(ended == 1)
        }
    }

    @Test func aViewerStaysAViewerAfterAPassingProblem() {
        let screen = TerminalScreenHost()
        screen.apply(.reset(cols: 50, rows: 12))
        screen.apply(.ready(owner: false))
        screen.apply(.problem("Terminal refused the request"))
        screen.apply(.bytes(Data("x".utf8)))
        #expect(screen.status == "Viewing")
        #expect(screen.canTakeControl)
    }

    @Test func anExitedShellIsNamedWithItsCode() {
        let running = Terminal(
            id: "t1", cwd: "/p", shell: "zsh", title: "build", status: .running, exitCode: 0,
            createdAt: Date(timeIntervalSince1970: 0))
        var exited = running
        exited.status = .exited
        exited.exitCode = 2
        #expect(TerminalPanel.name(running) == "build")
        #expect(TerminalPanel.name(exited) == "build · exited 2")
    }

    @Test func transcriptCommandsAreOfferedWheneverAWindowHasATalkToWalk() {
        #expect(!FindCommands.canNavigate(nil))
        // The talk's view is made after the menu was last drawn.
        #expect(FindCommands.canNavigate(FindTargets()))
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
