import ChamberCore
import ChamberWire
import Foundation
import Testing

@testable import ChamberVM

/// A server's files, answered by the test.
@MainActor
final class ScriptedFiles: FileSource {
    struct Call: Equatable {
        var path: String
        var session: SessionID
        var limit: Int
    }

    struct Refusal: Error, CustomStringConvertible {
        var description: String
    }

    private(set) var calls: [Call] = []
    private var waits: [CheckedContinuation<FileHead, any Error>] = []

    func file(_ path: String, in session: SessionID, upTo limit: Int) async throws -> FileHead {
        calls.append(Call(path: path, session: session, limit: limit))
        return try await withCheckedThrowingContinuation { waits.append($0) }
    }

    func give(_ text: String, size: Int? = nil) {
        waits.removeFirst().resume(returning: FileHead(bytes: Data(text.utf8), size: size))
    }

    func give(_ bytes: Data) {
        waits.removeFirst().resume(returning: FileHead(bytes: bytes, size: bytes.count))
    }

    func refuse(_ error: any Error) {
        waits.removeFirst().resume(throwing: error)
    }
}

@MainActor @Suite struct LookingAtAFile {
    let files = ScriptedFiles()

    private func viewer(_ link: String, folder: String? = "/Users/me/proj") throws -> FileViewerModel {
        try #require(FileViewerModel(link: link, session: "s1", folder: folder, files: files))
    }

    private func loading(_ viewer: FileViewerModel) async throws -> Task<Void, Never> {
        let asked = files.calls.count
        let task = Task { await viewer.load() }
        try await eventually("the file is asked for") { files.calls.count == asked + 1 }
        return task
    }

    @Test func aWebLinkIsNotAFile() {
        #expect(FileViewerModel(link: "https://x.dev/a.md", session: "s1", folder: nil, files: files) == nil)
        #expect(FileViewerModel(link: "#top", session: "s1", folder: nil, files: files) == nil)
    }

    @Test func aFileIsNamedFromTheSessionsFolder() throws {
        #expect(try viewer("/Users/me/proj/docs/plan.md#L7").label == "docs/plan.md")
        #expect(try viewer("src/app.go:42").label == "src/app.go")
        #expect(try viewer("/etc/hosts").label == "/etc/hosts")
        #expect(try viewer("/Users/me/proj/a.go", folder: nil).label == "/Users/me/proj/a.go")
        let shown = try viewer("src/app.go:42")
        #expect(shown.path == "src/app.go")
        #expect(shown.line == 42)
        #expect(shown.kind == .text)
        #expect(shown.language == "go")
        #expect(shown.title == "src/app.go:42")
        #expect(try viewer("README.md").title == "README.md")
    }

    @Test func theHeadOfATextFileIsRead() async throws {
        let viewer = try viewer("src/app.go")
        #expect(viewer.phase == .loading)
        let load = try await loading(viewer)
        #expect(files.calls == [.init(path: "src/app.go", session: "s1", limit: FilePreview.limit)])
        #expect(viewer.phase == .loading)
        files.give("package main\n", size: 9000)
        await load.value
        #expect(viewer.phase == .text("package main\n", truncated: false, size: 9000))
    }

    @Test func aLongFileSaysHowMuchOfItIsShown() async throws {
        let viewer = try viewer("logs/big.log")
        #expect(viewer.note == nil)
        var load = try await loading(viewer)
        files.give("only the head", size: 9_000_000)
        await load.value
        #expect(viewer.phase == .text("only the head", truncated: true, size: 9_000_000))
        #expect(viewer.note == "Showing the first 512 KB of 8.6 MB.")
        // A file read whole needs no note.
        load = try await loading(viewer)
        files.give("all of it")
        await load.value
        #expect(viewer.note == nil)
    }

    @Test func aLinkInTheFileIsFollowedFromItsFolder() throws {
        #expect(try viewer("docs/plan.md").link("other.md#L3") == "docs/other.md#L3")
        #expect(try viewer("docs/plan.md").link("https://x.dev") == "https://x.dev")
    }

    @Test func whatIsNotTextIsSaidToBeBinary() async throws {
        let viewer = try viewer("bin/tool")
        let load = try await loading(viewer)
        files.give(Data([1, 0, 2]))
        await load.value
        #expect(viewer.phase == .binary)
    }

    @Test func aFileKnownToBeBinaryIsNotAskedFor() async throws {
        let viewer = try viewer("dist/app.zip")
        await viewer.load()
        #expect(viewer.phase == .binary)
        #expect(files.calls.isEmpty)
    }

    @Test func aPictureIsReadWhole() async throws {
        let viewer = try viewer("out/shot.png")
        let load = try await loading(viewer)
        #expect(files.calls.last?.limit == FileViewerModel.pictureLimit)
        files.give(Data([137, 80, 78, 71, 0, 1]))
        await load.value
        #expect(viewer.phase == .image(Data([137, 80, 78, 71, 0, 1])))
    }

    @Test func aPictureTooLargeIsNotShownInPart() async throws {
        let viewer = try viewer("out/huge.png")
        let load = try await loading(viewer)
        files.waitsGive(count: FileViewerModel.pictureLimit + 1)
        await load.value
        #expect(viewer.phase == .failed("the picture is too large to show here"))
    }

    @Test func aRefusalIsSaidInItsOwnWords() async throws {
        let viewer = try viewer("gone.txt")
        var load = try await loading(viewer)
        files.refuse(FileUnavailable(reason: "there is no such file"))
        await load.value
        #expect(viewer.phase == .failed("there is no such file"))
        // Asked again, it may be there.
        load = try await loading(viewer)
        #expect(viewer.phase == .loading)
        files.refuse(ScriptedFiles.Refusal(description: "disk on fire"))
        await load.value
        #expect(viewer.phase == .failed("disk on fire"))
        load = try await loading(viewer)
        files.give("here now")
        await load.value
        #expect(viewer.phase == .text("here now", truncated: false, size: 8))
    }
}

extension ScriptedFiles {
    /// Answers with that many bytes of a picture.
    func waitsGive(count: Int) {
        give(Data(repeating: 7, count: count))
    }
}

private func listed(_ id: String, in folder: String) -> SessionSnapshot {
    SessionSnapshot(id: SessionID(id), agent: .claude, cwd: folder, status: .idle)
}

@MainActor @Suite struct FollowingLinksInTheWorkspace {
    @Test func aLinkToAFileOpensItBesideTheTranscript() async throws {
        let room = try await Room.online(listed: [listed("s1", in: "/Users/me/proj")])
        defer { room.stop() }
        try await room.open("s1", with: [])
        #expect(room.model.viewer == nil)

        #expect(room.model.follow("/Users/me/proj/src/app.go#L3") == nil)
        let viewer = try #require(room.model.viewer)
        #expect(viewer.label == "src/app.go")
        #expect(viewer.line == 3)
        try await eventually("the file is asked for") { room.files.calls.count == 1 }
        #expect(room.files.calls[0].session == "s1")
        room.files.give("package main")
        try await eventually("the file is shown") { viewer.phase == .text("package main", truncated: false, size: 12) }

        room.model.closeViewer()
        #expect(room.model.viewer == nil)
    }

    @Test func aWebLinkIsTheSystemsToOpen() async throws {
        let room = try await Room.online(listed: [listed("s1", in: "/Users/me/proj")])
        defer { room.stop() }
        try await room.open("s1", with: [])
        #expect(room.model.follow("https://x.dev/a.md#L3") == URL(string: "https://x.dev/a.md#L3"))
        #expect(room.model.follow("mailto:a@b.dev") == URL(string: "mailto:a@b.dev"))
        #expect(room.model.viewer == nil)
        // What an agent wrote does not get to start other programs.
        #expect(room.model.follow("x-apple.systempreferences:com.apple.preference") == nil)
        #expect(room.model.follow("javascript:alert(1)") == nil)
        #expect(room.model.follow("#top") == nil)
        #expect(room.model.viewer == nil)
        #expect(room.files.calls.isEmpty)
    }

    @Test func theFileIsPutAwayWithItsSession() async throws {
        let room = try await Room.online(listed: [
            listed("s1", in: "/a"), listed("s2", in: "/b"),
        ])
        defer { room.stop() }
        try await room.open("s1", with: [])
        _ = room.model.follow("notes.txt")
        #expect(room.model.viewer != nil)
        try await room.open("s2", with: [])
        #expect(room.model.viewer == nil)
        // With nothing open there is nowhere to look for a file.
        room.model.close()
        #expect(room.model.follow("notes.txt") == nil)
        #expect(room.model.viewer == nil)
    }
}
