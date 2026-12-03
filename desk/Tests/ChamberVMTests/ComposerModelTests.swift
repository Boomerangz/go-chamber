import ChamberCore
import ChamberWire
import Foundation
import Testing

@testable import ChamberVM

// MARK: - Fakes

/// A server whose every answer to the owner's word waits for the test.
@MainActor
final class ScriptedActions: SessionActions {
    enum Call: Equatable {
        case send(String, [String])
        case steer(String)
        case interrupt
        case resume
    }

    struct Refusal: Error, CustomStringConvertible {
        var description: String
    }

    private(set) var calls: [Call] = []
    private var waiting: [CheckedContinuation<Void, any Error>] = []

    func send(_ text: String, images: [String], to session: SessionID) async throws {
        try await asked(.send(text, images))
    }

    func steer(_ text: String, in session: SessionID) async throws {
        try await asked(.steer(text))
    }

    func interrupt(_ session: SessionID) async throws {
        try await asked(.interrupt)
    }

    func resume(_ session: SessionID) async throws {
        try await asked(.resume)
    }

    private func asked(_ call: Call) async throws {
        calls.append(call)
        try await withCheckedThrowingContinuation { waiting.append($0) }
    }

    /// The calls not answered yet.
    var pending: Int { waiting.count }

    func accept() {
        waiting.removeFirst().resume()
    }

    func refuse(_ reason: String = "turn already running") {
        waiting.removeFirst().resume(throwing: Refusal(description: reason))
    }
}

/// Drafts kept in memory.
@MainActor
final class Drafts: DraftKeeper {
    var kept: [SessionID: String] = [:]

    func draft(of session: SessionID) -> String { kept[session] ?? "" }

    func keep(_ draft: String, of session: SessionID) {
        kept[session] = draft.isEmpty ? nil : draft
    }
}

@MainActor
struct Counter {
    let actions = ScriptedActions()
    let drafts = Drafts()
    let completions = ScriptedCompletions()
    let sleep = ManualSleep()
    let model: ComposerModel

    init(draft: String = "", status: SessionStatus = .idle, online: Bool = true) {
        let sleep = sleep
        if !draft.isEmpty { drafts.kept["s1"] = draft }
        model = ComposerModel(session: "s1", actions: actions, drafts: drafts, completions: completions) {
            await sleep.sleep($0)
        }
        model.status = status
        model.online = online
    }

    /// Types and sends, and waits until the server is asked.
    func say(_ text: String, after: ItemID? = nil) async throws {
        let asked = actions.calls.count
        model.text = text
        model.submit(after: after)
        try await eventually("\(text) goes out") { actions.calls.count > asked }
    }

    /// Answers the call that waits and lets the model take the answer.
    func accept() async throws {
        let sending = model.outbox.inFlight != nil
        actions.accept()
        if sending { try await eventually("the answer is taken") { model.outbox.inFlight == nil } }
    }
}

// MARK: - Sending

@MainActor @Suite struct SendingMessages {
    @Test func whatIsTypedGoesOutAndTheFieldEmpties() async throws {
        let counter = Counter()
        try await counter.say("  hello \n", after: "u1")
        #expect(counter.actions.calls == [.send("hello", [])])
        #expect(counter.model.text == "")
        #expect(counter.model.outbox.entries.map(\.state) == [.sending])
        #expect(counter.model.outbox.entries.first?.after == "u1")
        #expect(counter.model.sendLabel == "Sending…")
        try await counter.accept()
        #expect(counter.model.outbox.entries.map(\.state) == [.sent])
        #expect(counter.model.failure == nil)
    }

    @Test func nothingToSayIsNotSent() async throws {
        let counter = Counter()
        counter.model.text = " \n "
        #expect(!counter.model.canSubmit)
        counter.model.submit(after: nil)
        #expect(counter.model.outbox.entries.isEmpty)
        #expect(counter.actions.calls.isEmpty)
        // What was typed stays: it is not a message, but it is the owner's.
        #expect(counter.model.text == " \n ")
    }

    @Test func aRunningTurnIsSteered() async throws {
        let counter = Counter(status: .running)
        #expect(counter.model.isBusy)
        #expect(counter.model.sendLabel == "Steer")
        #expect(counter.model.placeholder == Composer.placeholder(busy: true))
        try await counter.say("first the tests")
        #expect(counter.actions.calls == [.steer("first the tests")])
        #expect(counter.model.sendLabel == "Steering…")
        try await counter.accept()
        #expect(counter.model.outbox.entries.map(\.steer) == [true])
    }

    @Test func theNextMessageWaitsForTheAnswerToTheFirst() async throws {
        let counter = Counter()
        try await counter.say("one")
        counter.model.text = "two"
        counter.model.submit(after: nil)
        #expect(counter.actions.calls == [.send("one", [])])
        #expect(counter.model.outbox.entries.map(\.state) == [.sending, .queued])
        counter.actions.accept()
        // The first one started a turn, though nothing says so yet: the
        // second goes to that turn.
        try await eventually("the second goes out") { counter.actions.calls.count == 2 }
        #expect(counter.actions.calls.last == .steer("two"))
    }

    @Test func anAcceptedMessageCountsAsATurnUntilTheTurnShows() async throws {
        let counter = Counter()
        try await counter.say("one")
        #expect(!counter.model.isBusy)
        try await counter.accept()
        #expect(counter.model.isBusy)
        counter.model.status = .running
        counter.model.turnMoved()
        #expect(counter.model.isBusy)
        counter.model.status = .idle
        counter.model.turnMoved()
        #expect(!counter.model.isBusy)
    }

    @Test func aTurnThatNeverShowsIsNotWaitedForLong() async throws {
        let counter = Counter()
        try await counter.say("one")
        try await counter.accept()
        try await eventually("the hold begins") { counter.sleep.asked.contains(ComposerModel.starting) }
        counter.sleep.wake()
        try await eventually("the hold ends") { !counter.model.isBusy }
        try await counter.say("two")
        #expect(counter.actions.calls.last == .send("two", []))
    }

    @Test func aTurnThatCameAndWentBeforeTheAnswerIsNotWaitedFor() async throws {
        let counter = Counter()
        try await counter.say("one")
        counter.model.status = .running
        counter.model.turnMoved()
        counter.model.status = .idle
        counter.model.turnMoved()
        try await counter.accept()
        #expect(!counter.model.isBusy)
    }

    @Test func whileTheServerIsAwayAMessageWaits() async throws {
        let counter = Counter(online: false)
        counter.model.text = "later"
        counter.model.submit(after: nil)
        await Task.yield()
        #expect(counter.actions.calls.isEmpty)
        #expect(counter.model.outbox.entries.map(\.state) == [.queued])
        #expect(counter.model.text == "")
        counter.model.online = true
        try await eventually("it goes out") { counter.actions.calls == [.send("later", [])] }
    }

    @Test func whetherToSteerIsDecidedWhenItGoesOut() async throws {
        let counter = Counter(online: false)
        counter.model.text = "later"
        counter.model.submit(after: nil)
        counter.model.status = .running
        counter.model.online = true
        try await eventually("it goes out") { counter.actions.calls == [.steer("later")] }
    }

    @Test func aRefusedMessageComesBackToTheField() async throws {
        let counter = Counter()
        try await counter.say("one")
        counter.model.text = " two "
        counter.model.submit(after: nil)
        counter.model.text = "three"
        counter.actions.refuse("turn already running")
        try await eventually("the refusal is taken") { counter.model.failure != nil }
        #expect(counter.model.failure == "Couldn't send the message: turn already running")
        #expect(counter.model.text == "one\n\n two \n\nthree")
        #expect(counter.model.outbox.entries.isEmpty)
        #expect(counter.actions.calls.count == 1)
        // The next try starts clean.
        try await counter.say(counter.model.text)
        #expect(counter.model.failure == nil)
    }

    @Test func aDeliveredMessageIsForgottenWhenItsEchoNeverComes() async throws {
        let counter = Counter(status: .running)
        try await counter.say("one")
        try await counter.accept()
        try await eventually("the wait for its echo begins") { counter.sleep.asked == [ComposerModel.echo] }
        counter.sleep.wake()
        try await eventually("it is forgotten") { counter.model.outbox.entries.isEmpty }
    }
}

// MARK: - Drafts

@MainActor @Suite struct KeepingDrafts {
    @Test func whatWasTypedLastTimeIsThere() {
        let counter = Counter(draft: "half a thought")
        #expect(counter.model.text == "half a thought")
        #expect(counter.model.canSubmit)
    }

    @Test func everyChangeIsKeptAndSendingClearsIt() async throws {
        let counter = Counter()
        counter.model.text = "half"
        #expect(counter.drafts.kept == ["s1": "half"])
        try await counter.say("half a thought")
        #expect(counter.drafts.kept.isEmpty)
    }

    @Test func whatComesBackIsKeptToo() async throws {
        let counter = Counter()
        try await counter.say("one")
        counter.actions.refuse()
        try await eventually("the refusal is taken") { counter.model.failure != nil }
        #expect(counter.drafts.kept == ["s1": "one"])
    }
}

// MARK: - Stopping and going on

@MainActor @Suite struct StoppingAndGoingOn {
    @Test func stoppingHoldsUntilTheTurnEnds() async throws {
        let counter = Counter(status: .running)
        counter.model.stop()
        #expect(counter.model.isStopping)
        try await eventually("the server is asked") { counter.actions.calls == [.interrupt] }
        // A second press while the first is on its way asks nothing.
        counter.model.stop()
        try await counter.accept()
        await Task.yield()
        #expect(counter.model.isStopping)
        #expect(counter.actions.calls == [.interrupt])
        counter.model.status = .idle
        counter.model.turnMoved()
        #expect(!counter.model.isStopping)
    }

    @Test func aStopThatChangesNothingIsNotHeldLong() async throws {
        let counter = Counter(status: .running)
        counter.model.stop()
        try await eventually("the hold begins") { counter.sleep.asked == [ComposerModel.holding] }
        counter.sleep.wake()
        try await eventually("the hold ends") { !counter.model.isStopping }
    }

    @Test func aRefusedStopSaysWhy() async throws {
        let counter = Counter(status: .running)
        counter.model.stop()
        try await eventually("the server is asked") { counter.actions.pending == 1 }
        counter.actions.refuse("no route")
        try await eventually("the refusal is taken") { !counter.model.isStopping }
        #expect(counter.model.failure == "Couldn't stop the turn: no route")
    }

    @Test func goingOnHoldsUntilTheTurnStarts() async throws {
        let counter = Counter(status: .interrupted)
        #expect(counter.model.canContinue)
        counter.model.resume()
        #expect(counter.model.isContinuing)
        try await eventually("the server is asked") { counter.actions.calls == [.resume] }
        counter.model.resume()
        try await counter.accept()
        await Task.yield()
        #expect(counter.model.isContinuing)
        #expect(counter.actions.calls == [.resume])
        counter.model.status = .running
        counter.model.turnMoved()
        #expect(!counter.model.isContinuing)
        #expect(!counter.model.canContinue)
    }

    @Test func aRefusedContinueSaysWhy() async throws {
        let counter = Counter(status: .interrupted)
        counter.model.resume()
        try await eventually("the server is asked") { counter.actions.pending == 1 }
        counter.actions.refuse("nothing to continue")
        try await eventually("the refusal is taken") { !counter.model.isContinuing }
        #expect(counter.model.failure == "Couldn't continue: nothing to continue")
    }

    @Test func onlyAnInterruptedSessionGoesOn() {
        #expect(!Counter(status: .idle).model.canContinue)
        #expect(!Counter(status: .running).model.canContinue)
    }
}

@MainActor @Suite struct CompletingInTheComposer {
    /// Types as the field does: the text, then where the caret is.
    private func type(_ text: String, in counter: Counter) {
        counter.model.text = text
        counter.model.caret(at: text.utf16.count, in: text)
    }

    /// A composer with the files a mention found on offer.
    private func offered(_ text: String, _ paths: String...) async throws -> Counter {
        let counter = Counter()
        type(text, in: counter)
        try await eventually("the pause") { counter.sleep.asked.count == 1 }
        counter.sleep.wake()
        try await eventually("the lookup") { counter.completions.calls.count == 1 }
        counter.completions.found(paths[0], paths[1])
        try await eventually("the list") { counter.model.completion.isOpen }
        return counter
    }

    @Test func theListTakesTheKeysWhileItIsUp() async throws {
        let counter = try await offered("look at @s", "src/", "setup.sh")
        #expect(counter.model.steer(.down))
        #expect(counter.model.completion.active == 1)
        #expect(counter.model.steer(.up))
        #expect(counter.model.steer(.up))
        #expect(counter.model.completion.active == 1)
        // Return takes the choice instead of sending.
        #expect(counter.model.steer(.accept))
        #expect(counter.model.text == "look at @setup.sh ")
        #expect(counter.model.caretAsked == 18)
        #expect(counter.actions.calls.isEmpty)
        counter.model.caretPlaced()
        #expect(counter.model.caretAsked == nil)
        // With the list away the keys are the field's again.
        #expect(!counter.model.steer(.down))
        #expect(!counter.model.steer(.up))
        #expect(!counter.model.steer(.accept))
        #expect(!counter.model.steer(.dismiss))
    }

    @Test func returnWaitsForAListOnItsWay() async throws {
        let counter = Counter()
        type("/rev", in: counter)
        #expect(counter.model.completion.isSearching)
        #expect(counter.model.steer(.accept))
        #expect(counter.model.text == "/rev")
        // Up and down have nothing to walk yet.
        #expect(!counter.model.steer(.down))
        try await eventually("the commands are asked for") { counter.completions.calls == [.commands] }
        counter.completions.listed("init")
        try await eventually("nothing found") { counter.model.completion.note == "no matches" }
        // Nothing to take: Return sends what is typed.
        #expect(!counter.model.steer(.accept))
        // Escape puts the note away, and then is the field's.
        #expect(counter.model.steer(.dismiss))
        #expect(counter.model.completion.note == nil)
        #expect(!counter.model.steer(.dismiss))
    }

    @Test func anOptionPointedAtIsTaken() async throws {
        let counter = try await offered("@s", "src/", "setup.sh")
        counter.model.take(counter.model.completion.options[0])
        #expect(counter.model.text == "@src/")
        #expect(counter.model.caretAsked == 5)
        // A folder keeps its word open.
        #expect(counter.model.completion.token != nil)
    }

    @Test func aSentMessageAndALostKeyboardPutTheListAway() async throws {
        let counter = try await offered("@s", "src/", "setup.sh")
        counter.model.leftField()
        #expect(!counter.model.completion.isOpen)
        type("@s", in: counter)
        #expect(counter.model.completion.isOpen)
        counter.model.submit(after: nil)
        #expect(counter.model.text.isEmpty)
        #expect(counter.model.completion.token == nil)
    }

    @Test func aTurnThatMovedMakesTheCommandsBeAskedForAgain() async throws {
        let counter = Counter()
        type("/r", in: counter)
        try await eventually { counter.completions.calls.count == 1 }
        counter.completions.listed("review")
        try await eventually("the list") { counter.model.completion.isOpen }
        counter.model.turnMoved()
        type("/re", in: counter)
        try await eventually("asked again") { counter.completions.calls.count == 2 }
        counter.completions.listed("review")
        try await eventually("the list again") { !counter.model.completion.isStale }
    }
}
