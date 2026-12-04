import ChamberVM
import SwiftUI

struct TerminalHistorySheet: View {
    let model: TerminalHistoryModel
    @Environment(\.dismiss) private var dismiss
    @State private var query = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                TextField("Search terminal history", text: $query)
                Button("Refresh") { Task { await model.search(query) } }
                Button("Done") { dismiss() }.keyboardShortcut(.cancelAction)
            }
            if let error = model.error { Text(error).foregroundStyle(Theme.bad) }
            if model.evictedThrough > 0 { Text("Earlier history through line \(model.evictedThrough) expired.") }
            if model.hasOlder { Button("Load older") { Task { await model.older() } }.disabled(model.loading) }
            ScrollView([.horizontal, .vertical]) {
                Text(model.lines.map(\.text).joined(separator: "\n"))
                    .font(.system(.body, design: .monospaced)).textSelection(.enabled)
            }.frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            if model.loading { ProgressView().controlSize(.small) }
        }
        .padding(12)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(Theme.paper)
        .task(id: query) {
            do {
                try await Task.sleep(for: .milliseconds(150))
                await model.search(query)
            } catch {}
        }
    }
}
