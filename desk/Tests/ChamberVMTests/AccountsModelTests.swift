import ChamberCore
import ChamberWire
import Foundation
import Testing

@testable import ChamberVM

/// Answers for the accounts as the server would, or refuses.
@MainActor
final class ScriptedAccounts: AccountSource {
    var known: [AgentKind: AccountInfo] = [:]
    /// The agents whose account cannot be read, and why.
    var failures: [AgentKind: String] = [:]
    var challenge = LoginChallenge(loginId: "l1", userCode: "ABCD", url: "https://example.com/device")
    /// Refuses to start a sign-in with these words.
    var loginRefusal: String?
    private(set) var asked: [AgentKind] = []
    private(set) var logins: [AgentKind] = []
    /// Holds every answer until the test lets them go.
    var holding = false
    private var held: [CheckedContinuation<Void, Never>] = []

    func release() {
        holding = false
        for one in held { one.resume() }
        held = []
    }

    private func pause() async {
        guard holding else { return }
        await withCheckedContinuation { held.append($0) }
    }

    func account(of agent: AgentKind) async throws -> AccountInfo {
        asked.append(agent)
        await pause()
        if let failure = failures[agent] { throw FakeServer.Failure(text: failure) }
        return known[agent] ?? AccountInfo(agent: agent, loggedIn: false)
    }

    func startLogin(of agent: AgentKind) async throws -> LoginChallenge {
        logins.append(agent)
        await pause()
        if let loginRefusal { throw FakeServer.Failure(text: loginRefusal) }
        return challenge
    }
}

private func cli(_ agent: AgentKind) -> CLIStatus {
    CLIStatus(
        agent: agent,
        capabilities: AgentCapabilities(
            steer: false, images: false, fork: false, subagents: false, permissionModes: false,
            approvalReviewer: false, login: false, quotas: false, historyImport: false), found: true)
}

@MainActor
private struct AccountsDesk {
    let source = ScriptedAccounts()
    let limits = ScriptedQuotas()
    let sleep = ManualSleep()
    let quotas: QuotasModel
    let model: AccountsModel

    init() {
        let sleep = sleep
        quotas = QuotasModel(source: limits)
        model = AccountsModel(source: source, quotas: quotas) { await sleep.sleep($0) }
        source.known[.claude] = AccountInfo(agent: .claude, loggedIn: true, authMode: "cli")
    }

    func line(_ agent: AgentKind) -> AccountLine? {
        model.lines.first { $0.agent == agent }
    }

    /// Lets the wait for the code go round once.
    func tick() async throws {
        let before = source.asked.count
        let naps = sleep.asked.count
        sleep.wake()
        try await eventually("the account is looked at") {
            source.asked.count > before && sleep.asked.count > naps
        }
    }
}

@MainActor @Suite struct TheAccountsOfTheAgents {
    @Test func theyAreCheckedWhenFirstShown() async throws {
        let desk = AccountsDesk()
        #expect(desk.model.agents.isEmpty)
        #expect(desk.model.lines.isEmpty)
        desk.source.holding = true
        let showing = Task { await desk.model.show([cli(.claude), cli(.codex), cli(.opencode)]) }
        try await eventually("the accounts are asked about") { desk.source.asked.count == 3 }
        #expect(desk.model.agents == [.claude, .codex, .opencode])
        #expect(
            desk.model.lines.map(\.checking) == [
                "checking Claude account…", "checking Codex account…", "checking OpenCode account…",
            ])
        desk.source.release()
        await showing.value
        #expect(Set(desk.source.asked) == [.claude, .codex, .opencode])
        #expect(desk.line(.claude)?.status == "Signed in with the CLI login")
        #expect(desk.line(.codex)?.offer == "Sign in to Codex")
        #expect(desk.line(.opencode)?.providers == "No connected providers")
        #expect(desk.model.failure == nil)
        #expect(!desk.model.anyFailed)

        // Shown again, what is known is not asked about again.
        await desk.model.show([cli(.claude), cli(.codex), cli(.opencode), cli(.native)])
        #expect(desk.source.asked.count == 4)
        #expect(desk.source.asked.last == .native)
        #expect(desk.model.agents == [.claude, .codex, .native, .opencode])
    }

    @Test func anAccountIsAskedAboutAgainOnRequest() async {
        let desk = AccountsDesk()
        await desk.model.show([cli(.opencode)])
        desk.source.known[.opencode] = AccountInfo(agent: .opencode, loggedIn: true, providers: ["openrouter"])
        await desk.model.check(.opencode)
        #expect(desk.line(.opencode)?.providers == "Providers: openrouter")
    }

    @Test func aCheckThatFailedIsSaidOnceAndTriedAgain() async throws {
        let desk = AccountsDesk()
        desk.source.failures[.codex] = "codex stopped"
        await desk.model.show([])
        #expect(desk.model.failure == "Couldn't check the Codex account: codex stopped")
        #expect(desk.model.anyFailed)
        #expect(desk.line(.codex) == nil)
        #expect(desk.line(.claude)?.status != nil)

        // Retry asks every account again, and says it is asking.
        desk.source.failures = [:]
        desk.source.known[.codex] = AccountInfo(agent: .codex, loggedIn: true, email: "dev@example.com", plan: "plus")
        let asked = desk.source.asked.count
        desk.source.holding = true
        let retrying = Task { await desk.model.retry() }
        try await eventually("asked again") { desk.source.asked.count == asked + 2 }
        #expect(desk.model.failure == nil)
        #expect(desk.line(.codex)?.checking == "checking Codex account…")
        // What was known stays in sight meanwhile.
        #expect(desk.line(.claude)?.status == "Signed in with the CLI login")
        desk.source.release()
        await retrying.value
        #expect(desk.source.asked.count == asked + 2)
        #expect(desk.line(.codex)?.status == "Signed in as dev@example.com (plus)")
        // The quotas were not down: they are left alone.
        #expect(desk.limits.listings == 0)
    }

    @Test func retryReadsTheQuotasTooWhenTheyAreDown() async {
        let desk = AccountsDesk()
        desk.source.failures = [.claude: "no route", .codex: "no route"]
        desk.limits.failure = "no route"
        await desk.quotas.load()
        await desk.model.show([])
        #expect(desk.model.failure == "Couldn't reach the accounts or quotas: no route")

        desk.source.failures = [:]
        desk.limits.failure = nil
        await desk.model.retry()
        #expect(desk.model.failure == nil)
        #expect(desk.limits.listings == 2)
        #expect(desk.quotas.status == .ready)
    }

    @Test func aConnectionThatComesBackAsksAboutWhatFailed() async {
        let desk = AccountsDesk()
        desk.source.failures[.codex] = "the server does not answer"
        await desk.model.show([])
        let asked = desk.source.asked.count
        desk.source.failures = [:]
        await desk.model.connected()
        #expect(desk.source.asked.count == asked + 1)
        #expect(desk.source.asked.last == .codex)
        #expect(desk.model.failure == nil)
        #expect(desk.line(.codex)?.offer == "Sign in to Codex")

        // With nothing failed nobody is asked.
        await desk.model.connected()
        #expect(desk.source.asked.count == asked + 1)
    }

    @Test func aServerWithoutAccountsSaysSo() async {
        let quotas = QuotasModel(source: NoQuotas())
        let model = AccountsModel(source: NoAccounts(), quotas: quotas)
        await model.show([])
        #expect(model.failure == "Couldn't reach the accounts: accounts are not supported")
        await model.signIn(.codex)
        #expect(model.states[.codex]?.error == "Couldn't start the Codex sign-in: accounts are not supported")
    }
}

@MainActor @Suite struct SigningInByACode {
    @Test func theCodeIsShownUntilTheAgentSeesItUsed() async throws {
        let desk = AccountsDesk()
        await desk.model.show([])
        desk.source.holding = true
        let asking = Task { await desk.model.signIn(.codex) }
        try await eventually("a code is asked for") { desk.source.logins == [.codex] }
        #expect(desk.line(.codex)?.offer == "Requesting code…")
        #expect(desk.line(.codex)?.busy == true)
        // One asking at a time.
        await desk.model.signIn(.codex)
        #expect(desk.source.logins == [.codex])
        desk.source.release()
        await asking.value
        #expect(desk.line(.codex)?.challenge?.userCode == "ABCD")
        #expect(desk.line(.codex)?.offer == nil)

        // The account is looked at every few seconds.
        try await eventually("the wait begins") { desk.sleep.asked.last == AccountsModel.pollEvery }
        try await desk.tick()
        #expect(desk.line(.codex)?.challenge != nil)
        desk.source.known[.codex] = AccountInfo(agent: .codex, loggedIn: true, email: "dev@example.com", plan: "plus")
        let naps = desk.sleep.asked.count
        let asked = desk.source.asked.count
        desk.sleep.wake()
        try await eventually("the sign-in is seen") { desk.line(.codex)?.challenge == nil }
        #expect(desk.line(.codex)?.status == "Signed in as dev@example.com (plus)")
        #expect(desk.source.asked.count == asked + 1)
        // Nothing waits any more.
        for _ in 0..<50 { await Task.yield() }
        #expect(desk.sleep.asked.count == naps)
    }

    @Test func aLookThatFailsIsSaidAndForgottenWhenOneSucceeds() async throws {
        let desk = AccountsDesk()
        await desk.model.show([])
        await desk.model.signIn(.codex)
        try await eventually("the wait begins") { desk.sleep.asked.last == AccountsModel.pollEvery }
        desk.source.failures[.codex] = "codex stopped"
        try await desk.tick()
        #expect(desk.line(.codex)?.error == "Couldn't check the Codex sign-in: codex stopped")
        #expect(desk.line(.codex)?.challenge != nil)
        // The check of the account itself did not fail: only the look.
        #expect(desk.model.failure == nil)
        desk.source.failures = [:]
        try await desk.tick()
        #expect(desk.line(.codex)?.error == nil)
        #expect(desk.line(.codex)?.challenge != nil)
    }

    @Test func aCodeNotUsedInTimeRunsOut() async throws {
        let source = ScriptedAccounts()
        let naps = Naps()
        let model = AccountsModel(source: source, quotas: QuotasModel(source: NoQuotas())) { naps.took.append($0) }
        await model.show([])
        await model.signIn(.codex)
        try await eventually("the code runs out") { model.states[.codex]?.expired == true }
        #expect(model.states[.codex]?.challenge == nil)
        #expect(naps.took.count == 300)
        // Once when shown, and after every nap but the last, which ends
        // the wait without a look.
        #expect(source.asked.filter { $0 == .codex }.count == 300)
        let line = try #require(model.lines.first { $0.agent == .codex })
        #expect(line.expired)
        #expect(line.offer == "New code")

        // A new code takes the word back.
        source.holding = true
        let asking = Task { await model.signIn(.codex) }
        try await eventually("a new code is asked for") { source.logins.count == 2 }
        #expect(model.states[.codex]?.expired == false)
        model.cancel(.codex)
        source.release()
        await asking.value
    }

    @Test func aCodeGivenUpIsNotWaitedFor() async throws {
        let desk = AccountsDesk()
        await desk.model.show([])
        await desk.model.signIn(.codex)
        try await eventually("the wait begins") { desk.sleep.asked.last == AccountsModel.pollEvery }
        desk.model.cancel(.codex)
        #expect(desk.line(.codex)?.challenge == nil)
        #expect(desk.line(.codex)?.offer == "Sign in to Codex")
        let asked = desk.source.asked.count
        desk.sleep.wake()
        for _ in 0..<50 { await Task.yield() }
        #expect(desk.source.asked.count == asked)
    }

    @Test func aSignInThatCannotStartSaysWhyUntilItIsTriedAgain() async throws {
        let desk = AccountsDesk()
        await desk.model.show([])
        desk.source.loginRefusal = "no network"
        await desk.model.signIn(.codex)
        #expect(desk.line(.codex)?.error == "Couldn't start the Codex sign-in: no network")
        #expect(desk.line(.codex)?.offer == "Sign in to Codex")
        #expect(desk.line(.codex)?.busy == false)

        desk.source.loginRefusal = nil
        desk.source.holding = true
        let asking = Task { await desk.model.signIn(.codex) }
        try await eventually("asked again") { desk.source.logins.count == 2 }
        #expect(desk.line(.codex)?.error == nil)
        desk.source.release()
        await asking.value
        #expect(desk.line(.codex)?.challenge?.userCode == "ABCD")
    }

    @Test func aCopyIsAcknowledgedForAMoment() async throws {
        let desk = AccountsDesk()
        await desk.model.show([])
        await desk.model.signIn(.codex)
        try await eventually("the wait begins") { desk.sleep.asked.last == AccountsModel.pollEvery }
        desk.model.codeCopied(.codex)
        #expect(desk.line(.codex)?.copied == true)
        try await eventually("the moment begins") { desk.sleep.asked.last == AccountsModel.copiedFor }
        // Copied again before the moment is over, it lasts from the second.
        desk.model.codeCopied(.codex)
        try await eventually("the second moment begins") {
            desk.sleep.asked.filter { $0 == AccountsModel.copiedFor }.count == 2
        }
        #expect(desk.line(.codex)?.copied == true)
        desk.sleep.wake()
        try await eventually("the moment is over") { desk.line(.codex)?.copied == false }
    }
}

/// Naps that end at once and are counted.
@MainActor
private final class Naps {
    var took: [Duration] = []
}
