import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

// What a session's menu offers: the rules of the web's SessionMenu.tsx.

private func s(
    _ id: String = "a", status: SessionStatus = .idle, title: String? = nil, pinned: Bool? = nil,
    parentId: String? = nil, archived: Bool = false
) -> SessionSnapshot {
    SessionSnapshot(
        pinned: pinned, id: id, agent: .claude, cwd: "/p", parentId: parentId, status: status, title: title,
        archivedAt: archived ? Date(timeIntervalSince1970: 1_800_000_000) : nil)
}

@Suite struct WhatAMenuOffers {
    @Test func aSessionAtRestIsNamedPinnedPutAwayOrDeleted() {
        #expect(SessionList.offers(for: s()) == [.rename, .pin, .archive, .delete(blocked: false)])
    }

    @Test func aPinnedOneIsLetGo() {
        #expect(SessionList.offers(for: s(pinned: true)) == [.rename, .unpin, .archive, .delete(blocked: false)])
    }

    @Test func aRunningOneIsStoppedBeforeItIsDeleted() {
        #expect(
            SessionList.offers(for: s(status: .running)) == [.rename, .pin, .stop, .archive, .delete(blocked: true)])
    }

    @Test func aSubagentIsNotPinned() {
        #expect(SessionList.offers(for: s(parentId: "p")) == [.rename, .archive, .delete(blocked: false)])
    }

    @Test func onePutAwayComesBackAndIsNotPinned() {
        #expect(
            SessionList.offers(for: s(pinned: true, archived: true)) == [.rename, .unarchive, .delete(blocked: false)])
    }

    @Test func everyOfferHasItsWords() {
        let all: [SessionOffer] = [.rename, .pin, .unpin, .stop, .archive, .unarchive, .delete(blocked: false)]
        #expect(all.map(\.title) == ["Rename", "Pin", "Unpin", "Stop turn", "Archive", "Unarchive", "Delete…"])
        #expect(SessionOffer.delete(blocked: true).title == "Delete… (stop first)")
        #expect(SessionOffer.delete(blocked: true).isBlocked)
        #expect(!SessionOffer.delete(blocked: false).isBlocked)
        #expect(!SessionOffer.stop.isBlocked)
    }
}

@Suite struct TheWordForOnePutAway {
    @Test func itNamesTheSession() {
        #expect(SessionList.archivedWord(s(title: "The plan")) == "Archived The plan")
        #expect(SessionList.archivedWord(s()) == "Archived New Claude session")
    }

    @Test func aLongNameIsCut() {
        let long = String(repeating: "x", count: 61)
        #expect(SessionList.archivedWord(s(title: long)) == "Archived " + String(repeating: "x", count: 59) + "…")
        let fits = String(repeating: "x", count: 60)
        #expect(SessionList.archivedWord(s(title: fits)) == "Archived " + fits)
    }

    @Test func theQuestionBeforeDeletingNamesItToo() {
        #expect(SessionList.deleteQuestion(s(title: "The plan")) == "Delete “The plan” from go-chamber?")
    }
}

@Suite struct ForkingASession {
    private func session(agent: AgentKind = .claude, nativeId: String? = "n1", folderGone: Bool? = nil)
        -> SessionSnapshot
    {
        SessionSnapshot(
            id: "a", agent: agent, cwd: "/p", nativeId: nativeId, status: .idle, title: "The plan",
            folderGone: folderGone)
    }

    private func cli(_ agent: AgentKind, found: Bool = true, forks: Bool = true, hint: String? = nil) -> CLIStatus {
        CLIStatus(
            agent: agent,
            capabilities: AgentCapabilities(
                steer: true, images: true, fork: forks, subagents: true, permissionModes: true,
                approvalReviewer: false, login: false, quotas: false, historyImport: false),
            found: found, hint: hint)
    }

    /// A fork starts from what the agent keeps of the session, in the
    /// session's folder.
    @Test func itNeedsTheAgentsOwnSessionAndTheFolder() {
        #expect(SessionList.canFork(session()))
        #expect(!SessionList.canFork(session(nativeId: nil)))
        #expect(!SessionList.canFork(session(nativeId: "")))
        #expect(!SessionList.canFork(session(folderGone: true)))
    }

    @Test func theQuestionStartsWithTheSessionsOwnAgent() {
        let form = ForkForm(session: session(agent: .codex), agents: [cli(.claude), cli(.codex)])
        #expect(form.picked == .codex)
        #expect(form.choices.map(\.agent) == [.claude, .codex])
        #expect(form.choices.map(\.name) == ["Claude", "Codex"])
        // Its own agent forks by itself: the server is told no agent.
        #expect(form.sends == nil)
        #expect(form.note == nil)
        #expect(form.blocked == nil)
    }

    @Test func anotherAgentIsSentAndGetsTheTranscript() {
        var form = ForkForm(session: session(), agents: [cli(.claude), cli(.codex)])
        form.picked = .codex
        #expect(form.sends == .codex)
        #expect(form.note == "The new agent will receive a transcript file to continue from.")
        #expect(form.blocked == nil)
    }

    @Test func anAgentWhoseCLIIsNotThereCannotTakeIt() {
        var form = ForkForm(
            session: session(), agents: [cli(.claude), cli(.opencode, found: false, hint: "brew install opencode")])
        form.picked = .opencode
        #expect(form.blocked == "The OpenCode CLI is not installed: brew install opencode")
        #expect(form.choices.last?.missing == form.blocked)
    }

    @Test func anAgentThatCannotForkItsOwnSessionsSaysSo() {
        var form = ForkForm(session: session(agent: .opencode), agents: [cli(.claude), cli(.opencode, forks: false)])
        #expect(form.blocked == "OpenCode cannot fork a session of its own: pick another agent")
        // Another agent takes a transcript, which any session has.
        form.picked = .claude
        #expect(form.blocked == nil)
        // And one that cannot fork can still take another's.
        var other = ForkForm(session: session(), agents: [cli(.claude), cli(.opencode, forks: false)])
        other.picked = .opencode
        #expect(other.blocked == nil)
    }

    /// The server did not say what it has: every known agent is on offer,
    /// and the server says why not when asked.
    @Test func beforeTheServerSaidWhatItHasNothingIsRuledOut() {
        let form = ForkForm(session: session())
        #expect(form.choices.map(\.agent) == [.claude, .codex, .opencode, .native])
        #expect(form.blocked == nil)
    }
}
