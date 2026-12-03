import ChamberCore
import ChamberWire
import Foundation
import Observation

/// Where the pictures sent with messages are read from.
public protocol PictureSource: Sendable {
    /// A picture of a session's message, whole, by the name the server
    /// keeps it under.
    func picture(_ id: String, of session: SessionID) async throws -> Data
}

/// A window that shows no pictures.
public struct NoPictures: PictureSource {
    public init() {}

    public func picture(_ id: String, of session: SessionID) async throws -> Data {
        throw FileUnavailable(reason: "this window shows no pictures")
    }
}

/// A sent picture read as a file is: for looking at it whole.
struct SentPictures: FileSource {
    let pictures: any PictureSource

    func file(_ path: String, in session: SessionID, upTo limit: Int) async throws -> FileHead {
        let bytes = try await pictures.picture(path, of: session)
        return FileHead(bytes: bytes, size: bytes.count)
    }
}

/// The pictures of the owner's messages as the transcript shows them:
/// small. They are fetched one at a time, and only the small picture is
/// kept: what was sent may be megabytes.
@MainActor @Observable
public final class PictureShelf {
    /// How far each picture asked for got.
    public private(set) var states: [String: PictureState] = [:]

    @ObservationIgnored private var thumbs: [String: Data] = [:]
    @ObservationIgnored private var queue: [(id: String, session: SessionID)] = []
    @ObservationIgnored private var working = false
    @ObservationIgnored private let source: any PictureSource
    @ObservationIgnored private let shrink: @Sendable (Data) -> Data?

    /// shrink makes the small picture of a whole one, or nothing of what
    /// is no picture.
    public init(source: any PictureSource, shrink: @escaping @Sendable (Data) -> Data? = { $0 }) {
        self.source = source
        self.shrink = shrink
    }

    /// Asks for the pictures of a session that were not asked for yet.
    public func want(_ ids: [String], of session: SessionID) {
        let fresh = ids.filter { states[$0] == nil }
        guard !fresh.isEmpty else { return }
        for id in fresh {
            states[id] = .waiting
            queue.append((id, session))
        }
        guard !working else { return }
        working = true
        Task { await work() }
    }

    /// The small picture, once it is here.
    public func thumb(_ id: String) -> Data? {
        thumbs[id]
    }

    /// Forgets the pictures that did not come: the next time they are
    /// wanted, they are asked for anew.
    public func tryAgain() {
        states = states.filter { $0.value != .failed }
    }

    private func work() async {
        // The end of a talk is what is read: its pictures come first.
        while let next = queue.popLast() {
            if let small = await Self.fetch(next.id, of: next.session, from: source, shrink) {
                thumbs[next.id] = small
                states[next.id] = .ready
            } else {
                states[next.id] = .failed
            }
        }
        working = false
    }

    /// Off the main actor: a large picture takes a while to make small.
    private nonisolated static func fetch(
        _ id: String, of session: SessionID, from source: any PictureSource,
        _ shrink: @escaping @Sendable (Data) -> Data?
    ) async -> Data? {
        guard let whole = try? await source.picture(id, of: session) else { return nil }
        return await Task.detached { shrink(whole) }.value
    }
}
