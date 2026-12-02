import ChamberClient
import ChamberCore
import ChamberPlatform
import ChamberVM
import ChamberWire
import Foundation
import Testing

// Phase 1 of the client: it connects by URL and token and shows the sessions
// grouped by project.

@Test func connectsAndListsSessionsByProject() async throws {
    try await withServer { server in
        let client = APIClient(address: server.address)

        let health = try await client.health()
        #expect(health.status == "ok")
        #expect(health.protocol == Wire.protocolVersion)
        #expect(try await client.sessions().isEmpty)

        let alpha = try server.folder("alpha")
        let beta = try server.folder("beta")
        let first = try await client.createSession(agent: .claude, cwd: alpha)
        let second = try await client.createSession(agent: .codex, cwd: beta)
        let third = try await client.createSession(agent: .claude, cwd: alpha)

        let groups = SessionList.groups(try await client.sessions())
        #expect(groups.map(\.name) == ["alpha", "beta"])
        #expect(groups[0].nodes.map(\.session.id) == [third.id, first.id])
        #expect(groups[1].nodes.map(\.session.id) == [second.id])
        #expect(groups[1].nodes[0].session.agent == .codex)
        #expect(SessionList.title(of: groups[1].nodes[0].session) == "New Codex session")
    }
}

@Test func aWrongTokenIsRefusedAsUnauthorized() async throws {
    try await withServer { server in
        let stranger = APIClient(address: ServerAddress(baseURL: server.address.baseURL, token: "not-the-token"))
        await #expect(throws: APIError.unauthorized) { try await stranger.health() }
    }
}

@Test func aRefusalCarriesTheServersCode() async throws {
    try await withServer { server in
        let client = APIClient(address: server.address)
        let gone = server.scratch.appending(path: "never-made").path()
        do {
            _ = try await client.createSession(agent: .claude, cwd: gone)
            Issue.record("a session started in a folder that does not exist")
        } catch let APIError.refused(status, _, code) {
            #expect(status == 422)
            #expect(code == Wire.codeFolderGone)
        }
    }
}

// The connection step: the app finds the server on this machine by itself,
// and takes a typed token for any other.

private final class MemorySecrets: SecretStore, @unchecked Sendable {
    private let lock = NSLock()
    private var kept: [String: String] = [:]

    func secret(for account: String) -> String? { lock.withLock { kept[account] } }
    func save(_ secret: String, for account: String) { lock.withLock { kept[account] = secret } }
}

/// The app's connection step over throwaway settings.
@MainActor
private final class Launch {
    let suite = "chamber-desk-scenario-\(UUID().uuidString)"
    let model: ConnectModel

    init(dataFolder: URL, localServer: String = ConnectModel.localServer) {
        let keeper = ConnectionStore(
            defaults: UserDefaults(suiteName: suite)!, secrets: MemorySecrets(), dataFolder: dataFolder)
        model = ConnectModel(keeper: keeper, probe: HealthProbe(), localServer: localServer)
    }

    func cleanUp() {
        UserDefaults().removePersistentDomain(forName: suite)
    }
}

@MainActor @Test func theFirstLaunchBesideALocalServerOpensWithoutAsking() async throws {
    try await withServer { server in
        let launch = Launch(dataFolder: server.data, localServer: server.address.baseURL.absoluteString)
        defer { launch.cleanUp() }
        await launch.model.start()
        #expect(launch.model.state == .connected(server.address))
    }
}

@MainActor @Test func aTypedTokenIsCheckedAndRememberedForTheNextLaunch() async throws {
    try await withServer { server in
        // No token file in reach, as with a server on another machine.
        let launch = Launch(
            dataFolder: server.scratch.appending(path: "no-data"),
            localServer: server.address.baseURL.absoluteString)
        defer { launch.cleanUp() }
        let model = launch.model
        await model.start()
        #expect(model.state == .editing)

        model.tokenText = "not-the-token"
        await model.connect()
        #expect(model.state == .failed("The server refuses this token."))

        model.tokenText = server.address.token
        await model.connect()
        #expect(model.state == .connected(server.address))

        // The next launch goes straight back.
        model.disconnect()
        await model.start()
        #expect(model.state == .connected(server.address))
    }
}

@MainActor @Test func anAddressWithNoServerBehindItIsSaidSo() async throws {
    let gone = try await withServer { $0.address }
    let launch = Launch(dataFolder: FileManager.default.temporaryDirectory.appending(path: UUID().uuidString))
    defer { launch.cleanUp() }
    launch.model.urlText = gone.baseURL.absoluteString
    launch.model.tokenText = gone.token
    await launch.model.connect()
    guard case .failed(let why) = launch.model.state else {
        Issue.record("unexpected \(launch.model.state)")
        return
    }
    #expect(why.hasPrefix("The server does not answer"))
}

@Test func aStoppedServerIsUnreachable() async throws {
    let address = try await withServer { $0.address }
    do {
        _ = try await APIClient(address: address).health()
        Issue.record("a stopped server answered")
    } catch APIError.unreachable {
    }
}
