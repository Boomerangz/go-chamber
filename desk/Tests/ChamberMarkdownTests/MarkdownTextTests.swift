import Testing

@testable import ChamberMarkdown

private func blocks(_ text: String) -> [MarkdownBlock] {
    MarkdownText.blocks(of: text)
}

@Suite struct Paragraphs {
    @Test func plainTextIsOneParagraph() {
        #expect(blocks("Привет, мир") == [.paragraph([.text("Привет, мир")])])
    }

    @Test func aBlankLineStartsAnotherParagraph() {
        #expect(blocks("one\n\ntwo") == [.paragraph([.text("one")]), .paragraph([.text("two")])])
    }

    @Test func nothingIsNothing() {
        #expect(blocks("").isEmpty)
        #expect(blocks(" \n\n").isEmpty)
    }

    @Test func aLineEndInsideAParagraphIsSoftAndTwoSpacesMakeItHard() {
        #expect(blocks("one\ntwo") == [.paragraph([.text("one"), .softBreak, .text("two")])])
        #expect(blocks("one  \ntwo") == [.paragraph([.text("one"), .lineBreak, .text("two")])])
    }

    @Test func marksTheInlineStyles() {
        #expect(
            blocks("a *b* **c** ~~d~~ `e`") == [
                .paragraph([
                    .text("a "), .emphasis([.text("b")]), .text(" "), .strong([.text("c")]), .text(" "),
                    .strikethrough([.text("d")]), .text(" "), .code("e"),
                ])
            ])
    }

    @Test func stylesNest() {
        #expect(blocks("**a *b***") == [.paragraph([.strong([.text("a "), .emphasis([.text("b")])])])])
    }

    @Test func aLinkKeepsItsDestinationAndWhatItSays() {
        #expect(
            blocks("see [the *docs*](https://x.test/a) and <https://y.test>") == [
                .paragraph([
                    .text("see "),
                    .link(destination: "https://x.test/a", [.text("the "), .emphasis([.text("docs")])]),
                    .text(" and "), .link(destination: "https://y.test", [.text("https://y.test")]),
                ])
            ])
    }

    @Test func anImageIsItsSourceAndWords() {
        #expect(blocks("![a *cat*](cat.png)") == [.paragraph([.image(source: "cat.png", alt: "a cat")])])
    }

    @Test func inlineHTMLStaysAsWritten() {
        #expect(blocks("a <b>c</b>") == [.paragraph([.text("a "), .text("<b>"), .text("c"), .text("</b>")])])
    }
}

@Suite struct Blocks {
    @Test func headingsKeepTheirLevel() {
        #expect(
            blocks("# One\n\n### Three `x`") == [
                .heading(level: 1, [.text("One")]), .heading(level: 3, [.text("Three "), .code("x")]),
            ])
    }

    @Test func aFencedBlockKeepsItsLanguageAndItsTextWithoutTheLastLineEnd() {
        #expect(
            blocks("```swift\nlet a = 1\n\nlet b = 2\n```") == [
                .code(language: "swift", text: "let a = 1\n\nlet b = 2")
            ])
        #expect(blocks("```\nplain\n```") == [.code(language: nil, text: "plain")])
        #expect(blocks("    indented") == [.code(language: nil, text: "indented")])
    }

    @Test func aFenceStillOpenIsCodeToTheEnd() {
        // A reply on its way: the fence has not closed yet.
        #expect(blocks("```go\nfunc main() {") == [.code(language: "go", text: "func main() {")])
    }

    @Test func aQuoteHoldsBlocks() {
        #expect(
            blocks("> one\n>\n> - two") == [
                .quote([
                    .paragraph([.text("one")]),
                    .list(start: nil, items: [MarkdownItem(blocks: [.paragraph([.text("two")])])]),
                ])
            ])
    }

    @Test func aRuleIsARule() {
        #expect(blocks("a\n\n---\n\nb") == [.paragraph([.text("a")]), .rule, .paragraph([.text("b")])])
    }

    @Test func anHTMLBlockStaysAsWritten() {
        #expect(blocks("<details>\nx\n</details>") == [.html("<details>\nx\n</details>")])
    }
}

@Suite struct Lists {
    @Test func bulletsAreItems() {
        #expect(
            blocks("- one\n- two") == [
                .list(
                    start: nil,
                    items: [
                        MarkdownItem(blocks: [.paragraph([.text("one")])]),
                        MarkdownItem(blocks: [.paragraph([.text("two")])]),
                    ])
            ])
    }

    @Test func aNumberedListKeepsWhereItStarts() {
        guard case .list(let start, let items)? = blocks("3. three\n4. four").first else {
            Issue.record("not a list")
            return
        }
        #expect(start == 3)
        #expect(items.count == 2)
    }

    @Test func listsNestAndItemsHoldSeveralBlocks() {
        #expect(
            blocks("- one\n  - inner\n\n  more\n") == [
                .list(
                    start: nil,
                    items: [
                        MarkdownItem(blocks: [
                            .paragraph([.text("one")]),
                            .list(start: nil, items: [MarkdownItem(blocks: [.paragraph([.text("inner")])])]),
                            .paragraph([.text("more")]),
                        ])
                    ])
            ])
    }

    @Test func aTaskKnowsWhetherItIsDone() {
        guard case .list(_, let items)? = blocks("- [x] done\n- [ ] not yet\n- plain").first else {
            Issue.record("not a list")
            return
        }
        #expect(items.map(\.checked) == [true, false, nil])
        #expect(items[0].blocks == [.paragraph([.text("done")])])
    }
}

@Suite struct Tables {
    @Test func aTableKeepsItsHeadRowsAndAlignments() {
        let table = "| Name | Count |  |\n|:--|--:|:-:|\n| `a` | 1 | x |\n| b | **2** | y |"
        #expect(
            blocks(table) == [
                .table(
                    MarkdownTable(
                        alignments: [.left, .right, .center],
                        header: [[.text("Name")], [.text("Count")], []],
                        rows: [
                            [[.code("a")], [.text("1")], [.text("x")]],
                            [[.text("b")], [.strong([.text("2")])], [.text("y")]],
                        ]))
            ])
    }

    @Test func columnsWithoutAnAlignmentHaveNone() {
        guard case .table(let table)? = blocks("| a | b |\n|---|---|\n| 1 | 2 |").first else {
            Issue.record("not a table")
            return
        }
        #expect(table.alignments == [nil, nil])
    }
}

@Suite struct PlainWords {
    @Test func inlinesReadAsTheirWords() {
        let inlines: [MarkdownInline] = [
            .text("a "), .strong([.text("b"), .emphasis([.text("c")])]), .code("d"),
            .link(destination: "u", [.text("e")]), .strikethrough([.text("f")]), .softBreak, .lineBreak,
            .image(source: "s", alt: "g"),
        ]
        #expect(MarkdownText.plain(inlines) == "a bcdef \ng")
    }
}
