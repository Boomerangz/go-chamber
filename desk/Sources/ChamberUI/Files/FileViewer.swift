import AppKit
import ChamberCore
import ChamberVM
import SwiftUI

/// How the open session and a file share the pane.
@MainActor
enum FilePlace {
    /// What the transcript keeps for itself when a file stands beside it:
    /// its column and the space at both sides.
    static let transcript = TranscriptDocumentView.column + 2 * TranscriptDocumentView.side
    /// The least a file is worth showing in; with less left over, it
    /// covers the transcript until it is closed.
    static let least: CGFloat = 480
}

/// A file an agent mentioned: its name, and what can be shown of it.
struct FileViewer: View {
    let model: FileViewerModel
    /// The file lies over the transcript: Escape puts it away.
    var covers = false
    /// A link in the file was pressed.
    var follow: (String) -> Void = { _ in }
    let close: () -> Void
    @Environment(\.marksHoldStill) private var still
    @State private var copied = false

    var body: some View {
        VStack(spacing: 0) {
            heading
            Hairline()
            if let note = model.note {
                Text(note)
                    .font(Theme.sans(Theme.Size.meta))
                    .foregroundStyle(Theme.ink3)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 20)
                    .padding(.vertical, 6)
                Hairline()
            }
            content.frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .background(Theme.paper)
    }

    private var heading: some View {
        HStack(spacing: 14) {
            Text(model.title)
                .font(Theme.mono())
                .foregroundStyle(Theme.ink)
                .lineLimit(1)
                // The name of a file is at the end of its path.
                .truncationMode(.head)
                .help(model.title)
            Spacer(minLength: 12)
            // A picture sent with a message is in no folder.
            if !model.attached {
                Button(copied ? "Copied" : "Copy path") {
                    NSPasteboard.general.clearContents()
                    NSPasteboard.general.setString(model.label, forType: .string)
                    copied = true
                    Task {
                        try? await Task.sleep(for: .seconds(1.5))
                        copied = false
                    }
                }
                .buttonStyle(QuietLink())
                .fixedSize()
            }
            closeButton
        }
        .padding(.horizontal, 20)
        .frame(height: 40)
    }

    @ViewBuilder private var closeButton: some View {
        let button = Button("Close", action: close).buttonStyle(QuietLink()).fixedSize()
        if covers {
            button.keyboardShortcut(.cancelAction)
        } else {
            button
        }
    }

    @ViewBuilder private var content: some View {
        switch model.phase {
        case .loading:
            LoadingLine(text: "loading the file…")
        case .failed(let why):
            VStack(alignment: .leading, spacing: 8) {
                said("Couldn't show this file: \(why)", bad: true)
                Button("Retry") { Task { await model.load() } }
                    .buttonStyle(ChamberButton(.plain, small: true))
            }
            .padding(.horizontal, 20)
        case .binary:
            said("This file is not text: there is nothing of it to show here.").padding(.horizontal, 20)
        case .image(let bytes):
            if let image = NSImage(data: bytes) {
                Picture(image: image)
            } else {
                said("This picture cannot be read.", bad: true).padding(.horizontal, 20)
            }
        case .text(let text, _, _):
            if text.isEmpty {
                said("This file is empty.").padding(.horizontal, 20)
            } else if model.kind == .markdown {
                TranscriptDocument(
                    rows: [TranscriptRow(id: "file", content: .plan(text: text))], fromStart: true, link: follow
                )
                .sharp()
            } else {
                CodeSheet(text: text, line: model.line, language: model.language, takesFocus: !still).sharp()
            }
        }
    }

    private func said(_ words: String, bad: Bool = false) -> some View {
        Text(words)
            .font(Theme.sans(Theme.Size.small))
            .foregroundStyle(bad ? Theme.bad : Theme.ink3)
            .fixedSize(horizontal: false, vertical: true)
            .textSelection(.enabled)
    }
}

/// A picture at its own size, or as large as the pane allows.
private struct Picture: View {
    let image: NSImage

    var body: some View {
        GeometryReader { room in
            let fits = image.size.width <= room.size.width - 40 && image.size.height <= room.size.height - 40
            Group {
                if fits {
                    Image(nsImage: image)
                } else {
                    Image(nsImage: image).resizable().scaledToFit().padding(20)
                }
            }
            .frame(width: room.size.width, height: room.size.height)
        }
        .accessibilityLabel("picture")
    }
}

extension WorkspaceModel {
    /// Follows a link the owner pressed: a file is shown in the window, a
    /// web address is the system's to open.
    func go(_ link: String) {
        if let address = follow(link) { NSWorkspace.shared.open(address) }
    }
}
