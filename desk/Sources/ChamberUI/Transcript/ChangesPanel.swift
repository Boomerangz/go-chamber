import ChamberCore
import ChamberVM
import ChamberWire
import SwiftUI

struct DiffLines: View {
    let rows: [UnifiedDiff.Row]

    var body: some View {
        GeometryReader { room in
            lines(atLeast: room.size.width)
        }
        .background(Theme.paper)
    }

    /// The lines, each as wide as the widest or as the view: the wash of a
    /// changed line runs to the edge, not to the end of its words.
    private func lines(atLeast width: CGFloat) -> some View {
        ScrollView([.vertical, .horizontal]) {
            LazyVStack(alignment: .leading, spacing: 0) {
                ForEach(rows.indices, id: \.self) { index in
                    let row = rows[index]
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        number(row.oldLine)
                        number(row.newLine)
                        Text(row.kind == .addition ? "+" : row.kind == .deletion ? "−" : " ")
                        Text(verbatim: String(row.text)).textSelection(.enabled)
                    }
                    .padding(.horizontal, 8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(row.kind == .addition ? Theme.actWash : row.kind == .deletion ? Theme.badWash : .clear)
                    .foregroundStyle(row.kind == .hunk ? Theme.ink3 : Theme.ink)
                }
            }
            .font(Theme.mono())
            .padding(.vertical, 8)
            .frame(minWidth: width, alignment: .leading)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    private func number(_ value: Int?) -> some View {
        Text(value.map(String.init) ?? "").frame(minWidth: 40, alignment: .trailing).foregroundStyle(Theme.ink3)
    }
}

struct ChangesPanel: View {
    let model: ChangesModel
    let session: SessionSnapshot
    let removed: (SessionSnapshot) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var confirmsRemoval = false

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text("Changes").font(Theme.sans(Theme.Size.title, .semibold))
                if let branch = model.summary?.branch ?? session.worktree?.branch {
                    Text(branch).font(Theme.mono()).foregroundStyle(Theme.ink3)
                }
                Spacer()
                Button("Refresh") { Task { await model.refresh() } }
                if session.worktree != nil && session.worktree?.removed != true && model.summary?.removed != true {
                    Button(model.needsForce ? "Discard changes and remove…" : "Remove worktree…") {
                        confirmsRemoval = true
                    }
                    .disabled(model.removing)
                }
                Button("Done") { dismiss() }.keyboardShortcut(.cancelAction)
            }
            if let branch = model.unmerged {
                Text("\(branch.branch) is \(branch.ahead) commit(s) ahead of \(branch.into).")
                Text(branch.merge).font(Theme.mono()).textSelection(.enabled)
            }
            if let failure = model.failure { Text(failure).foregroundStyle(Theme.bad).textSelection(.enabled) }
            Divider()
            if let summary = model.summary {
                if !model.files.isEmpty {
                    HSplitView {
                        ScrollView {
                            LazyVStack(alignment: .leading, spacing: 2) {
                                ForEach(model.files, id: \.path) { file in
                                    Button {
                                        Task { await model.select(file.path) }
                                    } label: {
                                        VStack(alignment: .leading, spacing: 2) {
                                            Text(verbatim: file.path).lineLimit(2).truncationMode(.middle)
                                            Text("\(file.status)   +\(file.added)  −\(file.removed)").foregroundStyle(
                                                Theme.ink3)
                                        }
                                        .font(Theme.mono(11)).padding(5)
                                        .frame(maxWidth: .infinity, alignment: .leading)
                                        .background(model.selected == file.path ? Theme.actWash : .clear)
                                        .contentShape(Rectangle())
                                    }.buttonStyle(.plain)
                                }
                            }
                        }.frame(minWidth: 120, idealWidth: 190, maxWidth: 300)
                        VStack(alignment: .leading) {
                            if let path = model.selected {
                                HStack {
                                    Text(verbatim: path).font(Theme.mono()).lineLimit(1).truncationMode(.middle)
                                    Spacer()
                                    Button("Copy diff") {
                                        NSPasteboard.general.clearContents()
                                        NSPasteboard.general.setString(model.raw, forType: .string)
                                    }.disabled(model.raw.isEmpty)
                                }
                            }
                            // A diff read again stays in place meanwhile.
                            if model.loadingDiff && model.rows.isEmpty { ProgressView().controlSize(.small) }
                            DiffLines(rows: model.rows).id(model.selected)
                        }.padding(.leading, 8)
                    }
                } else {
                    Text(
                        summary.removed == true
                            ? "Worktree removed"
                            : summary.repository ? "No changes" : "This folder is not a Git repository.")
                    Spacer()
                }
            } else {
                if model.failure == nil { ProgressView() }
                Spacer()
            }
        }
        .padding(16)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(Theme.paper)
        .task { await model.refresh() }
        .alert(
            model.needsForce ? "Discard uncommitted changes and remove the worktree?" : "Remove the worktree folder?",
            isPresented: $confirmsRemoval
        ) {
            Button("Cancel", role: .cancel) {}
            Button("Remove", role: .destructive) {
                let force = model.needsForce
                Task { if let updated = await model.remove(force: force) { removed(updated) } }
            }
        } message: {
            Text(session.worktree?.path ?? session.cwd)
        }
    }
}
