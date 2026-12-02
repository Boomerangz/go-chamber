import ChamberClient
import ChamberCore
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

@Test func aStoppedServerIsUnreachable() async throws {
    let address = try await withServer { $0.address }
    do {
        _ = try await APIClient(address: address).health()
        Issue.record("a stopped server answered")
    } catch APIError.unreachable {
    }
}
