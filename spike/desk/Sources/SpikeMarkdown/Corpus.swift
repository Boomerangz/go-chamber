import Foundation

/// Deterministic transcript content for the benchmark and the demo:
/// paragraphs (Latin and Cyrillic), lists, fenced code, a wide GFM table.
public enum Corpus {
    static let paragraphs = [
        "The server streams **normalized events** over one WebSocket; the client keeps a reducer and renders `Item`s as they arrive. Finished blocks never change, so only the tail is re-parsed.",
        "Сервер отдаёт нормализованные события через один WebSocket, а клиент собирает из них транскрипт. Готовые блоки не меняются — заново разбирается только *последний* незакрытый блок, и это `дёшево`.",
        "Съешь же ещё этих мягких французских булок, да выпей чаю. Широкая электрификация южных губерний даст мощный толчок подъёму сельского хозяйства.",
        "A [link to the docs](https://example.com/docs) and ~~strikethrough~~ text, with an inline `let x = 42` and a long word: Donaudampfschifffahrtsgesellschaftskapitän.",
    ]

    static let lists = [
        "- первый пункт списка\n- second item with `code`\n  - вложенный пункт\n  - nested item two\n- третий пункт",
        "1. Build the server: `go build ./cmd/go-chamber`\n2. Start it with fake CLIs on `PATH`\n3. Открыть окно и проверить прокрутку",
    ]

    static let code = [
        "```swift\nfunc greet(_ name: String) -> String {\n    // Привет из Swift\n    let count = name.count * 2\n    return \"Hello, \\(name)! \\(count)\"\n}\n```",
        "```go\nfunc (s *server) websocket(w http.ResponseWriter, r *http.Request) {\n\tc, err := acceptSameOrigin(w, r) // проверка Origin\n\tif err != nil {\n\t\treturn\n\t}\n\tdefer c.CloseNow()\n}\n```",
        "```python\ndef fib(n: int) -> int:\n    \"\"\"Числа Фибоначчи.\"\"\"\n    a, b = 0, 1\n    for _ in range(n):\n        a, b = b, a + b\n    return a\n```",
    ]

    public static let wideTable =
        "| Файл | Строк | Покрытие | Статус | Owner | Changed | Added | Removed | Language | Path | Notes | Ещё колонка |\n"
        + "|---|---:|---:|---|---|---|---:|---:|---|---|---|---|\n"
        + "| server.go | 412 | 91.2% | ✅ ok | igor | 2026-12-01 | 12 | 3 | Go | internal/adapters/http/server.go | the router and middleware | длинное значение ячейки |\n"
        + "| ws.go | 188 | 88.0% | ⚠️ warn | igor | 2026-11-29 | 40 | 17 | Go | internal/adapters/http/ws.go | events socket, presence | проверка Origin |\n"
        + "| Types.generated.swift | 1320 | — | 🤖 generated | swiftwire | 2026-12-02 | 1320 | 0 | Swift | desk/Sources/ChamberWire | do not edit by hand | сгенерировано из Go |"

    /// The n-th block's markdown.
    public static func block(_ n: Int) -> String {
        switch n % 10 {
        case 0: "## Раздел \(n / 10 + 1): heading"
        case 1, 4, 7: paragraphs[n % paragraphs.count]
        case 2, 8: lists[n % lists.count]
        case 3, 6: code[n % code.count]
        case 5: paragraphs[(n + 1) % paragraphs.count]
        default: n % 50 == 9 ? wideTable : "> Цитата: a quoted remark, block \(n)."
        }
    }

    public static func markdown(blocks: Int) -> String {
        (0..<blocks).map(block).joined(separator: "\n\n")
    }

    /// The streaming text for the live block: words of mixed scripts.
    public static func delta(_ i: Int) -> String {
        let words = ["stream", "поток", "events", "события", "`code`", "**жирный**", "tail", "хвост", "блок", "block"]
        return words[i % words.count] + (i % 37 == 36 ? "\n\n" : " ")
    }
}
