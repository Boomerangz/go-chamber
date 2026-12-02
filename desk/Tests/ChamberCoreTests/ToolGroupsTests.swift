import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

// Ported from web/src/lib/group.test.ts and the toolLabel cases of
// toolSummary.test.ts.

private func node(
    _ id: String, kind: ItemKind = .toolCall, status: ItemStatus = .completed, name: String? = "Read",
    turn: String = "t1", exitCode: Int? = nil, input: JSONValue? = nil, text: String? = nil,
    children: [ItemNode] = []
) -> ItemNode {
    ItemNode(
        item: Item(
            id: id, sessionId: "s1", turnId: turn, kind: kind, status: status, text: text, name: name, input: input,
            exitCode: exitCode), children: children)
}

/// Tools that do more than look, so a pair of them alone stays apart.
private func todo(_ id: String, status: ItemStatus = .completed) -> ItemNode {
    node(id, status: status, name: "TodoWrite")
}

private func ran(_ id: String, exit: Int = 0, status: ItemStatus = .completed) -> ItemNode {
    node(id, kind: .command, status: status, name: "Bash", exitCode: exit)
}

private func thought(_ id: String, status: ItemStatus = .completed) -> ItemNode {
    node(id, kind: .reasoning, status: status, name: nil, text: "hmm")
}

private let message = node("m", kind: .assistantMessage, name: nil)

private func ids(_ nodes: [ItemNode]) -> [String] {
    nodes.map { node in
        node.group.map { "[" + $0.map(\.item.id).joined(separator: ",") + "]" } ?? node.item.id
    }
}

@Suite struct FoldingToolRuns {
    @Test func foldsThreeOrMoreFinishedToolLinesIntoOneRow() {
        let folded = ToolGroups.fold([
            node("u", kind: .userMessage, name: nil), node("a"), ran("b"), node("c", name: "Grep"), message,
        ])
        #expect(ids(folded) == ["u", "[a,b,c]", "m"])
        #expect(folded[1].item.id == "a")
        #expect(folded[1].children.isEmpty)
    }

    @Test func leavesRunsOfTwoAloneUnlessBothOnlyLooked() {
        #expect(ids(ToolGroups.fold([ran("a"), node("b"), message, node("c")])) == ["a", "b", "m", "c"])
    }

    @Test func foldsTwoReadsOrSearchesInARow() {
        #expect(ids(ToolGroups.fold([node("a"), node("b", name: "Grep"), message])) == ["[a,b]", "m"])
    }

    @Test func keepsACommandThatNeverRanOutOfAGroup() {
        let denied = node("no", kind: .command, name: "Bash")
        #expect(ids(ToolGroups.fold([node("a"), node("b"), denied])) == ["[a,b]", "no"])
    }

    @Test func keepsOutWhatIsRunningOrHasChildren() {
        let folded = ToolGroups.fold([
            todo("a"), todo("b"), todo("run", status: .streaming), todo("g"), todo("h"),
            node("sub", kind: .subagent, name: nil), todo("i"), todo("j"),
            node("kids", name: "TodoWrite", children: [todo("x")]),
        ])
        #expect(ids(folded) == ["a", "b", "run", "g", "h", "sub", "i", "j", "kids"])
    }

    @Test func takesAFailedToolAndACommandThatExitedNonZeroAndCountsThem() throws {
        let folded = ToolGroups.fold([todo("a"), todo("bad", status: .failed), ran("exit", exit: 1, status: .failed)])
        #expect(ids(folded) == ["[a,bad,exit]"])
        #expect(ToolGroups.failures(in: try #require(folded[0].group)) == 2)
    }

    @Test func carriesTheThoughtsBetweenToolLinesIntoTheGroupWithoutCountingThem() {
        #expect(
            ids(ToolGroups.fold([ran("a"), thought("r1"), ran("b"), thought("r2"), ran("c"), message]))
                == ["[a,r1,b,r2,c]", "m"])
        // Two tools that do more than look stay apart, thoughts or not.
        #expect(ids(ToolGroups.fold([ran("a"), thought("r1"), ran("b"), message])) == ["a", "r1", "b", "m"])
        #expect(ids(ToolGroups.fold([thought("r1"), message])) == ["r1", "m"])
        // A thought still being written is not folded away.
        #expect(ids(ToolGroups.fold([node("a"), node("b"), thought("t", status: .streaming)])) == ["[a,b]", "t"])
        #expect(
            ToolGroups.summary(of: [node("a"), thought("r1"), node("b", name: "Grep")])
                == "Read 1 file · searched 1 pattern")
    }

    @Test func keepsEditsOnLinesOfTheirOwn() {
        let folded = ToolGroups.fold([
            todo("a"), todo("b"), node("f", kind: .fileChange, name: "Edit"), todo("c"), todo("d"),
            node("w", name: "Write"), todo("e"), todo("g"), todo("h"),
        ])
        #expect(ids(folded) == ["a", "b", "f", "c", "d", "w", "[e,g,h]"])
    }

    @Test func takesACommandThatExitedZero() {
        #expect(ids(ToolGroups.fold([ran("a"), node("b"), node("c")])) == ["[a,b,c]"])
    }

    @Test func doesNotFoldAcrossTurns() {
        let folded = ToolGroups.fold([node("a"), node("b"), node("c"), node("d", turn: "t2"), node("e", turn: "t2")])
        #expect(ids(folded) == ["[a,b,c]", "[d,e]"])
    }

    @Test func startsANewRunAtTheSplitItem() {
        let nodes = ["a", "b", "c", "d", "e", "f", "g"].map { node($0) }
        #expect(ids(ToolGroups.fold(nodes, split: "d")) == ["[a,b,c]", "[d,e,f,g]"])
        #expect(ids(ToolGroups.fold(nodes, split: "b")) == ["a", "[b,c,d,e,f,g]"])
        #expect(ids(ToolGroups.fold(nodes, split: "a")) == ["[a,b,c,d,e,f,g]"])
        #expect(ids(ToolGroups.fold(nodes)) == ["[a,b,c,d,e,f,g]"])
    }

    @Test func namesTheLastMemberOfAGroupOrTheItemItself() {
        let group = ToolGroups.fold([node("a"), node("b"), node("c")])[0]
        #expect(group.lastItemID == "c")
        #expect(node("z").lastItemID == "z")
    }
}

@Suite struct GroupSummaries {
    private func reading(_ id: String, _ input: JSONValue) -> ItemNode {
        node(id, input: input)
    }

    @Test func saysWhatTheToolsDidInOrderCountingDistinctFiles() {
        let nodes = [
            reading("1", .object(["file_path": .string("/a")])), reading("2", .object(["file_path": .string("/b")])),
            reading("3", .object(["file_path": .string("/a")])),
            node("4", name: "Grep", input: .object(["pattern": .string("x")])),
            node("5", name: "Glob", input: .object(["pattern": .string("y")])),
            node("6", kind: .command, name: "Bash"),
        ]
        #expect(ToolGroups.summary(of: nodes) == "Read 2 files · searched 2 patterns · ran 1 command")
    }

    @Test func countsAFileByItsPathFieldOrEachCallWithoutOne() {
        let nodes = [
            reading("1", .object(["path": .string("/p")])), reading("2", .object(["notebook_path": .string("/p")])),
            reading("3", .string("raw")),
        ]
        #expect(ToolGroups.summary(of: nodes) == "Read 2 files")
        #expect(
            ToolGroups.summary(of: [reading("1", .object(["file_path": .string("")])), node("2")]) == "Read 2 files")
    }

    @Test func namesWebToolsAndOtherToolsWithACount() {
        let nodes = [
            node("1", name: "WebFetch"), node("2", name: "WebFetch"), node("3", name: "WebSearch"),
            node("4", name: "webSearch"), node("5", name: "TodoWrite"), node("6", name: "TodoWrite"),
            node("7", name: "mcp__github__get_issue"), node("8", name: nil), node("9", kind: .command, name: nil),
            node("10", kind: .command, name: nil),
        ]
        #expect(
            ToolGroups.summary(of: nodes)
                == "Fetched 2 pages · ran 2 web searches · TodoWrite ×2 · github · get_issue · tool · ran 2 commands")
    }

    @Test func readsOneSearchAndOnePageInTheSingular() {
        let nodes = [node("1", name: "Grep"), node("2", name: "WebFetch"), node("3", name: "WebSearch")]
        #expect(ToolGroups.summary(of: nodes) == "Searched 1 pattern · fetched 1 page · ran 1 web search")
    }

    @Test func nothingDoneNothingSaid() {
        #expect(ToolGroups.summary(of: []) == "")
    }
}

@Suite struct ToolLabels {
    @Test func namesMCPToolsByServerAndTool() {
        #expect(ToolGroups.label(of: "mcp__github__create_issue") == "github · create_issue")
        #expect(ToolGroups.label(of: "mcp__my_server__a__b") == "my_server · a__b")
    }

    @Test func leavesOtherNamesAlone() {
        #expect(ToolGroups.label(of: "Read") == "Read")
        #expect(ToolGroups.label(of: "mcp__only") == "mcp__only")
        #expect(ToolGroups.label(of: nil) == "tool")
        #expect(ToolGroups.label(of: "") == "tool")
    }
}
