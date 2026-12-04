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
        .frame(maxWidth: .infinity, maxHeight: .infinity)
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
    /// The list's share of the window: three tenths of it, never under
    /// what a session's name and age need, never over what they use.
    static func sidebarWidth(in width: CGFloat) -> CGFloat {
        min(300, max(200, (width * 0.3).rounded()))
    }
    @State private var finds = FindTargets()

    var body: some View {
        @Bindable var model = model
        VStack(spacing: 0) {
            if let terminals = model.terminals, let reports = model.reports {
                WorkspaceNavigation(
                    terminalOpen: terminals.place == .workspace, report: reports.presented,
                    toggleSidebar: { model.toggleSidebar() },
                    agents: {
                        reports.presented = nil
                        terminals.place = nil
                    },
                    terminal: {
                        reports.presented = nil
                        terminals.place = .workspace
                    },
                    diagnostics: { reports.presented = .diagnostics }, server: { reports.presented = .monitor })
                Hairline()
            }
            GeometryReader { room in
                HStack(spacing: 0) {
                    if model.showsSidebar {
                        SidebarView(
                            model: model.sidebar, start: model.start, keeping: model.keeping, quotas: model.quotas,
                            accounts: model.accounts, now: now, open: { model.open($0) }, changeServer: changeServer
                        )
                        .frame(width: Self.sidebarWidth(in: room.size.width))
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
                        if let reports = model.reports, let report = reports.presented {
                            ServerReportsPanel(model: reports, report: report)
                        } else if let terminals = model.terminals, let place = terminals.place {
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
                }
                .sheetRoom(CGSize(width: 650, height: 460))
                .task { await imports.load() }
            }
        }

        .background(WindowAttention { model.attend($0) })
        .focusedSceneValue(\.startSession, model.start)
        .focusedSceneValue(\.workspace, model)
        .environment(\.findTargets, finds)
        .focusedSceneValue(\.findTargets, finds)
    }
}

struct WorkspaceNavigation: View {
    let terminalOpen: Bool
    var report: ServerReport?
    var toggleSidebar: () -> Void = {}
    let agents: () -> Void
    let terminal: () -> Void
    let diagnostics: () -> Void
    let server: () -> Void

    var body: some View {
        HStack(spacing: 8) {
            Button(action: toggleSidebar) { Image(systemName: "sidebar.left") }
                .accessibilityLabel("Toggle sessions list").help("Toggle sessions list")
            Spacer(minLength: 0)
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 6) {
                    destination("Agents", active: report == nil && !terminalOpen, action: agents)
                    destination("Terminal", active: report == nil && terminalOpen, action: terminal)
                    destination("Diagnostics", active: report == .diagnostics, action: diagnostics)
                    destination("Server", active: report == .monitor, action: server)
                }.fixedSize()
                Menu(report?.rawValue ?? (terminalOpen ? "Terminal" : "Agents")) {
                    Button("Agents", action: agents)
                    Button("Terminal", action: terminal)
                    Button("Diagnostics", action: diagnostics)
                    Button("Server", action: server)
                }
            }
            SettingsLink { Image(systemName: "gearshape") }
                .accessibilityLabel("Appearance settings").help("Appearance settings")
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 10)
        .buttonStyle(.plain)
        .background(Theme.paper)
    }

    private func destination(_ title: String, active: Bool = false, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            // As wide as its heavier self: the row does not shift when
            // another place is chosen.
            Text(title)
                .font(Theme.sans(Theme.Size.small, .semibold))
                .hidden()
                .overlay {
                    Text(title).font(Theme.sans(Theme.Size.small, active ? .semibold : .regular))
                        .foregroundStyle(active ? Theme.ink : Theme.ink2)
                }
                .padding(.horizontal, 5).padding(.vertical, 9)
                .overlay(alignment: .bottom) { if active { Rectangle().fill(Theme.act).frame(height: 2) } }
                .contentShape(Rectangle())
        }
        .accessibilityAddTraits(active ? .isSelected : [])
    }
}
