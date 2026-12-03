import ChamberCore
import ChamberWire
import Foundation
import Testing

private func cli(_ agent: AgentKind, found: Bool = true, hint: String? = nil) -> CLIStatus {
    let none = AgentCapabilities(
        steer: false, images: false, fork: false, subagents: false, permissionModes: false, approvalReviewer: false,
        login: false, quotas: false, historyImport: false)
    return CLIStatus(agent: agent, capabilities: none, found: found, hint: hint)
}

private func session(
    _ id: String, in cwd: String, at seconds: TimeInterval = 0, worktree: Worktree? = nil, gone: Bool = false
) -> SessionSnapshot {
    var session = SessionSnapshot(id: id, agent: .claude, cwd: cwd, status: .idle)
    session.activeAt = Date(timeIntervalSince1970: seconds)
    session.worktree = worktree
    session.folderGone = gone ? true : nil
    return session
}

@Suite struct ChoosingAnAgent {
    @Test func theChosenAgentStartsWhenItsCLIIsThere() {
        var form = StartForm(picked: .codex)
        form.agents = [cli(.claude), cli(.codex)]
        #expect(form.agent == .codex)
        #expect(form.choices.map(\.agent) == [.claude, .codex])
        #expect(form.choices.map(\.name) == ["Claude", "Codex"])
        #expect(form.choices.allSatisfy { $0.missing == nil })
    }

    @Test func anAgentWithoutItsCLIGivesWayToOneThatHasIt() {
        var form = StartForm(picked: .codex)
        form.agents = [cli(.claude), cli(.codex, found: false, hint: "npm i -g @openai/codex")]
        #expect(form.agent == .claude)
        #expect(form.choices[1].missing == "The Codex CLI is not installed: npm i -g @openai/codex")
    }

    @Test func aMissingCLIWithoutAHintSaysJustThat() {
        var form = StartForm(picked: .claude)
        form.agents = [cli(.claude, found: false)]
        #expect(form.choices[0].missing == "The Claude CLI is not installed")
        // Nothing else to offer: the choice stands, and the server says why not.
        #expect(form.agent == .claude)
    }

    @Test func untilTheServerSaysEveryKnownAgentIsOffered() {
        let form = StartForm(picked: .native)
        #expect(form.choices.map(\.agent) == [.claude, .codex, .opencode, .native])
        #expect(form.agent == .native)
    }
}

@Suite struct OfferingAFolder {
    @Test func whatTheOwnerTypedWins() {
        var form = StartForm()
        form.typed = "/typed"
        let open = session("a", in: "/open")
        #expect(form.folder(open: open, remembered: "/last", among: [open]) == "/typed")
    }

    @Test func theOpenSessionsFolderIsOfferedThenTheLastOne() {
        let form = StartForm()
        let open = session("a", in: "/open")
        #expect(form.folder(open: open, remembered: "/last", among: [open]) == "/open")
        #expect(form.folder(open: nil, remembered: "/last", among: [open]) == "/last")
        #expect(form.folder(open: nil, remembered: "", among: []) == "")
    }

    @Test func aWorktreeSessionOffersItsRepository() {
        let form = StartForm()
        let tree = Worktree(repo: "/repo", path: "/repo/.trees/x", branch: "chamber/x", base: "main")
        let open = session("a", in: "/repo/.trees/x", worktree: tree)
        #expect(form.folder(open: open, remembered: "", among: [open]) == "/repo")
    }

    @Test func aFolderThatIsGoneIsNotOffered() {
        let form = StartForm()
        let open = session("a", in: "/gone", gone: true)
        #expect(form.folder(open: open, remembered: "/last", among: [open]) == "/last")
        #expect(form.folder(open: nil, remembered: "/gone", among: [open]) == "")
    }
}

@Suite struct CheckingTheForm {
    @Test func aFolderIsNeeded() {
        #expect(StartForm.problem(with: "") == "Choose a folder first")
        #expect(StartForm.problem(with: "  \n") == "Choose a folder first")
        #expect(StartForm.problem(with: "/somewhere") == nil)
    }

    @Test func theFolderIsTrimmed() {
        #expect(StartForm.cleaned(" /somewhere/ \n") == "/somewhere/")
    }
}
