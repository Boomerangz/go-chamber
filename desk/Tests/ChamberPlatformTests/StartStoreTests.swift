import ChamberWire
import Foundation
import Testing

@testable import ChamberPlatform

@MainActor @Suite struct KeepingWhatWasStartedLast {
    let suite = "chamber-desk-tests-\(UUID().uuidString)"
    let mini = URL(string: "http://mini.local:7777")!
    let other = URL(string: "https://chamber.example.com")!

    private func store(on server: URL) -> StartStore {
        StartStore(defaults: UserDefaults(suiteName: suite)!, server: server)
    }

    private func clean() {
        UserDefaults().removePersistentDomain(forName: suite)
    }

    @Test func nothingIsKeptAtFirst() {
        defer { clean() }
        #expect(store(on: mini).lastAgent == nil)
        #expect(store(on: mini).lastFolder == "")
    }

    @Test func theAgentAndTheFolderOutliveTheStore() {
        defer { clean() }
        store(on: mini).lastAgent = .codex
        store(on: mini).lastFolder = "/Users/me/Develop/go-chamber"
        #expect(store(on: mini).lastAgent == .codex)
        #expect(store(on: mini).lastFolder == "/Users/me/Develop/go-chamber")
    }

    @Test func eachServerHasItsOwn() {
        defer { clean() }
        store(on: mini).lastAgent = .codex
        store(on: mini).lastFolder = "/here"
        #expect(store(on: other).lastAgent == nil)
        #expect(store(on: other).lastFolder == "")
        store(on: other).lastFolder = "/there"
        #expect(store(on: mini).lastFolder == "/here")
    }

    @Test func whatIsClearedIsForgotten() {
        defer { clean() }
        store(on: mini).lastAgent = .codex
        store(on: mini).lastFolder = "/here"
        store(on: mini).lastAgent = nil
        store(on: mini).lastFolder = ""
        #expect(store(on: mini).lastAgent == nil)
        #expect(store(on: mini).lastFolder == "")
        #expect(UserDefaults(suiteName: suite)!.dictionary(forKey: "start")?.isEmpty != false)
    }
}
