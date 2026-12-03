import Foundation
import SwiftTerm
import Testing

/// The Go screen supplies physical cursor coordinates for the same bytes and resize.
@Suite struct TerminalWidthTests {
    static let root = URL(filePath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
        .deletingLastPathComponent().deletingLastPathComponent()
    struct Case: Decodable {
        var name: String
        var cols: Int
        var rows: Int
        var before: String
        var after: String
        var resizeCols: Int
        var resizeRows: Int
        var cursor: Point
        var afterCursor: Point
        var chunkBytes: Int?
        struct Point: Decodable {
            let x: Int
            let y: Int
        }
    }

    final class Quiet: TerminalDelegate {
        func send(source: Terminal, data: ArraySlice<UInt8>) {}
    }

    static func serverScreens() throws -> [Case] {
        let fixtures = Self.root.appendingPathComponent("internal/adapters/terminalscreen/testdata/contracts.json")
        return try serverScreens(input: try Data(contentsOf: fixtures))
    }

    static func serverScreens(input: Data) throws -> [Case] {
        let fixtures = FileManager.default.temporaryDirectory.appendingPathComponent(
            "chamber-screens-\(UUID().uuidString).json")
        try input.write(to: fixtures)
        defer { try? FileManager.default.removeItem(at: fixtures) }
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/usr/bin/env")
        p.arguments = ["go", "run", "./testutil/terminalscreen"]
        p.currentDirectoryURL = root
        p.standardInput = try FileHandle(forReadingFrom: fixtures)
        let out = Pipe()
        p.standardOutput = out
        try p.run()
        let data = out.fileHandleForReading.readDataToEndOfFile()
        p.waitUntilExit()
        return try JSONDecoder().decode([Case].self, from: data)
    }

    @Test func cursorAfterEachContractMatchesTheServer() throws {
        let cases = try Self.serverScreens()
        #expect(!cases.isEmpty)
        for c in cases {
            let t = Terminal(delegate: Quiet(), options: TerminalOptions(cols: c.cols, rows: c.rows))
            let bytes = Array(c.before.utf8)
            let chunk = max(1, c.chunkBytes ?? bytes.count)
            for offset in stride(from: 0, to: bytes.count, by: chunk) {
                t.feed(buffer: bytes[offset..<min(bytes.count, offset + chunk)])
            }
            if c.resizeCols > 0 { t.resize(cols: c.resizeCols, rows: c.resizeRows) }
            t.feed(text: c.after)
            let ours = t.getCursorLocation()
            let theirs = c.afterCursor
            #expect(ours.x == theirs.x && ours.y == theirs.y, "physical cursor after \(c.name)")
        }
    }

    @Test func widthsOfSingleCharacters() throws {
        let samples = [
            "Привет", "Ё", "世界", "👋", "👩‍💻", "🫠", "🫨", "é", "e\u{301}", "🇷🇺", "✅", "⚠️", "❤️", "1️⃣", "👍🏽", "→", "…", "─",
        ]
        let input = try JSONSerialization.data(
            withJSONObject: samples.map {
                ["name": $0, "cols": 40, "rows": 3, "before": $0, "after": ""] as [String: Any]
            })
        let server = try Self.serverScreens(input: input).map { $0.cursor.x }
        #expect(server.count == samples.count)
        for (sample, expected) in zip(samples, server) {
            let terminal = Terminal(delegate: Quiet(), options: TerminalOptions(cols: 40, rows: 3))
            terminal.feed(text: sample)
            #expect(terminal.getCursorLocation().x == expected, "cell width for \(sample)")
        }
    }
}
