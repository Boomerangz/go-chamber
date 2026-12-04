import ChamberCore
import ChamberVM
import Foundation
import SwiftUI
import Testing

@testable import ChamberUI

// The settings window as it is drawn.

@MainActor @Suite(.serialized, .enabled(if: Snapshot.canRender)) struct SettingsSnapshots {
    private let size = CGSize(width: 560, height: 680)

    // The list had two widths and a jump between them at 800 points: a
    // window dragged wider lost a third of its transcript at once.
    @Test func theListTakesItsShareOfTheWindowWithoutAJump() {
        #expect(Workspace.sidebarWidth(in: 1100) == 300)
        #expect(Workspace.sidebarWidth(in: 640) == 200)
        var last = Workspace.sidebarWidth(in: 600)
        for width in stride(from: CGFloat(601), through: 1800, by: 1) {
            let now = Workspace.sidebarWidth(in: width)
            #expect(now >= last && now - last <= 1, "at \(width)")
            #expect((200...300).contains(now))
            // The transcript never gets narrower as the window grows.
            #expect(width - now >= (width - 1) - last)
            last = now
        }
    }

    @Test func aZoomedWindowIsNeverLaidOutInLessThanItsLeastRoom() {
        let least = CGSize(width: 640, height: 400)
        let screen = CGSize(width: 1440, height: 840)
        #expect(Dress.least(least, zoom: 1, screen: screen) == least)
        #expect(Dress.least(least, zoom: 1.5, screen: screen) == CGSize(width: 960, height: 600))
        #expect(Dress.least(least, zoom: 0.75, screen: screen) == CGSize(width: 480, height: 300))
        // A screen that cannot hold the least window twice over: the
        // window stays on it, and the zoom gives way instead.
        #expect(
            Dress.least(least, zoom: 2, screen: CGSize(width: 1100, height: 700)) == CGSize(width: 1100, height: 700))
        #expect(Dress.zoom(2, in: CGSize(width: 1280, height: 800), least: least) == 2)
        #expect(Dress.zoom(2, in: CGSize(width: 1100, height: 700), least: least) == 1100.0 / 640)
        #expect(Dress.zoom(2, in: CGSize(width: 500, height: 300), least: least) == 1, "never under its own size")
        #expect(Dress.zoom(0.75, in: CGSize(width: 480, height: 300), least: least) == 0.75)
        #expect(Dress.zoom(1.5, in: CGSize(width: 300, height: 200), least: nil) == 1.5)
    }

    @Test func aSheetFitsTheScreenAtAnyZoom() {
        let ideal = CGSize(width: 820, height: 500)
        let screen = CGSize(width: 1440, height: 840)
        #expect(SheetRoom.fit(ideal, zoom: 1, screen: screen) == ideal)
        let doubled = SheetRoom.fit(ideal, zoom: 2, screen: screen)
        #expect(doubled.width * 2 <= screen.width && doubled.height * 2 <= screen.height)
        #expect(doubled.width >= 480, "and stays wide enough to read a diff in")
        #expect(SheetRoom.fit(ideal, zoom: 1, screen: nil) == ideal)
    }

    @Test func workspaceDestinationsAreVisible() throws {
        let bar = WorkspaceNavigation(terminalOpen: false, agents: {}, terminal: {}, diagnostics: {}, server: {})
        let verdict = try Snapshot.verify(bar, named: "workspace-navigation", size: CGSize(width: 720, height: 42))
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func theSetupAsItComes() throws {
        let model = AppearanceModel()
        let verdict = try Snapshot.verify(SettingsView(model: model), named: "settings", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aSetupOfTheOwnersOwn() throws {
        let keeper = MemoryAppearance()
        keeper.appearance.sheet = .dark
        keeper.appearance.scheme = "tokyo-night"
        keeper.appearance.agentIcons = .color
        keeper.appearance.text = .large
        keeper.appearance.wide = true
        let model = AppearanceModel(keeper: keeper)
        // The scheme is the app's own for the time of one picture.
        Theme.scheme.current = model.appearance.colours
        defer { Theme.scheme.current = Schemes.chamber }
        let verdict = try Snapshot.verify(SettingsView(model: model), named: "settings-own", size: size, dark: true)
        #expect(verdict.matched, "\(verdict)")
    }
}
