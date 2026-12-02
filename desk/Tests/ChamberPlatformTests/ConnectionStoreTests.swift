import Foundation
import Testing

@testable import ChamberPlatform

/// Secrets in memory: the tests leave the owner's Keychain alone.
final class MemorySecrets: SecretStore, @unchecked Sendable {
    private let lock = NSLock()
    private var kept: [String: String] = [:]

    func secret(for account: String) -> String? { lock.withLock { kept[account] } }
    func save(_ secret: String, for account: String) { lock.withLock { kept[account] = secret } }
}

/// A store over throwaway settings and a throwaway data folder.
@MainActor
private struct Bench {
    let suite = "chamber-desk-tests-\(UUID().uuidString)"
    let folder = FileManager.default.temporaryDirectory.appending(path: "chamber-desk-\(UUID().uuidString)")
    let secrets = MemorySecrets()

    var store: ConnectionStore {
        ConnectionStore(defaults: UserDefaults(suiteName: suite)!, secrets: secrets, dataFolder: folder)
    }

    func writeToken(_ text: String) throws {
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        try Data(text.utf8).write(to: folder.appending(path: "token"))
    }

    func clean() {
        UserDefaults().removePersistentDomain(forName: suite)
        try? FileManager.default.removeItem(at: folder)
    }
}

@MainActor @Suite struct Remembering {
    @Test func nothingIsRememberedAtFirst() {
        let bench = Bench()
        defer { bench.clean() }
        #expect(bench.store.savedURL() == nil)
        #expect(bench.store.token(for: URL(string: "http://mini.local:7777")!) == nil)
        #expect(bench.store.localToken() == nil)
    }

    @Test func theAddressOutlivesTheStore() {
        let bench = Bench()
        defer { bench.clean() }
        bench.store.saveURL("http://mini.local:7777")
        #expect(bench.store.savedURL() == "http://mini.local:7777")
    }

    @Test func theSessionLastOpenIsKeptPerServer() {
        let bench = Bench()
        defer { bench.clean() }
        let mini = URL(string: "http://mini.local:7777")!
        let other = URL(string: "https://chamber.example.com")!
        #expect(bench.store.lastSession(on: mini) == nil)
        bench.store.saveLastSession("s1", on: mini)
        bench.store.saveLastSession("s9", on: other)
        #expect(bench.store.lastSession(on: mini) == "s1")
        #expect(bench.store.lastSession(on: other) == "s9")
        bench.store.saveLastSession(nil, on: mini)
        #expect(bench.store.lastSession(on: mini) == nil)
        #expect(bench.store.lastSession(on: other) == "s9")
    }

    @Test func aTokenIsKeptPerServer() throws {
        let bench = Bench()
        defer { bench.clean() }
        let mini = URL(string: "http://mini.local:7777")!
        let other = URL(string: "https://chamber.example.com")!
        try bench.store.saveToken("first", for: mini)
        try bench.store.saveToken("second", for: other)
        #expect(bench.store.token(for: mini) == "first")
        #expect(bench.store.token(for: other) == "second")
        // Never beside the address, where a backup of the settings takes it.
        let settings = UserDefaults(suiteName: bench.suite)!.dictionaryRepresentation()
        #expect(!settings.values.contains { "\($0)".contains("first") })
    }

    @Test func theTokenOfTheServerOnThisMachineIsReadFromItsFolder() throws {
        let bench = Bench()
        defer { bench.clean() }
        try bench.writeToken("local-token\n")
        #expect(bench.store.localToken() == "local-token")
    }

    @Test func anEmptyTokenFileIsNoToken() throws {
        let bench = Bench()
        defer { bench.clean() }
        try bench.writeToken("\n")
        #expect(bench.store.localToken() == nil)
    }

    @Test func aDataFolderNamedInTheSettingsWins() throws {
        let bench = Bench()
        defer { bench.clean() }
        let elsewhere = FileManager.default.temporaryDirectory.appending(path: "chamber-desk-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: elsewhere) }
        try FileManager.default.createDirectory(at: elsewhere, withIntermediateDirectories: true)
        try Data("other-token".utf8).write(to: elsewhere.appending(path: "token"))
        let defaults = UserDefaults(suiteName: bench.suite)!
        defaults.set(elsewhere.path(), forKey: "dataFolder")
        #expect(ConnectionStore(defaults: defaults, secrets: bench.secrets).localToken() == "other-token")
    }
}
