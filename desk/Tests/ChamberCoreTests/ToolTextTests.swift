import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

// Ported from web/src/lib/toolSummary.test.ts and the relativePath cases of
// path.test.ts.

private func tool(_ name: String? = "Read", _ input: JSONValue? = nil, kind: ItemKind = .toolCall) -> Item {
    Item(id: "t", sessionId: "s1", kind: kind, status: .completed, name: name, input: input)
}

@Suite struct ToolSummaries {
    @Test func saysTheFileTheToolWorksOn() {
        let item = tool("Read", .object(["file_path": .string("/p/a.go"), "limit": .number(10)]))
        #expect(ToolText.summary(of: item) == "/p/a.go")
        #expect(ToolText.path(of: item) == "/p/a.go")
    }

    @Test func prefersTheMostTellingField() {
        let item = tool("Grep", .object(["pattern": .string("TODO"), "path": .string("/p/src")]))
        #expect(ToolText.summary(of: item) == "/p/src")
        #expect(ToolText.summary(of: tool("Grep", .object(["pattern": .string("TODO")]))) == "TODO")
        #expect(ToolText.path(of: tool("Grep", .object(["pattern": .string("TODO")]))) == nil)
        #expect(ToolText.summary(of: tool("WebFetch", .object(["url": .string("https://x.test")]))) == "https://x.test")
    }

    @Test func putsSeveralLinesOnOne() {
        let item = tool("Bash", .object(["command": .string("go test \\\n   ./...\n")]))
        #expect(ToolText.summary(of: item) == "go test \\ ./...")
    }

    @Test func fallsBackToAShortFieldAndNeverToContent() {
        #expect(ToolText.summary(of: tool("X", .object(["topic": .string("locks")]))) == "locks")
        #expect(ToolText.summary(of: tool("X", .object(["body": .string("one\ntwo")]))) == nil)
        #expect(ToolText.summary(of: tool("X", .object(["body": .string(String(repeating: "a", count: 201))]))) == nil)
        // Among several, the first by name: a JSON object keeps no order here.
        #expect(ToolText.summary(of: tool("X", .object(["b": .string("second"), "a": .string("first")]))) == "first")
        #expect(ToolText.summary(of: tool("X", .object(["n": .number(3), "flag": .bool(true)]))) == nil)
    }

    @Test func hasNothingToSayWithoutNamedInput() {
        #expect(ToolText.summary(of: tool("X", nil)) == nil)
        #expect(ToolText.summary(of: tool("X", .array([.string("a")]))) == nil)
        #expect(ToolText.summary(of: tool("X", .string("raw"))) == nil)
        #expect(ToolText.summary(of: tool("X", .object(["file_path": .string("  ")]))) == nil)
        #expect(ToolText.path(of: tool("X", nil)) == nil)
    }

    @Test func aPlanIsJustAPlanOnItsLine() {
        let item = tool("ExitPlanMode", .object(["plan": .string("1. do it"), "path": .string("/p")]))
        #expect(ToolText.summary(of: item) == "plan")
        #expect(ToolText.path(of: item) == nil)
    }

    @Test func aCommandIsItsCommandLineOrItsName() {
        #expect(ToolText.command(of: tool("Bash", .object(["command": .string("ls -la")]), kind: .command)) == "ls -la")
        #expect(ToolText.command(of: tool("Bash", .object(["command": .number(7)]), kind: .command)) == "7")
        #expect(ToolText.command(of: tool("shell", nil, kind: .command)) == "shell")
        #expect(ToolText.command(of: tool(nil, nil, kind: .command)) == "command")
    }

    @Test func readsTheQuestionsAnAskCarries() {
        let input = JSONValue.object([
            "questions": .array([
                .object(["question": .string(" Which one? ")]), .object(["header": .string("no question")]),
                .string("stray"), .object(["question": .string("And then?")]),
            ])
        ])
        #expect(ToolText.questions(in: input) == ["Which one?", "And then?"])
        #expect(ToolText.questions(in: .object(["questions": .string("none")])).isEmpty)
        #expect(ToolText.questions(in: nil).isEmpty)
    }

    @Test func readsANamedStringOfTheInput() {
        let input = JSONValue.object(["subagent_type": .string(" Explore "), "empty": .string(" "), "n": .number(1)])
        #expect(ToolText.string("subagent_type", in: input) == "Explore")
        #expect(ToolText.string("empty", in: input) == nil)
        #expect(ToolText.string("n", in: input) == nil)
        #expect(ToolText.string("x", in: .string("raw")) == nil)
    }
}

@Suite struct ToolInputs {
    @Test func printsTheInputAsIndentedJSONWithItsKeysInOrder() {
        let input = JSONValue.object([
            "b": .array([.number(1), .number(2.5), .bool(true), .null]), "a": .string("say \"hi\"\n"),
            "c": .object(["x": .object([:]), "y": .array([])]),
        ])
        #expect(
            ToolText.input(input) == """
                {
                  "a": "say \\"hi\\"\\n",
                  "b": [
                    1,
                    2.5,
                    true,
                    null
                  ],
                  "c": {
                    "x": {},
                    "y": []
                  }
                }
                """)
    }

    @Test func keepsWhatJSONNeedNotEscape() {
        #expect(ToolText.input(.string("путь/к файлу\t<a>")) == #""путь/к файлу\t<a>""#)
        #expect(ToolText.input(.string("\u{01}")) == #""\u0001""#)
        #expect(ToolText.input(.number(-12)) == "-12")
        #expect(ToolText.input(.number(1e21)) == "1e+21")
    }

    @Test func nothingToPrintWithoutInput() {
        #expect(ToolText.input(nil) == nil)
        #expect(ToolText.input(.null) == nil)
        #expect(ToolText.input(.object([:])) == nil)
    }
}

@Suite struct RelativePaths {
    @Test func writesAPathInsideTheFolderFromThatFolder() {
        #expect(ToolText.relative("/p/alpha/src/a.go", to: "/p/alpha") == "src/a.go")
        #expect(ToolText.relative("/p/alpha/src/a.go", to: "/p/alpha/") == "src/a.go")
        #expect(ToolText.relative("/p/alpha", to: "/p/alpha") == ".")
    }

    @Test func leavesAPathElsewhereAsItIs() {
        #expect(ToolText.relative("/p/alphabet/a.go", to: "/p/alpha") == "/p/alphabet/a.go")
        #expect(ToolText.relative("/etc/hosts", to: "/p/alpha") == "/etc/hosts")
        #expect(ToolText.relative("/etc/hosts", to: nil) == "/etc/hosts")
        #expect(ToolText.relative("/etc/hosts", to: "/") == "/etc/hosts")
        #expect(ToolText.relative("/etc/hosts", to: "") == "/etc/hosts")
    }
}

@Suite struct Counts {
    @Test func groupsThousands() {
        #expect(ToolText.count(7) == "7")
        #expect(ToolText.count(12001) == "12,001")
        #expect(ToolText.count(1_234_567) == "1,234,567")
        #expect(ToolText.count(-1500) == "-1,500")
    }

    @Test func saysHowLongAFileIs() {
        #expect(ToolText.size(0) == "0 bytes")
        #expect(ToolText.size(1) == "1 byte")
        #expect(ToolText.size(1023) == "1,023 bytes")
        #expect(ToolText.size(1024) == "1 KB")
        #expect(ToolText.size(1536) == "1.5 KB")
        #expect(ToolText.size(10 * 1024 + 600) == "11 KB")
        #expect(ToolText.size(512 * 1024) == "512 KB")
        #expect(ToolText.size(1_258_291) == "1.2 MB")
        #expect(ToolText.size(9_000_000) == "8.6 MB")
        #expect(ToolText.size(300 * 1024 * 1024) == "300 MB")
        // Just under a whole unit is not written as a thousand of the smaller.
        #expect(ToolText.size(1024 * 1024 - 1) == "1 MB")
    }

    @Test func countsLines() {
        #expect(ToolText.lineCount(of: "one") == "1 line")
        #expect(ToolText.lineCount(of: "one\ntwo\n") == "2 lines")
        #expect(ToolText.lineCount(of: "") == "1 line")
    }
}
