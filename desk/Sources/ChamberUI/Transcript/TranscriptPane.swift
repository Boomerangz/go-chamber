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
        let session = sidebar.open
        VStack(spacing: 0) {
            if let session {
                SessionHeading(session: session, status: sidebar.status(of: session), settings: workspace.settings)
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
                    end: { inView in Task { @MainActor in workspace.reachedEnd(inView) } })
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

/// Which session this is and what it is doing.
private struct SessionHeading: View {
    let session: SessionSnapshot
    let status: ShownStatus
    let settings: SettingsModel?

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text(SessionList.title(of: session))
                .font(Theme.sans(Theme.Size.body, .semibold))
                .foregroundStyle(Theme.ink)
                .lineLimit(1)
            HStack(spacing: 6) {
                StateMark(status: status)
                Text(status.word).font(Theme.sans(Theme.Size.meta)).foregroundStyle(Theme.ink2)
            }
            .fixedSize()
            Spacer(minLength: 12)
            if let settings {
                SettingsPickers(settings: settings)
            }
            // The folder gives way first: whole, then by its name alone,
            // then not at all. The sidebar says it too.
            ViewThatFits(in: .horizontal) {
                folder(session.cwd)
                folder((session.cwd as NSString).lastPathComponent + "/")
                Color.clear.frame(width: 0, height: 0)
            }
            .layoutPriority(-1)
        }
        .padding(.horizontal, 20)
        .frame(height: 40)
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

    func makeNSView(context: Context) -> TranscriptDocumentView {
        let view = TranscriptDocumentView(frame: .zero)
        view.keepsToEnd = !fromStart
        // What is read from its start is a file.
        context.coordinator.hold(view.textView, in: context.environment.findTargets, asFile: fromStart)
        return view
    }

    static func dismantleNSView(_ view: TranscriptDocumentView, coordinator: FindHold) {
        coordinator.letGo()
    }

    func updateNSView(_ view: TranscriptDocumentView, context: Context) {
        view.onToggle = toggle
        view.onNearTop = nearTop
        view.onLink = link
        view.pictures = pictures
        view.onPicture = picture
        view.onEnd = end
        view.show(rows)
    }
}
