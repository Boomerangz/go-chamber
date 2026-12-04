import Foundation
import SpikeNet
import SwiftTerm
import Testing

/// Question 5: SwiftTerm's character widths against the server's canonical
/// screen (Unicode 11, like @xterm/addon-unicode11). The server side is
/// `testutil/terminalscreen` run over the shared contract fixtures; its
/// snapshot ends with the canonical cursor position.
@Suite struct TerminalWidthTests {
    struct Case: Decodable {
        var name: String
        var cols: Int
        var rows: Int
        var before: String
        var after: String
        var resizeCols: Int
        var resizeRows: Int
        var snapshot: Snap
        var afterSnapshot: Snap
        struct Snap: Decodable { var data: Data }
    }

    final class Quiet: TerminalDelegate {
        func send(source: Terminal, data: ArraySlice<UInt8>) {}
    }

    static func serverScreens() throws -> [Case] {
        let fixtures = ChamberServer.repoRoot.appendingPathComponent("internal/adapters/terminalscreen/testdata/contracts.json")
        return try serverScreens(input: try Data(contentsOf: fixtures))
    }

    static func serverScreens(input: Data) throws -> [Case] {
        let root = ChamberServer.repoRoot
        let fixtures = FileManager.default.temporaryDirectory.appendingPathComponent("spike-screens-\(UUID().uuidString).json")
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

    /// The canonical cursor: the CUP right before the trailing pen reset.
    static func cursor(in snapshot: Data) -> (x: Int, y: Int)? {
        let text = String(decoding: snapshot, as: UTF8.self)
        let re = try! NSRegularExpression(pattern: #"\x1b\[(\d+);(\d+)H\x1b\[0m\x1b\[m\x1b\]8;;"#)
        guard let m = re.firstMatch(in: text, range: NSRange(text.startIndex..., in: text)) else { return nil }
        let row = Int(text[Range(m.range(at: 1), in: text)!])!
        let col = Int(text[Range(m.range(at: 2), in: text)!])!
        return (col - 1, row - 1)
    }

    @Test func cursorAfterEachContractMatchesTheServer() throws {
        let cases = try Self.serverScreens()
        var mismatches: [String] = []
        for c in cases {
            let t = Terminal(delegate: Quiet(), options: TerminalOptions(cols: c.cols, rows: c.rows))
            t.feed(text: c.before)
            if c.resizeCols > 0 { t.resize(cols: c.resizeCols, rows: c.resizeRows) }
            t.feed(text: c.after)
            let ours = t.getCursorLocation()
            guard let theirs = Self.cursor(in: c.afterSnapshot.data) else { continue }
            if ours.x != theirs.x || ours.y != theirs.y {
                mismatches.append("\(c.name): SwiftTerm (\(ours.x),\(ours.y)) server (\(theirs.x),\(theirs.y)) for \(String(reflecting: c.before + c.after))")
            }
        }
        print("[Q5] \(cases.count) contracts, \(mismatches.count) cursor mismatches:\n" + mismatches.joined(separator: "\n"))
        // Recorded, not asserted: the report lists them.
        #expect(cases.count > 20)
    }

    @Test func widthsOfSingleCharacters() throws {
        let samples = [
            "Привет", "Ё", "世界", "👋", "👩‍💻", "🫠", "🫨", "é", "e\u{301}", "🇷🇺", "✅", "⚠️", "❤️", "1️⃣", "👍🏽", "→", "…", "─",
        ]
        let input = try JSONSerialization.data(
            withJSONObject: samples.map { ["name": $0, "cols": 40, "rows": 3, "before": $0, "after": ""] as [String: Any] })
        let server = try Self.serverScreens(input: input).map { Self.cursor(in: $0.snapshot.data)?.x ?? -1 }
        var lines: [String] = []
        var differing = 0
        for (s, server) in zip(samples, server) {
            let t = Terminal(delegate: Quiet(), options: TerminalOptions(cols: 40, rows: 3))
            t.feed(text: s)
            let ours = t.getCursorLocation().x
            if ours != server { differing += 1 }
            lines.append("\(s.unicodeScalars.map { String(format: "U+%04X", $0.value) }.joined(separator: " ")) \(s): SwiftTerm \(ours), server \(server)\(ours == server ? "" : "  <-- differs")")
        }
        print("[Q5] widths (\(differing) of \(samples.count) differ):\n" + lines.joined(separator: "\n"))
        #expect(server.allSatisfy { $0 >= 0 })
    }
}
