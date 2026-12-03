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
        /// A picture of so many bytes.
        case attach(Int)
    }

    struct Refusal: Error, CustomStringConvertible {
        var description: String
    }

    private(set) var calls: [Call] = []
    private var waiting: [CheckedContinuation<Void, any Error>] = []
    private var uploaded = 0

    func attach(_ image: Data, to session: SessionID) async throws -> String {
        try await asked(.attach(image.count))
        uploaded += 1
        return "img\(uploaded).png"
    }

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

@MainActor @Suite struct AttachingPictures {
    private func picture(_ name: String, bytes: Int = 3) -> PickedFile {
        PickedFile(name: name, data: Data(repeating: 7, count: bytes), isImage: true)
    }

    /// A composer with pictures the server already has.
    private func holding(_ names: String..., status: SessionStatus = .idle) async throws -> Counter {
        let counter = Counter()
        counter.model.attach(names.map { picture($0) })
        for index in names.indices {
            try await eventually("upload \(index) is asked for") { counter.actions.pending == 1 }
            counter.actions.accept()
            try await eventually("upload \(index) is taken") {
                counter.model.attachments.pictures.count == index + 1
            }
        }
        counter.model.status = status
        return counter
    }

    @Test func picturesGoToTheServerOneAfterAnother() async throws {
        let counter = Counter()
        counter.model.text = "look"
        counter.model.attach([picture("one.png", bytes: 3), picture("two.png", bytes: 5)])
        #expect(counter.model.attachments.pending.map(\.name) == ["one.png", "two.png"])
        // A message sent now would go without them.
        #expect(!counter.model.canSubmit)
        #expect(counter.model.sendLabel == "Uploading…")
        counter.model.submit(after: nil)
        #expect(counter.model.outbox.entries.isEmpty)
        #expect(counter.model.text == "look")

        try await eventually("the first upload") { counter.actions.calls == [.attach(3)] }
        counter.actions.accept()
        try await eventually("the second upload") { counter.actions.calls == [.attach(3), .attach(5)] }
        #expect(counter.model.attachments.ids == ["img1.png"])
        counter.actions.accept()
        try await eventually("both are there") { !counter.model.attachments.isUploading }
        #expect(counter.model.attachments.ids == ["img1.png", "img2.png"])
        #expect(counter.model.canSubmit)
        #expect(counter.model.sendLabel == "Send")
    }

    @Test func aMessageCarriesItsPicturesAndTakesThemAlong() async throws {
        let counter = try await holding("one.png", "two.png")
        // Pictures alone are a message.
        #expect(counter.model.canSubmit)
        counter.model.text = "what is this?"
        counter.model.submit(after: nil)
        try await eventually("the message goes out") {
            counter.actions.calls.last == .send("what is this?", ["img1.png", "img2.png"])
        }
        // They stay in the tray until the server has the message.
        #expect(counter.model.attachments.ids == ["img1.png", "img2.png"])
        try await counter.accept()
        #expect(counter.model.attachments.isEmpty)
        #expect(counter.model.thumbnail(of: 1) == nil)
    }

    @Test func picturesAloneAreSentAsAMessage() async throws {
        let counter = try await holding("one.png")
        counter.model.submit(after: nil)
        try await eventually("the pictures go out") { counter.actions.calls.last == .send("", ["img1.png"]) }
        #expect(counter.model.outbox.entries.first?.shown == "[1 image]")
    }

    @Test func aRefusedMessageKeepsItsPictures() async throws {
        let counter = try await holding("one.png")
        counter.model.text = "look"
        counter.model.submit(after: nil)
        try await eventually("the message goes out") { counter.actions.pending == 1 }
        counter.actions.refuse("the agent is gone")
        try await eventually("the refusal") { counter.model.failure != nil }
        #expect(counter.model.text == "look")
        #expect(counter.model.attachments.ids == ["img1.png"])
    }

    @Test func aRunningTurnTakesWordsAndLeavesThePictures() async throws {
        let counter = try await holding("one.png", status: .running)
        // Nothing to say: the pictures wait for the next message.
        #expect(!counter.model.canSubmit)
        counter.model.text = "also this"
        #expect(counter.model.canSubmit)
        counter.model.submit(after: nil)
        try await eventually("the steer") { counter.actions.calls.last == .steer("also this") }
        try await counter.accept()
        #expect(counter.model.attachments.ids == ["img1.png"])

        // More pictures are not taken meanwhile, and the note says why.
        counter.model.attach([picture("two.png")])
        #expect(counter.model.attachments.pending.isEmpty)
        #expect(counter.model.attachments.failed.map(\.line) == ["images go with the next message"])
        #expect(counter.model.attachments.failed.map(\.retriable) == [false])
    }

    @Test func aMessageBehindAnotherGoesWithoutPictures() async throws {
        let counter = try await holding("one.png")
        counter.model.text = "first"
        counter.model.submit(after: nil)
        try await eventually("the first goes out") { counter.actions.calls.last == .send("first", ["img1.png"]) }
        // The second may well steer the turn the first starts.
        counter.model.attach([picture("two.png")])
        try await eventually("the upload waits its turn") { counter.model.attachments.pending.count == 1 }
        counter.model.text = "second"
        counter.model.submit(after: nil)
        #expect(counter.model.outbox.entries.map(\.images) == [["img1.png"], []])
    }

    @Test func whatIsNotAPictureIsRefusedAndAFailedUploadCanBeTriedAgain() async throws {
        let counter = Counter()
        counter.model.attach([
            PickedFile(name: "notes.txt", data: Data([1]), isImage: false), picture("huge.png", bytes: 9),
        ])
        #expect(counter.model.attachments.failed.map(\.line) == ["only images can be attached: notes.txt"])
        try await eventually("the upload") { counter.actions.calls == [.attach(9)] }
        // The picture shows while it is on its way.
        let key = try #require(counter.model.attachments.pending.first?.key)
        #expect(counter.model.thumbnail(of: key)?.count == 9)
        counter.actions.refuse("image is larger than 10 MB")
        try await eventually("the failure") { counter.model.attachments.failed.count == 2 }
        let failed = try #require(counter.model.attachments.failed.last)
        #expect(failed.line == "huge.png: image is larger than 10 MB")
        #expect(failed.retriable)

        // Trying again starts afresh: the old complaints go.
        counter.model.retry(failed.key)
        #expect(counter.model.attachments.failed.isEmpty)
        try await eventually("the second try") { counter.actions.calls == [.attach(9), .attach(9)] }
        counter.actions.accept()
        try await eventually("the picture is there") { counter.model.attachments.ids == ["img1.png"] }
        // What cannot be tried again is left alone.
        counter.model.retry(99)
        #expect(counter.actions.calls.count == 2)
    }

    @Test func aPictureIsTakenOffAndAComplaintPutAway() async throws {
        let counter = try await holding("one.png", "two.png")
        let first = try #require(counter.model.attachments.pictures.first)
        #expect(counter.model.thumbnail(of: first.key) != nil)
        counter.model.remove(first.id)
        #expect(counter.model.attachments.ids == ["img2.png"])
        #expect(counter.model.thumbnail(of: first.key) == nil)

        counter.model.attach([PickedFile(name: "a.txt", data: Data(), isImage: false)])
        let complaint = try #require(counter.model.attachments.failed.first)
        counter.model.dismiss(complaint.key)
        #expect(counter.model.attachments.failed.isEmpty)
    }
}
