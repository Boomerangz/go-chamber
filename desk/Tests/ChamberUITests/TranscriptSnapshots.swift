import AppKit
import ChamberCore
import ChamberVM
import ChamberWire
import Foundation
import SwiftUI
import Testing

@testable import ChamberUI

// MARK: - A session made of fixed events

private func item(
    _ id: String, _ kind: ItemKind, status: ItemStatus = .completed, text: String? = nil, name: String? = nil,
    input: JSONValue? = nil, path: String? = nil, diff: String? = nil, exitCode: Int? = nil, parent: String? = nil,
    outcome: HookOutcome? = nil, decision: Decision? = nil, turn: String = "t1"
) -> Item {
    Item(
        id: id, sessionId: "ask", turnId: turn, parentItemId: parent, kind: kind, status: status, text: text,
        name: name, input: input, path: path, diff: diff, exitCode: exitCode, outcome: outcome, decision: decision)
}

private func events(_ items: [Item], ending result: TurnResult? = nil) -> [Event] {
    var all = items.enumerated().map { index, item in
        Event(seq: index + 1, sessionId: "ask", type: .itemUpdated, item: item)
    }
    if let result { all.append(Event(seq: all.count + 1, sessionId: "ask", type: .turnEnded, result: result)) }
    return all
}

private func rows(
    _ items: [Item], ending result: TurnResult? = nil, toggled: Set<String> = [], firstNew: ItemID? = nil
) -> [TranscriptRow] {
    var chat = ChatState()
    for event in events(items, ending: result) { chat.apply(event) }
    return TranscriptRows.rows(
        of: chat, options: .init(folder: "/Users/me/Develop/go-chamber", toggled: toggled, firstNew: firstNew))
}

/// A talk of many turns: more than a view shows at once.
private func longTalk(turns: Int) -> [Item] {
    (1...turns).flatMap { turn in
        [
            item("u\(turn)", .userMessage, text: "Вопрос \(turn)?", turn: "t\(turn)"),
            item(
                "a\(turn)", .assistantMessage,
                text: (1...4).map { "Ответ \(turn), абзац \($0): сигнал уходит раньше, чем ребёнок сменил группу." }
                    .joined(separator: "\n\n"), turn: "t\(turn)"),
        ]
    }
}

private func command(_ id: String, _ line: String, exit: Int = 0, output: String? = nil, parent: String? = nil) -> Item
{
    item(
        id, .command, status: exit == 0 ? .completed : .failed, text: output, name: "Bash",
        input: .object(["command": .string(line)]), exitCode: exit, parent: parent)
}

private func read(_ id: String, _ path: String, parent: String? = nil) -> Item {
    item(id, .toolCall, name: "Read", input: .object(["file_path": .string(path)]), parent: parent)
}

private let answer = """
    ## Что нашлось

    Тест падает из‑за **гонки** в `session_darwin.go`: сигнал уходит раньше, чем ребёнок \
    успевает сменить группу. Подробности — в [issue 412](https://example.com/issues/412), \
    а *короткая* версия ниже.

    1. Читатель закрывает pty первым.
    2. `SIGHUP` получает уже чужая группа:
       - на Linux это видно сразу;
       - на macOS — раз в сотню прогонов.
    3. Тест ждёт вывода и не дожидается.

    ```go
    func (s *Session) Close() error {
        s.once.Do(func() { close(s.done) })
        return s.pty.Close()
    }
    ```

    > Сначала дождаться ребёнка, потом закрывать.

    | Платформа | Прогонов | Упало |
    |---|---|---|
    | darwin/arm64 | 500 | 4 |
    | linux/amd64 | 500 | 0 |

    - [x] воспроизвести
    - [ ] починить ~~и забыть~~
    """

/// A question, an answer with every kind of markdown, and a turn that
/// is still being written.
private let talk: [Item] = [
    item("u1", .userMessage, text: "Почему падает TestSessionClose?\nПосмотри pty."),
    item("a1", .assistantMessage, text: answer),
    item("u2", .userMessage, text: "Чини.", turn: "t2"),
    item("a2", .assistantMessage, status: .streaming, text: "Меняю порядок: сначала `Wait`, потом", turn: "t2"),
]

/// A table too wide for the column: a long path, a long sentence, numbers
/// set to the right.
private let wideTable = """
    Что меняется:

    | Файл | Что меняется | Строк |
    |:--|:--|--:|
    | `internal/adapters/pty/session_darwin.go` | Сигнал уходит группе только после того, как ребёнок сменил группу; до этого ждём `Wait` и закрываем pty, иначе читатель видит **EOF** раньше вывода. | 42 |
    | `internal/app/terminal.go` | Порт `PTYFactory` получает контекст. | 7 |
    | [docs/native-runtime.md](docs/native-runtime.md) | Абзац про порядок закрытия. | 118 |

    Больше ничего не трогаю.
    """

/// A turn of work: thought, commands, files, a subagent, what went wrong.
private let work: [Item] = [
    item("u1", .userMessage, text: "Run the pty tests and fix what fails."),
    item("r1", .reasoning, text: "The failure is likely in Close.\nLook at the order of teardown first."),
    command(
        "c1", "go test ./internal/adapters/pty -run TestSessionClose -count=50", exit: 1,
        output: """
            --- FAIL: TestSessionClose (0.42s)
                session_test.go:88: no output after close
            FAIL
            FAIL	go-chamber/internal/adapters/pty	3.117s
            """),
    read("t1", "/Users/me/Develop/go-chamber/internal/adapters/pty/session.go"),
    read("t2", "/Users/me/Develop/go-chamber/internal/adapters/pty/session_darwin.go"),
    item("t3", .toolCall, name: "Grep", input: .object(["pattern": .string("SIGHUP")])),
    command("c2", "git log --oneline -5 -- internal/adapters/pty"),
    item("m1", .assistantMessage, text: "The child is signalled before it is waited for."),
    item(
        "s1", .subagent, status: .streaming, name: "Explore",
        input: .object(["description": .string("Find every caller of Close")])),
    item("s1a", .toolCall, name: "Grep", input: .object(["pattern": .string("\\.Close\\(")]), parent: "s1"),
    read("s1b", "/Users/me/Develop/go-chamber/internal/app/terminals.go", parent: "s1"),
    item(
        "f1", .fileChange, name: "Edit", path: "/Users/me/Develop/go-chamber/internal/adapters/pty/session.go",
        diff: "@@ -41,2 +41,3 @@\n-\ts.pty.Close()\n+\t<-s.exited\n+\ts.pty.Close()\n"),
    item(
        "h1", .hook, status: .failed, text: "gofmt: session.go needs formatting", name: "PostToolUse", outcome: .blocked
    ),
    item("d1", .decision, text: "only inside the worktree", name: "Bash", decision: .denied),
    command("c3", "make check-go", parent: nil),
    item("e1", .error, status: .failed, text: "The agent stopped: usage limit reached", name: ChatState.turnFailed),
]

/// A short exchange for the window as a whole.
let shortTalk: [Event] = events(
    [
        item("u1", .userMessage, text: "Почему падает TestSessionClose?"),
        command("c1", "go test ./internal/adapters/pty -run TestSessionClose", exit: 1, output: "FAIL"),
        item(
            "a1", .assistantMessage,
            text: "Сигнал уходит раньше, чем ребёнок меняет группу. Починю порядок в `Close`:\n\n"
                + "1. дождаться ребёнка;\n2. закрыть pty."),
    ], ending: TurnResult(costUsd: 0.07, inputTokens: 5400, outputTokens: 310))

/// History answered from what the test holds.
struct CannedHistory: HistorySource {
    var events: [Event] = []
    var failure: HistoryUnavailable?

    func latest(of session: SessionID) async throws -> HistoryPage {
        if let failure { throw failure }
        return HistoryPage(events: events, before: 0, hasMore: false, lastSeq: events.last?.seq ?? 0)
    }
    func older(of session: SessionID, before: Int) async throws -> HistoryPage {
        HistoryPage(events: [], before: 0, hasMore: false, lastSeq: 0)
    }
    func events(of session: SessionID, after seq: Int) async throws -> [Event] { [] }
}

/// A server that takes every word and does nothing with it; one that
/// never answers; one that refuses.
struct NoActions: SessionActions, RequestAnswers, SessionStarter, SessionSettings, CompletionSource {
    enum Manner {
        case taken, silent
        case refusing(String)
    }

    struct Refusal: Error, CustomStringConvertible {
        var description: String
    }

    var manner = Manner.taken
    /// What the server says of its agents and of the folder it is asked for.
    var clis: [CLIStatus] = []
    var listing: FolderListing?
    /// The models every agent offers; nil when the list cannot be had.
    var models: [ModelInfo]? = []
    /// What a mention finds and what the agent's commands are.
    var files: [FileMatch] = []
    var commands: [Command] = []

    func files(matching query: String, in session: SessionID) async throws -> [FileMatch] { files }
    func commands(of session: SessionID) async throws -> [Command] { commands }

    func models(of agent: AgentKind, in folder: String?, anew: Bool) async throws -> [ModelInfo] {
        guard let models else { throw Refusal(description: "the CLI is not installed") }
        return models
    }
    func choose(_ choice: ModelChoice, for session: SessionID) async throws -> SessionSnapshot {
        try await answer()
        return SessionSnapshot(id: session, agent: .claude, cwd: "/", status: .idle)
    }
    func setMode(_ mode: String, of session: SessionID) async throws -> SessionSnapshot {
        try await answer()
        return SessionSnapshot(id: session, agent: .claude, cwd: "/", status: .idle)
    }

    func agents() async throws -> [CLIStatus] { clis }
    func startWorktree(_ agent: AgentKind, in folder: String, branch: String, continuing: Bool) async throws
        -> SessionSnapshot
    {
        try await start(agent, in: folder)
    }

    func start(_ agent: AgentKind, in folder: String) async throws -> SessionSnapshot {
        if case .refusing(let why) = manner { throw StartRefusal.folder(why) }
        try await answer()
        return SessionSnapshot(id: "started", agent: agent, cwd: folder, status: .detached)
    }
    func folders(at path: String, hidden: Bool) async throws -> FolderListing {
        guard let listing else { throw StartRefusal.other("no such folder: \(path)") }
        return listing
    }

    func send(_ text: String, images: [String], to session: SessionID) async throws { try await answer() }
    func attach(_ image: Data, to session: SessionID) async throws -> String {
        try await answer()
        // A name of its own for every picture.
        return "\(image.reduce(0) { ($0 &* 31) &+ Int($1) }).png"
    }
    func steer(_ text: String, in session: SessionID) async throws { try await answer() }
    func interrupt(_ session: SessionID) async throws { try await answer() }
    func resume(_ session: SessionID) async throws { try await answer() }
    func respond(_ answer: RespondRequest, to request: RequestID, in session: SessionID) async throws {
        try await self.answer()
    }

    private func answer() async throws {
        switch manner {
        case .taken: return
        case .silent: try? await Task.sleep(for: .seconds(3600))
        case .refusing(let why): throw Refusal(description: why)
        }
    }
}

/// Code in several languages, one of every tone among them.
private let coloured = """
    ```ts
    // Reads a session.
    @Injectable()
    export class Reader<T> extends Base {
      async read(id: string): Promise<T | null> {
        return this.cache.get(`session:${id}`) ?? null
      }
    }
    ```

    ```bash
    #!/bin/sh
    if [ -z "$HOME" ]; then echo "no home" >&2; exit 1; fi
    cat <<EOF > "${OUT:-out}.txt"
    It's $(date)
    EOF
    ```

    ```yaml
    name: desk # the client
    on: [push]
    steps:
      - run: |
          make check
        timeout: 30
    ```

    ```diff
    --- a/session.go
    +++ b/session.go
    @@ -12,3 +12,4 @@ func (s *Session) Close() error {
    -	return s.pty.Close()
    +	_ = s.cmd.Wait()
    +	return s.pty.Close()
    ```

    ```html
    <!-- the page -->
    <a class="link" href="/x">T&amp;C</a>
    ```

    ```css
    a.link:hover { color: #3550b8; margin: 0 4px; --gap: 2px }
    ```

    ```klingon
    nuqneH: "plain" // in no language we read
    ```
    """

/// A picture of one colour with a disc in it, so its bytes are the same on
/// every machine.
@MainActor private func shot(_ width: Int, _ height: Int, _ hex: UInt32) -> NSImage {
    let rep = NSBitmapImageRep(
        bitmapDataPlanes: nil, pixelsWide: width, pixelsHigh: height, bitsPerSample: 8, samplesPerPixel: 4,
        hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
    NSGraphicsContext.saveGraphicsState()
    NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
    NSColor(hex: hex).setFill()
    NSRect(x: 0, y: 0, width: width, height: height).fill()
    NSColor(hex: 0xf9f8f4).setFill()
    NSBezierPath(ovalIn: NSRect(x: width / 2 - 60, y: height / 2 - 60, width: 120, height: 120)).fill()
    NSGraphicsContext.restoreGraphicsState()
    let image = NSImage(size: NSSize(width: width, height: height))
    image.addRepresentation(rep)
    return image
}

/// The owner's message with pictures at every stage of getting here.
private func pictured(_ pictures: [(String, PictureState)], text: String = "Look.") -> TranscriptRow {
    TranscriptRow(
        id: "u1", turn: 1,
        content: .user(
            text: text, images: pictures.map { TranscriptPicture(id: $0.0, state: $0.1) }, viaMCP: false,
            folded: nil))
}

private let stages: [(String, PictureState)] = [
    ("wide", .ready), ("tall", .ready), ("soon", .waiting), ("gone", .failed),
    // Said to be here, and not: the same as one that never came.
    ("lost", .ready),
]

@MainActor private func album() -> [String: NSImage] {
    ["wide": shot(480, 300, 0x3550b8), "tall": shot(300, 480, 0xb86a00)]
}

// MARK: - Pictures

@MainActor @Suite(.serialized, .enabled(if: Snapshot.canRender)) struct TranscriptSnapshots {
    private func document(_ rows: [TranscriptRow]) -> some View {
        TranscriptDocument(rows: rows).background(Theme.paper)
    }

    @Test(arguments: [false, true]) func aConversationInMarkdown(dark: Bool) async throws {
        let verdict = try await Snapshot.verifyTranscript(
            document(rows(talk)), named: dark ? "transcript-talk-dark" : "transcript-talk",
            size: CGSize(width: 820, height: 900), dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test(arguments: [false, true]) func aTurnOfWork(dark: Bool) async throws {
        let all = rows(work, ending: TurnResult(costUsd: 0.42, inputTokens: 18200, outputTokens: 2310))
        let verdict = try await Snapshot.verifyTranscript(
            document(all), named: dark ? "transcript-work-dark" : "transcript-work",
            size: CGSize(width: 820, height: 760), dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func whatWasFoldedIsOpened() async throws {
        let all = rows(work, toggled: ["run:r1", "r1", "s1a", "f1"])
        let verdict = try await Snapshot.verifyTranscript(
            document(all), named: "transcript-work-open", size: CGSize(width: 820, height: 1100))
        #expect(verdict.matched, "\(verdict)")
    }

    @Test(arguments: [false, true]) func aTableWiderThanTheColumn(dark: Bool) async throws {
        let verdict = try await Snapshot.verifyTranscript(
            document(rows([item("a1", .assistantMessage, text: wideTable)])),
            named: dark ? "transcript-table-dark" : "transcript-table", size: CGSize(width: 820, height: 330),
            dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aTableInANarrowWindow() async throws {
        let verdict = try await Snapshot.verifyTranscript(
            document(rows([item("a1", .assistantMessage, text: wideTable)])), named: "transcript-table-narrow",
            size: CGSize(width: 420, height: 560))
        #expect(verdict.matched, "\(verdict)")
    }

    @Test(arguments: [false, true]) func codeInItsColours(dark: Bool) async throws {
        let verdict = try await Snapshot.verifyTranscript(
            document(rows([item("a1", .assistantMessage, text: coloured)])),
            named: dark ? "transcript-code-dark" : "transcript-code", size: CGSize(width: 820, height: 1010),
            dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test(arguments: [false, true]) func picturesUnderTheMessageTheyWereSentWith(dark: Bool) async throws {
        let album = album()
        let rows = [
            pictured(stages, text: "Что не так с графиком? Вот снимки."),
            TranscriptRow(
                id: "a1", content: .assistant(text: "На первом снимке ось подписана не той единицей.", streaming: false)
            ),
        ]
        let verdict = try await Snapshot.verifyTranscript(
            TranscriptDocument(rows: rows, pictures: { album[$0] }).background(Theme.paper),
            named: dark ? "transcript-pictures-dark" : "transcript-pictures", size: CGSize(width: 820, height: 300),
            dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test(arguments: [false, true]) func whatCameWhileTheOwnerWasAway(dark: Bool) async throws {
        let verdict = try await Snapshot.verifyTranscript(
            document(rows(talk, firstNew: "a2")), named: dark ? "transcript-new-dark" : "transcript-new",
            size: CGSize(width: 820, height: 900), dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aTurnThatCameWhileTheOwnerWasAway() async throws {
        let verdict = try await Snapshot.verifyTranscript(
            document(rows(talk, firstNew: "u2")), named: "transcript-new-turn", size: CGSize(width: 820, height: 900))
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aNarrowWindowKeepsTheColumn() async throws {
        let verdict = try await Snapshot.verifyTranscript(
            document(rows(talk)), named: "transcript-narrow", size: CGSize(width: 420, height: 1100))
        #expect(verdict.matched, "\(verdict)")
    }
}

/// The attribute edits a text storage went through.
@MainActor private final class EditsSeen {
    var ranges: [NSRange] = []
}

// MARK: - What the document does

@MainActor @Suite struct TheTranscriptDocument {
    @Test func navigateHeadingTurnAndCopyReply() throws {
        let document = view(
            rows([item("u", .userMessage, text: "Вопрос"), item("a", .assistantMessage, text: "## Итог\n\nОтвет")]))
        let text = document.textView
        #expect(text.navigate(.nextHeading))
        #expect((text.string as NSString).substring(with: text.selectedRange()).contains("Итог"))
        text.pasteboard = NSPasteboard.withUniqueName()
        #expect(text.navigate(.copyReply))
        #expect(text.pasteboard.string(forType: .string) == "## Итог\n\nОтвет")
        #expect(text.navigate(.previousTurn))
        #expect(text.selectedRange().location == 0)
    }

    // The caret of a talk is not seen, and stands where the talk ends: a
    // step is taken from what is read, and the next one from the last.
    @Test func aStepThroughTheTalkStartsFromWhatIsInView() throws {
        let items = (1...40).flatMap { turn in
            [
                item("u\(turn)", .userMessage, text: "Вопрос \(turn)", turn: "t\(turn)"),
                item("a\(turn)", .assistantMessage, text: "## Итог \(turn)\n\nОтвет \(turn)", turn: "t\(turn)"),
            ]
        }
        let document = view(rows(items))
        let text = document.textView
        func chosen() -> Int? {
            let words = (text.string as NSString).substring(with: text.selectedRange())
            return Int(words.trimmingCharacters(in: .whitespacesAndNewlines).dropFirst("Итог ".count))
        }
        let clip = document.scrollView.contentView
        clip.scroll(to: CGPoint(x: 0, y: 900))
        document.scrollView.reflectScrolledClipView(clip)

        #expect(text.navigate(.nextHeading))
        let first = try #require(chosen())
        #expect(first > 1 && first < 40)
        #expect(text.navigate(.nextHeading))
        #expect(chosen() == first + 1)
        #expect(text.navigate(.previousHeading))
        #expect(chosen() == first)
    }

    private func view(_ rows: [TranscriptRow]) -> TranscriptDocumentView {
        let view = TranscriptDocumentView(frame: NSRect(x: 0, y: 0, width: 800, height: 600))
        view.layoutSubtreeIfNeeded()
        view.show(rows)
        return view
    }

    @Test func existingAnswerUsesTheChosenTypographyAndInsets() throws {
        let answer = rows([item("a", .assistantMessage, text: "Русский текст")])
        let document = view(answer)
        let previous = document.textView.textContainerInset
        document.show(
            answer, renderer: TranscriptRenderer(readSize: 32, family: "Georgia", lineSpacing: 6, padding: 38))
        let storage = try #require(document.textView.textStorage)
        let font = try #require(storage.attribute(.font, at: 0, effectiveRange: nil) as? NSFont)
        let style = try #require(storage.attribute(.paragraphStyle, at: 0, effectiveRange: nil) as? NSParagraphStyle)
        #expect(font.familyName == "Georgia")
        #expect(font.pointSize == 32)
        #expect(style.minimumLineHeight == 57)
        #expect(document.textView.textContainerInset.height == 38)
        #expect(document.textView.textContainerInset.width == previous.width + 18)
    }

    /// The paragraph that holds a piece of the text.
    private func fragment(of piece: String, in view: TranscriptDocumentView) throws -> NSTextLayoutFragment {
        let layout = try #require(view.textView.textLayoutManager)
        let at = (view.string as NSString).range(of: piece).location
        try #require(at != NSNotFound, "no \(piece.debugDescription) in the document")
        layout.ensureLayout(for: layout.documentRange)
        let location = try #require(layout.location(layout.documentRange.location, offsetBy: at))
        return try #require(layout.textLayoutFragment(for: location))
    }

    /// A point inside that paragraph, as the text view counts.
    private func point(of piece: String, in view: TranscriptDocumentView) throws -> CGPoint {
        let frame = try fragment(of: piece, in: view).layoutFragmentFrame
        let origin = view.textView.textContainerOrigin
        return CGPoint(x: frame.minX + 4 + origin.x, y: frame.midY + origin.y)
    }

    private func decor(of piece: String, in view: TranscriptDocumentView) throws -> RowDecor {
        let at = (view.string as NSString).range(of: piece).location
        return try #require(view.textView.textStorage?.attribute(.rowDecor, at: at, effectiveRange: nil) as? RowDecor)
    }

    /// A pasteboard of the test's own: the system's is the owner's.
    private func board() -> NSPasteboard {
        NSPasteboard(name: NSPasteboard.Name("chamber.test.\(UUID().uuidString)"))
    }

    @Test func aBlockOfCodeHasABarWithItsLanguageAndCopy() throws {
        let view = view(rows([item("a1", .assistantMessage, text: "```go\nreturn nil\r\n}\n```\n\n```\nplain\n```")]))
        #expect(view.string.contains("go\nreturn nil\n}\n"))
        // A block in no language says so, as the web client does.
        #expect(view.string.contains("text\nplain\n"))
        let storage = try #require(view.textView.textStorage)
        let string = view.string as NSString
        #expect(try decor(of: "go\n", in: view).action == "Copy")
        #expect(try decor(of: "return nil", in: view).action == nil)
        #expect(try decor(of: "text\n", in: view).action == "Copy")
        // Every line of the block knows the whole of it.
        for piece in ["go\n", "return nil", "}\n"] {
            let at = string.range(of: piece).location
            #expect(storage.attribute(.codeCopy, at: at, effectiveRange: nil) as? String == "return nil\n}", "\(piece)")
        }
        #expect(
            storage.attribute(.codeCopy, at: string.range(of: "plain").location, effectiveRange: nil) as? String
                == "plain")
    }

    @Test func pressingCopyTakesTheCodeAndSaysSo() throws {
        let view = view(rows([item("a1", .assistantMessage, text: "Before.\n\n```go\nreturn nil\n```")]))
        let board = board()
        defer { board.releaseGlobally() }
        view.textView.pasteboard = board
        // The language is not the button, and prose has none.
        #expect(!view.textView.press(at: try point(of: "go\n", in: view)))
        #expect(!view.textView.press(at: try point(of: "Before.", in: view)))
        #expect(board.string(forType: .string) == nil)

        let bar = try #require(try fragment(of: "go\n", in: view) as? DecoratedFragment)
        let frame = try #require(bar.actionFrame)
        let origin = view.textView.textContainerOrigin
        // The word stands at the right end of the block's first line.
        #expect(frame.maxX > 600)
        #expect(view.textView.press(at: CGPoint(x: frame.midX + origin.x, y: frame.midY + origin.y)))
        #expect(board.string(forType: .string) == "return nil")
        let decor = try decor(of: "go\n", in: view)
        #expect(decor.acted)
        view.textView.settle(decor)
        #expect(!decor.acted)
        #expect(try fragment(of: "return nil", in: view) is DecoratedFragment)
        #expect((try fragment(of: "return nil", in: view) as? DecoratedFragment)?.actionFrame == nil)
    }

    /// What a pressed "Copy" draws is no text, and its decor is the same
    /// object as before: a live window draws the paragraph again only when
    /// the text system is told that its attributes changed.
    @Test func aPressedWordIsDrawnAgain() throws {
        let view = view(rows([item("a1", .assistantMessage, text: "Before.\n\n```go\nreturn nil\n```")]))
        let board = board()
        defer { board.releaseGlobally() }
        view.textView.pasteboard = board
        let storage = try #require(view.textView.textStorage)
        let seen = EditsSeen()
        let watch = NotificationCenter.default.addObserver(
            forName: NSTextStorage.didProcessEditingNotification, object: storage, queue: nil
        ) { note in
            guard let storage = note.object as? NSTextStorage, storage.editedMask == .editedAttributes else { return }
            let range = storage.editedRange
            MainActor.assumeIsolated { seen.ranges.append(range) }
        }
        defer { NotificationCenter.default.removeObserver(watch) }

        let bar = (view.string as NSString).range(of: "go\n")
        let frame = try #require((try fragment(of: "go\n", in: view) as? DecoratedFragment)?.actionFrame)
        let origin = view.textView.textContainerOrigin
        #expect(view.textView.press(at: CGPoint(x: frame.midX + origin.x, y: frame.midY + origin.y)))
        #expect(seen.ranges.count == 1)
        #expect(seen.ranges.allSatisfy { NSIntersectionRange($0, bar).length > 0 })
        view.textView.settle(try decor(of: "go\n", in: view))
        #expect(seen.ranges.count == 2)
        // Nothing of the text itself changed.
        #expect(view.string.contains("go\nreturn nil\n"))
    }

    @Test func theMenuOffersWhatLiesUnderThePointer() throws {
        let reply = "Done:\n\n```go\nreturn nil\n```"
        let view = view(
            rows([item("u1", .userMessage, text: "Do it."), item("a1", .assistantMessage, text: reply)]))
        let board = board()
        defer { board.releaseGlobally() }
        view.textView.pasteboard = board
        #expect(
            view.textView.offers(at: try point(of: "Do it.", in: view))
                == [CopyOffer(title: "Copy Message", text: "Do it.")])
        #expect(
            view.textView.offers(at: try point(of: "Done:", in: view)) == [CopyOffer(title: "Copy Reply", text: reply)])
        let code = try point(of: "return nil", in: view)
        #expect(
            view.textView.offers(at: code) == [
                CopyOffer(title: "Copy Code", text: "return nil"), CopyOffer(title: "Copy Reply", text: reply),
            ])
        #expect(view.textView.offers(at: CGPoint(x: 40, y: 90_000)).isEmpty)

        let items = view.textView.copyItems(at: code)
        #expect(items.map(\.title) == ["Copy Code", "Copy Reply"])
        #expect(items.allSatisfy { view.textView.validateMenuItem($0) })
        view.textView.copyOffered(items[1])
        #expect(board.string(forType: .string) == reply)
        view.textView.copyOffered(items[0])
        #expect(board.string(forType: .string) == "return nil")
    }

    /// The pictures drawn in each paragraph that has any.
    private func shots(in text: NSAttributedString) -> [[RowDecor.Shot]] {
        var all: [[RowDecor.Shot]] = []
        text.enumerateAttribute(.rowDecor, in: NSRange(location: 0, length: text.length)) { value, _, _ in
            if let decor = value as? RowDecor, !decor.shots.isEmpty { all.append(decor.shots) }
        }
        return all
    }

    private func lineHeights(in text: NSAttributedString) -> [CGFloat] {
        var all: [CGFloat] = []
        text.enumerateAttribute(.rowDecor, in: NSRange(location: 0, length: text.length)) { value, range, _ in
            guard let decor = value as? RowDecor, !decor.shots.isEmpty else { return }
            let style = text.attribute(.paragraphStyle, at: range.location, effectiveRange: nil) as? NSParagraphStyle
            all.append(style?.minimumLineHeight ?? -1)
        }
        return all
    }

    @Test func sentPicturesStandInARowUnderTheMessage() {
        let album = album()
        let text = TranscriptRenderer().attributed(pictured(stages), first: true, pictures: { album[$0] })
        // The pictures are drawn: the text has a line for them and no word.
        #expect(text.string == "Look.\n\n")
        let rows = shots(in: text)
        #expect(rows.map { $0.map(\.id) } == [["wide", "tall", "soon", "gone", "lost"]])
        // Each as wide as it is up to 120, a tall one cut, six apart, from
        // where the message starts.
        #expect(
            rows.first?.map(\.frame) == [
                CGRect(x: 56, y: 0, width: 120, height: 75), CGRect(x: 182, y: 0, width: 120, height: 120),
                CGRect(x: 308, y: 0, width: 120, height: 90), CGRect(x: 434, y: 0, width: 120, height: 90),
                CGRect(x: 560, y: 0, width: 120, height: 90),
            ])
        #expect(rows.first?.map { $0.image != nil } == [true, true, false, false, false])
        #expect(rows.first?.map(\.failed) == [false, false, false, true, true])
        // The line is as tall as the tallest of them.
        #expect(lineHeights(in: text) == [120])
    }

    @Test func picturesThatDoNotFitGoOnTheNextLine() {
        let album = album()
        var renderer = TranscriptRenderer()
        renderer.measure = 300
        let text = renderer.attributed(pictured(stages), first: true, pictures: { album[$0] })
        let rows = shots(in: text)
        #expect(rows.map { $0.map(\.id) } == [["wide", "tall"], ["soon", "gone"], ["lost"]])
        #expect(rows.map { $0.map(\.frame.minX) } == [[56, 182], [56, 182], [56]])
        #expect(lineHeights(in: text) == [120, 90, 90])
        #expect(text.string == "Look.\n\n\n\n")
    }

    @Test func aMessageWithoutPicturesHasNoLineForThem() {
        let text = TranscriptRenderer().attributed(pictured([]), first: true)
        #expect(text.string == "Look.\n")
        #expect(shots(in: text).isEmpty)
    }

    @Test func aMessageOfPicturesAloneHasNoLineOfWords() {
        let text = TranscriptRenderer().attributed(pictured([("soon", .waiting)], text: ""), first: true)
        #expect(text.string == "\n")
        let decor = text.attribute(.rowDecor, at: 0, effectiveRange: nil) as? RowDecor
        #expect(decor?.shots.map(\.id) == ["soon"])
        // The turn's number stands beside the top of the pictures, where
        // a line of words would have been.
        #expect(decor?.margin?.string == "1.")
        #expect(decor?.marginHeight == 23)
    }

    @Test func pressingAPictureOpensIt() throws {
        let album = album()
        let view = TranscriptDocumentView(frame: NSRect(x: 0, y: 0, width: 800, height: 600))
        view.layoutSubtreeIfNeeded()
        view.pictures = { album[$0] }
        var opened: [String] = []
        view.onPicture = { opened.append($0) }
        view.show([pictured(stages)])

        let layout = try #require(view.textView.textLayoutManager)
        layout.ensureLayout(for: layout.documentRange)
        // The pictures' line follows the words.
        let location = try #require(layout.location(layout.documentRange.location, offsetBy: 6))
        let line = try #require(layout.textLayoutFragment(for: location) as? DecoratedFragment)
        let tall = try #require(line.shotFrame("tall"))
        let wide = try #require(line.shotFrame("wide"))
        #expect(tall.size == CGSize(width: 120, height: 120))
        #expect(tall.minX - wide.minX == 126)
        #expect(line.shotFrame("nothing") == nil)
        let origin = view.textView.textContainerOrigin

        #expect(view.textView.press(at: CGPoint(x: tall.midX + origin.x, y: tall.midY + origin.y)))
        #expect(opened == ["tall"])
        // One that is not here yet opens too: whole, it may come.
        let soon = try #require(line.shotFrame("soon"))
        #expect(view.textView.press(at: CGPoint(x: soon.midX + origin.x, y: soon.midY + origin.y)))
        #expect(opened == ["tall", "soon"])
        // Under a picture shorter than its line, and between two, is paper.
        #expect(!view.textView.press(at: CGPoint(x: wide.midX + origin.x, y: wide.maxY + 10 + origin.y)))
        #expect(!view.textView.press(at: CGPoint(x: wide.maxX + 3 + origin.x, y: wide.midY + origin.y)))
        #expect(!view.textView.press(at: try point(of: "Look.", in: view)))
        #expect(opened == ["tall", "soon"])
    }

    @Test func aWordReceivedTogetherAppearsInSeveralSteps() async throws {
        func answer(_ text: String, live: Bool = true) -> TranscriptRow {
            TranscriptRow(id: "answer", content: .assistant(text: text, streaming: live))
        }
        let original = "Ответ "
        let word = "появляется"
        let view = view([answer(original)])
        view.present([answer(original + word)], renderer: TranscriptRenderer(), animate: true)
        #expect(view.string.contains(original + "п"))
        #expect(!view.string.contains(word))
        await view.waitForReveal()
        #expect(view.string.contains(original + word))
        view.present([answer(original + word + " целиком")], renderer: TranscriptRenderer(), animate: true)
        view.present([answer("Готово", live: false)], renderer: TranscriptRenderer(), animate: true)
        try await Task.sleep(for: .milliseconds(50))
        #expect(view.string.trimmingCharacters(in: .whitespacesAndNewlines) == "Готово")
    }

    @Test func revealingPreservesGraphemesAndBypassesHistoryAndReducedMotion() async throws {
        func answer(_ text: String) -> TranscriptRow {
            TranscriptRow(id: "answer", content: .assistant(text: text, streaming: true))
        }
        let view = view([])
        view.present([answer("История")], renderer: TranscriptRenderer(), animate: true)
        #expect(view.string.contains("История"))
        view.present([answer("История👩🏽‍💻текст")], renderer: TranscriptRenderer(), animate: true)
        #expect(view.string.contains("История👩🏽‍💻"))
        #expect(!view.string.contains("текст"))
        view.present([answer("История👩🏽‍💻текст")], renderer: TranscriptRenderer(), animate: false)
        #expect(view.string.contains("История👩🏽‍💻текст"))
        view.present([answer("Замена")], renderer: TranscriptRenderer(), animate: true)
        try await Task.sleep(for: .milliseconds(40))
        #expect(view.string.contains("Замена"))
        #expect(!view.string.contains("История"))
    }

    @Test func streamingTheLastParagraphPreservesEarlierTextKitParagraphs() throws {
        func answer(_ text: String) -> TranscriptRow {
            TranscriptRow(id: "answer", content: .assistant(text: text, streaming: true))
        }
        let start = "Первый абзац.\n\nВторой абзац"
        let view = view([answer(start)])
        let first = try decor(of: "Первый", in: view)
        let selection = (view.string as NSString).range(of: "Первый")
        view.textView.setSelectedRange(selection)
        view.show([answer(start + " растёт.\n\n# Новый заголовок")])
        #expect(try decor(of: "Первый", in: view) === first)
        #expect(view.textView.selectedRange() == selection)
        #expect(view.string.contains("Второй абзац растёт."))
        view.show([answer("Заменённый абзац.\n\nОтвет исправлен.")])
        #expect(!view.string.contains("Первый"))
        #expect(view.string.contains("Ответ исправлен."))
    }

    @Test func streamingCodeAfterRetainedProseIsColouredAtItsDocumentOffset() async throws {
        let prefix = TranscriptRow(id: "prior", content: .assistant(text: "👩🏽‍💻", streaming: false))
        func answer(_ text: String) -> TranscriptRow {
            TranscriptRow(id: "stream", content: .assistant(text: text, streaming: true))
        }
        let prose = "Сначала текст.\n\nЗатем ещё.\n\n"
        let view = view([prefix, answer(prose + "~~~swift\nlet a")])
        view.show([prefix, answer(prose + "~~~swift\nlet a = 1\n~~~")])
        await view.colours.settle()
        let storage = try #require(view.textView.textStorage)
        let range = (storage.string as NSString).range(of: "let a")
        #expect(
            storage.attribute(.foregroundColor, at: range.location, effectiveRange: nil) as? NSColor
                == Theme.Paint.colour(of: .keyword))
        #expect(storage.attribute(.codeCopy, at: range.location, effectiveRange: nil) as? String == "let a = 1")
    }

    @Test func aStreamingFenceStaysPlainUntilItCloses() async throws {
        let source = "Предисловие\n\n~~~~swift\nlet x = 1\n"
        let view = view(rows([item("a", .assistantMessage, status: .streaming, text: source)]))
        let storage = try #require(view.textView.textStorage)
        func colour() -> NSColor? {
            let position = (storage.string as NSString).range(of: "let x").location
            return storage.attribute(.foregroundColor, at: position, effectiveRange: nil) as? NSColor
        }
        #expect(colour() == Theme.Paint.ink)
        view.show(rows([item("a", .assistantMessage, status: .streaming, text: source + "~~~\n")]))
        #expect(colour() == Theme.Paint.ink)
        view.show(rows([item("a", .assistantMessage, status: .streaming, text: source + "~~~~\n")]))
        #expect(colour() == Theme.Paint.ink)
        await view.colours.settle()
        #expect(colour() == Theme.Paint.colour(of: .keyword))
    }

    @Test func pendingColoursFollowTheirRowAndDiscardReplacedText() async throws {
        let fenced = "~~~swift\nlet result = 1\n~~~"
        let prefix = TranscriptRow(id: "prefix", content: .assistant(text: "до", streaming: false))
        let stale = TranscriptRow(id: "old", content: .assistant(text: fenced, streaming: false))
        let kept = TranscriptRow(id: "kept", content: .assistant(text: fenced, streaming: false))
        let view = view([prefix, stale, kept])
        let replacement = TranscriptRow(id: "old", content: .assistant(text: "let plain 👩🏽‍💻", streaming: false))
        view.show([prefix, replacement, kept])
        await view.colours.settle()
        let storage = try #require(view.textView.textStorage)
        func colour(_ word: String) -> NSColor? {
            let range = (storage.string as NSString).range(of: word)
            return storage.attribute(.foregroundColor, at: range.location, effectiveRange: nil) as? NSColor
        }
        #expect(colour("let plain") == Theme.Paint.ink)
        #expect(colour("let result") == Theme.Paint.colour(of: .keyword))
    }

    /// Code in a language the client reads is set in the colours of what
    /// it is; in any other it stays ink.
    @Test func aCodeBlockInAKnownLanguageIsColoured() async throws {
        let said = "```go\n// note\r\nreturn nil\n```\n\n```klingon\nreturn nil\n```"
        let view = view(rows([item("a1", .assistantMessage, text: said)]))
        await view.colours.settle()
        let storage = try #require(view.textView.textStorage)
        let string = storage.string as NSString
        func colour(_ range: NSRange) -> NSColor? {
            storage.attribute(.foregroundColor, at: range.location, effectiveRange: nil) as? NSColor
        }
        let first = string.range(of: "return")
        let second = string.range(of: "return", range: NSRange(first.upperBound..<string.length))
        #expect(colour(string.range(of: "// note")) == Theme.Paint.colour(of: .comment))
        #expect(colour(first) == Theme.Paint.colour(of: .keyword))
        #expect(colour(string.range(of: "nil")) == Theme.Paint.colour(of: .constant))
        #expect(colour(second) == Theme.Paint.ink)
        #expect(second.location != NSNotFound)
    }

    /// Equal paragraphs share their attributes in Foundation: the gap under
    /// a row must be the last paragraph's alone, and wholly its own.
    @Test func theGapUnderARowBelongsToItsLastParagraphOnly() throws {
        let text = TranscriptRenderer().attributed(rows(talk)[0], first: true, gap: 14)
        let string = text.string as NSString
        let first = string.paragraphRange(for: NSRange(location: 0, length: 0))
        let second = string.paragraphRange(for: NSRange(location: first.upperBound, length: 0))
        #expect(second.upperBound == text.length)
        func spacing(at index: Int) -> CGFloat? {
            (text.attribute(.paragraphStyle, at: index, effectiveRange: nil) as? NSParagraphStyle)?.paragraphSpacing
        }
        #expect(spacing(at: first.location) == 0)
        #expect(spacing(at: first.upperBound - 1) == 0)
        #expect(spacing(at: second.location) == 14)
        #expect(spacing(at: second.upperBound - 1) == 14)

        // And so it is laid out, whatever else the process has rendered.
        let view = view(rows(talk))
        let layout = try #require(view.textView.textLayoutManager)
        layout.ensureLayout(for: layout.documentRange)
        var heights: [CGFloat] = []
        layout.enumerateTextLayoutFragments(from: layout.documentRange.location, options: []) { fragment in
            heights.append(fragment.layoutFragmentFrame.height)
            return heights.count < 2
        }
        #expect(heights == [23, 37])
    }

    /// A line is as tall as it is set. An offset of the baseline does not
    /// move the letters of a line in this layout, it makes the line
    /// shorter: the reply's 24 pt came out as 21.
    @Test func everyLineIsAsTallAsItIsSet() throws {
        for rows in [rows(talk), rows(work, toggled: ["run:r1", "r1", "s1a", "f1"])] {
            let view = view(rows)
            let storage = try #require(view.textView.textStorage)
            let layout = try #require(view.textView.textLayoutManager)
            layout.ensureLayout(for: layout.documentRange)
            var wrong: [String] = []
            var lines = 0
            layout.enumerateTextLayoutFragments(from: layout.documentRange.location, options: []) { fragment in
                let at = layout.offset(from: layout.documentRange.location, to: fragment.rangeInElement.location)
                guard at < storage.length,
                    let style = storage.attribute(.paragraphStyle, at: at, effectiveRange: nil) as? NSParagraphStyle
                else { return true }
                for line in fragment.textLineFragments where line.characterRange.length > 0 {
                    lines += 1
                    let height = line.typographicBounds.height
                    if abs(height - style.minimumLineHeight) > 0.01 {
                        wrong.append("\(height) for \(style.minimumLineHeight) at \(at)")
                    }
                }
                return true
            }
            #expect(lines > 10)
            #expect(wrong.isEmpty, "\(wrong.prefix(5))")
            var offsets = 0
            storage.enumerateAttribute(.baselineOffset, in: NSRange(location: 0, length: storage.length)) {
                value, _, _ in
                if value != nil { offsets += 1 }
            }
            #expect(offsets == 0)
        }
    }

    // A table's lines are cut to its columns before the layout sees them:
    // a line the layout wrapped on its own would throw the columns off.
    @Test(arguments: [800, 420] as [CGFloat]) func aWideTableIsWrappedInsideItsColumns(width: CGFloat) throws {
        let view = TranscriptDocumentView(frame: NSRect(x: 0, y: 0, width: width, height: 600))
        view.layoutSubtreeIfNeeded()
        view.show(rows([item("a1", .assistantMessage, text: wideTable)]))
        let layout = try #require(view.textView.textLayoutManager)
        layout.ensureLayout(for: layout.documentRange)
        var wrapped = 0
        var rowsSeen = 0
        layout.enumerateTextLayoutFragments(from: layout.documentRange.location, options: []) { fragment in
            guard let paragraph = fragment.textElement as? NSTextParagraph else { return true }
            let said = paragraph.attributedString.string
            guard said.contains("\t") else { return true }
            rowsSeen += 1
            let lines = said.components(separatedBy: "\u{2028}").count
            let laid = fragment.textLineFragments.filter { $0.characterRange.length > 0 }.count
            #expect(laid == lines, "\(said)")
            if lines > 1 { wrapped += 1 }
            return true
        }
        #expect(rowsSeen == 4)
        #expect(wrapped > 0)
        // Nothing of what the cells say is lost to the wrapping.
        let said = view.string.replacingOccurrences(of: "\u{2028}", with: "")
        for word in ["session_darwin.go", "ребёнок", "раньше", "вывода.", "PTYFactory", "118", "Строк"] {
            #expect(said.contains(word), "\(word)")
        }
    }

    // With a mouse plugged in a scroller has a track of its own, 17pt
    // wide: with nothing to scroll it is not kept on the sheet.
    @Test func aScrollerWithNothingToScrollTakesNoRoom() {
        let view = TranscriptDocumentView(frame: NSRect(x: 0, y: 0, width: 800, height: 900))
        view.scrollView.scrollerStyle = .legacy
        view.layoutSubtreeIfNeeded()
        view.show(rows(talk))
        view.scrollView.tile()
        #expect(view.textView.frame.height <= 900)
        #expect(view.scrollView.contentSize.width == 800)
    }

    // A request's block rises over the composer and the transcript gets
    // shorter: that is not the reader scrolling away from the end.
    @Test func aShorterViewStillFollowsTheEnd() {
        // In a window nobody sees: there a view learns of its size the
        // way it does in the app.
        let window = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 800, height: 900), styleMask: [.borderless], backing: .buffered,
            defer: true)
        window.isReleasedWhenClosed = false
        let view = TranscriptDocumentView(frame: NSRect(x: 0, y: 0, width: 800, height: 900))
        window.contentView = view
        func resize(to height: CGFloat) {
            window.setContentSize(NSSize(width: 800, height: height))
            view.layoutSubtreeIfNeeded()
        }
        func hidden() -> CGFloat { view.textView.frame.height - view.scrollView.contentView.bounds.maxY }
        // A talk that fits: nothing is hidden.
        view.layoutSubtreeIfNeeded()
        view.show(rows(talk))
        #expect(view.follows)
        #expect(hidden() < 1)

        resize(to: 300)
        #expect(view.follows)
        #expect(hidden() < 1)
        // And what comes next is seen.
        view.show(rows(talk + [item("u9", .userMessage, text: "Ещё вопрос.", turn: "t9")]))
        #expect(hidden() < 1)

        // Shorter and taller again, the end stays in view.
        resize(to: 200)
        #expect(view.follows)
        #expect(hidden() < 1)
        resize(to: 400)
        #expect(view.follows)
        #expect(hidden() < 1)
    }

    /// What stands at the top of what the view shows, a little way in.
    private func atTheTop(of view: TranscriptDocumentView) throws -> String {
        let layout = try #require(view.textView.textLayoutManager)
        let top = view.scrollView.contentView.bounds.minY - view.textView.textContainerOrigin.y
        let fragment = try #require(
            layout.textLayoutFragment(for: CGPoint(x: 0, y: top + TranscriptDocumentView.markRoom + 4)))
        return try #require(fragment.textElement as? NSTextParagraph).attributedString.string
    }

    @Test func theViewSaysWhetherTheEndOfTheTalkIsOnScreen() {
        let view = TranscriptDocumentView(frame: NSRect(x: 0, y: 0, width: 800, height: 600))
        var told: [Bool] = []
        view.onEnd = { told.append($0) }
        view.layoutSubtreeIfNeeded()
        // Nothing is shown: there is no end to see.
        #expect(told.isEmpty)
        view.show(rows(longTalk(turns: 12)))
        #expect(told == [true])
        // The reader goes back to the start.
        view.scrollView.contentView.scroll(to: .zero)
        #expect(told == [true, false])
        // What comes meanwhile does not bring the end into view.
        view.show(rows(longTalk(turns: 13)))
        #expect(told == [true, false])
        view.scrollToEnd()
        #expect(told == [true, false, true])
    }

    @Test func aTalkWithMoreNewsThanFitsOpensAtTheMark() throws {
        let view = TranscriptDocumentView(frame: NSRect(x: 0, y: 0, width: 800, height: 600))
        var told: [Bool] = []
        view.onEnd = { told.append($0) }
        view.layoutSubtreeIfNeeded()
        view.show(rows(longTalk(turns: 12), firstNew: "a6"))
        #expect(!view.follows)
        // The end was never on screen: there is nothing to take back.
        #expect(told.isEmpty)
        #expect(try atTheTop(of: view) == "new since you left\n")
        // What comes next leaves the reader there.
        view.show(rows(longTalk(turns: 13), firstNew: "a6"))
        #expect(try atTheTop(of: view) == "new since you left\n")
        // At the end they have read it all.
        view.scrollToEnd()
        #expect(told == [true])
    }

    @Test func aViewSizedAfterItsRowsStillOpensAtTheMark() throws {
        let window = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 800, height: 600), styleMask: [.borderless], backing: .buffered,
            defer: true)
        window.isReleasedWhenClosed = false
        let view = TranscriptDocumentView(frame: .zero)
        view.show(rows(longTalk(turns: 12), firstNew: "a6"))
        window.contentView = view
        view.layoutSubtreeIfNeeded()
        #expect(!view.follows)
        #expect(try atTheTop(of: view) == "new since you left\n")
    }

    @Test func newsThatFitsLeavesTheEndInView() {
        let view = TranscriptDocumentView(frame: NSRect(x: 0, y: 0, width: 800, height: 600))
        var told: [Bool] = []
        view.onEnd = { told.append($0) }
        view.layoutSubtreeIfNeeded()
        view.show(rows(longTalk(turns: 12), firstNew: "a12"))
        #expect(view.follows)
        #expect(told == [true])
        #expect(view.string.contains("new since you left"))
    }

    @Test func aMarkThatComesWhileTheReaderIsElsewhereMovesNothing() throws {
        let view = TranscriptDocumentView(frame: NSRect(x: 0, y: 0, width: 800, height: 600))
        view.layoutSubtreeIfNeeded()
        view.show(rows(longTalk(turns: 12)))
        view.scrollView.contentView.scroll(to: .zero)
        view.show(rows(longTalk(turns: 12), firstNew: "a6"))
        #expect(view.scrollView.contentView.bounds.minY == 0)
    }

    @Test func saysWhatTheRowsSay() {
        let view = view(rows(talk))
        #expect(view.string.contains("Почему падает TestSessionClose?"))
        #expect(view.string.contains("Читатель закрывает pty первым."))
        #expect(view.string.contains("darwin/arm64\t500\t4"))
        #expect(!view.string.contains("**"))
    }

    @Test func setsAgainOnlyWhatChanged() {
        var said = talk
        let view = view(rows(said))
        let before = view.string
        said[3] = item(
            "a2", .assistantMessage, status: .streaming, text: "Меняю порядок: сначала `Wait`, потом `Close`.",
            turn: "t2")
        view.show(rows(said))
        #expect(view.string.hasPrefix(String(before.dropLast(4))))
        #expect(view.string.contains("потом Close."))
        // The same rows shown again leave the text alone.
        let settled = view.string
        view.show(rows(said))
        #expect(view.string == settled)
    }

    @Test func olderRowsGoAboveWhatIsShown() {
        let view = view(rows(Array(talk[2...])))
        #expect(!view.string.contains("TestSessionClose"))
        view.show(rows(talk))
        #expect(view.string.contains("TestSessionClose"))
        #expect(view.string.components(separatedBy: "Чини.").count == 2)
    }

    @Test func aPressOnAFoldedLineTogglesIt() throws {
        let view = view(rows(work))
        let text = view.textView
        let layout = try #require(text.textLayoutManager)
        layout.ensureLayout(for: layout.documentRange)
        var found: [String] = []
        // Every paragraph is asked what a press in its middle would toggle.
        layout.enumerateTextLayoutFragments(from: layout.documentRange.location, options: []) { fragment in
            let frame = fragment.layoutFragmentFrame
            let origin = text.textContainerOrigin
            if let id = text.toggle(at: CGPoint(x: origin.x + 80, y: origin.y + frame.midY)), found.last != id {
                found.append(id)
            }
            return true
        }
        #expect(found == ["run:r1", "s1a", "s1b", "f1", "h1"], "\(found)")
        #expect(text.toggle(at: CGPoint(x: 80, y: 4)) == nil)
    }

    @Test func copiesLineBreaksAsLineEnds() {
        let view = view(rows([item("a", .assistantMessage, text: "one  \ntwo")]))
        view.textView.selectAll(nil)
        let board = NSPasteboard(name: NSPasteboard.Name("chamber.tests.\(UUID().uuidString)"))
        defer { board.releaseGlobally() }
        #expect(view.textView.writeSelection(to: board, type: .string))
        #expect(board.string(forType: .string) == "one\ntwo\n")
    }
}
