import ChamberCore
import Foundation
import Testing

@testable import ChamberVM

@MainActor @Suite struct ChoosingTheReadingSetup {
    @Test func itOpensWithWhatWasKept() {
        let keeper = MemoryAppearance()
        keeper.appearance.sheet = .dark
        keeper.appearance.scheme = "nord"
        let model = AppearanceModel(keeper: keeper)
        #expect(model.appearance.sheet == .dark)
        #expect(model.appearance.colours.name == "Nord")
        #expect(model.schemes.first?.name == "Chamber")
        #expect(model.schemes.count == Schemes.all.count)
    }

    @Test func aChoiceIsKeptAtOnceAndTold() {
        let keeper = MemoryAppearance()
        let model = AppearanceModel(keeper: keeper)
        var told: [Appearance] = []
        model.changed = { told.append($0) }
        model.appearance.text = .large
        #expect(keeper.appearance.text == .large)
        #expect(told.map(\.text) == [.large])

        // The same choice again changes nothing.
        model.appearance.text = .large
        #expect(told.count == 1)

        model.appearance.wide = true
        model.appearance.agentIcons = .color
        #expect(keeper.appearance.wide)
        #expect(keeper.appearance.agentIcons == .color)
        #expect(told.count == 3)
    }

    @Test func withNoKeeperItStartsFromTheDefaults() {
        #expect(AppearanceModel().appearance == Appearance())
    }
}
