import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

private func cli(_ agent: AgentKind) -> CLIStatus {
    CLIStatus(
        agent: agent,
        capabilities: AgentCapabilities(
            steer: false, images: false, fork: false, subagents: false, permissionModes: false,
            approvalReviewer: false, login: false, quotas: false, historyImport: false), found: true)
}

private func known(_ account: AccountInfo) -> AccountState {
    var state = AccountState()
    state.account = account
    state.checked = true
    return state
}

private func failed(_ why: String) -> AccountState {
    var state = AccountState()
    state.checked = true
    state.failure = why
    return state
}

@Suite struct TheAccountsShown {
    @Test func claudeAndCodexAreAlwaysThere() {
        #expect(Accounts.shown([]) == [.claude, .codex])
        #expect(Accounts.shown([cli(.codex)]) == [.claude, .codex])
    }

    @Test func theOtherAgentsComeWhenTheServerHasThem() {
        #expect(
            Accounts.shown([cli(.opencode), cli(.claude), cli(.native), cli(.codex)]) == [
                .claude, .codex, .native, .opencode,
            ])
        #expect(Accounts.shown([cli(.claude), cli(.opencode)]) == [.claude, .codex, .opencode])
        #expect(Accounts.shown([cli(.unknown("gemini"))]) == [.claude, .codex])
    }
}

@Suite struct AnAccountsLine {
    @Test func anAccountNotCheckedYetSaysSo() throws {
        let line = try #require(Accounts.line(of: .codex, AccountState()))
        #expect(line.checking == "checking Codex account…")
        #expect(line.status == nil)
        #expect(line.offer == nil)
        #expect(line.id == "codex")
        #expect(line.name == "Codex")
    }

    /// The heading says once what failed, for all of them.
    @Test func aCheckThatFailedIsLeftToTheHeading() {
        #expect(Accounts.line(of: .codex, failed("codex stopped")) == nil)
    }

    @Test func anAccountKnownBeforeAFailedCheckStays() throws {
        var state = known(AccountInfo(agent: .claude, loggedIn: true, authMode: "cli"))
        state.failure = "timed out"
        let line = try #require(Accounts.line(of: .claude, state))
        #expect(line.status == "Signed in with the CLI login")
    }

    @Test func aMissingCLIIsSaidWithTheWayToInstallIt() throws {
        let line = try #require(
            Accounts.line(of: .codex, known(AccountInfo(agent: .codex, loggedIn: false, cliMissing: true))))
        #expect(line.missing == "Codex CLI not found on PATH")
        #expect(line.install == "npm install -g @openai/codex")
        #expect(line.offer == nil)
        #expect(line.status == nil)
        let claude = try #require(
            Accounts.line(of: .claude, known(AccountInfo(agent: .claude, loggedIn: false, cliMissing: true))))
        #expect(claude.install == "npm install -g @anthropic-ai/claude-code")
        let opencode = try #require(
            Accounts.line(of: .opencode, known(AccountInfo(agent: .opencode, loggedIn: false, cliMissing: true))))
        #expect(opencode.install == "npm install -g opencode-ai")
        #expect(opencode.providers == nil)
        let native = try #require(
            Accounts.line(of: .native, known(AccountInfo(agent: .native, loggedIn: false, cliMissing: true))))
        #expect(native.missing == "Native CLI not found on PATH")
        #expect(native.install == nil)
    }

    @Test func whoIsSignedInIsNamedWithThePlan() throws {
        let line = try #require(
            Accounts.line(
                of: .codex,
                known(
                    AccountInfo(
                        agent: .codex, loggedIn: true, authMode: "chatgpt", email: "dev@example.com", plan: "plus")
                )))
        #expect(line.status == "Signed in as dev@example.com (plus)")
        #expect(line.offer == nil)
        let plain = try #require(
            Accounts.line(
                of: .codex,
                known(AccountInfo(agent: .codex, loggedIn: true, authMode: "chatgpt", email: "dev@example.com"))
            ))
        #expect(plain.status == "Signed in as dev@example.com (chatgpt)")
        let bare = try #require(
            Accounts.line(of: .codex, known(AccountInfo(agent: .codex, loggedIn: true, email: "dev@example.com"))))
        #expect(bare.status == "Signed in as dev@example.com")
    }

    @Test func aLoginWithNoNameIsToldByItsKind() throws {
        let cli = try #require(
            Accounts.line(of: .claude, known(AccountInfo(agent: .claude, loggedIn: true, authMode: "cli"))))
        #expect(cli.status == "Signed in with the CLI login")
        let key = try #require(
            Accounts.line(of: .codex, known(AccountInfo(agent: .codex, loggedIn: true, authMode: "API key"))))
        #expect(key.status == "Signed in with the API key")
        let none = try #require(Accounts.line(of: .claude, known(AccountInfo(agent: .claude, loggedIn: true))))
        #expect(none.status == "Signed in with the CLI login")
    }

    @Test func anAgentThatSignsInByItsCLISaysSo() throws {
        let line = try #require(Accounts.line(of: .claude, known(AccountInfo(agent: .claude, loggedIn: false))))
        #expect(line.status == "not signed in · sign in with its CLI")
        #expect(line.offer == nil)
    }

    @Test func codexOffersToSignIn() throws {
        var state = known(AccountInfo(agent: .codex, loggedIn: false))
        var line = try #require(Accounts.line(of: .codex, state))
        #expect(line.offer == "Sign in to Codex")
        #expect(!line.busy)
        #expect(line.status == nil)
        state.requesting = true
        line = try #require(Accounts.line(of: .codex, state))
        #expect(line.offer == "Requesting code…")
        #expect(line.busy)
    }

    @Test func theCodeTakesThePlaceOfTheOffer() throws {
        var state = known(AccountInfo(agent: .codex, loggedIn: false))
        state.challenge = LoginChallenge(loginId: "l1", userCode: "ABCD", url: "https://example.com/device")
        state.copied = true
        state.error = "Couldn't check the Codex sign-in: codex stopped"
        let line = try #require(Accounts.line(of: .codex, state))
        #expect(line.offer == nil)
        #expect(line.challenge?.userCode == "ABCD")
        #expect(line.copied)
        #expect(line.error == "Couldn't check the Codex sign-in: codex stopped")
        #expect(!line.expired)
    }

    @Test func aCodeThatRanOutOffersANewOne() throws {
        var state = known(AccountInfo(agent: .codex, loggedIn: false))
        state.expired = true
        var line = try #require(Accounts.line(of: .codex, state))
        #expect(line.expired)
        #expect(line.offer == "New code")
        state.requesting = true
        line = try #require(Accounts.line(of: .codex, state))
        #expect(line.offer == "Requesting code…")
    }

    @Test func theNativeAgentTellsItsProvidersAndOffersTheSubscription() throws {
        let line = try #require(
            Accounts.line(of: .native, known(AccountInfo(agent: .native, loggedIn: false, providers: ["openrouter"]))))
        #expect(line.providers == "Providers: openrouter")
        #expect(line.offer == "Connect Codex subscription")
        #expect(line.hint == nil)
        #expect(!line.refreshes)
        let none = try #require(Accounts.line(of: .native, known(AccountInfo(agent: .native, loggedIn: false))))
        #expect(none.providers == "No connected providers")
        let signedIn = try #require(
            Accounts.line(
                of: .native, known(AccountInfo(agent: .native, loggedIn: true, authMode: "Codex subscription"))))
        #expect(signedIn.status == "Signed in with the Codex subscription")
    }

    @Test func openCodeTellsItsProvidersAndWhereTheyAreSet() throws {
        let line = try #require(
            Accounts.line(
                of: .opencode,
                known(
                    AccountInfo(agent: .opencode, loggedIn: true, authMode: "config", providers: ["openrouter", "zen"]))
            ))
        #expect(line.name == "OpenCode")
        #expect(line.providers == "Providers: openrouter, zen")
        #expect(
            line.hint
                == "Configure providers with opencode auth login and project opencode.json. Permissions and the default agent come from OpenCode."
        )
        #expect(line.refreshes)
        #expect(line.status == nil)
        #expect(line.offer == nil)
        let none = try #require(
            Accounts.line(of: .opencode, known(AccountInfo(agent: .opencode, loggedIn: false, providers: []))))
        #expect(none.providers == "No connected providers")
    }
}

@Suite struct WhatFailedAmongTheAccounts {
    private let both: [AgentKind] = [.claude, .codex]

    @Test func nothingFailedIsNoLine() {
        #expect(Accounts.failure(agents: both, states: [:], quotasDown: false) == nil)
        #expect(Accounts.failure(agents: both, states: [.claude: AccountState()], quotasDown: true) == nil)
    }

    @Test func allOfThemForOneReasonIsTheServerOutOfReach() {
        let states: [AgentKind: AccountState] = [.claude: failed("no route"), .codex: failed("no route")]
        #expect(
            Accounts.failure(agents: both, states: states, quotasDown: false)
                == "Couldn't reach the accounts: no route")
        #expect(
            Accounts.failure(agents: both, states: states, quotasDown: true)
                == "Couldn't reach the accounts or quotas: no route")
    }

    @Test func allOfThemForTheirOwnReasonsAreEachNamed() {
        let states: [AgentKind: AccountState] = [.claude: failed("claude stopped"), .codex: failed("codex stopped")]
        #expect(
            Accounts.failure(agents: both, states: states, quotasDown: false)
                == "Couldn't reach the accounts: Claude: claude stopped; Codex: codex stopped")
    }

    @Test func someOfThemAreNamedWithTheirReasons() {
        let states: [AgentKind: AccountState] = [.claude: failed("a"), .codex: failed("b")]
        #expect(
            Accounts.failure(agents: [.claude, .codex, .opencode], states: states, quotasDown: true)
                == "Couldn't check the accounts: Claude: a; Codex: b")
    }

    @Test func theOneThatFailedIsNamed() {
        let states: [AgentKind: AccountState] = [.codex: failed("codex stopped")]
        #expect(
            Accounts.failure(agents: both, states: states, quotasDown: false)
                == "Couldn't check the Codex account: codex stopped")
        #expect(
            Accounts.failure(agents: both, states: states, quotasDown: true)
                == "Couldn't check the Codex account: codex stopped (and the quotas)")
    }

    @Test func theWordsOfASignInThatFailed() {
        #expect(Accounts.cannotStart(.codex, "no network") == "Couldn't start the Codex sign-in: no network")
        #expect(Accounts.cannotCheck(.codex, "codex stopped") == "Couldn't check the Codex sign-in: codex stopped")
    }
}
