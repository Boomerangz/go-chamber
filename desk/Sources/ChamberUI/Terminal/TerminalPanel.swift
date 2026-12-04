import ChamberVM
import ChamberWire
import SwiftUI

struct TerminalPanel: View {
    let model: TerminalWorkspaceModel
    let session: SessionSnapshot?
    @State private var history: TerminalHistoryModel?
    @State private var renaming = false
    @State private var name = ""
    @State private var closing: Terminal?

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                if let selected = model.selected {
                    Menu(Self.name(selected)) {
                        ForEach(model.shells, id: \.id) { shell in
                            Button(Self.name(shell)) { model.select(shell.id) }
                        }
                        Divider()
                        Button("Rename…") {
                            name = selected.title
                            renaming = true
                        }
                        if model.protocolVersion == 2 {
                            Button("Search History…") { history = model.history(for: selected.id) }
                        }
                        Button("Close Shell…") { closing = selected }
                    }.fixedSize()
                    Text(selected.cwd).font(.caption).foregroundStyle(Theme.ink2).lineLimit(1).truncationMode(.head)
                } else {
                    Text("Terminals").font(.headline)
                }
                Spacer()
                Button {
                    Task { await model.open(in: session?.cwd ?? "", session: session?.id ?? "") }
                } label: {
                    Image(systemName: "plus")
                }.help("Open shell").accessibilityLabel("Open shell").disabled(
                    model.busy || session?.folderGone == true)
                Button {
                    model.place = model.place == .dock ? .workspace : .dock
                } label: {
                    Image(
                        systemName: model.place == .dock
                            ? "arrow.up.left.and.arrow.down.right" : "rectangle.bottomthird.inset.filled")
                }.accessibilityLabel(model.place == .dock ? "Expand terminal" : "Dock terminal").help(
                    model.place == .dock ? "Expand terminal" : "Dock terminal")
                Button {
                    model.place = nil
                } label: {
                    Image(systemName: "xmark")
                }.accessibilityLabel("Hide terminal").help("Hide terminal")
            }.padding(8)
            Divider()
            if let error = model.error { Text(error).foregroundStyle(Theme.bad).padding(6) }
            if let selected = model.selected {
                ShellScreen(model: model, id: selected.id)
                    .id([model.run ?? "", selected.id, String(model.protocolVersion)])
            } else {
                Text("No open shells").foregroundStyle(Theme.ink2).frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .background(Theme.paper)
        .task { await model.refresh() }
        .sheet(item: $history) {
            TerminalHistorySheet(model: $0).sheetRoom(CGSize(width: 720, height: 460))
        }
        .alert("Rename shell", isPresented: $renaming) {
            TextField("Name", text: $name)
            Button("Rename") { if let id = model.selection { Task { await model.rename(id, to: name) } } }
            Button("Cancel", role: .cancel) {}
        }
        .alert(
            "Close shell?", isPresented: Binding(get: { closing != nil }, set: { if !$0 { closing = nil } }),
            presenting: closing
        ) { shell in
            Button("Close Shell", role: .destructive) { Task { await model.close(shell.id) } }
            Button("Cancel", role: .cancel) {}
        } message: { shell in
            Text("This ends \(shell.title) on the server.")
        }
    }
}

extension TerminalPanel {
    /// A shell by its title, and by how it ended once it has.
    static func name(_ shell: Terminal) -> String {
        shell.status == .exited ? "\(shell.title) · exited \(shell.exitCode)" : shell.title
    }
}

private struct ShellScreen: View {
    let model: TerminalWorkspaceModel
    let id: TerminalID
    @State private var host = TerminalScreenHost()

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if !host.status.isEmpty {
                HStack {
                    Text(host.status).font(.caption)
                    if host.canTakeControl { Button("Take control") { host.pane?.takeControl() } }
                }.padding(4)
            }
            TerminalCanvas(host: host).sharp()
        }.task {
            guard let pane = model.pane(id, model.protocolVersion) else { return }
            host.pane = pane
            host.ended = { Task { await model.refresh() } }
            let grid = host.view.terminalDimensions
            pane.resize(cols: UInt16(clamping: grid.cols), rows: UInt16(clamping: grid.rows))
            await pane.run { event in host.apply(event) }
        }.onDisappear { host.pane?.stop() }
    }
}
