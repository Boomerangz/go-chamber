import AppKit
import ChamberCore
import ChamberVM
import ChamberWire
import Foundation
import SwiftUI
import Testing

@testable import ChamberUI

/// A folder whose files are what the test says they are.
struct CannedFiles: FileSource {
    var files: [String: Data] = [:]
    /// How long a file is said to be, when longer than what is given.
    var sizes: [String: Int] = [:]

    func file(_ path: String, in session: SessionID, upTo limit: Int) async throws -> FileHead {
        guard let bytes = files[path] else { throw FileUnavailable(reason: "there is no such file") }
        return FileHead(bytes: Data(bytes.prefix(limit)), size: sizes[path] ?? bytes.count)
    }
}

// MARK: - Links

@MainActor @Suite struct LinksInWhatAnAgentSays {
    /// The links of a reply, each as it is kept; nil for one not kept as text.
    private func links(in markdown: String) -> [String?] {
        let row = TranscriptRow(id: "a", content: .assistant(text: markdown, streaming: false))
        let text = TranscriptRenderer().attributed(row, first: true)
        var found: [String?] = []
        text.enumerateAttribute(.link, in: NSRange(location: 0, length: text.length)) { value, _, _ in
            if let value { found.append(value as? String) }
        }
        return found
    }

    /// A link is kept as written: read as an address it would lose a path
    /// with a space, and the system would be free to open it.
    @Test func aLinkKeepsWhatWasWritten() {
        let found = links(in: "see [app](src/app.go#L3), [notes](<my notes.md>) and [site](https://x.dev/a)")
        #expect(found == ["src/app.go#L3", "my notes.md", "https://x.dev/a"])
    }

    @Test func aPressOnALinkIsToldAndNeverLeftToTheSystem() throws {
        let follower = LinkFollower()
        var followed: [String] = []
        follower.follow = { followed.append($0) }
        let text = NSTextView()
        #expect(follower.textView(text, clickedOnLink: "src/app.go#L3", at: 0))
        #expect(follower.textView(text, clickedOnLink: try #require(URL(string: "https://x.dev")), at: 0))
        #expect(followed == ["src/app.go#L3", "https://x.dev"])
        // What is no link at all goes nowhere either.
        #expect(follower.textView(text, clickedOnLink: 7, at: 0))
        #expect(followed.count == 2)
    }

    @Test func theTranscriptAndAPlanFollowTheirLinks() throws {
        var followed: [String] = []
        let document = TranscriptDocumentView(frame: NSRect(x: 0, y: 0, width: 800, height: 600))
        document.onLink = { followed.append("transcript " + $0) }
        let plan = ProseHolder()
        plan.onLink = { followed.append("plan " + $0) }
        for view in [document.textView as NSTextView, plan.textView] {
            let delegate = try #require(view.delegate)
            #expect(delegate.textView?(view, clickedOnLink: "a.md", at: 0) == true)
        }
        #expect(followed == ["transcript a.md", "plan a.md"])
    }

    /// A plan says "Copy" over its code as the transcript does: the word
    /// has to work there too.
    @Test func aPlanGivesItsCodeAsTheTranscriptDoes() throws {
        let plan = ProseHolder(frame: NSRect(x: 0, y: 0, width: 600, height: 300))
        plan.show("First:\n\n```go\nreturn nil\n```")
        plan.layoutSubtreeIfNeeded()
        let board = NSPasteboard(name: NSPasteboard.Name("chamber.test.\(UUID().uuidString)"))
        defer { board.releaseGlobally() }
        plan.textView.pasteboard = board

        let layout = try #require(plan.textView.textLayoutManager)
        layout.ensureLayout(for: layout.documentRange)
        let at = (plan.textView.string as NSString).range(of: "go\n").location
        let location = try #require(layout.location(layout.documentRange.location, offsetBy: at))
        let bar = try #require(layout.textLayoutFragment(for: location) as? DecoratedFragment)
        let word = try #require(bar.actionFrame)
        let origin = plan.textView.textContainerOrigin
        let point = CGPoint(x: word.midX + origin.x, y: word.midY + origin.y)
        #expect(plan.textView.press(at: point))
        #expect(board.string(forType: .string) == "return nil")
        #expect(plan.textView.offers(at: point).map(\.title) == ["Copy Code", "Copy Plan"])
    }

    @Test func aFileReadFromItsStartStaysThere() {
        let long = (1...200).map { "Paragraph \($0) of a long file." }.joined(separator: "\n\n")
        let view = TranscriptDocumentView(frame: NSRect(x: 0, y: 0, width: 800, height: 300))
        view.keepsToEnd = false
        view.layoutSubtreeIfNeeded()
        view.show([TranscriptRow(id: "file", content: .plan(text: long))])
        view.layoutSubtreeIfNeeded()
        #expect(view.scrollView.contentView.bounds.minY == 0)
        #expect(!view.follows)
    }
}

// MARK: - A text file

@MainActor @Suite struct TheCodeSheet {
    private func sheet(_ text: String, marked: Int? = nil, height: CGFloat = 300) -> CodeSheetView {
        let view = CodeSheetView(frame: NSRect(x: 0, y: 0, width: 600, height: height))
        view.show(text, marked: marked)
        view.layoutSubtreeIfNeeded()
        return view
    }

    /// The decor of every paragraph of the sheet, in order.
    private func decors(_ view: CodeSheetView) -> [RowDecor?] {
        guard let storage = view.textView.textStorage else { return [] }
        let string = storage.string as NSString
        var all: [RowDecor?] = []
        var at = 0
        while at < string.length {
            let range = string.paragraphRange(for: NSRange(location: at, length: 0))
            all.append(storage.attribute(.rowDecor, at: at, effectiveRange: nil) as? RowDecor)
            at = range.upperBound
        }
        return all
    }

    /// Where a line of the sheet lies, in the text view's coordinates.
    private func frame(of line: Int, in view: CodeSheetView) throws -> CGRect {
        let layout = try #require(view.textView.textLayoutManager)
        let string = view.string as NSString
        var at = 0
        for _ in 1..<line { at = string.paragraphRange(for: NSRange(location: at, length: 0)).upperBound }
        let location = try #require(layout.location(layout.documentRange.location, offsetBy: at))
        let fragment = try #require(layout.textLayoutFragment(for: location))
        return fragment.layoutFragmentFrame.offsetBy(dx: 0, dy: view.textView.textContainerOrigin.y)
    }

    @Test func everyLineHasItsNumber() {
        let view = sheet("first\nsecond\n\nfourth\n")
        #expect(view.string == "first\nsecond\n\nfourth")
        #expect(decors(view).map { $0?.margin?.string } == ["1", "2", "3", "4"])
        #expect(decors(view).allSatisfy { $0?.fill == nil })
    }

    @Test func aFileInAKnownLanguageIsColoured() throws {
        let view = CodeSheetView(frame: NSRect(x: 0, y: 0, width: 600, height: 300))
        let text = "// note\r\nfunc main() {}\n"
        view.show(text, marked: nil, language: "go")
        let storage = try #require(view.textView.textStorage)
        func colour(_ at: Int) -> NSColor? {
            storage.attribute(.foregroundColor, at: at, effectiveRange: nil) as? NSColor
        }
        #expect(colour(0) == Theme.Paint.colour(of: .comment))
        #expect(colour(8) == Theme.Paint.colour(of: .keyword))
        #expect(colour(13) == Theme.Paint.colour(of: .entity))
        #expect(colour(17) == Theme.Paint.ink)
        // The same text read as no language is all ink.
        view.show(text, marked: nil, language: nil)
        #expect(colour(0) == Theme.Paint.ink)
        #expect(colour(8) == Theme.Paint.ink)
    }

    @Test func aHeadingOfMarkdownSourceIsSetBold() throws {
        let set = NSMutableAttributedString(
            string: "# Title", attributes: [.font: Theme.Paint.mono(), .foregroundColor: Theme.Paint.ink])
        Theme.Paint.colour(set, by: [CodeSpan(range: 0..<7, tone: .heading), CodeSpan(range: 5..<90, tone: .tag)])
        let font = try #require(set.attribute(.font, at: 0, effectiveRange: nil) as? NSFont)
        #expect(font.fontDescriptor.symbolicTraits.contains(.bold))
        // A run that leaves the text is cut to it.
        #expect(set.attribute(.foregroundColor, at: 6, effectiveRange: nil) as? NSColor == Theme.Paint.colour(of: .tag))
        #expect(set.length == 7)
    }

    @Test func aLineEndOfAnotherSystemIsNotALetter() {
        let view = sheet("one\r\ntwo\r\n")
        #expect(view.string == "one\ntwo")
        #expect(decors(view).count == 2)
    }

    @Test func theLineALinkPointsAtIsMarked() {
        #expect(decors(sheet("a\nb\nc", marked: 2)).map { $0?.fill != nil } == [false, true, false])
        // A line the file does not have marks nothing.
        #expect(decors(sheet("a\nb\nc", marked: 9)).allSatisfy { $0?.fill == nil })
    }

    @Test func theNumbersTakeTheRoomTheirDigitsNeed() throws {
        #expect(CodeSheetView.textStart(lines: 1) == CodeSheetView.textStart(lines: 99))
        #expect(CodeSheetView.textStart(lines: 99) < CodeSheetView.textStart(lines: 100))
        #expect(CodeSheetView.textStart(lines: 999) < CodeSheetView.textStart(lines: 12_000))
        let view = sheet((1...120).map { "line \($0)" }.joined(separator: "\n"))
        let style = try #require(
            view.textView.textStorage?.attribute(.paragraphStyle, at: 0, effectiveRange: nil) as? NSParagraphStyle)
        #expect(style.headIndent == CodeSheetView.textStart(lines: 120))
        #expect(style.firstLineHeadIndent == style.headIndent)
    }

    @Test func theMarkedLineIsBroughtIntoTheMiddle() throws {
        let text = (1...400).map { "line \($0)" }.joined(separator: "\n")
        let view = sheet(text, marked: 300)
        let seen = view.scrollView.contentView.bounds
        let line = try frame(of: 300, in: view)
        #expect(seen.minY > 0)
        #expect(abs(line.midY - seen.midY) < CodeSheetView.lineHeight, "line at \(line), seen \(seen)")
    }

    @Test func aLineNearAnEndLeavesTheSheetAtThatEnd() throws {
        let text = (1...400).map { "line \($0)" }.joined(separator: "\n")
        #expect(sheet(text, marked: 3).scrollView.contentView.bounds.minY == 0)
        let view = sheet(text, marked: 399)
        let seen = view.scrollView.contentView.bounds
        #expect(abs(seen.maxY - view.textView.frame.height) < 1, "seen \(seen), sheet \(view.textView.frame)")
        #expect(seen.intersects(try frame(of: 399, in: view)))
    }

    @Test func anotherFileStartsAtItsTop() {
        let text = (1...400).map { "line \($0)" }.joined(separator: "\n")
        let view = sheet(text, marked: 300)
        view.show(text + "\nmore", marked: nil)
        view.layoutSubtreeIfNeeded()
        #expect(view.scrollView.contentView.bounds.minY == 0)
    }

    @Test func aLongLineIsWrappedUnderItself() throws {
        let view = sheet("short\n" + String(repeating: "word ", count: 80) + "\nlast")
        let layout = try #require(view.textView.textLayoutManager)
        layout.ensureLayout(for: layout.documentRange)
        let short = try frame(of: 1, in: view)
        let long = try frame(of: 2, in: view)
        #expect(short.height == CodeSheetView.lineHeight, "\(short)")
        #expect(long.height >= 2 * CodeSheetView.lineHeight, "\(long)")
        // Nothing runs past the right edge of the sheet.
        #expect(layout.usageBoundsForTextContainer.maxX <= 600)
    }
}

// MARK: - Pictures

private let source = """
    package pty

    import (
    \t"os"
    \t"syscall"
    )

    // Session is one terminal: the process group it runs and the pty it reads.
    type Session struct {
    \tfile *os.File
    \tpgid int
    }

    // Close hangs the group up before the reader lets go of the pty, so the
    // signal reaches the children the shell started and nobody else.
    func (s *Session) Close() error {
    \tif err := syscall.Kill(-s.pgid, syscall.SIGHUP); err != nil && err != syscall.ESRCH {
    \t\treturn err
    \t}
    \treturn s.file.Close()
    }

    func (s *Session) Resize(cols, rows uint16) error {
    \treturn setSize(s.file, cols, rows)
    }
    """

private let notes = """
    # План починки

    Тест падает из‑за **гонки** при закрытии: подробности в [session_darwin.go](session_darwin.go#L17).

    1. Сначала сигнал группе.
    2. Потом закрыть pty.

    | Система | Как часто |
    |---|---|
    | Linux | всегда |
    | macOS | раз в сотню прогонов |

    ```go
    syscall.Kill(-pgid, syscall.SIGHUP)
    ```
    """

/// A picture drawn here, so its bytes are the same on every machine.
@MainActor private func drawing() -> Data {
    let size = NSSize(width: 240, height: 140)
    let rep = NSBitmapImageRep(
        bitmapDataPlanes: nil, pixelsWide: 240, pixelsHigh: 140, bitsPerSample: 8, samplesPerPixel: 4,
        hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
    NSGraphicsContext.saveGraphicsState()
    NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
    NSColor(hex: 0xf1efea).setFill()
    NSRect(origin: .zero, size: size).fill()
    NSColor(hex: 0x3550b8).setFill()
    NSBezierPath(ovalIn: NSRect(x: 30, y: 30, width: 80, height: 80)).fill()
    NSColor(hex: 0xb86a00).setFill()
    NSRect(x: 130, y: 40, width: 80, height: 60).fill()
    NSGraphicsContext.restoreGraphicsState()
    return rep.representation(using: .png, properties: [:])!
}

@MainActor @Suite(.serialized, .enabled(if: Snapshot.canRender)) struct FileViewerSnapshots {
    private let size = CGSize(width: 720, height: 420)

    private func shown(_ link: String, _ files: CannedFiles) async throws -> FileViewerModel {
        let model = try #require(
            FileViewerModel(link: link, session: "s1", folder: "/Users/me/Develop/go-chamber", files: files))
        await model.load()
        return model
    }

    private func picture(_ model: FileViewerModel) -> some View {
        FileViewer(model: model, close: {}).environment(\.marksHoldStill, true)
    }

    @Test(arguments: [false, true]) func aSourceFileAtALine(dark: Bool) async throws {
        let path = "/Users/me/Develop/go-chamber/internal/adapters/pty/session_darwin.go"
        let model = try await shown(path + "#L17", CannedFiles(files: [path: Data(source.utf8)]))
        let verdict = try Snapshot.verify(
            picture(model), named: dark ? "file-code-dark" : "file-code", size: size, dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aMarkdownFileIsSetAsProse() async throws {
        let model = try await shown("docs/fix.md", CannedFiles(files: ["docs/fix.md": Data(notes.utf8)]))
        let verdict = try await Snapshot.verifyTranscript(
            picture(model), named: "file-markdown", size: CGSize(width: 820, height: 520))
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func theHeadOfALongFile() async throws {
        let log = (1...40).map { "2026-12-03T10:\($0 % 60):00Z server: request \($0) answered" }.joined(separator: "\n")
        let model = try await shown(
            "logs/server.log",
            CannedFiles(files: ["logs/server.log": Data(log.utf8)], sizes: ["logs/server.log": 9_000_000])
        )
        let verdict = try Snapshot.verify(picture(model), named: "file-long", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aPictureIsShownAsOne() async throws {
        let model = try await shown("out/chart.png", CannedFiles(files: ["out/chart.png": drawing()]))
        let verdict = try Snapshot.verify(picture(model), named: "file-picture", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    /// A picture sent with a message has no path to copy.
    @Test func aSentPictureIsShownWithoutAPath() async throws {
        struct Sent: PictureSource {
            let bytes: Data
            func picture(_ id: String, of session: SessionID) async throws -> Data { bytes }
        }
        let model = FileViewerModel(picture: "0a1b.png", session: "s1", pictures: Sent(bytes: drawing()))
        await model.load()
        let verdict = try Snapshot.verify(picture(model), named: "file-attached", size: size)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func whatCannotBeShownSaysSo() async throws {
        let small = CGSize(width: 720, height: 160)
        var model = try await shown("gone.txt", CannedFiles())
        var verdict = try Snapshot.verify(picture(model), named: "file-gone", size: small)
        #expect(verdict.matched, "\(verdict)")
        model = try await shown("bin/tool", CannedFiles(files: ["bin/tool": Data([0x7f, 0x45, 0, 0, 1])]))
        verdict = try Snapshot.verify(picture(model), named: "file-binary", size: small)
        #expect(verdict.matched, "\(verdict)")
        model = try await shown("empty.txt", CannedFiles(files: ["empty.txt": Data()]))
        verdict = try Snapshot.verify(picture(model), named: "file-empty", size: small)
        #expect(verdict.matched, "\(verdict)")
        model = try await shown("broken.png", CannedFiles(files: ["broken.png": Data([1, 2, 3])]))
        verdict = try Snapshot.verify(picture(model), named: "file-broken-picture", size: small)
        #expect(verdict.matched, "\(verdict)")
    }
}
