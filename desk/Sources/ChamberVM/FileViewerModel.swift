import ChamberCore
import ChamberWire
import Foundation
import Observation

/// Where the files of a session's folder are read from.
public protocol FileSource: Sendable {
    /// The first bytes of a file, limit of them at most, and how long the
    /// whole file is. A path is taken from the session's folder.
    func file(_ path: String, in session: SessionID, upTo limit: Int) async throws -> FileHead
}

/// Why a file could not be read, in words the window can show.
public struct FileUnavailable: Error, Equatable, Sendable, CustomStringConvertible {
    public var reason: String

    public init(reason: String) {
        self.reason = reason
    }

    public var description: String { reason }
}

/// A window that reads no files.
public struct NoFiles: FileSource {
    public init() {}

    public func file(_ path: String, in session: SessionID, upTo limit: Int) async throws -> FileHead {
        throw FileUnavailable(reason: "this window reads no files")
    }
}

/// A file an agent mentioned, looked at beside the transcript.
@MainActor @Observable
public final class FileViewerModel: Identifiable {
    public enum Phase: Equatable, Sendable {
        case loading
        /// size is the whole file's; truncated says the text is only its head.
        case text(String, truncated: Bool, size: Int)
        case image(Data)
        /// Not text: nothing of it is shown.
        case binary
        case failed(String)
    }

    /// A picture is shown whole or not at all.
    public static let pictureLimit = 16 * 1024 * 1024

    public let session: SessionID
    /// The path as the link gave it: the server takes it from the folder.
    public let path: String
    /// The line the link points at.
    public let line: Int?
    /// The path as the owner reads it: from the session's folder.
    public let label: String
    public let kind: FileKind
    /// The language the file is written in, for colouring it.
    public let language: String?
    /// A picture the owner sent, not a file of the folder: it has no path.
    public let attached: Bool
    public private(set) var phase: Phase = .loading

    @ObservationIgnored private let files: any FileSource

    /// nil for a link that is not to a file.
    public init?(link: String, session: SessionID, folder: String?, files: any FileSource) {
        guard let path = FileLink.path(of: link) else { return nil }
        self.session = session
        self.path = path
        line = FileLink.line(of: link)
        label = ToolText.relative(path, to: folder)
        kind = FileLink.kind(of: path)
        language = FileLink.language(of: path)
        attached = false
        self.files = files
    }

    /// A picture sent with a message, by the name the server keeps it under.
    public init(picture: String, session: SessionID, pictures: any PictureSource) {
        self.session = session
        path = picture
        line = nil
        label = "attached image"
        kind = .image
        language = nil
        attached = true
        files = SentPictures(pictures: pictures)
    }

    /// The file and the place in it: "src/app.go:42".
    public var title: String {
        line.map { "\(label):\($0)" } ?? label
    }

    /// Says that only the head of a long file is shown.
    public var note: String? {
        guard case .text(_, truncated: true, let size) = phase else { return nil }
        return "Showing the first \(ToolText.size(FilePreview.limit)) of \(ToolText.size(size))."
    }

    /// A link written in this file, as a link from the session's folder.
    public func link(_ href: String) -> String {
        FileLink.rebase(href, onto: path)
    }

    /// Reads the file, anew when asked again.
    public func load() async {
        phase = .loading
        guard kind != .download else {
            phase = .binary
            return
        }
        do {
            let limit = kind == .image ? Self.pictureLimit : FilePreview.limit
            phase = shown(try await files.file(path, in: session, upTo: limit))
        } catch {
            phase = .failed("\(error)")
        }
    }

    private func shown(_ head: FileHead) -> Phase {
        if kind == .image {
            guard max(head.bytes.count, head.size ?? 0) <= Self.pictureLimit else {
                return .failed("the picture is too large to show here")
            }
            return .image(head.bytes)
        }
        switch FilePreview.read(head.bytes, size: head.size) {
        case .text(let text, let truncated, let size): return .text(text, truncated: truncated, size: size)
        case .binary: return .binary
        }
    }
}
