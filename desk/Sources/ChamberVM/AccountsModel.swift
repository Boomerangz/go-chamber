import ChamberCore
import ChamberWire
import Foundation
import Observation

/// Where the agents' logins are read, and a sign-in is started.
public protocol AccountSource: Sendable {
    func account(of agent: AgentKind) async throws -> AccountInfo
    /// Begins a sign-in by a code the owner enters on the provider's page.
    func startLogin(of agent: AgentKind) async throws -> LoginChallenge
}

/// A server that knows no accounts.
public struct NoAccounts: AccountSource {
    public struct Unsupported: Error, CustomStringConvertible {
        public var description: String { "accounts are not supported" }
    }

    public init() {}
    public func account(of agent: AgentKind) async throws -> AccountInfo { throw Unsupported() }
    public func startLogin(of agent: AgentKind) async throws -> LoginChallenge { throw Unsupported() }
}

/// The agents' accounts: who is signed in, what could not be checked, and
/// a sign-in by code from its asking to its end.
@MainActor @Observable
public final class AccountsModel {
    public var isExpanded = false
    /// How often the account is looked at while a code waits.
    public static let pollEvery: Duration = .seconds(3)
    /// Device codes are short-lived: the asking stops well after one could
    /// be used.
    public static let codeLasts: Duration = .seconds(15 * 60)
    /// How long a copy is acknowledged.
    public static let copiedFor: Duration = .milliseconds(1500)

    /// The agents whose accounts are shown, in their order.
    public private(set) var agents: [AgentKind] = []
    public private(set) var states: [AgentKind: AccountState] = [:]

    @ObservationIgnored private let source: any AccountSource
    @ObservationIgnored private let quotas: QuotasModel
    @ObservationIgnored private let sleep: @MainActor (Duration) async -> Void
    @ObservationIgnored private var waits: [AgentKind: Task<Void, Never>] = [:]
    @ObservationIgnored private var copies: [AgentKind: Int] = [:]

    public init(
        source: any AccountSource, quotas: QuotasModel,
        sleep: @escaping @MainActor (Duration) async -> Void = { try? await Task.sleep(for: $0) }
    ) {
        self.source = source
        self.quotas = quotas
        self.sleep = sleep
    }

    /// A line for each account there is something to say of.
    public var lines: [AccountLine] {
        agents.compactMap { Accounts.line(of: $0, states[$0] ?? AccountState()) }
    }

    /// What could not be checked, said once for all the accounts, and for
    /// the quotas when they could not be loaded either.
    public var failure: String? {
        Accounts.failure(agents: agents, states: states, quotasDown: quotas.isDown)
    }

    /// Some account could not be checked: the failure line speaks for the
    /// quotas too.
    public var anyFailed: Bool { agents.contains { states[$0]?.failure != nil } }

    /// The server's agents are known: their accounts are shown, and those
    /// not asked about yet are.
    public func show(_ clis: [CLIStatus]) async {
        agents = Accounts.shown(clis)
        await check(agents.filter { states[$0] == nil })
    }

    /// Asks about one account again, keeping what is known meanwhile.
    public func check(_ agent: AgentKind) async {
        await check([agent])
    }

    /// The owner's Retry under the failure: every account is asked again,
    /// and the quotas when they could not be loaded.
    public func retry() async {
        let down = quotas.isDown
        async let checked: Void = again(agents)
        if down { await quotas.load() }
        await checked
    }

    /// The connection is back: what could not be checked is asked again.
    public func connected() async {
        await again(agents.filter { states[$0]?.failure != nil })
    }

    private func again(_ list: [AgentKind]) async {
        for agent in list {
            change(agent) {
                if $0.account == nil { $0.checked = false }
                $0.failure = nil
            }
        }
        await check(list)
    }

    private func check(_ list: [AgentKind]) async {
        for agent in list where states[agent] == nil { states[agent] = AccountState() }
        await withTaskGroup(of: Void.self) { group in
            for agent in list { group.addTask { await self.ask(agent) } }
        }
    }

    private func ask(_ agent: AgentKind) async {
        do {
            let account = try await source.account(of: agent)
            change(agent) {
                $0.account = account
                $0.failure = nil
                $0.checked = true
            }
        } catch {
            change(agent) {
                $0.failure = "\(error)"
                $0.checked = true
            }
        }
    }

    /// Asks for a code to sign in with, one asking at a time, and waits
    /// for the agent to see it used.
    public func signIn(_ agent: AgentKind) async {
        guard states[agent]?.requesting != true else { return }
        change(agent) {
            $0.error = nil
            $0.expired = false
            $0.requesting = true
        }
        do {
            let challenge = try await source.startLogin(of: agent)
            change(agent) {
                $0.challenge = challenge
                $0.requesting = false
            }
            wait(for: agent)
        } catch {
            change(agent) {
                $0.error = Accounts.cannotStart(agent, "\(error)")
                $0.requesting = false
            }
        }
    }

    /// Gives the code up.
    public func cancel(_ agent: AgentKind) {
        waits.removeValue(forKey: agent)?.cancel()
        change(agent) { $0.challenge = nil }
    }

    /// The window copied the code: it says so for a moment.
    public func codeCopied(_ agent: AgentKind) {
        let mine = copies[agent, default: 0] + 1
        copies[agent] = mine
        change(agent) { $0.copied = true }
        Task { [weak self, sleep] in
            await sleep(AccountsModel.copiedFor)
            guard let self, self.copies[agent] == mine else { return }
            self.change(agent) { $0.copied = false }
        }
    }

    /// The agent finishes the sign-in on its own: the account is looked at
    /// until it does, or the code runs out.
    private func wait(for agent: AgentKind) {
        waits[agent]?.cancel()
        waits[agent] = Task { [weak self, sleep] in
            var waited: Duration = .zero
            while true {
                await sleep(AccountsModel.pollEvery)
                waited += AccountsModel.pollEvery
                guard !Task.isCancelled, let model = self, await model.look(at: agent, after: waited) else { return }
            }
        }
    }

    /// One look at the account while its code waits. False ends the wait.
    private func look(at agent: AgentKind, after waited: Duration) async -> Bool {
        if waited >= Self.codeLasts {
            change(agent) {
                $0.challenge = nil
                $0.expired = true
            }
            return false
        }
        do {
            let account = try await source.account(of: agent)
            if Task.isCancelled { return false }
            change(agent) {
                $0.account = account
                $0.error = nil
                if account.loggedIn { $0.challenge = nil }
            }
            return !account.loggedIn
        } catch {
            if Task.isCancelled { return false }
            change(agent) { $0.error = Accounts.cannotCheck(agent, "\(error)") }
            return true
        }
    }

    private func change(_ agent: AgentKind, _ edit: (inout AccountState) -> Void) {
        var state = states[agent] ?? AccountState()
        edit(&state)
        if states[agent] != state { states[agent] = state }
    }
}
