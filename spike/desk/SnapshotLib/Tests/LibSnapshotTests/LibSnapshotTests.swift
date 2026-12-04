import AppKit
import SnapshotTesting
import SpikeMarkdown
import SpikeTranscript
import SwiftUI
import Testing

/// The same three checks as SpikeTests/SnapshotTests, through
/// swift-snapshot-testing's `.image` strategy for NSView.
@MainActor @Suite(.serialized, .snapshots(record: .missing)) struct LibSnapshotTests {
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

    static func card(shift: CGFloat = 0) -> NSView {
        let view = NSHostingView(rootView: Card().padding(.leading, shift))
        view.appearance = NSAppearance(named: .aqua)
        view.frame = NSRect(x: 0, y: 0, width: 320, height: 120)
        return view
    }

    @Test func swiftUICardIsStableAcrossRenders() {
        for _ in 0..<20 {
            assertSnapshot(of: Self.card(), as: .image(size: CGSize(width: 320, height: 120)), named: "card")
        }
    }

    @Test func transcriptDocumentIsStableAcrossRenders() {
        let blocks = MarkdownRenderer.document(
            "## Заголовок\n\nАбзац с **жирным** и `кодом`.\n\n- один\n- two\n\n```swift\nlet x = 1 // один\n```\n\n"
                + "| a | b |\n|---|---|\n| 1 | два |")
        for _ in 0..<20 {
            let t = DocumentTranscript()
            t.load(blocks)
            t.scrollView.appearance = NSAppearance(named: .aqua)
            t.scrollView.frame = NSRect(x: 0, y: 0, width: 420, height: 260)
            assertSnapshot(of: t.scrollView, as: .image(size: CGSize(width: 420, height: 260)), named: "transcript")
        }
    }

    @Test func aChangedViewIsCaught() {
        assertSnapshot(of: Self.card(), as: .image(size: CGSize(width: 320, height: 120)), named: "card")
        let failure = verifySnapshot(
            of: Self.card(shift: 3), as: .image(size: CGSize(width: 320, height: 120)), named: "card",
            record: .never)
        print("[Q4-lib] shifted card: \(failure.map { String($0.prefix(160)) } ?? "no difference")")
        #expect(failure != nil)
    }
}
