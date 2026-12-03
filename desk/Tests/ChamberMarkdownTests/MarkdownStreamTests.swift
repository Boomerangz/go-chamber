import Testing

@testable import ChamberMarkdown

@Test func streamingReusesClosedBlocksAndMatchesTheFullParser() {
    var stream = MarkdownStream()
    let beginning = String(repeating: "Готовый абзац.\n\n", count: 200)
    var text = beginning + "Последний абзац\n"
    #expect(stream.update(text) == MarkdownText.blocks(of: text))
    text += "ещё одна строка"
    #expect(stream.update(text) == MarkdownText.blocks(of: text))
    #expect(stream.reparsedBytes < 100)

    let samples = [
        "## Заголовок\n\n- первая\n- вторая\n\n  продолжение\n\n- третья",
        "| a | b |\n|---|---|\n| один | два |\n\nдалее",
        "до\n\n```swift\nlet x = 1\n\nlet y = 2\n```\n\nпосле",
        "[пример][url]\n\nдальше\n\n[url]: https://example.com",
        "> a\n> b\n\n> c\n\nнезакрытый *текст*",
        "Первый абзац\r\n\r\nВторой\r\n\r\nПоследний",
        "a\rb\n\n* x\n\n* y\n\n# header\nlast",
        "text\n#\n\n---\n\nindented\n    code",
    ]
    for sample in samples {
        var prefix = ""
        for character in sample {
            prefix.append(character)
            #expect(stream.update(prefix) == MarkdownText.blocks(of: prefix))
        }
    }
}

@Test func anOpenFenceIsRecognizedInsideListsAndQuotes() {
    for prefix in ["", "> ", "- "] {
        let body = prefix == "- " ? "  " : prefix
        let start = prefix + "~~~~go\n" + body + "return nil\n"
        var stream = MarkdownStream()
        _ = stream.update(start + body + "~~~")
        #expect(stream.endsInOpenFence)
        _ = stream.update(start + body + "~~~~")
        #expect(!stream.endsInOpenFence)
    }
}
