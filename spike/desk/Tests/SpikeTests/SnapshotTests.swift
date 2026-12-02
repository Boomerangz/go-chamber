import AppKit
import SpikeMarkdown
import SpikeSnapshot
import SpikeTranscript
import SwiftUI
import Testing

/// Question 4: offscreen snapshots of SwiftUI and AppKit views under
/// `swift test`, without a window and without XCTest.
@MainActor @Suite(.serialized) struct SnapshotTests {
    static let dir = URL(fileURLWithPath: #filePath).deletingLastPathComponent().appendingPathComponent("Snapshots")

    struct Card: View {
        var body: some View {
            VStack(alignment: .leading, spacing: 6) {
                Text("Сессия: проверка снимков").font(.headline)
                Text("Claude · ~/Develop/go-chamber").foregroundStyle(.secondary)
                Text("let привет = \"мир\" // monospace").font(.system(.body, design: .monospaced))
                HStack {
                    Label("running", systemImage: "circle.fill").foregroundStyle(.green)
                    Spacer()
                    Text("12:04")
                }
            }
            .padding(12)
            .frame(width: 320, alignment: .leading)
        }
    }

    @Test func swiftUICardIsStableAcrossRenders() throws {
        let reference = Self.dir.appendingPathComponent("card.png")
        for i in 0..<20 {
            let result = try Snapshot.verify(NSHostingView(rootView: Card()), size: NSSize(width: 320, height: 120), reference: reference)
            if i == 0 { print("[Q4] card: \(result)") }
            #expect(result.matched, "render \(i): \(result)")
        }
    }

    @Test func transcriptDocumentIsStableAcrossRenders() throws {
        let reference = Self.dir.appendingPathComponent("transcript.png")
        let blocks = MarkdownRenderer.document(
            "## Заголовок\n\nАбзац с **жирным** и `кодом`.\n\n- один\n- two\n\n```swift\nlet x = 1 // один\n```\n\n"
                + "| a | b |\n|---|---|\n| 1 | два |")
        for i in 0..<20 {
            let t = DocumentTranscript()
            t.load(blocks)
            let result = try Snapshot.verify(t.scrollView, size: NSSize(width: 420, height: 260), reference: reference)
            if i == 0 { print("[Q4] transcript: \(result)") }
            #expect(result.matched, "render \(i): \(result)")
        }
    }

    @Test func aChangedViewIsCaught() throws {
        let reference = Self.dir.appendingPathComponent("card.png")
        _ = try Snapshot.verify(NSHostingView(rootView: Card()), size: NSSize(width: 320, height: 120), reference: reference)
        let other = NSHostingView(rootView: Card().padding(.leading, 3))
        let result = try Snapshot.verify(other, size: NSSize(width: 320, height: 120), reference: reference)
        print("[Q4] shifted card: \(result)")
        #expect(!result.matched || result.recorded)
        try? FileManager.default.removeItem(at: Self.dir.appendingPathComponent("card.failed.png"))
    }
}
