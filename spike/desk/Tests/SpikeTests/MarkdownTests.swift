import AppKit
import SpikeMarkdown
import SpikeTranscript
import Testing

/// Question 2 (correctness half): the streaming renderer and Cmd+C.
@MainActor @Suite struct MarkdownTests {
    @Test func finishedBlocksFreezeAndOnlyTheTailIsReparsed() {
        var s = StreamingMarkdown()
        var text = ""
        for i in 0..<400 {
            let d = Corpus.delta(i)
            text += d
            s.append(d)
        }
        s.finish()
        let whole = MarkdownRenderer.document(text)
        #expect(s.frozen.count == whole.count)
        #expect(s.frozen.map { $0.attributed().string } == whole.map { $0.attributed().string })
        // Re-parsing everything on each delta would cost ~ n²/2 bytes.
        let quadratic = (text.utf8.count * 400) / 2
        print("[Q2] streamed \(text.utf8.count) bytes in 400 deltas; parsed \(s.parsedBytes) bytes (whole-text reparse: ~\(quadratic))")
        #expect(s.parsedBytes < quadratic / 10)
    }

    @Test func openFenceStaysTheTailUntilClosed() {
        var s = StreamingMarkdown()
        s.append("Intro paragraph.\n\n```go\nfunc main() {\n")
        #expect(s.frozen.count == 1)
        if case .code(let lang, _, _) = s.tail?.content { #expect(lang == "go") } else { Issue.record("tail is not code") }
        s.append("}\n```\n\nAfter.")
        #expect(s.frozen.count == 2)
    }

    @Test func corpusRendersEveryKindIncludingTheWideTable() {
        let blocks = MarkdownRenderer.document(Corpus.markdown(blocks: 60))
        let tables = blocks.filter { if case .table = $0.content { true } else { false } }
        let code = blocks.filter { if case .code = $0.content { true } else { false } }
        #expect(tables.count >= 1)
        #expect(code.count >= 10)
        if case .table(let t) = tables.first?.content { #expect(t.header.count == 12) }
    }

    @Test func documentCopiesAcrossBlocksWithTablesAsTSV() {
        let t = DocumentTranscript()
        t.load(MarkdownRenderer.document("Первый абзац.\n\n- пункт\n\n| a | b |\n|---|---|\n| 1 | два |\n\nПосле таблицы."))
        t.selectBlocks(0, 3)
        let copied = t.copySelection()
        print("[Q2] B copy across 4 blocks: \(String(reflecting: copied))")
        #expect(copied == "Первый абзац.\n•\tпункт\na\tb\n1\tдва\nПосле таблицы.\n")
    }

    @Test func rowsCopyOnlyFromTheModel() {
        let t = RowTranscript()
        t.load(MarkdownRenderer.document("Первый абзац.\n\n- пункт\n\nПосле."))
        t.selectBlocks(0, 2)
        #expect(t.copySelection() == "Первый абзац.\n•\tпункт\nПосле.\n")
    }
}

@MainActor @Suite struct InlineStyleTests {
    @Test func inlineCodeIsMonospaced() {
        let s = MarkdownRenderer.document("Абзац с `кодом` тут.")[0].attributed()
        let r = (s.string as NSString).range(of: "кодом")
        let font = s.attribute(.font, at: r.location, effectiveRange: nil) as? NSFont
        #expect(font?.isFixedPitch == true, "font: \(String(describing: font))")
    }
}
