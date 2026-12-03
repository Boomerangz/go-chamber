import ChamberCore
import ChamberWire
import Foundation
import Testing

@testable import ChamberVM

// MARK: - Fakes

/// A server whose lists of files and commands wait for the test.
@MainActor
final class ScriptedCompletions: CompletionSource {
    enum Call: Equatable {
        case files(String)
        case commands
    }

    struct Refusal: Error, CustomStringConvertible {
        var description: String
    }

    private(set) var calls: [Call] = []
    private var fileWaits: [CheckedContinuation<[FileMatch], any Error>] = []
    private var commandWaits: [CheckedContinuation<[Command], any Error>] = []

    func files(matching query: String, in session: SessionID) async throws -> [FileMatch] {
        calls.append(.files(query))
        return try await withCheckedThrowingContinuation { fileWaits.append($0) }
    }

    func commands(of session: SessionID) async throws -> [Command] {
        calls.append(.commands)
        return try await withCheckedThrowingContinuation { commandWaits.append($0) }
    }

    func found(_ paths: String...) {
        fileWaits.removeFirst().resume(returning: paths.map { FileMatch(path: $0, dir: $0.hasSuffix("/")) })
    }

    func failFiles(_ reason: String) {
        fileWaits.removeFirst().resume(throwing: Refusal(description: reason))
    }

    func listed(_ names: String...) {
        commandWaits.removeFirst().resume(returning: names.map { Command(name: $0, insert: "/" + $0) })
    }

    func failCommands(_ reason: String) {
        commandWaits.removeFirst().resume(throwing: Refusal(description: reason))
    }
}

/// A clock the test moves.
@MainActor
final class Clock {
    var now = Date(timeIntervalSince1970: 1_790_000_000)
}

@MainActor
struct Lookup {
    let source = ScriptedCompletions()
    let sleep = ManualSleep()
    let clock = Clock()
    let model: CompletionModel

    init(agent: AgentKind? = .claude) {
        let sleep = sleep
        let clock = clock
        model = CompletionModel(
            session: "s1", source: source, now: { clock.now }, sleep: { await sleep.sleep($0) })
        model.agent = agent
    }

    /// Types a text with the caret at its end.
    func type(_ text: String) { model.track(text, caret: text.utf16.count) }

    /// Types a mention and lets its pause pass, up to the server being asked.
    func mention(_ text: String) async throws {
        let asked = source.calls.count
        let slept = sleep.asked.count
        type(text)
        try await eventually("the pause before \(text)") { sleep.asked.count == slept + 1 }
        sleep.wake()
        try await eventually("the files for \(text) are asked for") { source.calls.count == asked + 1 }
    }
}

// MARK: - Tests

@MainActor @Suite struct CompletingAMention {
    @Test func filesAreLookedUpAPauseAfterTheLastKey() async throws {
        let lookup = Lookup()
        lookup.type("see @m")
        #expect(lookup.model.note == "searching…")
        #expect(!lookup.model.isOpen)
        lookup.type("see @ma")
        try await eventually("both pauses") { lookup.sleep.asked == [.milliseconds(80), .milliseconds(80)] }
        lookup.sleep.wake()
        try await eventually("the lookup") { !lookup.source.calls.isEmpty }
        // Only what is typed now is asked about.
        #expect(lookup.source.calls == [.files("ma")])
        lookup.source.found("main.go", "make/")
        try await eventually("the list") { lookup.model.isOpen }
        #expect(lookup.model.options.map(\.insert) == ["@main.go", "@make/"])
        #expect(lookup.model.note == nil)
        #expect(lookup.model.active == 0)
        #expect(!lookup.model.isStale)
    }

    @Test func theLastListStaysDimmedWhileTheNextIsLookedUp() async throws {
        let lookup = Lookup()
        try await lookup.mention("@m")
        lookup.source.found("main.go", "make/")
        try await eventually("the list") { lookup.model.isOpen }
        lookup.model.move(by: 1)
        try await lookup.mention("@ma")
        #expect(lookup.model.isStale)
        #expect(lookup.model.options.count == 2)
        #expect(lookup.model.note == nil)
        // What is dimmed cannot be taken.
        #expect(lookup.model.take(in: "@ma") == nil)
        lookup.source.found("main.go")
        try await eventually("the new list") { !lookup.model.isStale }
        #expect(lookup.model.options.map(\.label) == ["main.go"])
        // A new list starts from its top.
        #expect(lookup.model.active == 0)
    }

    @Test func anAnswerToWhatIsNoLongerTypedIsDropped() async throws {
        let lookup = Lookup()
        try await lookup.mention("@m")
        try await lookup.mention("@ma")
        lookup.source.found("old.go")
        lookup.source.found("main.go")
        try await eventually("the list") { lookup.model.isOpen }
        #expect(lookup.model.options.map(\.label) == ["main.go"])
    }

    @Test func nothingFoundAndAFailedLookupSaySo() async throws {
        let lookup = Lookup()
        try await lookup.mention("@zz")
        lookup.source.found()
        try await eventually("the note") { lookup.model.note == "no matches" }
        #expect(!lookup.model.isOpen)
        try await lookup.mention("@zzz")
        // Nothing to keep on screen meanwhile.
        #expect(lookup.model.note == "searching…")
        lookup.source.failFiles("the folder is gone")
        try await eventually("the failure") { lookup.model.note == "Couldn't list files: the folder is gone" }
        // A failure is not kept dimmed over the next lookup.
        try await lookup.mention("@z")
        #expect(lookup.model.note == "searching…")
    }

    @Test func leavingTheWordPutsTheListAway() async throws {
        let lookup = Lookup()
        try await lookup.mention("@m")
        lookup.source.found("main.go")
        try await eventually("the list") { lookup.model.isOpen }
        lookup.type("@m and")
        #expect(lookup.model.token == nil)
        #expect(!lookup.model.isOpen)
        #expect(lookup.model.note == nil)
        // Coming back to the same word shows what was found for it.
        lookup.model.track("@m and", caret: 2)
        #expect(lookup.model.isOpen)
        lookup.model.dismiss()
        #expect(!lookup.model.isOpen)
        #expect(lookup.source.calls == [.files("m")])
    }
}

@MainActor @Suite struct CompletingACommand {
    @Test func theAgentsCommandsAreAskedForOnceAndSiftedHere() async throws {
        let lookup = Lookup()
        lookup.type("/re")
        try await eventually("the commands are asked for") { lookup.source.calls == [.commands] }
        // No pause: the list is one request however much is typed.
        #expect(lookup.sleep.asked.isEmpty)
        #expect(lookup.model.note == "searching…")
        lookup.source.listed("review", "init", "release", "preview")
        try await eventually("the list") { lookup.model.isOpen }
        #expect(lookup.model.options.map(\.insert) == ["/review", "/release", "/preview"])
        lookup.type("/rev")
        try await eventually("the sifted list") { lookup.model.options.map(\.insert) == ["/review", "/preview"] }
        #expect(lookup.source.calls == [.commands])
    }

    @Test func theListIsAskedForAgainWhenItIsOldOrATurnEnded() async throws {
        let lookup = Lookup()
        lookup.type("/r")
        try await eventually { lookup.source.calls.count == 1 }
        lookup.source.listed("review")
        try await eventually("the list") { lookup.model.isOpen }

        lookup.clock.now += 299
        lookup.type("/re")
        try await eventually("sifted") { !lookup.model.isStale && lookup.model.token?.query == "re" }
        #expect(lookup.source.calls.count == 1)

        lookup.clock.now += 2
        lookup.type("/rev")
        try await eventually("asked again") { lookup.source.calls.count == 2 }
        lookup.source.listed("review", "revert")
        try await eventually("the newer list") { lookup.model.options.count == 2 }

        // A turn may have installed a plugin or written a command.
        lookup.model.forgetCommands()
        lookup.type("/reve")
        try await eventually("asked once more") { lookup.source.calls.count == 3 }
        lookup.source.listed("revert")
        try await eventually("the newest list") { lookup.model.options.map(\.insert) == ["/revert"] }
    }

    @Test func aListThatFailedIsAskedForAgainNextTime() async throws {
        let lookup = Lookup()
        lookup.type("/r")
        try await eventually { lookup.source.calls.count == 1 }
        lookup.source.failCommands("the agent is not installed")
        try await eventually("the failure") {
            lookup.model.note == "Couldn't list commands: the agent is not installed"
        }
        lookup.type("/re")
        try await eventually("asked again") { lookup.source.calls.count == 2 }
        lookup.source.listed("review")
        try await eventually("the list") { lookup.model.isOpen }
    }

    @Test func codexSkillsAreCalledWithADollar() async throws {
        let lookup = Lookup(agent: .codex)
        lookup.type("use $re")
        #expect(lookup.model.token?.kind == .command)
        let other = Lookup(agent: .claude)
        other.type("use $re")
        #expect(other.model.token == nil)
    }
}

@MainActor @Suite struct WalkingAndTakingCompletions {
    private func listed() async throws -> Lookup {
        let lookup = Lookup()
        try await lookup.mention("see @s")
        lookup.source.found("src/", "setup.sh", "spec.md")
        try await eventually("the list") { lookup.model.isOpen }
        return lookup
    }

    @Test func theChoiceWalksRoundTheList() async throws {
        let lookup = try await listed()
        lookup.model.move(by: 1)
        #expect(lookup.model.active == 1)
        lookup.model.move(by: 1)
        lookup.model.move(by: 1)
        #expect(lookup.model.active == 0)
        lookup.model.move(by: -1)
        #expect(lookup.model.active == 2)
        lookup.model.point(at: 1)
        #expect(lookup.model.active == 1)
        // Pointing past the list points nowhere new.
        lookup.model.point(at: 7)
        #expect(lookup.model.active == 1)
    }

    @Test func takingAFilePutsItInAndTheListAway() async throws {
        let lookup = try await listed()
        lookup.model.move(by: 1)
        let edit = try #require(lookup.model.take(in: "see @s"))
        #expect(edit.text == "see @setup.sh ")
        #expect(edit.caret == 14)
        #expect(lookup.model.token == nil)
        #expect(!lookup.model.isOpen)
    }

    @Test func takingAFolderKeepsTheWordOpen() async throws {
        let lookup = try await listed()
        let edit = try #require(lookup.model.take(in: "see @s"))
        #expect(edit.text == "see @src/")
        #expect(edit.caret == 9)
        // The field says where the caret is now, and the folder is looked into.
        try await lookup.mention(edit.text)
        #expect(lookup.source.calls.last == .files("src/"))
    }

    @Test func aGivenOptionIsTakenWhateverIsChosen() async throws {
        let lookup = try await listed()
        let spec = lookup.model.options[2]
        #expect(lookup.model.take(spec, in: "see @s")?.text == "see @spec.md ")
    }

    @Test func nothingListedNothingTaken() async throws {
        let lookup = Lookup()
        #expect(lookup.model.take(in: "plain") == nil)
        lookup.model.move(by: 1)
        #expect(lookup.model.active == 0)
    }
}
