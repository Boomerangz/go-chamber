import ChamberCore
import ChamberVM
import Foundation
import SwiftUI
import Testing

@testable import ChamberUI

// The settings window as it is drawn.

@MainActor @Suite(.serialized, .enabled(if: Snapshot.canRender)) struct SettingsSnapshots {
    private let size = CGSize(width: 560, height: 330)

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
