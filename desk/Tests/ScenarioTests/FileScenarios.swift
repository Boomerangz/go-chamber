import ChamberClient
import ChamberCore
import ChamberVM
import ChamberWire
import Foundation
import Testing

// Files an agent mentions, against a real server: a link opens the file
// from the session's folder, and only from there.

/// The smallest picture there is: one transparent pixel.
private let pixel = Data(
    base64Encoded:
        "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="
)!

@MainActor @Test func aLinkToAFileOpensItFromTheSessionsFolder() async throws {
    try await withServer { server in
        let folder = try server.folder("alpha")
        let root = URL(filePath: folder)
        try FileManager.default.createDirectory(at: root.appending(path: "src"), withIntermediateDirectories: true)
        let code = (1...30).map { "line \($0)" }.joined(separator: "\n")
        try Data(code.utf8).write(to: root.appending(path: "src/app.go"))
        try Data("# План\n\nтекст".utf8).write(to: root.appending(path: "plan.md"))
        try Data(repeating: 120, count: FilePreview.limit + 4096).write(to: root.appending(path: "big.log"))
        try Data([0x7f, 0x45, 0, 0, 1, 2]).write(to: root.appending(path: "tool"))
        try Data().write(to: root.appending(path: "empty.txt"))
        try pixel.write(to: root.appending(path: "shot.png"))

        let client = APIClient(address: server.address)
        let session = try await client.createSession(agent: .claude, cwd: folder)
        @MainActor func shown(_ href: String) async throws -> FileViewerModel {
            let viewer = try #require(FileViewerModel(link: href, session: session.id, folder: folder, files: client))
            await viewer.load()
            return viewer
        }

        // A path from the folder, with the line the link points at.
        var viewer = try await shown("src/app.go:12")
        #expect(viewer.label == "src/app.go")
        #expect(viewer.line == 12)
        #expect(viewer.phase == .text(code, truncated: false, size: code.utf8.count))

        // A whole path into the folder is the same file.
        viewer = try await shown(folder + "/plan.md")
        #expect(viewer.label == "plan.md")
        #expect(viewer.kind == .markdown)
        #expect(viewer.phase == .text("# План\n\nтекст", truncated: false, size: 22))

        // Of a long file the head is read, and its whole length is known.
        viewer = try await shown("big.log")
        #expect(
            viewer.phase
                == .text(
                    String(repeating: "x", count: FilePreview.limit), truncated: true,
                    size: FilePreview.limit + 4096))

        viewer = try await shown("tool")
        #expect(viewer.phase == .binary)

        viewer = try await shown("empty.txt")
        #expect(viewer.phase == .text("", truncated: false, size: 0))

        viewer = try await shown("shot.png")
        #expect(viewer.phase == .image(pixel))

        // Outside the folder the server gives nothing, and says so.
        viewer = try await shown("/etc/hosts")
        #expect(viewer.phase == .failed("this file is outside the session's folder"))
        viewer = try await shown("../../data/token")
        #expect(viewer.phase == .failed("this file is outside the session's folder"))

        viewer = try await shown("gone.txt")
        #expect(viewer.phase == .failed("there is no such file"))
    }
}

/// A file read from the server is coloured in the language its name gives,
/// and a file in no language is left as it is.
@MainActor @Test func aSourceFileFromTheServerIsColouredByItsLanguage() async throws {
    try await withServer { server in
        let folder = try server.folder("alpha")
        let root = URL(filePath: folder)
        try Data("// Run starts it.\r\nfunc Run() error { return nil }\n".utf8).write(
            to: root.appending(path: "run.go"))
        try Data("func Run() error".utf8).write(to: root.appending(path: "notes.txt"))

        let client = APIClient(address: server.address)
        let session = try await client.createSession(agent: .claude, cwd: folder)
        @MainActor func read(_ href: String) async throws -> (text: String, language: String?) {
            let viewer = try #require(FileViewerModel(link: href, session: session.id, folder: folder, files: client))
            await viewer.load()
            guard case .text(let text, _, _) = viewer.phase else {
                Issue.record("\(href): \(viewer.phase)")
                return ("", nil)
            }
            return (text, viewer.language)
        }

        let source = try await read("run.go")
        let language = try #require(source.language)
        let spans = try #require(CodePaint.spans(of: source.text, in: language))
        #expect(spans.map(\.tone) == [.comment, .keyword, .entity, .keyword, .keyword, .constant])

        let notes = try await read("notes.txt")
        #expect(notes.text == "func Run() error")
        #expect(notes.language == nil)
    }
}
