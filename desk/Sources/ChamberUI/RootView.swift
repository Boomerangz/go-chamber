import ChamberCore
import ChamberVM
import SwiftUI

/// The window: the connection step, then the workspace of the server it
/// led to.
public struct RootView: View {
    private let connect: ConnectModel
    private let makeSidebar: @MainActor (ServerAddress) -> SidebarModel

    /// makeSidebar builds the sidebar of a server once the window is on it.
    public init(connect: ConnectModel, makeSidebar: @escaping @MainActor (ServerAddress) -> SidebarModel) {
        self.connect = connect
        self.makeSidebar = makeSidebar
    }

    public var body: some View {
        Group {
            if case .connected(let address) = connect.state {
                WorkspaceView(address: address, notice: connect.notice, makeSidebar: makeSidebar) {
                    connect.disconnect()
                }
                .id(address.baseURL)
            } else {
                ConnectView(model: connect)
            }
        }
        .frame(minWidth: 640, minHeight: 400)
        .background(Theme.paper)
        .background(WindowSheet())
        .task { await connect.start() }
    }
}

/// One server: its sessions on the left, the open one beside them.
struct WorkspaceView: View {
    let address: ServerAddress
    /// Something about the connection worth knowing that did not stop it.
    let notice: String?
    let makeSidebar: @MainActor (ServerAddress) -> SidebarModel
    let changeServer: () -> Void
    @State private var sidebar: SidebarModel?

    var body: some View {
        Group {
            if let sidebar {
                Workspace(sidebar: sidebar, notice: notice, changeServer: changeServer)
            } else {
                Theme.paper
            }
        }
        .task {
            // Lives as long as the window stays on this server.
            let model = makeSidebar(address)
            sidebar = model
            await model.run()
        }
    }
}

/// The layout of a server's window: the sidebar, a hairline, the open
/// session.
struct Workspace: View {
    let sidebar: SidebarModel
    var notice: String?
    var now: Date?
    let changeServer: () -> Void

    var body: some View {
        HStack(spacing: 0) {
            SidebarView(model: sidebar, now: now, changeServer: changeServer).frame(width: 300)
            Rectangle().fill(Theme.rule).frame(width: 1)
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
                OpenSession(model: sidebar)
            }
        }
        .background(Theme.paper)
    }
}

/// The open session's place. Until the transcript is here it says which
/// session is open and what it is doing.
struct OpenSession: View {
    let model: SidebarModel

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let line = openLine {
                Text(line.title)
                    .font(Theme.sans(Theme.Size.title, .semibold))
                    .foregroundStyle(Theme.ink)
                HStack(spacing: 7) {
                    StateMark(status: line.status)
                    Text(line.status.word).font(Theme.sans(Theme.Size.meta)).foregroundStyle(Theme.ink2)
                }
                Text(line.session.cwd).font(Theme.mono()).foregroundStyle(Theme.ink3).textSelection(.enabled)
            } else {
                Text("No session open")
                    .font(Theme.sans(Theme.Size.display, .semibold))
                    .foregroundStyle(Theme.ink)
                Text("Pick one on the left.").font(Theme.sans(Theme.Size.body)).foregroundStyle(Theme.ink3)
            }
        }
        .padding(.horizontal, 56)
        .padding(.vertical, 20)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: openLine == nil ? .center : .topLeading)
        .background(Theme.paper)
    }

    private var openLine: SessionLine? {
        for case .session(let line) in model.rows(now: .now) where line.active { return line }
        return nil
    }
}
