import ChamberCore
import ChamberVM
import ChamberWire
import Foundation
import SwiftUI
import Testing

@testable import ChamberUI

// The foot of the list as it is drawn: the agents' accounts and their
// subscription limits.

private struct CannedQuotas: QuotaSource {
    var listed: [QuotaSnapshot] = []
    var failure: String?

    func quotas() async throws -> [QuotaSnapshot] {
        if let failure { throw CannedRefusal(text: failure) }
        return listed
    }

    func refreshQuota(of agent: AgentKind) async throws -> QuotaSnapshot {
        throw CannedRefusal(text: "\(agent.rawValue) reports no limits")
    }
}

private struct CannedAccounts: AccountSource {
    var known: [AgentKind: AccountInfo] = [:]
    var failure: String?

    func account(of agent: AgentKind) async throws -> AccountInfo {
        if let failure { throw CannedRefusal(text: failure) }
        return known[agent] ?? AccountInfo(agent: agent, loggedIn: false)
    }

    func startLogin(of agent: AgentKind) async throws -> LoginChallenge {
        LoginChallenge(loginId: "l1", userCode: "ABCD-EFGH", url: "https://auth.example.com/codex/device")
    }
}

private func at(_ text: String) -> Date {
    ISO8601DateFormatter().date(from: text)!
}

private func cli(_ agent: AgentKind) -> CLIStatus {
    CLIStatus(
        agent: agent,
        capabilities: AgentCapabilities(
            steer: false, images: false, fork: false, subagents: false, permissionModes: false,
            approvalReviewer: false, login: false, quotas: false, historyImport: false), found: true)
}

private let signedIn: [AgentKind: AccountInfo] = [
    .claude: AccountInfo(agent: .claude, loggedIn: true, authMode: "cli"),
    .codex: AccountInfo(agent: .codex, loggedIn: true, authMode: "chatgpt", email: "dev@example.com", plan: "plus"),
]

private let reported = [
    QuotaSnapshot(
        agent: .claude,
        windows: [
            QuotaWindow(name: "five_hour", usedPct: 42, resetsAt: at("2026-09-25T14:10:00Z")),
            QuotaWindow(name: "seven_day", usedPct: 76, resetsAt: at("2026-09-28T16:00:00Z")),
            QuotaWindow(name: "seven_day_opus", usedPct: 12, resetsAt: at("2026-09-24T09:00:00Z")),
        ], plan: "Max", updatedAt: at("2026-09-25T11:56:00Z")),
    QuotaSnapshot(
        agent: .codex,
        windows: [
            QuotaWindow(name: "primary", usedPct: 93, resetsAt: at("2026-09-25T13:20:00Z"), status: "300m"),
            QuotaWindow(name: "secondary", usedPct: 31, status: "10080m"),
        ], plan: "plus", updatedAt: at("2026-09-25T11:20:00Z")),
]

@MainActor @Suite(.serialized, .enabled(if: Snapshot.canRender)) struct FootSnapshots {
    private let size = CGSize(width: 300, height: 520)

    private func foot(
        quotas: CannedQuotas = CannedQuotas(listed: reported),
        accounts: CannedAccounts = CannedAccounts(known: signedIn),
        clis: [CLIStatus] = []
    ) async -> (quotas: QuotasModel, accounts: AccountsModel) {
        let limits = QuotasModel(source: quotas)
        let logins = AccountsModel(source: accounts, quotas: limits) { _ in
            try? await Task.sleep(for: .seconds(3600))
        }
        await limits.load()
        await logins.show(clis)
        return (limits, logins)
    }

    private func sidebar(_ staged: Staged, _ foot: (quotas: QuotasModel, accounts: AccountsModel)) -> some View {
        SidebarView(
            model: staged.model, quotas: foot.quotas, accounts: foot.accounts, now: noon, open: { _ in },
            changeServer: {}
        )
        .environment(\.marksHoldStill, true)
        .environment(\.calendar, utc)
    }

    @Test func theAccountsAndTheQuotasInALine() async throws {
        let staged = try await Staged(busyDay)
        let foot = await foot()
        let verdict = try Snapshot.verify(sidebar(staged, foot), named: "foot", size: size)
        #expect(verdict.matched, "\(verdict)")
        let dark = try Snapshot.verify(sidebar(staged, foot), named: "foot-dark", size: size, dark: true)
        #expect(dark.matched, "\(dark)")
    }

    @Test func everyWindowUnfolded() async throws {
        let staged = try await Staged(busyDay)
        let foot = await foot()
        foot.quotas.isOpen = true
        let tall = CGSize(width: 300, height: 760)
        let verdict = try Snapshot.verify(sidebar(staged, foot), named: "foot-open", size: tall)
        #expect(verdict.matched, "\(verdict)")
        // In a short window the windows scroll, and the list keeps its room.
        let short = try Snapshot.verify(sidebar(staged, foot), named: "foot-open-short", size: size)
        #expect(short.matched, "\(short)")
    }

    @Test func aCodeToSignInWith() async throws {
        let staged = try await Staged(busyDay)
        let foot = await foot(
            quotas: CannedQuotas(), accounts: CannedAccounts(known: [.claude: signedIn[.claude]!]))
        foot.accounts.isExpanded = true
        let offered = try Snapshot.verify(sidebar(staged, foot), named: "foot-sign-in", size: size)
        #expect(offered.matched, "\(offered)")
        await foot.accounts.signIn(.codex)
        foot.accounts.codeCopied(.codex)
        await foot.quotas.refresh([.claude, .codex])
        let verdict = try Snapshot.verify(sidebar(staged, foot), named: "foot-code", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func nothingCouldBeReached() async throws {
        let staged = try await Staged(busyDay)
        let foot = await foot(
            quotas: CannedQuotas(failure: "the server answers HTTP 502"),
            accounts: CannedAccounts(failure: "the server answers HTTP 502"))
        let verdict = try Snapshot.verify(sidebar(staged, foot), named: "foot-unreachable", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func theQuotasAloneCouldNotBeLoaded() async throws {
        let staged = try await Staged(busyDay)
        let foot = await foot(quotas: CannedQuotas(failure: "the database is locked"))
        let verdict = try Snapshot.verify(sidebar(staged, foot), named: "foot-quotas-failed", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func theOtherAgentsAndAMissingCLI() async throws {
        let staged = try await Staged(busyDay)
        var known = signedIn
        known[.codex] = AccountInfo(agent: .codex, loggedIn: false, cliMissing: true)
        known[.native] = AccountInfo(agent: .native, loggedIn: false, providers: ["openrouter"])
        known[.opencode] = AccountInfo(
            agent: .opencode, loggedIn: true, authMode: "config", providers: ["openrouter", "anthropic"])
        let foot = await foot(
            quotas: CannedQuotas(listed: [reported[0]]), accounts: CannedAccounts(known: known),
            clis: [cli(.claude), cli(.codex), cli(.native), cli(.opencode)])
        let tall = CGSize(width: 300, height: 760)
        foot.accounts.isExpanded = true
        let verdict = try Snapshot.verify(sidebar(staged, foot), named: "foot-agents", size: tall)
        #expect(verdict.matched, "\(verdict)")
    }
}
