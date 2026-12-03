import ChamberCore
import Foundation
import Testing

@testable import ChamberPlatform

@MainActor @Suite struct KeepingTheReadingSetup {
    let suite = "chamber-desk-tests-\(UUID().uuidString)"

    private var defaults: UserDefaults { UserDefaults(suiteName: suite)! }

    private func clean() {
        UserDefaults().removePersistentDomain(forName: suite)
    }

    @Test func nothingKeptIsTheDefaults() {
        defer { clean() }
        #expect(AppearanceStore(defaults: defaults).appearance == Appearance())
    }

    @Test func aSetupOutlivesTheStore() {
        defer { clean() }
        var setup = Appearance()
        setup.sheet = .dark
        setup.scheme = "gruvbox"
        setup.text = .small
        setup.wide = true
        setup.agentIcons = .color
        AppearanceStore(defaults: defaults).appearance = setup
        #expect(AppearanceStore(defaults: defaults).appearance == setup)
    }

    @Test func goingBackToTheDefaultsLeavesNothingBehind() {
        defer { clean() }
        var setup = Appearance()
        setup.wide = true
        AppearanceStore(defaults: defaults).appearance = setup
        #expect(defaults.data(forKey: "appearance") != nil)
        AppearanceStore(defaults: defaults).appearance = Appearance()
        #expect(defaults.data(forKey: "appearance") == nil)
    }

    @Test func whatCannotBeReadIsTheDefaults() {
        defer { clean() }
        defaults.set(Data("not json".utf8), forKey: "appearance")
        #expect(AppearanceStore(defaults: defaults).appearance == Appearance())
    }
}
