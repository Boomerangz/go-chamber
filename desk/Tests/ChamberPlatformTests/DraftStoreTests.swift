import Foundation
import Testing

@testable import ChamberPlatform

@MainActor @Suite struct KeepingDraftsBetweenLaunches {
    let suite = "chamber-desk-tests-\(UUID().uuidString)"
    let mini = URL(string: "http://mini.local:7777")!
    let other = URL(string: "https://chamber.example.com")!

    private func store(on server: URL) -> DraftStore {
        DraftStore(defaults: UserDefaults(suiteName: suite)!, server: server)
    }

    private func clean() {
        UserDefaults().removePersistentDomain(forName: suite)
    }

    @Test func aDraftOutlivesTheStore() {
        defer { clean() }
        #expect(store(on: mini).draft(of: "s1") == "")
        store(on: mini).keep("half a thought", of: "s1")
        store(on: mini).keep("another", of: "s2")
        #expect(store(on: mini).draft(of: "s1") == "half a thought")
        #expect(store(on: mini).draft(of: "s2") == "another")
    }

    @Test func anEmptyDraftIsForgotten() {
        defer { clean() }
        store(on: mini).keep("half a thought", of: "s1")
        store(on: mini).keep("", of: "s1")
        #expect(store(on: mini).draft(of: "s1") == "")
        #expect(UserDefaults(suiteName: suite)!.dictionary(forKey: "drafts")?.isEmpty != false)
    }

    @Test func eachServerHasItsOwnDrafts() {
        defer { clean() }
        store(on: mini).keep("here", of: "s1")
        #expect(store(on: other).draft(of: "s1") == "")
        store(on: other).keep("there", of: "s1")
        #expect(store(on: mini).draft(of: "s1") == "here")
        store(on: other).keep("", of: "s1")
        #expect(store(on: mini).draft(of: "s1") == "here")
    }
}
