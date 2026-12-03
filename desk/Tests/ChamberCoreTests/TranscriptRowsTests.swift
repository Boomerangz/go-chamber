import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

// What web/src/components/chat/Transcript.tsx draws for each item, as rows.

private func item(
    _ id: String, _ kind: ItemKind, status: ItemStatus = .completed, text: String? = nil, name: String? = nil,
    input: JSONValue? = nil, path: String? = nil, diff: String? = nil, exitCode: Int? = nil, parent: String? = nil,
    outcome: HookOutcome? = nil, decision: Decision? = nil, images: [String]? = nil, origin: Origin? = nil,
    turn: String = "t1"
) -> Item {
    Item(
        id: id, sessionId: "s1", turnId: turn, parentItemId: parent, kind: kind, status: status, text: text,
        name: name, input: input, path: path, diff: diff, exitCode: exitCode, outcome: outcome, decision: decision,
        images: images, origin: origin)
}

private func chat(_ items: Item..., ending result: TurnResult? = nil) -> ChatState {
    var state = ChatState()
    var seq = 0
    for item in items {
        seq += 1
        state.apply(Event(seq: seq, sessionId: "s1", type: .itemUpdated, item: item))
    }
    if let result { state.apply(Event(seq: seq + 1, sessionId: "s1", type: .turnEnded, result: result)) }
    return state
}

private func rows(_ items: Item..., toggled: Set<String> = [], hooks: HookVisibility = .objected, folder: String? = nil)
    -> [TranscriptRow]
{
    var state = ChatState()
    for (index, item) in items.enumerated() {
        state.apply(Event(seq: index + 1, sessionId: "s1", type: .itemUpdated, item: item))
    }
    return TranscriptRows.rows(of: state, options: .init(hooks: hooks, folder: folder, toggled: toggled))
}

private func line(_ row: TranscriptRow?) -> TranscriptLine? {
    if case .line(let line)? = row?.content { line } else { nil }
}

@Suite struct MessageRows {
    @Test func numbersTheTurnsByTheOwnersMessages() {
        let all = rows(
            item("u1", .userMessage, text: "one"), item("a1", .assistantMessage, text: "first"),
            item("u2", .userMessage, text: "two"), item("a2", .assistantMessage, status: .streaming, text: "sec"))
        #expect(all.map(\.id) == ["u1", "a1", "u2", "a2"])
        #expect(all.map(\.turn) == [1, nil, 2, nil])
        #expect(all[0].content == .user(text: "one", images: [], viaMCP: false, folded: nil))
        #expect(all[1].content == .assistant(text: "first", streaming: false))
        #expect(all[3].content == .assistant(text: "sec", streaming: true))
        #expect(all.allSatisfy { $0.depth == 0 && $0.rail == .none })
    }

    @Test func aLongMessageOfTheOwnersFoldsUntilAskedFor() {
        let pasted = Array(repeating: "line", count: 21).joined(separator: "\n")
        let long = item("u1", .userMessage, text: pasted, images: ["img1"], origin: .mcp)
        let head = Array(repeating: "line", count: 20).joined(separator: "\n")
        let picture = [TranscriptPicture(id: "img1", state: .waiting)]
        #expect(rows(long)[0].content == .user(text: head, images: picture, viaMCP: true, folded: true))
        #expect(rows(long)[0].toggles == "u1")
        #expect(
            rows(long, toggled: ["u1"])[0].content == .user(text: pasted, images: picture, viaMCP: true, folded: false)
        )
        let wide = String(repeating: "a", count: 2001)
        #expect(
            rows(item("u1", .userMessage, text: wide))[0].content
                == .user(text: String(repeating: "a", count: 2000), images: [], viaMCP: false, folded: true))
        #expect(rows(item("u1", .userMessage, text: "short"))[0].toggles == nil)
    }

    @Test func aPlanIsReadAsText() {
        #expect(rows(item("p", .plan, text: "1. do")).map(\.content) == [.plan(text: "1. do")])
    }

    @Test func blankItemsTakeNoRow() {
        #expect(rows(item("a", .assistantMessage, text: " "), item("r", .reasoning, text: "")).isEmpty)
    }

    @Test func anErrorSaysWhatBrokeInTheOpen() {
        let all = rows(
            item("e1", .error, status: .failed, text: " boom \n"), item("e2", .error, status: .failed),
            item("e3", .error, status: .failed, text: "limit", name: ChatState.turnFailed))
        #expect(
            all.map(\.content) == [
                .error(keyword: "error", text: "boom"), .error(keyword: "error", text: "Something went wrong."),
                .error(keyword: "turn failed", text: "limit"),
            ])
    }
}

@Suite struct ThoughtRows {
    @Test func aFinishedThoughtFoldsBehindWhereItStarted() {
        let all = rows(item("r", .reasoning, text: "**Plan**\n\n> then `this`\n"))
        #expect(all.map(\.content) == [.thought(label: "Thought", preview: "Plan", streaming: false, open: false)])
        #expect(all[0].toggles == "r")
    }

    @Test func aThoughtOnItsWayShowsItsNewestLine() {
        let all = rows(item("r", .reasoning, status: .streaming, text: "first\nsecond\n"))
        #expect(all.map(\.content) == [.thought(label: "Thinking…", preview: "second", streaming: true, open: false)])
        #expect(
            rows(item("r", .reasoning, status: .streaming)).map(\.content) == [
                .thought(label: "Thinking…", preview: nil, streaming: true, open: false)
            ])
    }

    @Test func anOpenedThoughtIsReadWhole() {
        let all = rows(item("r", .reasoning, text: "why\nbecause"), toggled: ["r"])
        #expect(all.map(\.id) == ["r", "r#body"])
        #expect(all[0].content == .thought(label: "Thought", preview: nil, streaming: false, open: true))
        #expect(all[1].content == .thinking(text: "why\nbecause"))
    }
}

@Suite struct CommandRows {
    private func bash(_ status: ItemStatus = .completed, exit: Int? = 0, text: String? = nil) -> Item {
        item(
            "c", .command, status: status, text: text, name: "Bash", input: .object(["command": .string("make")]),
            exitCode: exit)
    }

    @Test func aCleanExitSaysNothing() {
        let row = line(rows(bash()).first)
        #expect(row == TranscriptLine(icon: .command, code: "make"))
        #expect(rows(bash())[0].toggles == nil)
    }

    @Test func outputFoldsBehindTheLine() {
        let closed = rows(bash(text: "ok\n"))
        #expect(closed.map(\.id) == ["c"])
        #expect(line(closed[0])?.open == false)
        #expect(closed[0].toggles == "c")
        let open = rows(bash(text: "ok\n"), toggled: ["c"])
        #expect(open.map(\.id) == ["c", "c#block0"])
        #expect(open[1].content == .block(label: nil, text: "ok\n", earlier: nil))
    }

    @Test func aFailureIsTaggedAndOpensItsOutputByItself() {
        let failed = rows(bash(.failed, exit: 2, text: "no rule"))
        #expect(line(failed[0])?.tags == [.init("exit 2", .bad)])
        #expect(line(failed[0])?.state == .failed)
        #expect(line(failed[0])?.open == true)
        #expect(failed.count == 2)
        // The owner can still close it.
        #expect(rows(bash(.failed, exit: 2, text: "no rule"), toggled: ["c"]).count == 1)
    }

    @Test func longOutputShowsItsEndUntilAskedForWhole() {
        let printed = (1...45).map { "line \($0)" }.joined(separator: "\n") + "\n"
        let clipped = rows(bash(text: printed), toggled: ["c"])
        guard case .block(_, let text, let earlier) = clipped[1].content else {
            Issue.record("not a block")
            return
        }
        #expect(earlier == 5)
        #expect(text.hasPrefix("line 6\n"))
        #expect(text.hasSuffix("line 45"))
        #expect(clipped[1].toggles == "c#block0")
        let whole = rows(bash(text: printed), toggled: ["c", "c#block0"])
        #expect(whole[1].content == .block(label: nil, text: printed, earlier: 0))
        #expect(whole[1].toggles == "c#block0")
        // Output that fits is never cut and has nothing to toggle.
        #expect(rows(bash(text: "ok"), toggled: ["c"])[1].toggles == nil)
    }

    @Test func saysWhenACommandNeverRanOrWasStopped() {
        #expect(line(rows(bash(exit: nil)).first)?.tags == [.init("not run")])
        #expect(line(rows(bash(.stopped, exit: nil)).first)?.tags == [.init("stopped")])
        #expect(line(rows(bash(.stopped, exit: nil)).first)?.state == .stopped)
        let running = line(rows(bash(.streaming, exit: nil)).first)
        #expect(running?.tags.isEmpty == true)
        #expect(running?.state == .live)
    }
}

@Suite struct ToolRows {
    @Test func namesTheToolAndWhatItWorksOn() {
        let read = item("t", .toolCall, name: "Read", input: .object(["file_path": .string("/p/alpha/src/a.go")]))
        let row = line(rows(read, folder: "/p/alpha").first)
        #expect(row?.icon == .tool)
        #expect(row?.code == "Read")
        #expect(row?.words == "src/a.go")
        #expect(row?.open == false)
        let mcp = item("t", .toolCall, name: "mcp__github__get_issue", input: .object(["query": .string("bug")]))
        #expect(line(rows(mcp).first)?.code == "github · get_issue")
        #expect(line(rows(mcp).first)?.words == "bug")
    }

    @Test func theLineOpensItsInputAndOutput() {
        let grep = item("t", .toolCall, text: "a.go:1", name: "Grep", input: .object(["pattern": .string("x")]))
        let open = rows(grep, toggled: ["t"])
        #expect(open.map(\.id) == ["t", "t#block0", "t#block1"])
        #expect(open[1].content == .block(label: "Input", text: "{\n  \"pattern\": \"x\"\n}", earlier: nil))
        #expect(open[2].content == .block(label: "Output", text: "a.go:1", earlier: nil))
        // One of the two needs no label.
        let quiet = item("t", .toolCall, name: "Grep", input: .object(["pattern": .string("x")]))
        #expect(
            rows(quiet, toggled: ["t"])[1].content
                == .block(label: nil, text: "{\n  \"pattern\": \"x\"\n}", earlier: nil))
        #expect(line(rows(item("t", .toolCall, name: "Ping")).first)?.open == nil)
    }

    @Test func aFailedToolOpensItsOutputByItself() {
        let failed = item("t", .toolCall, status: .failed, text: "denied", name: "Ping")
        #expect(rows(failed).map(\.id) == ["t", "t#block0"])
        #expect(line(rows(failed)[0])?.state == .failed)
        // With nothing to show it stays one line.
        #expect(
            rows(item("t", .toolCall, status: .failed, name: "Ping", input: .object(["a": .string("b")]))).count == 1)
    }

    @Test func aStoppedToolSaysSo() {
        #expect(line(rows(item("t", .toolCall, status: .stopped, name: "Ping")).first)?.tags == [.init("stopped")])
    }

    @Test func anUnansweredQuestionKeepsItsWordsInView() {
        let asked = item(
            "q", .toolCall, status: .stopped, name: "AskUserQuestion",
            input: .object(["questions": .array([.object(["question": .string("Which?")])])]))
        let all = rows(asked)
        #expect(all.map(\.id) == ["q", "q#q0"])
        #expect(line(all[0])?.open == nil)
        #expect(all[1].content == .question("Which?"))
    }

    @Test func anItemOfAKindNotKnownYetReadsAsATool() {
        let row = line(rows(item("x", .unknown("web_search"), name: "search")).first)
        #expect(row?.icon == .tool)
        #expect(row?.code == "search")
    }
}

@Suite struct FileRows {
    @Test func namesTheFileFromTheSessionsFolderAndFoldsItsDiff() {
        let edit = item("f", .fileChange, name: "Edit", path: "/p/alpha/a.go", diff: "@@ -1 +1 @@\n-a\n+b\n")
        let closed = rows(edit, folder: "/p/alpha")
        #expect(line(closed[0]) == TranscriptLine(icon: .file, code: "a.go", open: false))
        let open = rows(edit, toggled: ["f"], folder: "/p/alpha")
        #expect(open[1].content == .block(label: "Diff", text: "@@ -1 +1 @@\n-a\n+b\n", earlier: nil))
    }

    @Test func withoutADiffItFoldsItsInputAndWithoutAPathItIsNamedByItsTool() {
        let write = item("f", .fileChange, name: "Write", input: .object(["content": .string("x")]))
        #expect(line(rows(write)[0])?.code == "Write")
        #expect(
            rows(write, toggled: ["f"])[1].content
                == .block(label: "Input", text: "{\n  \"content\": \"x\"\n}", earlier: nil))
        #expect(line(rows(item("f", .fileChange, status: .failed, path: "/a")).first)?.open == nil)
    }

    @Test func aFailedEditOpensItsDiffByItself() {
        #expect(rows(item("f", .fileChange, status: .failed, path: "/a", diff: "-a")).count == 2)
    }
}

@Suite struct HookRows {
    private func hook(_ outcome: HookOutcome?, status: ItemStatus = .completed, text: String? = nil) -> Item {
        item("h", .hook, status: status, text: text, name: "Stop", outcome: outcome)
    }

    @Test func aHookIsOneLineWithItsOutcomeInBrackets() {
        let blocked = line(rows(hook(.blocked, text: "tests fail\nrun them")).first)
        #expect(blocked?.words == "Stop hook")
        #expect(blocked?.tags == [.init("blocked", .struck)])
        #expect(blocked?.preview == "tests fail")
        #expect(blocked?.open == false)
        let failed = line(rows(hook(.error, status: .failed)).first)
        #expect(failed?.tags == [.init("error", .bad)])
        #expect(failed?.state == .failed)
        #expect(failed?.open == nil)
    }

    @Test func everyHookShowsWhenAskedFor() {
        #expect(rows(hook(.success, text: "fine")).isEmpty)
        #expect(line(rows(hook(.success, text: "fine"), hooks: .all).first)?.tags == [.init("ok")])
        #expect(line(rows(hook(nil, text: "fine"), hooks: .all).first)?.tags == [.init("ok")])
        let running = line(rows(hook(nil, status: .streaming, text: "…"), hooks: .all).first)
        #expect(running?.tags == [.init("running")])
        #expect(running?.state == .live)
        #expect(line(rows(hook(.unknown("skipped"), text: "x"), hooks: .all).first)?.tags == [.init("skipped")])
    }

    @Test func itsLineOpensWhatItSaid() {
        #expect(
            rows(hook(.blocked, text: "why"), toggled: ["h"])[1].content
                == .block(label: nil, text: "why", earlier: nil))
    }
}

@Suite struct DecisionRows {
    private func decided(_ decision: Decision?, name: String?, text: String? = nil, origin: Origin? = nil)
        -> TranscriptRow.Content?
    {
        rows(item("d", .decision, text: text, name: name, decision: decision, origin: origin)).first?.content
    }

    @Test func recordsTheOutcomeAndTheRequestsName() {
        #expect(
            decided(.approved, name: "Bash")
                == .decision(keyword: "approved", name: "Bash", denied: false, viaMCP: false, text: nil))
        #expect(
            decided(.denied, name: "Bash", text: "not now", origin: .mcp)
                == .decision(keyword: "denied", name: "Bash", denied: true, viaMCP: true, text: "not now"))
    }

    @Test func anAnsweredQuestionIsItsAnswerAndASkippedOneNamesNothing() {
        #expect(
            decided(.answered, name: "AskUserQuestion", text: "the second")
                == .decision(keyword: "answered", name: nil, denied: false, viaMCP: false, text: "the second"))
        #expect(
            decided(.denied, name: "Question")
                == .decision(keyword: "skipped", name: nil, denied: false, viaMCP: false, text: nil))
        #expect(
            decided(nil, name: nil, text: "")
                == .decision(keyword: "answered", name: nil, denied: false, viaMCP: false, text: nil))
    }

    @Test func aRequestWithoutANameIsARequest() {
        #expect(
            decided(.approved, name: "")
                == .decision(keyword: "approved", name: "Request", denied: false, viaMCP: false, text: nil))
    }
}

@Suite struct RunRows {
    private let reads = [
        item("a", .toolCall, name: "Read", input: .object(["file_path": .string("/a")])),
        item("b", .toolCall, status: .failed, text: "gone", name: "Read", input: .object(["file_path": .string("/b")])),
        item("c", .command, name: "Bash", input: .object(["command": .string("ls")]), exitCode: 0),
    ]

    @Test func aRunOfToolLinesIsOneLineSayingWhatTheyDid() {
        let all = rows(reads[0], reads[1], reads[2])
        #expect(all.map(\.id) == ["run:a"])
        let run = line(all[0])
        #expect(run?.icon == .run)
        #expect(run?.words == "Read 2 files · ran 1 command")
        #expect(run?.tags == [.init("1 failed", .bad)])
        #expect(run?.open == false)
    }

    @Test func openedItListsTheLinesUnderARuleWithTheFailuresOpen() {
        let all = rows(reads[0], reads[1], reads[2], toggled: ["run:a"])
        #expect(all.map(\.id) == ["run:a", "a", "b", "b#block0", "b#block1", "c"])
        #expect(all.dropFirst().allSatisfy { $0.depth == 1 && $0.rail == .solid })
        #expect(all[0].depth == 0)
    }

    @Test func theTurnsFootStandsUnderTheRunThatEndsIt() {
        var state = chat(reads[0], reads[1], reads[2], ending: TurnResult(inputTokens: 1200, outputTokens: 34))
        #expect(TranscriptRows.rows(of: state).map(\.id) == ["run:a", "c#foot"])
        state.apply(
            Event(seq: 99, sessionId: "s1", type: .itemUpdated, item: item("m", .assistantMessage, text: "next")))
        #expect(TranscriptRows.rows(of: state).map(\.id) == ["run:a", "c#foot", "m"])
    }
}

@Suite struct SubagentRows {
    private func task(_ status: ItemStatus, text: String? = nil, name: String? = "Task", type: String? = "Explore")
        -> Item
    {
        var input: [String: JSONValue] = ["description": .string("find the bug")]
        if let type { input["subagent_type"] = .string(type) }
        return item("s", .subagent, status: status, text: text, name: name, input: .object(input))
    }

    private let steps = [
        item("s1", .command, name: "Bash", input: .object(["command": .string("ls")]), exitCode: 0, parent: "s"),
        item("s2", .assistantMessage, text: "found it\nin a.go", parent: "s"),
    ]

    @Test func aRunningSubagentShowsItsStepsUnderADashedRail() {
        let all = rows(task(.streaming), steps[0], steps[1])
        #expect(all.map(\.id) == ["s", "s1", "s2"])
        let head = line(all[0])
        #expect(head?.icon == .subagent)
        #expect(head?.words == "subagent: Explore")
        #expect(head?.preview == "find the bug")
        #expect(head?.state == .live)
        #expect(head?.open == nil)
        #expect(all.dropFirst().allSatisfy { $0.depth == 1 && $0.rail == .dashed })
        #expect(all.map(\.turn) == [nil, nil, nil])
    }

    @Test func aFinishedOneFoldsItsStepsBehindTheLastOfThem() {
        let all = rows(task(.completed, text: "done\nall"), steps[0], steps[1])
        #expect(all.map(\.id) == ["s", "s#output", "s#steps"])
        #expect(line(all[1]) == TranscriptLine(icon: .fold, words: "Output · 2 lines", open: false))
        #expect(line(all[2]) == TranscriptLine(icon: .fold, words: "2 steps", preview: "last: found it", open: false))
        let open = rows(task(.completed, text: "done"), steps[0], steps[1], toggled: ["s#steps", "s#output"])
        #expect(open.map(\.id) == ["s", "s#output", "s#output#block0", "s#steps", "s1", "s2"])
        #expect(open.suffix(2).allSatisfy { $0.depth == 1 && $0.rail == .solid })
    }

    @Test func itIsNamedByItsTypeItsToolOrWhatItWasAsked() {
        #expect(line(rows(task(.completed, type: nil)).first)?.words == "subagent: Task")
        #expect(line(rows(task(.completed, type: nil)).first)?.preview == "find the bug")
        let asked = line(rows(task(.completed, name: "agent", type: nil)).first)
        #expect(asked?.words == "subagent: find the bug")
        #expect(asked?.preview == nil)
        #expect(line(rows(item("s", .subagent, name: "")).first)?.words == "subagent: agent")
        #expect(line(rows(task(.stopped)).first)?.tags == [.init("stopped")])
    }

    @Test func oneStepIsCountedInTheSingularAndNamedByWhatItWas() {
        func last(_ step: Item) -> String? {
            line(rows(task(.failed), step, folder: "/p").last)?.preview
        }
        #expect(line(rows(task(.failed), steps[0]).last)?.words == "1 step")
        #expect(last(steps[0]) == "last: ls")
        #expect(last(item("x", .fileChange, name: "Edit", path: "/p/a.go", parent: "s")) == "last: edit a.go")
        #expect(last(item("x", .fileChange, name: "Edit", parent: "s")) == "last: edit Edit")
        #expect(
            last(item("x", .toolCall, name: "Grep", input: .object(["pattern": .string("x")]), parent: "s"))
                == "last: Grep x")
        #expect(last(item("x", .toolCall, name: "Ping", parent: "s")) == "last: Ping")
        #expect(last(item("x", .reasoning, status: .streaming, text: "  ", parent: "s")) == "last: reasoning")
    }
}

@Suite struct TurnFeet {
    private func foot(_ result: TurnResult) -> TranscriptRow.Content? {
        TranscriptRows.foot(of: result)
    }

    @Test func saysWhatTheTurnCost() {
        #expect(
            foot(TurnResult(costUsd: 0.01234, inputTokens: 12001, outputTokens: 340))
                == .foot(keyword: nil, text: "12,001 in · 340 out · $0.0123"))
        #expect(foot(TurnResult(outputTokens: 5)) == .foot(keyword: nil, text: "5 out"))
    }

    @Test func aTurnThatCostNothingHasNoFoot() {
        #expect(foot(TurnResult(text: "done", costUsd: 0, inputTokens: 0, outputTokens: 0)) == nil)
        let state = chat(item("m", .assistantMessage, text: "hi"), ending: TurnResult(text: "hi"))
        #expect(TranscriptRows.rows(of: state).map(\.id) == ["m"])
    }

    @Test func recordsATurnTheOwnerStopped() {
        #expect(foot(TurnResult(stopped: true)) == .foot(keyword: "turn stopped", text: ""))
        // Stopping is the owner's doing, whatever the agent then exited with.
        #expect(
            foot(TurnResult(interruptionReason: .crashed, inputTokens: 5, stopped: true))
                == .foot(keyword: "turn stopped", text: "5 in"))
    }

    @Test func saysWhyATurnWasCutOff() {
        #expect(
            foot(TurnResult(interruptionReason: .crashed))
                == .foot(keyword: "turn interrupted", text: "the agent exited"))
        #expect(
            foot(TurnResult(interruptionReason: .serverRestart, outputTokens: 2))
                == .foot(keyword: "turn interrupted", text: "go-chamber restarted · 2 out"))
        #expect(
            foot(TurnResult(interruptionReason: .quota))
                == .foot(keyword: "turn interrupted", text: "the subscription limit was reached"))
        #expect(foot(TurnResult(interruptionReason: .idleTimeout)) == .foot(keyword: "turn interrupted", text: ""))
    }

    @Test func theFootFollowsTheLastItemOfItsTurn() {
        let state = chat(
            item("u", .userMessage, text: "go"), item("m", .assistantMessage, text: "done"),
            ending: TurnResult(inputTokens: 3))
        let all = TranscriptRows.rows(of: state)
        #expect(all.map(\.id) == ["u", "m", "m#foot"])
        #expect(all[2].content == .foot(keyword: nil, text: "3 in"))
    }
}

@Suite struct HiddenRows {
    @Test func anAnsweredQuestionToolLineGivesWayToItsRecord() {
        let all = rows(
            item("u", .userMessage, text: "go"), item("q", .toolCall, name: "AskUserQuestion"),
            item("d", .decision, text: "yes", name: "AskUserQuestion", decision: .answered))
        #expect(all.map(\.id) == ["u", "d"])
    }
}

@Suite struct TheMarkOfWhatIsNew {
    private func rows(_ items: [Item], firstNew: ItemID?, hooks: HookVisibility = .objected) -> [TranscriptRow] {
        var state = ChatState()
        for (index, item) in items.enumerated() {
            state.apply(Event(seq: index + 1, sessionId: "s1", type: .itemUpdated, item: item))
        }
        return TranscriptRows.rows(of: state, options: .init(hooks: hooks, firstNew: firstNew))
    }

    private let talk = [
        item("u1", .userMessage, text: "one"), item("a1", .assistantMessage, text: "first"),
        item("a2", .assistantMessage, text: "second"),
    ]

    @Test func itStandsBeforeTheFirstItemThatCameSince() {
        let all = rows(talk, firstNew: "a2")
        #expect(all.map(\.id) == ["u1", "a1", "new", "a2"])
        #expect(all[2].content == .newMark)
        #expect(all[2].toggles == nil)
    }

    @Test func withNothingNewThereIsNone() {
        #expect(rows(talk, firstNew: nil).map(\.id) == ["u1", "a1", "a2"])
        #expect(rows(talk, firstNew: "nobody").map(\.id) == ["u1", "a1", "a2"])
    }

    /// A hook that is not shown, a blank item: the mark stands before what
    /// is shown next.
    @Test func beforeAnItemThatIsNotShownItStandsBeforeTheNextThatIs() {
        let withHook = [
            talk[0], talk[1], item("h1", .hook, name: "PreToolUse", outcome: .success), talk[2],
        ]
        #expect(rows(withHook, firstNew: "h1").map(\.id) == ["u1", "a1", "new", "a2"])
        // With nothing shown after it, there is nothing to stand before.
        #expect(rows(Array(withHook.prefix(3)), firstNew: "h1").map(\.id) == ["u1", "a1"])
    }

    /// A run of tool lines folds into one row: the one that is new starts
    /// a run of its own, and the mark stands between the two.
    @Test func itSplitsARunOfToolLines() {
        let tools = (1...8).map {
            item("t\($0)", .toolCall, name: "Read", input: .object(["file_path": .string("/f\($0)")]))
        }
        let all = rows([talk[0]] + tools, firstNew: "t5")
        #expect(all.map(\.id) == ["u1", "run:t1", "new", "run:t5"])
    }

    @Test func itIsNotCountedAsTheStartOfATurn() {
        let all = rows([talk[0], talk[1], item("u2", .userMessage, text: "two")], firstNew: "u2")
        #expect(all.map(\.id) == ["u1", "a1", "new", "u2"])
        #expect(all.map(\.turn) == [1, nil, nil, 2])
    }
}
