import ChamberCore
import ChamberVM
import ChamberWire
import SwiftUI

/// The open session: its heading and what was said in it.
struct TranscriptPane: View {
    let workspace: WorkspaceModel

    var body: some View {
        if let transcript = workspace.transcript {
            GeometryReader { room in
                let viewer = workspace.viewer
                // A file stands beside the transcript when the window has
                // the room, and over it when not.
                let spare = room.size.width - FilePlace.transcript
                let beside = viewer != nil && spare >= FilePlace.least
                HStack(spacing: 0) {
                    OpenTranscript(workspace: workspace, model: transcript, sidebar: workspace.sidebar)
                        // What the owner unfolded belongs to one session.
                        .id(transcript.sessionID)
                        .frame(width: beside ? FilePlace.transcript : room.size.width)
                    if beside, let viewer {
                        Rectangle().fill(Theme.rule).frame(width: 1)
                        file(viewer).frame(width: spare - 1)
                    }
                }
                .overlay {
                    if !beside, let viewer { file(viewer, covers: true) }
                }
            }
        } else {
            NothingOpen()
        }
    }
}

extension TranscriptPane {
    private func file(_ viewer: FileViewerModel, covers: Bool = false) -> some View {
        FileViewer(model: viewer, covers: covers, follow: { workspace.go(viewer.link($0)) }) {
            workspace.closeViewer()
        }
        // Another file is another sheet, read from its own start.
        .id(ObjectIdentifier(viewer))
    }
}

private struct NothingOpen: View {
    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("No session open")
                .font(Theme.sans(Theme.Size.display, .semibold))
                .foregroundStyle(Theme.ink)
            Text("Pick one on the left, or start one with ⌘N.").font(Theme.sans(Theme.Size.body)).foregroundStyle(
                Theme.ink3)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Theme.paper)
    }
}

private struct OpenTranscript: View {
    let workspace: WorkspaceModel
    let model: TranscriptModel
    let sidebar: SidebarModel
    /// The rows the owner folded or unfolded.
    @State private var toggled: Set<String> = []
    @Environment(\.marksHoldStill) private var still

    var body: some View {
        @Bindable var workspace = workspace
        let session = sidebar.open
        VStack(spacing: 0) {
            if let session {
                HStack(spacing: 0) {
                    SessionHeading(
                        session: session, status: sidebar.status(of: session), settings: workspace.settings,
                        keeping: workspace.keeping)
                    if let changes = workspace.changes {
                        Button("Changes") { workspace.showsChanges = true }
                            .buttonStyle(ChamberButton(.plain)).padding(.trailing, 8)
                            .sheet(isPresented: $workspace.showsChanges) {
                                ChangesPanel(model: changes, session: session, removed: sidebar.learn)
                                    .sheetRoom(CGSize(width: 820, height: 500))
                            }
                    }
                }
                Hairline()
            }
            if let failure = workspace.settings?.failure {
                Notice(text: failure, bad: true)
            }
            content(folder: session?.cwd)
            if let composer = workspace.composer {
                ComposerDock(workspace: workspace, composer: composer, takesFocus: !still)
            }
        }
        .background(Theme.paper)
    }

    /// What was said, then what the owner sent that the transcript does
    /// not have yet.
    private func rows(folder: String?) -> [TranscriptRow] {
        TranscriptRows.rows(
            of: model.chat,
            options: .init(
                folder: folder, toggled: toggled, pictures: workspace.pictures.states, firstNew: model.firstNew))
            + TranscriptRows.outgoing(workspace.pending, offline: sidebar.connection != .online)
    }

    @ViewBuilder private func content(folder: String?) -> some View {
        let rows = rows(folder: folder)
        if !rows.isEmpty {
            VStack(spacing: 0) {
                if let failure = model.olderFailure {
                    Notice(text: "Couldn't load what came before: \(failure)", bad: true, action: "Retry") {
                        Task { await model.loadOlder() }
                    }
                } else if model.olderLoading {
                    Notice(text: "loading what came before…")
                }
                TranscriptDocument(
                    rows: rows,
                    toggle: { toggled.formSymmetricDifference([$0]) },
                    nearTop: {
                        guard model.hasOlder, !model.olderLoading, model.olderFailure == nil else { return }
                        Task { await model.loadOlder() }
                    },
                    link: { workspace.go($0) },
                    pictures: { workspace.pictures.thumb($0).flatMap { NSImage(data: $0) } },
                    picture: { workspace.openPicture($0) },
                    // Told after the view is set: what the owner has read
                    // is not found out in the middle of drawing it.
                    end: { inView in Task { @MainActor in workspace.reachedEnd(inView) } }
                )
                .sharp()
            }
        } else {
            switch model.phase {
            case .loading:
                Centred { LoadingLine(text: "loading the transcript…") }
            case .failed(let failure):
                Centred {
                    VStack(alignment: .leading, spacing: 8) {
                        Text(
                            failure.notFound
                                ? "This session is gone." : "Couldn't load the transcript: \(failure.reason)"
                        )
                        .font(Theme.sans(Theme.Size.small))
                        .foregroundStyle(Theme.bad)
                        .fixedSize(horizontal: false, vertical: true)
                        if !failure.notFound {
                            Button("Retry") { Task { await model.retry() } }
                                .buttonStyle(ChamberButton(.plain, small: true))
                        }
                    }
                }
            case .ready:
                Centred {
                    Text("Nothing said yet.").font(Theme.sans(Theme.Size.small)).foregroundStyle(Theme.ink3)
                }
            }
        }
    }
}

/// Which session this is and what it is doing. Its name is typed here
/// after two presses on it or one on the pencil beside it; one put away is
/// brought back from here, and a fork of it is made.
private struct SessionHeading: View {
    let session: SessionSnapshot
    let status: ShownStatus
    let settings: SettingsModel?
    let keeping: KeepingModel

    @State private var showsActions = false

    /// The least of a name the whole row is still shown with.
    static let leastName: CGFloat = 96

    var body: some View {
        // Whole while the pane has the room. In less, the pickers, the fork
        // and the folder go behind one button, and the name keeps the row.
        ViewThatFits(in: .horizontal) {
            row(compact: false)
            row(compact: true)
        }
        .padding(.horizontal, 20)
        .frame(height: 40)
        // In a window too narrow even for that the heading loses its right
        // end, and does not spill over the list.
        .frame(maxWidth: .infinity, alignment: .leading)
        .clipped()
    }

    private func row(compact: Bool) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            // The name takes the room the folder leaves, and is cut before
            // the model and the mode are put away: a short piece of it is
            // enough to tell the row by.
            IdealUpTo(width: Self.leastName) {
                if keeping.isNaming(session.id, in: .heading) { naming } else { title }
            }
            .layoutPriority(1)
            HStack(spacing: 6) {
                StateMark(status: status)
                Text(status.word).font(Theme.sans(Theme.Size.meta)).foregroundStyle(Theme.ink2)
            }
            .fixedSize()
            // One put away says so by the way back it offers.
            if session.archivedAt != nil {
                Button("Unarchive") { keeping.unarchive(session.id) }
                    .buttonStyle(QuietLink())
                    .disabled(keeping.busy.contains(session.id))
                    .fixedSize()
                    .help("This session is archived")
            }
            Spacer(minLength: 12)
            if compact {
                // That the agent does not ask is never put away.
                if let settings, settings.isUnguarded {
                    Unguarded(word: settings.unguardedWord)
                }
                Button {
                    showsActions.toggle()
                } label: {
                    Image(systemName: "ellipsis.circle")
                }
                .buttonStyle(.plain).accessibilityLabel("Session actions")
                .help("Model, mode, fork and folder")
                .popover(isPresented: $showsActions, arrowEdge: .bottom) {
                    HeadingActions(session: session, settings: settings, keeping: keeping).popoverRoom()
                }
            } else {
                if let settings {
                    SettingsPickers(settings: settings)
                }
                if SessionList.canFork(session) {
                    HeadingFork(session: session, keeping: keeping)
                }
                // The folder gives way first: whole, then by its name alone,
                // then not at all. The sidebar says it too, so the row
                // fits without it.
                IdealUpTo(width: 0) {
                    ViewThatFits(in: .horizontal) {
                        folder(session.cwd)
                        folder((session.cwd as NSString).lastPathComponent + "/")
                        Color.clear.frame(width: 0, height: 0)
                    }
                }
                .layoutPriority(-1)
            }
        }
    }

    private var title: some View {
        Hovering { hovered in
            HStack(alignment: .firstTextBaseline, spacing: 2) {
                Text(SessionList.title(of: session))
                    .font(Theme.sans(Theme.Size.body, .semibold))
                    .foregroundStyle(Theme.ink)
                    .lineLimit(1)
                    .onTapGesture(count: 2) { keeping.beginRename(session.id, in: .heading) }
                Button {
                    keeping.beginRename(session.id, in: .heading)
                } label: {
                    Image(systemName: "pencil").font(.system(size: 11))
                        .foregroundStyle(Theme.ink3)
                        .frame(width: 20, height: 24)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .opacity(hovered ? 1 : 0)
                .help("Rename session")
                .accessibilityLabel("Rename session")
            }
        }
    }

    /// A field where the title stood. Return gives the name, and so does
    /// going elsewhere; Escape keeps the old one.
    private var naming: some View {
        LineField(
            label: "Session name",
            text: Binding(get: { keeping.name }, set: { keeping.name = $0 }),
            prompt: SessionList.title(of: session),
            font: Theme.Paint.sans(Theme.Size.body, .semibold),
            focusOnAppear: true,
            submit: { keeping.commitRename() },
            focus: { if !$0 { keeping.commitRename() } },
            cancel: { keeping.cancelRename() }
        )
        .sharp()
        .padding(.horizontal, 6)
        .frame(minWidth: 80, maxWidth: 360, minHeight: 26)
        .background(RoundedRectangle(cornerRadius: Theme.corner).fill(Theme.paper))
        .overlay(RoundedRectangle(cornerRadius: Theme.corner).strokeBorder(Theme.ink, lineWidth: 1))
    }

    private func folder(_ path: String) -> some View {
        Text(path)
            .font(Theme.mono())
            .foregroundStyle(Theme.ink3)
            .lineLimit(1)
            .fixedSize()
            .textSelection(.enabled)
            .help(session.cwd)
    }
}

/// The fork of the open session, among the choices of its heading.
struct HeadingFork: View {
    let session: SessionSnapshot
    let keeping: KeepingModel

    var body: some View {
        let forking = keeping.forking == session.id
        let asked = keeping.forkForm?.session.id == session.id
        return HeadingPicker(
            name: "Fork session", label: forking ? "Forking…" : "Fork", unsettled: forking, open: asked
        ) {
            if asked { keeping.cancelFork() } else { keeping.askFork(session.id) }
        }
        .disabled(forking)
        .popover(
            isPresented: Binding(get: { asked }, set: { if !$0 { keeping.cancelFork() } }), arrowEdge: .bottom
        ) {
            if let form = keeping.forkForm {
                ForkMenu(
                    form: form, pick: { keeping.pickFork($0) }, cancel: { keeping.cancelFork() },
                    create: { keeping.fork() }
                )
                .popoverRoom()
            }
        }
    }
}

/// What a narrow heading puts away: the model, the mode, the fork and the
/// folder, on a sheet of the paper no wider than a menu.
struct HeadingActions: View {
    let session: SessionSnapshot
    let settings: SettingsModel?
    let keeping: KeepingModel

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 2) {
                if let settings { SettingsPickers(settings: settings) }
                if SessionList.canFork(session) { HeadingFork(session: session, keeping: keeping) }
            }
            // The mark of a session that never asks has no edge of its own.
            .padding(.leading, settings?.isUnguarded == true ? 7 : 0)
            // The sheet is as wide as its choices, however long the way to
            // the folder: that is cut at its start, its end names it.
            IdealUpTo(width: 0) {
                Text(session.cwd)
                    .font(Theme.mono())
                    .foregroundStyle(Theme.ink3)
                    .lineLimit(1)
                    .truncationMode(.head)
                    .textSelection(.enabled)
                    .help(session.cwd)
                    .padding(.horizontal, 7)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .padding(.horizontal, 5)
        .padding(.vertical, 8)
        .frame(minWidth: 220, alignment: .leading)
        .background(Theme.paper)
    }
}

/// The question before a fork: which agent goes on with the session.
struct ForkMenu: View {
    let form: ForkForm
    let pick: (AgentKind) -> Void
    let cancel: () -> Void
    let create: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 4) {
                Text(ForkForm.title).font(Theme.sans(Theme.Size.small, .semibold)).foregroundStyle(Theme.ink)
                Text(ForkForm.explains)
                    .font(Theme.sans(Theme.Size.label))
                    .foregroundStyle(Theme.ink3)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(12)
            Hairline()
            VStack(alignment: .leading, spacing: 0) {
                ForEach(form.choices, id: \.agent) { choice in
                    ChoiceRow(name: choice.name, note: choice.missing, checked: form.picked == choice.agent) {
                        pick(choice.agent)
                    }
                    // An agent that is not there takes nothing over.
                    .disabled(choice.missing != nil && form.picked != choice.agent)
                    .opacity(choice.missing == nil ? 1 : 0.55)
                }
            }
            .padding(.vertical, 4)
            Hairline()
            VStack(alignment: .leading, spacing: 10) {
                if let words {
                    Text(words)
                        .font(Theme.sans(Theme.Size.label))
                        .foregroundStyle(form.blocked == nil ? Theme.ink2 : Theme.bad)
                        .fixedSize(horizontal: false, vertical: true)
                }
                HStack(spacing: 8) {
                    Button("Create fork", action: create)
                        .buttonStyle(ChamberButton(.primary))
                        .keyboardShortcut(.defaultAction)
                        .disabled(form.blocked != nil)
                    Button("Cancel", action: cancel)
                        .buttonStyle(ChamberButton(.plain))
                        .keyboardShortcut(.cancelAction)
                }
            }
            .padding(12)
        }
        .frame(width: 300)
        .background(Theme.paper)
    }

    /// What stands over the buttons: why not, or what another agent gets.
    /// A missing CLI is said at its own row already.
    private var words: String? {
        let atItsRow = form.choices.first { $0.agent == form.picked }?.missing
        guard let blocked = form.blocked else { return form.note }
        return blocked == atItsRow ? nil : blocked
    }
}

/// A line above the transcript about what is being fetched for it.
private struct Notice: View {
    let text: String
    var bad = false
    var action: String?
    var act: (() -> Void)?

    var body: some View {
        HStack(spacing: 10) {
            Text(text)
                .font(Theme.sans(Theme.Size.meta))
                .foregroundStyle(bad ? Theme.bad : Theme.ink3)
                .lineLimit(2)
            if let action, let act {
                Button(action, action: act).buttonStyle(QuietLink())
            }
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 20)
        .padding(.vertical, 6)
        Hairline()
    }
}

/// A few words in the middle of an empty pane.
private struct Centred<Content: View>: View {
    @ViewBuilder var content: Content

    var body: some View {
        content.frame(maxWidth: .infinity, maxHeight: .infinity).background(Theme.paper)
    }
}

/// The document view inside SwiftUI.
struct TranscriptDocument: NSViewRepresentable {
    let rows: [TranscriptRow]
    var toggle: (String) -> Void = { _ in }
    var nearTop: () -> Void = {}
    /// Read from its start, like a file, and not kept at its end.
    var fromStart = false
    /// A link was pressed.
    var link: (String) -> Void = { _ in }
    /// The small picture of a message by its name, once it is here.
    var pictures: (String) -> NSImage? = { _ in nil }
    /// A picture of a message was pressed.
    var picture: (String) -> Void = { _ in }
    /// The end of what is said came on screen, or left it.
    var end: (Bool) -> Void = { _ in }

    func makeCoordinator() -> FindHold { FindHold() }

    func makeNSView(context: Context) -> ZoomHost<TranscriptDocumentView> {
        let view = TranscriptDocumentView(frame: .zero)
        view.keepsToEnd = !fromStart
        // What is read from its start is a file.
        context.coordinator.hold(view.textView, in: context.environment.findTargets, asFile: fromStart)
        return ZoomHost(view)
    }

    static func dismantleNSView(_ host: ZoomHost<TranscriptDocumentView>, coordinator: FindHold) {
        host.content.stopRevealing()
        coordinator.letGo()
    }

    func updateNSView(_ host: ZoomHost<TranscriptDocumentView>, context: Context) {
        host.zoom = context.environment.hostZoom
        let view = host.content
        view.onToggle = toggle
        view.onNearTop = nearTop
        view.onLink = link
        view.pictures = pictures
        view.onPicture = picture
        view.onEnd = end
        let look = context.environment.look
        view.present(
            rows,
            renderer: TranscriptRenderer(
                readSize: look.readSize, family: look.family, lineSpacing: look.lineSpacing, padding: look.padding,
                wide: look.wide),
            animate: !fromStart && !context.environment.accessibilityReduceMotion && !context.environment.marksHoldStill
        )
    }
}
