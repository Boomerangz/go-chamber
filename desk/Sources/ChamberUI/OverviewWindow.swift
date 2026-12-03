import ChamberCore
import ChamberVM
import ChamberWire
import SwiftUI

public struct OverviewWindow: View {
    private let workspace: WorkspaceModel?
    @Environment(\.openWindow) private var openWindow

    public init(workspace: WorkspaceModel?) { self.workspace = workspace }

    public var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            if let workspace {
                HStack {
                    Text("Overview").font(Theme.sans(Theme.Size.title, .semibold))
                    Spacer()
                    Text(
                        "\(workspace.sidebar.listed.filter { $0.parentId == nil && $0.status == .running }.count) running · \(workspace.sidebar.waitingCount) waiting"
                    ).font(Theme.mono())
                }
                if let error = workspace.overviewFailure ?? workspace.sidebar.loadFailure {
                    Text(error).foregroundStyle(Theme.bad)
                }
                if workspace.sidebar.connection != .online { Text("Connecting to the server…") }
                if workspace.overviewSessions.isEmpty {
                    Text("No sessions need attention").foregroundStyle(Theme.ink3)
                } else {
                    ScrollView {
                        LazyVStack(alignment: .leading, spacing: 14) {
                            ForEach(workspace.overviewSessions, id: \.id) { session in
                                ActivityRow(model: workspace, session: session) {
                                    workspace.open(session.id)
                                    openWindow(id: "main")
                                }
                                Divider()
                            }
                        }
                    }
                }
            } else {
                Button("Open workspace") { openWindow(id: "main") }
            }
            Spacer(minLength: 0)
        }
        .padding(16).frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .frame(minWidth: 330, minHeight: 240)
        .background(Theme.paper)
    }
}

private struct ActivityRow: View {
    let model: WorkspaceModel
    let session: SessionSnapshot
    let open: () -> Void
    @State private var feed: TranscriptModel?

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text(session.agent.rawValue + " · " + session.cwd).font(Theme.mono(11)).lineLimit(1).truncationMode(
                    .middle)
                Spacer()
                if let start = session.activeAt, session.status == .running {
                    Text(start, style: .timer).monospacedDigit()
                }
            }.foregroundStyle(Theme.ink3)
            Button(SessionList.title(of: session), action: open).buttonStyle(.plain).font(
                Theme.sans(Theme.Size.body, .semibold))
            ForEach(model.overviewRequests(for: session.id)) { card in RequestBlock(model: card) }
            if let feed {
                let last = feed.chat.order.reversed().lazy.compactMap { feed.chat.items[$0] }.first {
                    $0.kind != .userMessage
                }
                if session.status == .running {
                    Text(last?.name ?? last?.text ?? "Working…").lineLimit(3)
                } else if let text = feed.chat.result?.error ?? feed.chat.result?.text ?? last?.text {
                    Text(text).lineLimit(4).textSelection(.enabled)
                }
                if case .failed(let reason) = feed.phase { Text(reason.reason).foregroundStyle(Theme.bad) }
            }
            HStack {
                Button("Open session", action: open)
                if SessionList.isUnseen(session) {
                    Button("Mark seen") { Task { await model.dismissResult(session.id) } }
                }
            }
        }
        .task(id: session.id) {
            let activity = model.overviewFeed(for: session.id)
            feed = activity
            await activity.resync()
        }
        .onDisappear { model.closeOverviewFeed(session.id) }
    }
}
