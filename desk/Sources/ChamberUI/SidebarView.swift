import ChamberCore
import ChamberVM
import ChamberWire
import SwiftUI

/// The sessions of one server as an outline: what is pinned, then each
/// project folder with its sessions, and under them the state of the
/// connection they come over.
public struct SidebarView: View {
    private let model: SidebarModel
    private let start: StartModel?
    private let now: Date?
    private let open: (SessionID) -> Void
    private let changeServer: () -> Void
    @Environment(\.calendar) private var calendar

    /// now fixes the time the ages are counted from; without it they follow
    /// the clock. open is called with the session a pressed row stands for.
    public init(
        model: SidebarModel, start: StartModel? = nil, now: Date? = nil, open: @escaping (SessionID) -> Void,
        changeServer: @escaping () -> Void
    ) {
        self.model = model
        self.start = start
        self.now = now
        self.open = open
        self.changeServer = changeServer
    }

    public var body: some View {
        VStack(spacing: 0) {
            if let mismatch = model.versionMismatch {
                VersionNotice(mismatch: mismatch)
                Hairline()
            }
            if let start {
                StartPanel(model: start)
                Hairline()
            }
            ScrollView {
                if let now {
                    lines(at: now)
                } else {
                    // Ages ("4m ago") must not freeze.
                    TimelineView(.periodic(from: .now, by: 60)) { lines(at: $0.date) }
                }
            }
            Hairline()
            ConnectionLine(model: model, changeServer: changeServer)
        }
        .background(Theme.paper)
    }

    private func lines(at now: Date) -> some View {
        let rows = model.rows(now: now, calendar: calendar)
        return LazyVStack(alignment: .leading, spacing: 0) {
            if let failure = model.loadFailure {
                LoadFailed(reason: failure) { Task { await model.reload() } }
            } else if rows.isEmpty {
                if model.isLoaded {
                    Text("No sessions yet").font(Theme.sans(Theme.Size.small)).foregroundStyle(Theme.ink3)
                        .padding(.vertical, 18)
                } else if model.connection == .online || model.connection == .connecting {
                    LoadingLine(text: "loading sessions…")
                }
            }
            ForEach(rows) { row in
                line(row, first: row.id == rows.first?.id)
            }
        }
        .padding(.horizontal, 14)
        .padding(.top, 10)
        .padding(.bottom, 14)
    }

    @ViewBuilder private func line(_ row: SidebarRow, first: Bool) -> some View {
        switch row {
        case .pinnedHeading:
            Text("Pinned").font(Theme.sans(Theme.Size.meta)).foregroundStyle(Theme.ink)
                .frame(height: 26).padding(.leading, 23)
        case .project(let project):
            ProjectHeading(project: project, start: start) { model.fold(project.cwd) }
                .padding(.top, first ? 0 : 12)
        case .bucket(_, let bucket):
            Outlined {
                Text(bucket.label).font(Theme.sans(Theme.Size.label)).foregroundStyle(Theme.ink3)
                    .padding(EdgeInsets(top: 8, leading: 8, bottom: 2, trailing: 8))
            }
        case .session(let session):
            Outlined {
                SessionRowView(line: session) { open(session.id) }
            }
        case .more(let cwd, let hidden):
            Button(hidden > 0 ? "Show \(hidden) older" : "Show less") {
                model.show(hidden > 0 ? .all : .recent, in: cwd)
            }
            .buttonStyle(QuietLink())
            .padding(.leading, 16)
        }
    }
}

/// What belongs to a heading stands to the right of a hairline running down
/// from it.
private struct Outlined<Content: View>: View {
    @ViewBuilder var content: Content

    var body: some View {
        HStack(spacing: 0) {
            Rectangle().fill(Theme.rule).frame(width: 1).padding(.leading, 5)
            content.padding(.leading, 10)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

private struct ProjectHeading: View {
    let project: ProjectLine
    let start: StartModel?
    let fold: () -> Void

    var body: some View {
        Hovering { hovered in
            HStack(spacing: 0) {
                heading
                if let start {
                    let starting = start.startingIn == project.cwd
                    // One more session here with the agent chosen last;
                    // it shows when pointed at, and while it starts.
                    Button {
                        start.start(in: project.cwd)
                    } label: {
                        Group {
                            if starting {
                                BusyRing()
                            } else {
                                Image(systemName: "plus").font(.system(size: 10, weight: .medium))
                            }
                        }
                        .foregroundStyle(Theme.ink2)
                        .frame(width: 24, height: 24)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .disabled(start.isStarting)
                    .opacity(hovered || starting ? 1 : 0)
                    .help("New \(SessionList.agentName(start.agent)) session in \(project.cwd)")
                    .accessibilityLabel("New session in \(project.name)")
                }
            }
        }
    }

    private var heading: some View {
        Button(action: fold) {
            HStack(spacing: 7) {
                Image(systemName: "chevron.down")
                    .font(.system(size: 9, weight: .medium))
                    .foregroundStyle(Theme.ink3)
                    .rotationEffect(.degrees(project.mode == .collapsed ? -90 : 0))
                    .frame(width: 14)
                HStack(spacing: 0) {
                    Text(project.name).foregroundStyle(Theme.ink).lineLimit(1).truncationMode(.middle)
                    Text("/").foregroundStyle(Theme.ink3)
                }
                .font(Theme.sans(Theme.Size.meta))
                Text("(\(project.count))").font(Theme.sans(Theme.Size.label)).foregroundStyle(Theme.ink3)
                if project.running {
                    RoundedRectangle(cornerRadius: 1).fill(Theme.ink).frame(width: 7, height: 7)
                        .help("A session is running")
                }
                if project.unseen > 0 {
                    Text("\(project.unseen) new").font(Theme.sans(Theme.Size.label)).foregroundStyle(Theme.ink)
                        .help("\(project.unseen) changed since you last looked")
                }
                if project.waiting > 0 {
                    WaitingCount(count: project.waiting)
                }
                Spacer(minLength: 0)
            }
            .frame(height: 26)
            .padding(.horizontal, 2)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(project.cwd)
        .accessibilityLabel("Project \(project.name), \(project.cwd)")
        .accessibilityValue(project.mode == .collapsed ? "collapsed" : "expanded")
    }
}

/// One session: the agent's mark, the title, then what it is doing and when.
/// A row with more to say than fits takes that to a second line.
struct SessionRowView: View {
    let line: SessionLine
    let open: () -> Void
    @State private var hovered = false

    var body: some View {
        Button(action: open) {
            HStack(alignment: .firstTextBaseline, spacing: 9) {
                AgentGlyph(agent: line.session.agent)
                    .fill(Theme.ink3, style: FillStyle(eoFill: true))
                    .frame(width: 12, height: 12)
                    .alignmentGuide(.firstTextBaseline) { $0[.bottom] - 1.5 }
                ViewThatFits(in: .horizontal) {
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        title.frame(idealWidth: 104, maxWidth: .infinity, alignment: .leading)
                        meta.fixedSize()
                    }
                    VStack(alignment: .leading, spacing: 2) {
                        title
                        HStack(spacing: 0) {
                            Spacer(minLength: 0)
                            meta
                        }
                    }
                }
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 6)
            .background(
                RoundedRectangle(cornerRadius: Theme.corner)
                    .fill(line.active ? Theme.paper3 : hovered ? Theme.paper2 : .clear)
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovered = $0 }
        .padding(.vertical, 0.5)
        .padding(.leading, CGFloat(line.depth) * 14)
        .overlay(alignment: .topLeading) {
            if line.depth > 0 {
                Elbow().stroke(Theme.ruleStrong, lineWidth: 1)
                    .frame(width: 7)
                    .padding(.leading, CGFloat(line.depth) * 14 - 9)
            }
        }
        .accessibilityLabel(line.title)
        .accessibilityValue(line.status.word)
        .accessibilityAddTraits(line.active ? .isSelected : [])
    }

    private var title: some View {
        Text(line.title)
            .font(Theme.sans(Theme.Size.small, .medium))
            .foregroundStyle(line.active ? Theme.ink : Theme.ink2)
            .lineLimit(1)
            .truncationMode(.tail)
            .help(line.title)
    }

    private var meta: some View {
        HStack(alignment: .center, spacing: 6) {
            StateMark(status: line.status)
            if line.status == .waiting {
                Text("waiting for you").foregroundStyle(Theme.ink)
            }
            if line.waiting > 0 {
                WaitingCount(count: line.waiting)
            }
            if line.unseen {
                Text("new").foregroundStyle(Theme.ink).help("Changed since you last opened it")
            }
            if let branch = line.branch {
                Text("⎇ \(branch)").lineLimit(1).truncationMode(.middle).layoutPriority(-1)
            }
            if line.session.folderGone == true {
                Text("gone").help("Folder \(line.session.cwd) no longer exists")
            }
            if line.session.forkOf != nil {
                Text("fork").padding(.horizontal, 4)
                    .overlay(Rectangle().strokeBorder(style: StrokeStyle(lineWidth: 1, dash: [2, 2])))
                    .help("Forked from another session")
            }
            Text(line.age)
        }
        .font(Theme.sans(Theme.Size.label))
        .foregroundStyle(Theme.ink3)
        .lineLimit(1)
    }
}

/// The hairline that hangs a subagent under its parent.
private struct Elbow: Shape {
    func path(in rect: CGRect) -> Path {
        var path = Path()
        path.move(to: CGPoint(x: rect.minX + 0.5, y: rect.minY))
        path.addLine(to: CGPoint(x: rect.minX + 0.5, y: rect.midY))
        path.addLine(to: CGPoint(x: rect.maxX, y: rect.midY))
        return path
    }
}

struct Hairline: View {
    var body: some View {
        Rectangle().fill(Theme.rule).frame(height: 1)
    }
}

/// Housekeeping that reads as text until pointed at.
struct QuietLink: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        Hovering { hovered in
            configuration.label
                .font(Theme.sans(Theme.Size.meta))
                .foregroundStyle(hovered || configuration.isPressed ? Theme.ink : Theme.ink3)
                .frame(height: 24)
                .contentShape(Rectangle())
        }
    }
}

/// Tells its content whether the pointer is over it.
struct Hovering<Content: View>: View {
    @ViewBuilder var content: (Bool) -> Content
    @State private var hovered = false

    var body: some View {
        content(hovered).onHover { hovered = $0 }
    }
}

struct LoadingLine: View {
    let text: String

    var body: some View {
        HStack(spacing: 8) {
            BusyRing()
            Text(text)
        }
        .font(Theme.sans(Theme.Size.small))
        .foregroundStyle(Theme.ink3)
        .padding(.vertical, 12)
    }
}

/// A load that failed says so in red, with a way to try again.
private struct LoadFailed: View {
    let reason: String
    let retry: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("Couldn't load sessions: \(reason)")
                .font(Theme.sans(Theme.Size.small))
                .foregroundStyle(Theme.bad)
                .fixedSize(horizontal: false, vertical: true)
            Button("Retry", action: retry).buttonStyle(ChamberButton(.plain, small: true))
        }
        .padding(.vertical, 10)
    }
}

/// The server speaks another version of the API: what it sends may be
/// misread, and that needs the owner.
private struct VersionNotice: View {
    let mismatch: SidebarModel.VersionMismatch

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(
                mismatch.server > mismatch.client
                    ? "This app is older than its server" : "The server is older than this app"
            )
            .font(Theme.sans(Theme.Size.small, .medium))
            .foregroundStyle(Theme.req)
            Text(
                "It speaks protocol \(mismatch.server), the app protocol \(mismatch.client). Some things may be shown wrong until both are updated."
            )
            .font(Theme.sans(Theme.Size.label))
            .foregroundStyle(Theme.ink2)
            .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
        .overlay(alignment: .top) { Rectangle().fill(Theme.reqMark).frame(height: 3) }
    }
}

/// The foot of the sidebar: whether the list above is live.
private struct ConnectionLine: View {
    let model: SidebarModel
    let changeServer: () -> Void

    var body: some View {
        HStack(spacing: 7) {
            switch model.connection {
            case .connecting:
                StateMark(status: .detached)
                Text("connecting…").foregroundStyle(Theme.ink3)
            case .online:
                // The server's version is the hash of its binary: it tells
                // builds apart and says nothing to a reader.
                Text("online").foregroundStyle(Theme.ink3)
            case .offline(let retryIn):
                RoundedRectangle(cornerRadius: 1)
                    .strokeBorder(Theme.bad, style: StrokeStyle(lineWidth: 1, dash: [2, 1.5]))
                    .frame(width: 7, height: 7)
                Text("offline · next try in \(retryIn.components.seconds)s").foregroundStyle(Theme.bad)
            case .unauthorized:
                RoundedRectangle(cornerRadius: 1).strokeBorder(Theme.bad, lineWidth: 1).frame(width: 7, height: 7)
                Text("the server refuses this token").foregroundStyle(Theme.bad)
            }
            Spacer(minLength: 0)
            if model.connection == .unauthorized {
                Button("Change…", action: changeServer).buttonStyle(ChamberButton(.plain, small: true))
            } else {
                if model.unseenCount > 0 {
                    Text("\(model.unseenCount) new").foregroundStyle(Theme.ink)
                }
                if model.waitingCount > 0 {
                    WaitingCount(count: model.waitingCount)
                }
            }
        }
        .font(Theme.sans(Theme.Size.label))
        .lineLimit(1)
        .padding(.horizontal, 14)
        .frame(height: 34)
    }
}
