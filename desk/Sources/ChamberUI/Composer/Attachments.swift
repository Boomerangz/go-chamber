import AppKit
import ChamberCore
import ChamberVM
import SwiftUI
import UniformTypeIdentifiers

/// Reads what the owner pasted, dropped or picked into files for the
/// composer.
enum PickedFiles {
    /// The kinds of picture the server takes as they are.
    static let taken: [UTType] = [.png, .jpeg, .gif, .webP]
    /// What a pasteboard may carry that the composer takes.
    static let carried: [NSPasteboard.PasteboardType] = [.fileURL, .png, .tiff]

    /// Whether a pasteboard carries files or a picture.
    static func has(_ pasteboard: NSPasteboard) -> Bool {
        pasteboard.availableType(from: carried) != nil
    }

    /// The files of a pasteboard, or the picture it carries by itself (a
    /// screenshot, a picture copied out of a page).
    static func read(_ pasteboard: NSPasteboard) -> [PickedFile] {
        // Files first: a copied file also carries its icon as a picture.
        let files = pasteboard.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true])
        if let urls = files as? [URL], !urls.isEmpty { return urls.map(read) }
        if let png = pasteboard.data(forType: .png) {
            return [PickedFile(name: "pasted image", data: png, isImage: true)]
        }
        if let tiff = pasteboard.data(forType: .tiff), let png = png(of: tiff) {
            return [PickedFile(name: "pasted image", data: png, isImage: true)]
        }
        return []
    }

    /// A file by its place on disk. A picture of a kind the server does
    /// not take goes as a PNG; what cannot be read goes as it is, and the
    /// server says why it is not taken.
    static func read(_ url: URL) -> PickedFile {
        let name = url.lastPathComponent
        guard let kind = UTType(filenameExtension: url.pathExtension), kind.conforms(to: .image) else {
            return PickedFile(name: name, data: Data(), isImage: false)
        }
        let data = (try? Data(contentsOf: url)) ?? Data()
        if taken.contains(where: { kind.conforms(to: $0) }) {
            return PickedFile(name: name, data: data, isImage: true)
        }
        return PickedFile(name: name, data: png(of: data) ?? data, isImage: true)
    }

    static func png(of image: Data) -> Data? {
        NSBitmapImageRep(data: image)?.representation(using: .png, properties: [:])
    }

    /// Asks the owner for pictures on this Mac.
    @MainActor
    static func ask(_ take: @escaping @MainActor ([PickedFile]) -> Void) {
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = true
        panel.canChooseDirectories = false
        panel.allowedContentTypes = [.image]
        panel.prompt = "Attach"
        panel.begin { answer in
            guard answer == .OK else { return }
            let urls = panel.urls
            MainActor.assumeIsolated { take(urls.map(read)) }
        }
    }
}

/// The pictures of the message being written, in the composer's tray: the
/// ones the server has, the ones on their way, and what was not taken.
struct AttachmentStrip: View {
    let composer: ComposerModel

    var body: some View {
        let held = composer.attachments
        VStack(alignment: .leading, spacing: 6) {
            if !held.pictures.isEmpty || !held.pending.isEmpty {
                Flow(spacing: 8) {
                    ForEach(held.pictures) { picture in
                        Thumbnail(data: composer.thumbnail(of: picture.key), name: picture.name)
                            .overlay(alignment: .topTrailing) {
                                Button {
                                    composer.remove(picture.id)
                                } label: {
                                    Image(systemName: "xmark").font(.system(size: 8, weight: .bold))
                                        .foregroundStyle(Theme.ink)
                                        .frame(width: 16, height: 16)
                                        .background(Theme.paper)
                                        .overlay(Rectangle().strokeBorder(Theme.ruleStrong, lineWidth: 1))
                                        .contentShape(Rectangle())
                                }
                                .buttonStyle(.plain)
                                .offset(x: 5, y: -5)
                                .help("Remove \(picture.name)")
                                .accessibilityLabel("Remove \(picture.name)")
                            }
                    }
                    ForEach(held.pending) { upload in
                        Thumbnail(data: composer.thumbnail(of: upload.key), name: upload.name, unsettled: true)
                            .overlay { BusyRing() }
                            .help("Uploading \(upload.name)")
                            .accessibilityLabel("Uploading \(upload.name)")
                    }
                }
            }
            ForEach(held.failed) { failure in
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text(failure.line)
                        .font(Theme.sans(Theme.Size.meta))
                        .foregroundStyle(failure.retriable ? Theme.bad : Theme.ink2)
                        .fixedSize(horizontal: false, vertical: true)
                    if failure.retriable {
                        Button("Retry") { composer.retry(failure.key) }
                            .buttonStyle(QuietLink())
                            .accessibilityLabel("Retry \(failure.name)")
                    }
                    Button {
                        composer.dismiss(failure.key)
                    } label: {
                        Image(systemName: "xmark").font(.system(size: 9, weight: .semibold))
                    }
                    .buttonStyle(QuietLink())
                    .accessibilityLabel("Dismiss \(failure.name)")
                }
            }
        }
    }
}

/// A picture small: cut to a square, framed by a rule. One still on its
/// way is paler behind a dashed frame.
private struct Thumbnail: View {
    static let side: CGFloat = 48

    let data: Data?
    let name: String
    var unsettled = false

    var body: some View {
        Group {
            if let image = data.flatMap(NSImage.init(data:)) {
                Image(nsImage: image).resizable().aspectRatio(contentMode: .fill)
            } else {
                Theme.paper3
            }
        }
        .frame(width: Self.side, height: Self.side)
        .clipShape(RoundedRectangle(cornerRadius: Theme.corner))
        .opacity(unsettled ? 0.45 : 1)
        .overlay(
            RoundedRectangle(cornerRadius: Theme.corner)
                .strokeBorder(
                    unsettled ? Theme.ink3 : Theme.ruleStrong,
                    style: StrokeStyle(lineWidth: 1, dash: unsettled ? [3, 2] : []))
        )
        .accessibilityLabel(name)
    }
}
