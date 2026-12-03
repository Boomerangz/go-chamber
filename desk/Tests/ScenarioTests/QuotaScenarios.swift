import ChamberClient
import ChamberCore
import ChamberVM
import ChamberWire
import Foundation
import Testing

// The foot of the list against a real server: the quotas the agents report,
// asked for and heard live, and the accounts with a sign-in by code.

@MainActor
private func eventually(_ what: String, within seconds: Double = 10, _ condition: @MainActor () -> Bool) async throws {
    let deadline = ContinuousClock.now + .seconds(seconds)
    while ContinuousClock.now < deadline {
        if condition() { return }
        try await Task.sleep(for: .milliseconds(10))
    }
    Issue.record("never happened: \(what)")
    throw CancellationError()
}

@MainActor @Test func theQuotasAreAskedForAndHeardLive() async throws {
    try await withServer { server in
        let client = APIClient(address: server.address)
        let model = WorkspaceModel(
            sidebar: SidebarModel(sessions: client, events: EventSocket(address: server.address)), history: client,
            actions: client, answers: client, starter: client, settings: client, quotas: client, accounts: client)
        let running = Task { await model.run() }
        defer { running.cancel() }
        try await eventually("online") { model.sidebar.connection == .online && model.sidebar.isLoaded }
        try await eventually("the quotas are asked for") { model.quotas.status == .ready }
        #expect(model.quotas.snapshots.isEmpty)

        // Nothing was reported yet: the agents are asked. Codex answers.
        await model.quotas.refresh([.claude, .codex])
        #expect(model.quotas.refusal == nil)
        let now = Date()
        let codex = try #require(model.quotas.cards(now: now).first { $0.agent == .codex })
        #expect(codex.name == "Codex")
        #expect(codex.plan == "plus")
        #expect(codex.windows.map(\.label) == ["5h window", "7d window"])
        #expect(codex.windows.map(\.percent) == ["25%", "5%"])
        let brief = try #require(model.quotas.briefs(now: now).first { $0.agent == .codex })
        #expect(brief.percent == "25%")
        #expect(brief.when.hasPrefix("5h · resets in "))

        // A turn of Claude reports its own limits over the socket.
        let session = try await client.createSession(agent: .claude, cwd: try server.folder("alpha"))
        try await client.sendMessage("hello", to: session.id)
        try await eventually("Claude's quota is heard") {
            model.quotas.cards(now: .now).contains {
                $0.agent == .claude && $0.windows.map(\.label).contains("5h window")
            }
        }
    }
}

@MainActor @Test func theAccountsAreShownAndCodexIsSignedInByCode() async throws {
    try await withServer { server in
        let client = APIClient(address: server.address)
        let model = WorkspaceModel(
            sidebar: SidebarModel(sessions: client, events: EventSocket(address: server.address)), history: client,
            actions: client, answers: client, starter: client, settings: client, quotas: client, accounts: client)
        let running = Task { await model.run() }
        defer { running.cancel() }
        try await eventually("the accounts are checked") {
            let lines = model.accounts.lines
            return lines.contains { $0.agent == .claude && $0.status != nil }
                && lines.contains { $0.agent == .codex && $0.offer != nil }
        }
        #expect(model.accounts.failure == nil)
        let claude = try #require(model.accounts.lines.first { $0.agent == .claude })
        #expect(claude.status == "Signed in with the CLI login")
        let codex = try #require(model.accounts.lines.first { $0.agent == .codex })
        #expect(codex.offer == "Sign in to Codex")

        await model.accounts.signIn(.codex)
        let asked = try #require(model.accounts.lines.first { $0.agent == .codex })
        #expect(asked.challenge?.userCode == "ABCD-EFGH")
        #expect(asked.challenge?.url == "https://example.com/device")
        #expect(asked.offer == nil)

        model.accounts.cancel(.codex)
        #expect(model.accounts.lines.first { $0.agent == .codex }?.offer == "Sign in to Codex")
    }
}
