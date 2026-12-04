import ChamberVM
import ChamberWire
import SwiftUI

struct ImportHistoryPanel: View {
    @Bindable var model: ImportHistoryModel
    let opened: (SessionSnapshot) -> Void
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text("Import CLI history").font(Theme.sans(Theme.Size.title, .semibold))
                Spacer()
                Button("Refresh") { Task { await model.load() } }
                    .disabled(model.importing != nil)
                Button("Done") { dismiss() }.keyboardShortcut(.cancelAction)
            }
            TextField("Filter by title or folder", text: $model.filter)
            if let failure = model.failure { Text(failure).foregroundStyle(Theme.bad).textSelection(.enabled) }
            if model.loading { ProgressView() }
            if !model.loading && model.matches.isEmpty && model.failure == nil {
                Text(model.filter.isEmpty ? "No CLI conversations to import" : "No matching conversations")
                    .foregroundStyle(Theme.ink3)
            }
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 8) {
                    ForEach(model.matches, id: \.historyKey) { entry in
                        Button {
                            Task {
                                if let session = await model.open(entry) {
                                    opened(session)
                                    dismiss()
                                }
                            }
                        } label: {
                            HStack {
                                VStack(alignment: .leading) {
                                    Text(entry.title ?? entry.nativeId).font(Theme.sans(Theme.Size.body, .medium))
                                    Text(verbatim: entry.cwd).font(Theme.mono(11)).foregroundStyle(Theme.ink3)
                                }
                                Spacer()
                                Text(entry.agent.rawValue).font(Theme.mono(11))
                                if model.importing == entry { ProgressView().controlSize(.small) }
                            }.padding(.vertical, 4).contentShape(Rectangle())
                        }.buttonStyle(.plain).disabled(model.importing != nil)
                        Divider()
                    }
                }
            }
        }
        .padding(16)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(Theme.paper)
    }
}

extension ExternalSession {
    fileprivate var historyKey: String { agent.rawValue + "/" + nativeId }
}
