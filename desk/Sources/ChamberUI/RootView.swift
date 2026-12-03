import ChamberCore
import ChamberVM
import SwiftUI

/// The window: the connection step, then the workspace of the server it
/// led to.
public struct RootView: View {
    private let connect: ConnectModel
    private let makeWorkspace: @MainActor (ServerAddress) -> WorkspaceModel

    /// makeWorkspace builds the model of a server's window once the window
    /// is on that server.
    public init(connect: ConnectModel, makeWorkspace: @escaping @MainActor (ServerAddress) -> WorkspaceModel) {
        self.connect = connect
        self.makeWorkspace = makeWorkspace
    }

    @Environment(\.look) private var look

    public var body: some View {
        Group {
            if case .connected(let address) = connect.state {
                WorkspaceView(address: address, notice: connect.notice, makeWorkspace: makeWorkspace) {
                    connect.disconnect()
                }
                .id(address.baseURL)
            } else {
                // Another scheme is drawn afresh: colours are read when a
                // view is made.
                ConnectView(model: connect).id(look.scheme)
            }
        }
        .frame(minWidth: 640, minHeight: 400)
        .background { Theme.paper.id(look.scheme) }
        .background(WindowSheet())
        .task { await connect.start() }
    }
}

/// One server: its sessions on the left, the open one beside them.
struct WorkspaceView: View {
    let address: ServerAddress
    /// Something about the connection worth knowing that did not stop it.
    let notice: String?
    let makeWorkspace: @MainActor (ServerAddress) -> WorkspaceModel
    let changeServer: () -> Void
    @State private var workspace: WorkspaceModel?
    @Environment(\.look) private var look

    var body: some View {
        Group {
            if let workspace {
                // The model outlives a change of scheme; what is drawn of
                // it is drawn afresh.
                Workspace(model: workspace, notice: notice, changeServer: changeServer).id(look.scheme)
            } else {
                Theme.paper.id(look.scheme)
            }
        }
        .task {
            // Lives as long as the window stays on this server.
            let model = makeWorkspace(address)
            workspace = model
            await model.run()
        }
    }
}

/// The layout of a server's window: the sidebar, a hairline, the open
/// session.
struct Workspace: View {
    let model: WorkspaceModel
    var notice: String?
    var now: Date?
    let changeServer: () -> Void
    @State private var finds = FindTargets()

    var body: some View {
        @Bindable var model = model
        HStack(spacing: 0) {
            if model.showsSidebar {
                SidebarView(
                    model: model.sidebar, start: model.start, keeping: model.keeping, quotas: model.quotas,
                    accounts: model.accounts, now: now, open: { model.open($0) }, changeServer: changeServer
                )
                .frame(width: 300)
                Rectangle().fill(Theme.rule).frame(width: 1)
            }
            VStack(spacing: 0) {
                if let notice {
                    Text(notice)
                        .font(Theme.sans(Theme.Size.small))
                        .foregroundStyle(Theme.bad)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.horizontal, 20)
                        .padding(.vertical, 8)
                    Hairline()
                }
                if let terminals = model.terminals, let place = terminals.place {
                    if place == .workspace {
                        TerminalPanel(model: terminals, session: model.sidebar.open)
                    } else {
                        VSplitView {
                            TranscriptPane(workspace: model).frame(minHeight: 140)
                            TerminalPanel(model: terminals, session: model.sidebar.open).frame(minHeight: 140)
                        }
                    }
                } else {
                    TranscriptPane(workspace: model)
                }
            }
        }
        .background(Theme.paper)
        .overlay {
            if model.switcher.isOpen { SwitcherOverlay(model: model.switcher, now: now) }
        }
        .sheet(isPresented: $model.showsImports) {
            if let imports = model.imports {
                ImportHistoryPanel(model: imports) { session in
                    model.sidebar.learn(session)
                    model.open(session.id)
                }.task { await imports.load() }
            }
        }
        .background { if let reports = model.reports { ServerReportsPresenter(model: reports) } }
        .background(WindowAttention { model.attend($0) })
        .focusedSceneValue(\.startSession, model.start)
        .focusedSceneValue(\.workspace, model)
        .environment(\.findTargets, finds)
        .focusedSceneValue(\.findTargets, finds)
    }
}
