import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

// Ported from web/src/lib/tree.test.ts. sameNode has no port: it compared
// object identity for React; here a node is a value and == says the same.

private func item(
    _ id: String, parent: String? = nil, kind: ItemKind = .toolCall, status: ItemStatus = .completed,
    name: String? = nil
) -> Item {
    Item(id: id, sessionId: "s1", parentItemId: parent, kind: kind, status: status, name: name)
}

private func tree(_ items: Item..., order: [String]? = nil) -> [ItemNode] {
    ItemTree.nodes(
        order: order ?? items.map(\.id), items: Dictionary(uniqueKeysWithValues: items.map { ($0.id, $0) }))
}

private func ids(_ nodes: [ItemNode]) -> [String] { nodes.map(\.item.id) }

@Suite struct Nesting {
    @Test func nestsChildrenUnderTheirParentPreservingOrder() {
        let nodes = tree(item("a"), item("b", parent: "a"), item("c"), item("d", parent: "a"))
        #expect(ids(nodes) == ["a", "c"])
        #expect(ids(nodes[0].children) == ["b", "d"])
    }

    @Test func treatsOrphansAndUnknownParentsAsRoots() {
        #expect(ids(tree(item("a", parent: "missing"), item("b"))) == ["a", "b"])
    }

    @Test func skipsIDsWithoutItems() {
        #expect(ids(tree(item("a"), order: ["ghost", "a"])) == ["a"])
    }

    @Test func handlesDeepNesting() {
        let nodes = tree(item("a"), item("b", parent: "a"), item("c", parent: "b"))
        #expect(nodes[0].children[0].children[0].item.id == "c")
    }

    @Test func aChildListedBeforeItsParentStillNestsUnderIt() {
        let nodes = tree(item("kid", parent: "a"), item("a"))
        #expect(ids(nodes) == ["a"])
        #expect(ids(nodes[0].children) == ["kid"])
    }

    @Test func rebuiltTreesOverTheSameItemsAreEqualAndAnyChangedItemShows() {
        let before = tree(item("a"), item("b", parent: "a"))
        #expect(before == tree(item("a"), item("b", parent: "a")))
        #expect(before != tree(item("a"), item("b", parent: "a", status: .failed)))
        #expect(before != tree(item("a"), item("b", parent: "a"), item("c", parent: "a")))
    }
}

@Suite struct Pruning {
    @Test func dropsWhatIsNotKeptChildrenIncluded() {
        let nodes = tree(item("a"), item("b", parent: "a"), item("c", parent: "a"), item("d"))
        let kept = ItemTree.prune(nodes) { $0.id != "b" && $0.id != "d" }
        #expect(ids(kept) == ["a"])
        #expect(ids(kept[0].children) == ["c"])
    }

    @Test func keepsEverythingWhenNothingIsDropped() {
        let nodes = tree(item("a"), item("b", parent: "a"))
        #expect(ItemTree.prune(nodes) { _ in true } == nodes)
    }

    @Test func aDroppedParentTakesItsChildrenWithIt() {
        let nodes = tree(item("a"), item("b", parent: "a"))
        #expect(ItemTree.prune(nodes) { $0.id != "a" }.isEmpty)
    }
}

@Suite struct HookSettings {
    private func hook(status: ItemStatus = .completed, text: String? = nil, outcome: HookOutcome? = .success) -> Item {
        Item(id: "h", sessionId: "s1", kind: .hook, status: status, text: text, name: "Stop", outcome: outcome)
    }

    private func shown(_ hooks: HookVisibility) -> [Bool] {
        let said = hook(text: "context")
        let silent = hook()
        let failed = hook(status: .failed, text: "exit 1", outcome: .error)
        let blocked = hook(text: "no", outcome: .blocked)
        let blank = Item(id: "m", sessionId: "s1", kind: .assistantMessage, status: .completed)
        return [said, silent, failed, blocked, blank].map { ItemTree.shows($0, hooks: hooks) }
    }

    @Test func showsByDefaultOnlyHooksThatStoppedTheAgentOrFailed() {
        #expect(shown(.objected) == [false, false, true, true, false])
    }

    @Test func showsEveryHookWhenAskedToButNotBlankMessages() {
        #expect(shown(.all) == [true, true, true, true, false])
    }

    @Test func keepsOnlyFailedHooksWhenHooksAreOff() {
        #expect(shown(.none) == [false, false, true, false, false])
    }

    @Test func aHookThatFailedWithoutAnOutcomeIsStillShown() {
        #expect(ItemTree.shows(hook(status: .failed, outcome: nil), hooks: .none))
    }
}

@Suite struct ShownRows {
    private let rows = ["a", "c", "e"].map { ItemNode(item: item($0)) }
    private let order = ["a", "b", "c", "d", "e"]

    @Test func keepsAnIDTheTranscriptShows() {
        #expect(ItemTree.shownFrom("c", order: order, rows: rows) == "c")
    }

    @Test func movesAHiddenIDOnToTheNextRowShown() {
        #expect(ItemTree.shownFrom("b", order: order, rows: rows) == "c")
        #expect(ItemTree.shownFrom("d", order: order, rows: rows) == "e")
    }

    @Test func hasNothingWhenNoRowFollowsOrThereIsNoID() {
        #expect(ItemTree.shownFrom("f", order: order + ["f"], rows: rows) == nil)
        #expect(ItemTree.shownFrom("zz", order: order, rows: rows) == nil)
        #expect(ItemTree.shownFrom(nil, order: order, rows: rows) == nil)
    }
}

@Suite struct AnsweredQuestions {
    private func node(_ id: String, kind: ItemKind = .toolCall, name: String? = nil, status: ItemStatus = .completed)
        -> ItemNode
    {
        ItemNode(item: item(id, kind: kind, status: status, name: name))
    }

    @Test func dropsAQuestionToolLineItsDecisionRecordAlreadyTells() {
        let nodes = [
            node("u", kind: .userMessage), node("q", name: "AskUserQuestion"), node("d", kind: .decision),
            node("a", kind: .assistantMessage),
        ]
        #expect(ids(ItemTree.withoutAnsweredQuestions(nodes)) == ["u", "d", "a"])
    }

    @Test func keepsAQuestionWithNoRecordAfterItInItsTurnAndOtherTools() {
        let nodes = [
            node("q1", name: "AskUserQuestion"), node("u", kind: .userMessage), node("d", kind: .decision),
            node("r", name: "Read"), node("q2", name: "AskUserQuestion", status: .pending),
        ]
        #expect(ids(ItemTree.withoutAnsweredQuestions(nodes)) == ["q1", "u", "d", "r", "q2"])
    }

    @Test func hidesOnlyQuestionToolLinesBeforeTheRecordNotWhatRanBesideThem() {
        let nodes = [
            node("q", name: "AskUserQuestion"), node("r", name: "Read"),
            node("c", kind: .command, name: "AskUserQuestion"), node("n"), node("d", kind: .decision),
        ]
        #expect(ids(ItemTree.withoutAnsweredQuestions(nodes)) == ["r", "c", "n", "d"])
    }

    @Test func changesNothingWhenNothingIsHidden() {
        let nodes = [node("a", kind: .assistantMessage)]
        #expect(ItemTree.withoutAnsweredQuestions(nodes) == nodes)
    }
}
