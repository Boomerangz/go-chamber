import ChamberCore
import ChamberWire
import Foundation
import Testing

@testable import ChamberVM

/// Answers the list's housekeeping as the server would, or refuses.
@MainActor
final class ScriptedKeeper: SessionKeeper {
    enum Call: Equatable {
        case rename(SessionID, String)
        case pin(SessionID, Bool)
        case archive(SessionID)
        case unarchive(SessionID)
        case delete(SessionID)
        case stop(SessionID)
        case fork(SessionID, AgentKind?)
    }

    private(set) var calls: [Call] = []
    /// What the server knows of the sessions it is asked about.
    var known: [SessionID: SessionSnapshot] = [:]
    /// Refuses every call with these words.
    var refusal: String?
    /// Holds the next answer until the test lets it go.
    var holdNext = false
    private var held: CheckedContinuation<Void, Never>?

    func release() {
        held?.resume()
        held = nil
    }

    private func answer(_ call: Call, _ change: (inout SessionSnapshot) -> Void = { _ in }) async throws
        -> SessionSnapshot
    {
        calls.append(call)
        if holdNext {
            holdNext = false
            await withCheckedContinuation { held = $0 }
        }
        if let refusal { throw FakeServer.Failure(text: refusal) }
        let id: SessionID =
            switch call {
            case .rename(let id, _), .pin(let id, _), .archive(let id), .unarchive(let id), .delete(let id),
                .stop(let id), .fork(let id, _):
                id
            }
        var session = known[id] ?? SessionSnapshot(id: id, agent: .claude, cwd: "/p/alpha", status: .idle)
        change(&session)
        known[id] = session
        return session
    }

    func rename(_ session: SessionID, to title: String) async throws -> SessionSnapshot {
        try await answer(.rename(session, title)) { $0.title = title.isEmpty ? nil : title }
    }

    func setPinned(_ on: Bool, of session: SessionID) async throws -> SessionSnapshot {
        try await answer(.pin(session, on)) {
            $0.pinned = on ? true : nil
            $0.pinRevision = ($0.pinRevision ?? 0) + 1
        }
    }

    func archive(_ session: SessionID) async throws -> SessionSnapshot {
        try await answer(.archive(session)) { $0.archivedAt = Date(timeIntervalSince1970: 1_800_000_000) }
    }

    func unarchive(_ session: SessionID) async throws -> SessionSnapshot {
        try await answer(.unarchive(session)) { $0.archivedAt = nil }
    }

    func delete(_ session: SessionID) async throws {
        _ = try await answer(.delete(session))
    }

    func interrupt(_ session: SessionID) async throws {
        _ = try await answer(.stop(session))
    }

    func fork(_ session: SessionID, as agent: AgentKind?) async throws -> SessionSnapshot {
        let source = try await answer(.fork(session, agent))
        var fork = source
        fork.id = session + "-fork"
        fork.forkOf = session
        fork.agent = agent ?? source.agent
        fork.title = (source.title ?? "Session") + " (fork)"
        known[fork.id] = fork
        return fork
    }
}

@MainActor
private struct Shelf {
    let bench = Bench()
    let keeper = ScriptedKeeper()
    let sleep = ManualSleep()
    let gone = Gone()
    let model: KeepingModel

    @MainActor final class Gone {
        var ids: [SessionID] = []
        var forks: [SessionSnapshot] = []
    }

    init(_ listed: [SessionSnapshot]) async throws {
        let sleep = sleep
        let gone = gone
        bench.server.listed = listed
        for session in listed { keeper.known[session.id] = session }
        model = KeepingModel(
            keeper: keeper, sidebar: bench.model, sleep: { await sleep.sleep($0) }, gone: { gone.ids.append($0) })
        model.forked = { gone.forks.append($0) }
        try await eventually("a connection") { bench.events.connections == 1 }
        bench.events.hello()
        try await eventually("the list") { bench.model.isLoaded }
    }

    func stop() { bench.stop() }

    func title(_ id: SessionID) -> String? { bench.model.session(id)?.title }
}

private func s(
    _ id: String, status: SessionStatus = .idle, title: String? = nil, parentId: String? = nil,
    nativeId: String? = nil
) -> SessionSnapshot {
    SessionSnapshot(
        id: id, agent: .claude, cwd: "/p/alpha", nativeId: nativeId, parentId: parentId, status: status,
        title: title)
}

private func has(_ agent: AgentKind, found: Bool = true, forks: Bool = true) -> CLIStatus {
    CLIStatus(
        agent: agent,
        capabilities: AgentCapabilities(
            steer: true, images: true, fork: forks, subagents: true, permissionModes: true, approvalReviewer: false,
            login: false, quotas: false, historyImport: false),
        found: found)
}

@MainActor @Suite struct NamingASession {
    @Test func theFieldStartsWithTheNameItHas() async throws {
        let shelf = try await Shelf([s("a", title: "Old name"), s("b")])
        defer { shelf.stop() }
        shelf.model.beginRename("a")
        #expect(shelf.model.renaming == "a")
        #expect(shelf.model.name == "Old name")
        // One with no name of its own starts empty: what the list shows
        // for it is not its name.
        shelf.model.beginRename("b")
        #expect(shelf.model.renaming == "b")
        #expect(shelf.model.name == "")
    }

    @Test func aNewNameIsSentTrimmedAndShownAtOnce() async throws {
        let shelf = try await Shelf([s("a", title: "Old name")])
        defer { shelf.stop() }
        shelf.model.beginRename("a")
        shelf.model.name = "  New name \n"
        shelf.model.commitRename()
        #expect(shelf.model.renaming == nil)
        try await eventually("the answer") { shelf.title("a") == "New name" }
        #expect(shelf.keeper.calls == [.rename("a", "New name")])
        #expect(shelf.model.word == nil)
    }

    @Test func theSameNameIsNotSent() async throws {
        let shelf = try await Shelf([s("a", title: "Old name")])
        defer { shelf.stop() }
        shelf.model.beginRename("a")
        shelf.model.name = " Old name "
        shelf.model.commitRename()
        #expect(shelf.model.renaming == nil)
        for _ in 0..<50 { await Task.yield() }
        #expect(shelf.keeper.calls.isEmpty)
    }

    @Test func anEmptiedNameIsTakenAway() async throws {
        let shelf = try await Shelf([s("a", title: "Old name")])
        defer { shelf.stop() }
        shelf.model.beginRename("a")
        shelf.model.name = "  "
        shelf.model.commitRename()
        try await eventually("the answer") { shelf.title("a") == nil }
        #expect(shelf.keeper.calls == [.rename("a", "")])
    }

    @Test func givingUpSendsNothing() async throws {
        let shelf = try await Shelf([s("a", title: "Old name")])
        defer { shelf.stop() }
        shelf.model.beginRename("a")
        shelf.model.name = "Half typed"
        shelf.model.cancelRename()
        #expect(shelf.model.renaming == nil)
        shelf.model.commitRename()
        for _ in 0..<50 { await Task.yield() }
        #expect(shelf.keeper.calls.isEmpty)
    }

    @Test func aSessionTheListDoesNotKnowIsNotNamed() async throws {
        let shelf = try await Shelf([s("a")])
        defer { shelf.stop() }
        shelf.model.beginRename("nobody")
        #expect(shelf.model.renaming == nil)
    }

    @Test func aRefusedNameSaysWhy() async throws {
        let shelf = try await Shelf([s("a", title: "Old name")])
        defer { shelf.stop() }
        shelf.keeper.refusal = "title is too long"
        shelf.model.beginRename("a")
        shelf.model.name = "Longer"
        shelf.model.commitRename()
        try await eventually("the refusal") { shelf.model.word != nil }
        #expect(
            shelf.model.word
                == KeepingModel.Word(text: "Couldn't rename the session: title is too long", failed: true))
        #expect(shelf.title("a") == "Old name")
        // Said until the owner puts it away: it does not go by itself.
        #expect(shelf.sleep.asked.isEmpty)
        shelf.model.dismiss()
        #expect(shelf.model.word == nil)
    }
}

@MainActor @Suite struct PinningASession {
    @Test func aPinGoesToTheServerAndTheListFollows() async throws {
        let shelf = try await Shelf([s("a"), s("b")])
        defer { shelf.stop() }
        shelf.model.pin("a", true)
        try await eventually("pinned") { shelf.bench.model.sidebar.pinned.map(\.session.id) == ["a"] }
        shelf.model.pin("a", false)
        try await eventually("let go") { shelf.bench.model.sidebar.pinned.isEmpty }
        #expect(shelf.keeper.calls == [.pin("a", true), .pin("a", false)])
    }

    @Test func aRefusedPinSaysWhy() async throws {
        let shelf = try await Shelf([s("a")])
        defer { shelf.stop() }
        shelf.keeper.refusal = "no such session"
        shelf.model.pin("a", true)
        try await eventually("the refusal") { shelf.model.word != nil }
        #expect(shelf.model.word?.text == "Couldn't pin the session: no such session")
        shelf.model.dismiss()
        shelf.model.pin("a", false)
        try await eventually("the refusal") { shelf.model.word != nil }
        #expect(shelf.model.word?.text == "Couldn't unpin the session: no such session")
    }

    @Test func aSecondPressWhileTheFirstIsOnItsWayIsNotSent() async throws {
        let shelf = try await Shelf([s("a"), s("b")])
        defer { shelf.stop() }
        shelf.keeper.holdNext = true
        shelf.model.pin("a", true)
        try await eventually("asked") { shelf.keeper.calls.count == 1 }
        #expect(shelf.model.busy == ["a"])
        shelf.model.pin("a", true)
        shelf.model.archive("a")
        // Another session is not held up by it.
        shelf.model.pin("b", true)
        try await eventually("the other one") { shelf.keeper.calls.count == 2 }
        #expect(shelf.keeper.calls == [.pin("a", true), .pin("b", true)])
        shelf.keeper.release()
        try await eventually("free") { shelf.model.busy.isEmpty }
    }
}

@MainActor @Suite struct PuttingASessionAway {
    @Test func itLeavesTheListAndTheListOffersItBack() async throws {
        let shelf = try await Shelf([s("a", title: "The plan"), s("b")])
        defer { shelf.stop() }
        shelf.model.archive("a")
        try await eventually("put away") { shelf.bench.model.archived.map(\.session.id) == ["a"] }
        #expect(shelf.model.word == KeepingModel.Word(text: "Archived The plan", undo: "a"))

        shelf.model.undo()
        try await eventually("back") { shelf.bench.model.archived.isEmpty }
        #expect(shelf.model.word == nil)
        #expect(shelf.keeper.calls == [.archive("a"), .unarchive("a")])
    }

    @Test func theOfferGoesAfterAWhile() async throws {
        let shelf = try await Shelf([s("a")])
        defer { shelf.stop() }
        shelf.model.archive("a")
        try await eventually("the word") { shelf.model.word != nil }
        try await eventually("it waits") { shelf.sleep.asked == [KeepingModel.wordStays] }
        shelf.sleep.wake()
        try await eventually("gone") { shelf.model.word == nil }
        // With nothing offered, there is nothing to undo.
        shelf.model.undo()
        for _ in 0..<50 { await Task.yield() }
        #expect(shelf.keeper.calls == [.archive("a")])
    }

    @Test func aLaterWordIsNotTakenAwayByAnEarlierOnesTime() async throws {
        let shelf = try await Shelf([s("a"), s("b", title: "Second")])
        defer { shelf.stop() }
        shelf.model.archive("a")
        try await eventually("the first word") { shelf.model.word?.undo == "a" }
        shelf.model.archive("b")
        try await eventually("the second word") { shelf.model.word?.undo == "b" }
        try await eventually("both wait") { shelf.sleep.asked.count == 2 }
        // Both sleeps end; only the second word's own may take it.
        shelf.keeper.refusal = "no such session"
        shelf.model.pin("b", true)
        try await eventually("a refusal in its place") { shelf.model.word?.failed == true }
        shelf.sleep.wake()
        for _ in 0..<50 { await Task.yield() }
        #expect(shelf.model.word?.failed == true)
    }

    @Test func broughtBackFromWhereItLiesTheOfferGoesToo() async throws {
        let shelf = try await Shelf([s("a")])
        defer { shelf.stop() }
        shelf.model.archive("a")
        try await eventually("the word") { shelf.model.word != nil }
        shelf.model.unarchive("a")
        try await eventually("back") { shelf.bench.model.archived.isEmpty }
        #expect(shelf.model.word == nil)
    }

    @Test func aRefusalSaysWhyAndWhichWay() async throws {
        let shelf = try await Shelf([s("a")])
        defer { shelf.stop() }
        shelf.keeper.refusal = "database is locked"
        shelf.model.archive("a")
        try await eventually("the refusal") { shelf.model.word != nil }
        #expect(
            shelf.model.word
                == KeepingModel.Word(text: "Couldn't archive the session: database is locked", failed: true))
        shelf.model.unarchive("a")
        try await eventually("the refusal") {
            shelf.model.word?.text == "Couldn't unarchive the session: database is locked"
        }
    }
}

@MainActor @Suite struct DeletingASession {
    @Test func itIsAskedFirst() async throws {
        let shelf = try await Shelf([s("a", title: "The plan")])
        defer { shelf.stop() }
        shelf.model.askDelete("a")
        #expect(shelf.model.doomed?.id == "a")
        shelf.model.keep()
        #expect(shelf.model.doomed == nil)
        shelf.model.delete()
        for _ in 0..<50 { await Task.yield() }
        #expect(shelf.keeper.calls.isEmpty)
        #expect(shelf.bench.model.session("a") != nil)
    }

    @Test func oneTheListDoesNotKnowIsNotAskedAbout() async throws {
        let shelf = try await Shelf([s("a")])
        defer { shelf.stop() }
        shelf.model.askDelete("nobody")
        #expect(shelf.model.doomed == nil)
    }

    @Test func deletedItLeavesTheListWithItsSubagentsAndTheWindowIsTold() async throws {
        let shelf = try await Shelf([s("a"), s("kid", parentId: "a"), s("b")])
        defer { shelf.stop() }
        shelf.model.askDelete("a")
        shelf.model.delete()
        #expect(shelf.model.doomed == nil)
        try await eventually("gone") { shelf.bench.model.listed.map(\.id) == ["b"] }
        #expect(shelf.keeper.calls == [.delete("a")])
        #expect(shelf.gone.ids == ["a"])
        #expect(shelf.model.word == nil)
    }

    @Test func aRefusalLeavesItAndSaysWhy() async throws {
        let shelf = try await Shelf([s("a", status: .running)])
        defer { shelf.stop() }
        shelf.keeper.refusal = "session is busy"
        shelf.model.askDelete("a")
        shelf.model.delete()
        try await eventually("the refusal") { shelf.model.word != nil }
        #expect(
            shelf.model.word == KeepingModel.Word(text: "Couldn't delete the session: session is busy", failed: true))
        #expect(shelf.bench.model.session("a") != nil)
        #expect(shelf.gone.ids.isEmpty)
    }
}

@MainActor @Suite struct StoppingATurnFromTheList {
    @Test func theTurnIsStopped() async throws {
        let shelf = try await Shelf([s("a", status: .running)])
        defer { shelf.stop() }
        shelf.model.stop("a")
        try await eventually("asked") { shelf.keeper.calls == [.stop("a")] }
        try await eventually("free") { shelf.model.busy.isEmpty }
        #expect(shelf.model.word == nil)
    }

    @Test func aRefusalSaysWhy() async throws {
        let shelf = try await Shelf([s("a", status: .running)])
        defer { shelf.stop() }
        shelf.keeper.refusal = "no agent"
        shelf.model.stop("a")
        try await eventually("the refusal") { shelf.model.word != nil }
        #expect(shelf.model.word?.text == "Couldn't stop the turn: no agent")
    }
}

@MainActor @Suite struct ChoosingFromAMenu {
    @Test func everyOfferDoesItsThing() async throws {
        let shelf = try await Shelf([s("a", title: "The plan")])
        defer { shelf.stop() }
        shelf.model.choose(.rename, for: "a")
        #expect(shelf.model.renaming == "a")
        shelf.model.cancelRename()
        shelf.model.choose(.delete(blocked: false), for: "a")
        #expect(shelf.model.doomed?.id == "a")
        shelf.model.keep()
        // One that is blocked is shown and does nothing.
        shelf.model.choose(.delete(blocked: true), for: "a")
        #expect(shelf.model.doomed == nil)

        let offers: [SessionOffer] = [.pin, .unpin, .stop, .archive, .unarchive]
        for offer in offers {
            shelf.model.choose(offer, for: "a")
            try await eventually("\(offer)") { shelf.model.busy.isEmpty && shelf.keeper.calls.last != nil }
        }
        #expect(
            shelf.keeper.calls == [.pin("a", true), .pin("a", false), .stop("a"), .archive("a"), .unarchive("a")])
    }
}

@MainActor @Suite struct ASessionThatWentWhileItWasBeingKept {
    @Test func whatWasAskedAboutItIsDropped() async throws {
        let shelf = try await Shelf([s("a"), s("b")])
        defer { shelf.stop() }
        shelf.model.archive("a")
        try await eventually("the word") { shelf.model.word?.undo == "a" }
        shelf.model.beginRename("a")
        shelf.model.askDelete("a")
        shelf.model.forget("b")
        #expect(shelf.model.renaming == "a")
        #expect(shelf.model.doomed?.id == "a")
        #expect(shelf.model.word != nil)
        shelf.model.forget("a")
        #expect(shelf.model.renaming == nil)
        #expect(shelf.model.doomed == nil)
        #expect(shelf.model.word == nil)
    }
}

@MainActor @Suite struct AWindowThatKeepsNothing {
    @Test func saysSo() async throws {
        let bench = Bench()
        defer { bench.stop() }
        bench.server.listed = [s("a")]
        let model = KeepingModel(keeper: NoKeeper(), sidebar: bench.model)
        try await eventually("a connection") { bench.events.connections == 1 }
        bench.events.hello()
        try await eventually("the list") { bench.model.isLoaded }
        let keeper = NoKeeper()
        await #expect(throws: KeepingUnavailable.self) { _ = try await keeper.rename("a", to: "x") }
        await #expect(throws: KeepingUnavailable.self) { _ = try await keeper.setPinned(true, of: "a") }
        await #expect(throws: KeepingUnavailable.self) { _ = try await keeper.archive("a") }
        await #expect(throws: KeepingUnavailable.self) { _ = try await keeper.unarchive("a") }
        await #expect(throws: KeepingUnavailable.self) { try await keeper.delete("a") }
        await #expect(throws: KeepingUnavailable.self) { try await keeper.interrupt("a") }
        model.pin("a", true)
        try await eventually("the refusal") { model.word != nil }
        #expect(model.word?.text == "Couldn't pin the session: this window changes no sessions")
    }
}

@MainActor @Suite struct NamingASessionFromItsHeading {
    @Test func theNameIsTypedWhereItWasAskedFor() async throws {
        let shelf = try await Shelf([s("a", title: "Old name")])
        defer { shelf.stop() }
        shelf.model.beginRename("a", in: .heading)
        #expect(shelf.model.isNaming("a", in: .heading))
        // The row of the list keeps its title meanwhile.
        #expect(!shelf.model.isNaming("a", in: .list))
        shelf.model.name = "New name"
        shelf.model.commitRename()
        #expect(!shelf.model.isNaming("a", in: .heading))
        try await eventually("named") { shelf.title("a") == "New name" }
        // Asked for from the list, it is typed in the list.
        shelf.model.beginRename("a")
        #expect(shelf.model.isNaming("a", in: .list))
        #expect(!shelf.model.isNaming("a", in: .heading))
    }
}

@MainActor @Suite struct ForkingFromTheHeading {
    @Test func theQuestionIsAskedWithTheAgentsTheWindowKnows() async throws {
        let shelf = try await Shelf([s("a", title: "The plan", nativeId: "n1"), s("b")])
        defer { shelf.stop() }
        shelf.model.agents = { [has(.claude), has(.codex)] }
        shelf.model.askFork("a")
        let form = try #require(shelf.model.forkForm)
        #expect(form.session.id == "a")
        #expect(form.choices.map(\.agent) == [.claude, .codex])
        shelf.model.cancelFork()
        #expect(shelf.model.forkForm == nil)
        // A session the agent keeps nothing of has nothing to fork from.
        shelf.model.askFork("b")
        #expect(shelf.model.forkForm == nil)
        shelf.model.askFork("nobody")
        #expect(shelf.model.forkForm == nil)
    }

    @Test func theForkIsMadeListedAndHandedOver() async throws {
        let shelf = try await Shelf([s("a", title: "The plan", nativeId: "n1")])
        defer { shelf.stop() }
        shelf.keeper.holdNext = true
        shelf.model.askFork("a")
        shelf.model.fork()
        #expect(shelf.model.forkForm == nil)
        #expect(shelf.model.forking == "a")
        try await eventually("asked") { shelf.keeper.calls == [.fork("a", nil)] }
        // One fork at a time: asking again waits for this one.
        shelf.model.askFork("a")
        #expect(shelf.model.forkForm == nil)
        shelf.keeper.release()
        try await eventually("forked") { shelf.model.forking == nil }
        #expect(shelf.bench.model.session("a-fork")?.forkOf == "a")
        #expect(shelf.gone.forks.map(\.id) == ["a-fork"])
        #expect(shelf.model.word == nil)
    }

    @Test func anotherAgentPickedIsTheOneSent() async throws {
        let shelf = try await Shelf([s("a", nativeId: "n1")])
        defer { shelf.stop() }
        shelf.model.agents = { [has(.claude), has(.codex)] }
        shelf.model.askFork("a")
        shelf.model.pickFork(.codex)
        #expect(shelf.model.forkForm?.picked == .codex)
        shelf.model.fork()
        try await eventually("forked") { shelf.gone.forks.count == 1 }
        #expect(shelf.keeper.calls == [.fork("a", .codex)])
        #expect(shelf.gone.forks.first?.agent == .codex)
    }

    @Test func aForkThatCannotBeMadeIsNotAskedFor() async throws {
        let shelf = try await Shelf([s("a", nativeId: "n1")])
        defer { shelf.stop() }
        shelf.model.agents = { [has(.claude, forks: false), has(.codex)] }
        shelf.model.askFork("a")
        #expect(shelf.model.forkForm?.blocked != nil)
        shelf.model.fork()
        for _ in 0..<50 { await Task.yield() }
        #expect(shelf.keeper.calls.isEmpty)
        // The question stays, for another agent to be picked.
        #expect(shelf.model.forkForm != nil)
        // With nothing asked there is nothing to make.
        shelf.model.cancelFork()
        shelf.model.fork()
        for _ in 0..<50 { await Task.yield() }
        #expect(shelf.keeper.calls.isEmpty)
    }

    @Test func aRefusedForkIsSaid() async throws {
        let shelf = try await Shelf([s("a", nativeId: "n1")])
        defer { shelf.stop() }
        shelf.keeper.refusal = "the agent has no such session"
        shelf.model.askFork("a")
        shelf.model.fork()
        try await eventually("said") { shelf.model.word != nil }
        #expect(
            shelf.model.word
                == .init(text: "Couldn't fork the session: the agent has no such session", failed: true))
        #expect(shelf.model.forking == nil)
        #expect(shelf.gone.forks.isEmpty)
    }

    @Test func aSessionThatWentTakesItsQuestionAlong() async throws {
        let shelf = try await Shelf([s("a", nativeId: "n1")])
        defer { shelf.stop() }
        shelf.model.askFork("a")
        shelf.model.forget("a")
        #expect(shelf.model.forkForm == nil)
    }

    @Test func aWindowThatKeepsNothingForksNothing() async {
        await #expect(throws: KeepingUnavailable.self) { _ = try await NoKeeper().fork("a", as: nil) }
    }
}
