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
    private let keeping: KeepingModel?
    private let quotas: QuotasModel?
    private let accounts: AccountsModel?
    private let now: Date?
    private let pointed: SessionID?
    private let open: (SessionID) -> Void
    private let changeServer: () -> Void
    @Environment(\.calendar) private var calendar

    /// now fixes the time the ages are counted from; without it they follow
    /// the clock. open is called with the session a pressed row stands for.
    /// With keeping, a row has its menu; pointed is the row drawn as if the
    /// pointer were over it. With quotas and accounts, the foot tells of
    /// the agents' subscriptions.
    public init(
        model: SidebarModel, start: StartModel? = nil, keeping: KeepingModel? = nil, quotas: QuotasModel? = nil,
        accounts: AccountsModel? = nil, now: Date? = nil, pointed: SessionID? = nil,
        open: @escaping (SessionID) -> Void, changeServer: @escaping () -> Void
    ) {
        self.model = model
        self.start = start
        self.keeping = keeping
        self.quotas = quotas
        self.accounts = accounts
        self.now = now
        self.pointed = pointed
        self.open = open
        self.changeServer = changeServer
    }

    public var body: some View {
        GeometryReader { room in
            column(height: room.size.height)
        }
        .background(Theme.paper)
        .alert(
            keeping?.doomed.map(SessionList.deleteQuestion) ?? "",
            isPresented: Binding(get: { keeping?.doomed != nil }, set: { _ in })
        ) {
            // Every way out of the question is one of these two.
            Button("Delete", role: .destructive) { keeping?.delete() }
            Button("Keep", role: .cancel) { keeping?.keep() }
        } message: {
            Text("The agent's transcript on disk stays.")
        }
    }

    private func column(height: CGFloat) -> some View {
        VStack(spacing: 0) {
            if let mismatch = model.versionMismatch {
                VersionNotice(mismatch: mismatch)
                Hairline()
            }
            if let start {
                StartPanel(model: start)
                Hairline()
            }
            SearchField(model: model)
            ScrollView {
                if let now {
                    lines(at: now)
                } else {
                    // Ages ("4m ago") must not freeze.
                    TimelineView(.periodic(from: .now, by: 60)) { lines(at: $0.date) }
                }
            }
            if let keeping, let word = keeping.word {
                Hairline()
                WordLine(word: word, undo: { keeping.undo() }, dismiss: { keeping.dismiss() })
            }
            if let quotas, let accounts, ServiceFoot.speaks(accounts, quotas) {
                Hairline()
                // The list keeps the larger part of the column: a foot with
                // more to say than its share scrolls.
                UpTo(height: max(150, (height * 0.45).rounded())) {
                    ServiceFoot(accounts: accounts, quotas: quotas, now: now)
                }
            }
            Hairline()
            ConnectionLine(model: model, changeServer: changeServer)
        }
    }

    private func lines(at now: Date) -> some View {
        let rows = model.rows(now: now, calendar: calendar)
        return LazyVStack(alignment: .leading, spacing: 0) {
            if let failure = model.loadFailure {
                LoadFailed(text: "Couldn't load sessions: \(failure)") { Task { await model.reload() } }
            } else if rows.isEmpty, !model.isSearching {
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
            ProjectHeading(project: project, start: start, held: model.isSearching) { model.fold(project.cwd) }
                .padding(.top, first ? 0 : 12)
        case .bucket(_, let bucket):
            Outlined {
                Text(bucket.label).font(Theme.sans(Theme.Size.label)).foregroundStyle(Theme.ink3)
                    .padding(EdgeInsets(top: 8, leading: 8, bottom: 2, trailing: 8))
            }
        case .session(let session):
            Outlined {
                SessionRowView(line: session, keeping: keeping, pointed: session.id == pointed) { open(session.id) }
            }
        case .archivedHeading(let line):
            ArchivedHeading(line: line, held: model.isSearching) { model.foldArchived() }
                .padding(.top, first ? 0 : 12)
        case .note(.searching):
            LoadingLine(text: SearchNote.searching.text)
        case .note(.failed(let reason)):
            LoadFailed(text: SearchNote.failed(reason).text) { model.retrySearch() }
        case .note(let note):
            Text(note.text).font(Theme.sans(Theme.Size.small)).foregroundStyle(Theme.ink3)
                .padding(.vertical, 18)
        case .messagesHeading:
            VStack(alignment: .leading, spacing: 0) {
                if !first { Hairline().padding(.top, 12) }
                Text("In messages").font(Theme.sans(Theme.Size.meta)).foregroundStyle(Theme.ink)
                    .frame(height: 26).padding(.top, first ? 0 : 8).padding(.leading, 2)
            }
        case .messageHit(let hit):
            MessageHitRow(line: hit) { open(hit.id) }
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

/// The field the owner types in what they look for: the list narrows as
/// they type, and Escape or the cross clears it.
private struct SearchField: View {
    let model: SidebarModel
    @State private var focused = false

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: "magnifyingglass")
                .font(.system(size: 11, weight: .medium))
                .foregroundStyle(Theme.ink3)
                .frame(width: 14)
            LineField(
                label: "Search sessions",
                text: Binding(get: { model.query }, set: { model.query = $0 }),
                prompt: "Search sessions",
                font: Theme.Paint.sans(Theme.Size.small),
                focus: { focused = $0 },
                // Escape in an empty field is the window's.
                cancel: model.query.isEmpty ? nil : { model.query = "" },
                called: model.wantsSearch,
                took: { model.searchTaken() }
            )
            .sharp()
            if !model.query.isEmpty {
                Button {
                    model.query = ""
                } label: {
                    Image(systemName: "xmark").font(.system(size: 9, weight: .medium))
                        .foregroundStyle(Theme.ink3)
                        .frame(width: 24, height: 24)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help("Clear search")
                .accessibilityLabel("Clear search")
            }
        }
        .frame(height: 30)
        .padding(.horizontal, 2)
        .overlay(alignment: .bottom) {
            Rectangle().fill(focused ? Theme.act : Theme.ruleStrong).frame(height: 1)
        }
        .padding(.horizontal, 14)
        .padding(.top, 6)
        .help("Search sessions")
    }
}

/// A session the server found by what was said in it: its name, the words
/// around the match, and where it works.
private struct MessageHitRow: View {
    let line: MessageHitLine
    let open: () -> Void
    @State private var hovered = false

    var body: some View {
        Button(action: open) {
            HStack(alignment: .firstTextBaseline, spacing: 9) {
                AgentIcon(agent: line.session.agent)
                    .frame(width: 12, height: 12)
                    .alignmentGuide(.firstTextBaseline) { $0[.bottom] - 1.5 }
                VStack(alignment: .leading, spacing: 3) {
                    Text(line.title)
                        .font(Theme.sans(Theme.Size.small, .medium))
                        .foregroundStyle(line.active ? Theme.ink : Theme.ink2)
                        .lineLimit(1)
                        .truncationMode(.tail)
                    Text(snippet)
                        .font(Theme.sans(Theme.Size.meta))
                        .foregroundStyle(Theme.ink2)
                        .lineSpacing(2)
                        .lineLimit(2)
                        .fixedSize(horizontal: false, vertical: true)
                    Text(line.meta)
                        .font(Theme.sans(Theme.Size.label))
                        .foregroundStyle(Theme.ink3)
                        .lineLimit(1)
                        .help(line.session.cwd)
                }
                Spacer(minLength: 0)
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
        .accessibilityLabel(line.title)
        .accessibilityValue(line.snippet.map(\.text).joined())
        .accessibilityAddTraits(line.active ? .isSelected : [])
    }

    /// The words that matched stand on a darker ground over an ink rule.
    private var snippet: AttributedString {
        var out = AttributedString()
        for part in line.snippet {
            var piece = AttributedString(part.text)
            if part.match {
                piece.backgroundColor = Theme.paper3
                piece.foregroundColor = Theme.ink
                piece.underlineStyle = .single
            }
            out += piece
        }
        return out
    }
}

private struct ProjectHeading: View {
    let project: ProjectLine
    let start: StartModel?
    /// The list shows what a search found: there is nothing to fold.
    var held = false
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
                    .opacity(held ? 0.4 : 1)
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

/// The fold over what is put away: how many sessions, and what waits for
/// the owner among them.
private struct ArchivedHeading: View {
    let line: ArchivedLine
    var held = false
    let fold: () -> Void

    var body: some View {
        Button(action: fold) {
            HStack(spacing: 7) {
                Image(systemName: "chevron.down")
                    .font(.system(size: 9, weight: .medium))
                    .foregroundStyle(Theme.ink3)
                    .rotationEffect(.degrees(line.open ? 0 : -90))
                    .frame(width: 14)
                    .opacity(held ? 0.4 : 1)
                Text("Archived").font(Theme.sans(Theme.Size.meta)).foregroundStyle(Theme.ink)
                Text("(\(line.count))").font(Theme.sans(Theme.Size.label)).foregroundStyle(Theme.ink3)
                if line.waiting > 0 {
                    WaitingCount(count: line.waiting)
                }
                Spacer(minLength: 0)
            }
            .frame(height: 26)
            .padding(.horizontal, 2)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Archived, \(line.count)")
        .accessibilityValue(line.open ? "expanded" : "collapsed")
    }
}

/// What the list says about what was just done to it: where a session
/// went, with the way back, or what could not be done.
private struct WordLine: View {
    let word: KeepingModel.Word
    let undo: () -> Void
    let dismiss: () -> Void

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text(word.text)
                .foregroundStyle(word.failed ? Theme.bad : Theme.ink2)
                .lineLimit(word.failed ? 4 : 1)
                .truncationMode(.tail)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
            if word.undo != nil {
                Button("Undo", action: undo).buttonStyle(ChamberButton(.plain, small: true))
            }
            Button(action: dismiss) {
                Image(systemName: "xmark").font(.system(size: 8, weight: .medium)).foregroundStyle(Theme.ink3)
                    .frame(width: 18, height: 18).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Dismiss")
        }
        .font(Theme.sans(Theme.Size.label))
        .padding(.leading, 14)
        .padding(.trailing, 8)
        .padding(.vertical, 7)
    }
}

/// One session: the agent's mark, the title, then what it is doing and when.
/// A row with more to say than fits takes that to a second line. With
/// keeping it has a menu, under the pointer's right button and under a
/// button of its own, and its name is typed in place.
struct SessionRowView: View {
    let line: SessionLine
    var keeping: KeepingModel?
    /// Drawn as if the pointer were over it.
    var pointed = false
    let open: () -> Void
    @State private var hovered = false

    var body: some View {
        Group {
            if let keeping, keeping.isNaming(line.id, in: .list) {
                naming(keeping)
            } else {
                row
            }
        }
        .padding(.vertical, 0.5)
        .padding(.leading, CGFloat(line.depth) * 14)
        .overlay(alignment: .topLeading) {
            if line.depth > 0 {
                Elbow().stroke(Theme.ruleStrong, lineWidth: 1)
                    .frame(width: 7)
                    .padding(.leading, CGFloat(line.depth) * 14 - 9)
            }
        }
    }

    /// The row with a field where its title was. Return gives the name,
    /// and so does going elsewhere; Escape keeps the old one.
    private func naming(_ keeping: KeepingModel) -> some View {
        HStack(alignment: .center, spacing: 9) {
            AgentIcon(agent: line.session.agent)
                .frame(width: 12, height: 12)
            LineField(
                label: "Session name",
                text: Binding(get: { keeping.name }, set: { keeping.name = $0 }),
                prompt: SessionList.title(of: line.session),
                font: Theme.Paint.sans(Theme.Size.small, .medium),
                focusOnAppear: true,
                submit: { keeping.commitRename() },
                focus: { if !$0 { keeping.commitRename() } },
                cancel: { keeping.cancelRename() }
            )
            .sharp()
        }
        .padding(.horizontal, 8)
        .padding(.vertical, 6)
        .background(RoundedRectangle(cornerRadius: Theme.corner).fill(Theme.paper))
        .overlay(RoundedRectangle(cornerRadius: Theme.corner).strokeBorder(Theme.ink, lineWidth: 1))
    }

    @ViewBuilder private var row: some View {
        if let keeping {
            button
                .overlay(alignment: .topTrailing) {
                    if hovered || pointed {
                        Menu {
                            offers(keeping)
                        } label: {
                            Image(systemName: "ellipsis").font(.system(size: 11, weight: .medium))
                                .foregroundStyle(Theme.ink3)
                                .frame(width: 24, height: 24)
                                .contentShape(Rectangle())
                        }
                        .menuStyle(.button)
                        .buttonStyle(.plain)
                        .menuIndicator(.hidden)
                        .fixedSize()
                        .background(RoundedRectangle(cornerRadius: Theme.corner).fill(Theme.paper2))
                        .padding(.top, 2)
                        .padding(.trailing, 4)
                        .help("Actions")
                        .accessibilityLabel("Actions for \(line.title)")
                    }
                }
                .onHover { hovered = $0 }
                .contextMenu { offers(keeping) }
        } else {
            button.onHover { hovered = $0 }
        }
    }

    /// The session's menu: deleting stands apart from the rest.
    @ViewBuilder private func offers(_ keeping: KeepingModel) -> some View {
        ForEach(SessionList.offers(for: line.session), id: \.title) { offer in
            if case .delete = offer { Divider() }
            Button(offer.title) { keeping.choose(offer, for: line.id) }
                .disabled(offer.isBlocked)
        }
    }

    private var button: some View {
        Button(action: open) {
            HStack(alignment: .firstTextBaseline, spacing: 9) {
                AgentIcon(agent: line.session.agent)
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
                    .fill(line.active ? Theme.paper3 : hovered || pointed ? Theme.paper2 : .clear)
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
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
            // Of a session put away: how long ago that was.
            Text(line.archived && line.session.archivedAt != nil ? "archived \(line.age)" : line.age)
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
    let text: String
    let retry: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(text)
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
                mismatch.server == Wire.unversionedProtocol
                    ? "This server does not report a protocol version. Some features may be unavailable."
                    : "It speaks protocol \(mismatch.server), the app protocol \(mismatch.client). Some things may be shown wrong until both are updated."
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
