import ChamberWire
import Testing

@testable import ChamberCore

private func token(_ text: String, at caret: Int? = nil, agent: AgentKind? = .claude) -> Completion.Token? {
    Completion.token(in: text, caret: caret ?? text.utf16.count, agent: agent)
}

@Suite struct TheWordUnderTheCaret {
    @Test func aMentionIsCompletedAnywhere() {
        #expect(token("look at @src/ma") == Completion.Token(kind: .file, query: "src/ma", start: 8, end: 15))
        #expect(token("@") == Completion.Token(kind: .file, query: "", start: 0, end: 1))
        #expect(token("first line\n@re") == Completion.Token(kind: .file, query: "re", start: 11, end: 14))
    }

    @Test func theQueryEndsAtTheCaretAndTheWordWhereItEnds() {
        // The caret in the middle of "@src/main.go".
        #expect(token("see @src/main.go now", at: 8) == Completion.Token(kind: .file, query: "src", start: 4, end: 16))
    }

    @Test func aCommandIsCompletedOnlyAtTheStartOfTheMessage() {
        #expect(token("/rev") == Completion.Token(kind: .command, query: "rev", start: 0, end: 4))
        #expect(token("  \n /rev") == Completion.Token(kind: .command, query: "rev", start: 4, end: 8))
        #expect(token("run /rev") == nil)
        // A path is not a command.
        #expect(token("open /usr/bin") == nil)
    }

    @Test func aSkillOfCodexIsCompletedAnywhere() {
        #expect(
            token("use $rev", agent: .codex) == Completion.Token(kind: .command, query: "rev", start: 4, end: 8))
        #expect(token("costs $5", agent: .claude) == nil)
        #expect(token("costs $5", agent: nil) == nil)
    }

    @Test func plainWordsAndTheGapBetweenThemCompleteNothing() {
        #expect(token("hello") == nil)
        #expect(token("") == nil)
        #expect(token("hello @file ", at: 12) == nil)
        // The caret before the trigger is not in the word yet.
        #expect(token("see @file", at: 4) == nil)
        // An address is one word that does not start with the trigger.
        #expect(token("mail me@home") == nil)
    }

    @Test func offsetsCountAsTheTextViewDoes() {
        // An emoji is two units for the text view.
        let text = "👍 @re"
        #expect(token(text) == Completion.Token(kind: .file, query: "re", start: 3, end: 6))
        // A caret past the end, or inside a pair, is read as the end.
        #expect(Completion.token(in: "@re", caret: 99, agent: .claude)?.query == "re")
        #expect(Completion.token(in: "@re", caret: -1, agent: .claude) == nil)
        // Cyrillic and a no-break space as a gap.
        #expect(token("см.\u{00A0}@файл") == Completion.Token(kind: .file, query: "файл", start: 4, end: 9))
    }
}

@Suite struct TakingACompletion {
    @Test func theWordIsSwappedAndFollowedByASpace() {
        let text = "look at @src/ma"
        let found = token(text)!
        let taken = Completion.apply("@src/main.go", dir: false, to: text, at: found)
        #expect(taken.text == "look at @src/main.go ")
        #expect(taken.caret == 21)
    }

    @Test func aFolderStaysOpenForMoreTyping() {
        let text = "@sr and more"
        let found = token(text, at: 3)!
        let taken = Completion.apply("@src/", dir: true, to: text, at: found)
        #expect(taken.text == "@src/ and more")
        #expect(taken.caret == 5)
    }

    @Test func aSpaceAlreadyThereIsNotDoubled() {
        let text = "/rev the diff"
        let found = token(text, at: 4)!
        let taken = Completion.apply("/review", dir: false, to: text, at: found)
        #expect(taken.text == "/review the diff")
        // The caret lands after the space.
        #expect(taken.caret == 8)
    }

    @Test func theWholeWordIsReplacedFromTheMiddle() {
        let text = "see @src/main.go now"
        let found = token(text, at: 8)!
        let taken = Completion.apply("@src/app.go", dir: false, to: text, at: found)
        #expect(taken.text == "see @src/app.go now")
        #expect(taken.caret == 16)
    }
}

@Suite struct OfferingCompletions {
    private let commands = [
        Command(name: "review", description: "Review a pull request", argumentHint: "[pr]", insert: "/review"),
        Command(name: "preview", insert: "/preview"),
        Command(name: "Release", description: "Cut a release", insert: "/Release"),
        Command(name: "init", insert: "/init"),
    ]

    @Test func commandsThatStartWithTheQueryComeBeforeThoseThatHoldIt() {
        #expect(
            Completion.options(commands: commands, query: "re").map(\.insert) == ["/review", "/Release", "/preview"])
        #expect(Completion.options(commands: commands, query: "").count == 4)
        #expect(Completion.options(commands: commands, query: "zzz").isEmpty)
    }

    @Test func aCommandShowsHowItIsCalledAndWhatItDoes() {
        let option = Completion.options(commands: commands, query: "rev")[0]
        #expect(option.label == "/review [pr]")
        #expect(option.detail == "Review a pull request")
        #expect(!option.dir)
        #expect(Completion.options(commands: commands, query: "init")[0].label == "/init")
    }

    @Test func noMoreThanFiftyCommandsAreOffered() {
        let many = (1...80).map { Command(name: "c\($0)", insert: "/c\($0)") }
        #expect(Completion.options(commands: many, query: "c").count == 50)
    }

    @Test func aFileIsOfferedAsAMention() {
        let options = Completion.options(files: [FileMatch(path: "src/", dir: true), FileMatch(path: "src/main.go")])
        #expect(options.map(\.insert) == ["@src/", "@src/main.go"])
        #expect(options.map(\.label) == ["src/", "src/main.go"])
        #expect(options.map(\.dir) == [true, false])
        #expect(options.map(\.id) == ["src/", "src/main.go"])
    }
}
