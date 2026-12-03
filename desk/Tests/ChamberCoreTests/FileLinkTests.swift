import Foundation
import Testing

@testable import ChamberCore

// The cases of web/src/lib/files.test.ts, so both clients read a link alike.
@Suite struct LinksToFiles {
    @Test func findsFilePathsInLinksAndLeavesWebLinksAlone() {
        #expect(FileLink.path(of: "/Users/me/proj/notes.md") == "/Users/me/proj/notes.md")
        #expect(FileLink.path(of: "file:///Users/me/a%20b.png") == "/Users/me/a b.png")
        #expect(FileLink.path(of: "docs/plan.md#L12") == "docs/plan.md")
        #expect(FileLink.path(of: "src/app.go:42") == "src/app.go")
        #expect(FileLink.path(of: "src/app.go:42:7") == "src/app.go")
        #expect(FileLink.path(of: "./out.png") == "./out.png")
        for href in ["https://x.dev/a.md", "mailto:a@b", "#top", "//cdn/x.js", "", "javascript:alert(1)"] {
            #expect(FileLink.path(of: href) == nil, "\(href)")
        }
        #expect(FileLink.path(of: nil) == nil)
    }

    @Test func aSchemeIsToldFromAPathByItsLetters() {
        #expect(FileLink.path(of: "HTTPS://x.dev/a.md") == nil)
        #expect(FileLink.path(of: "x-custom+a.b:thing") == nil)
        // A colon after something that cannot be a scheme is part of a path.
        #expect(FileLink.path(of: "1st:note.md") == "1st:note.md")
        #expect(FileLink.path(of: "docs/a:b.md") == "docs/a:b.md")
        // More than a line and a column is not a place in a file.
        #expect(FileLink.path(of: "src/app.go:1:2:3") == "src/app.go:1")
        #expect(FileLink.path(of: "a%2Fb.md#x#y") == "a/b.md")
    }

    @Test func keepsTheLineALinkPointsAt() {
        #expect(FileLink.line(of: "docs/plan.md#L12") == 12)
        #expect(FileLink.line(of: "docs/plan.md#L12-L20") == 12)
        #expect(FileLink.line(of: "docs/plan.md#L12-20") == 12)
        #expect(FileLink.line(of: "src/app.go:42") == 42)
        #expect(FileLink.line(of: "src/app.go:42:7") == 42)
        #expect(FileLink.line(of: "file:///src/app.go#L3") == 3)
        #expect(FileLink.line(of: "src/app.go:42#intro") == 42)
        for href in ["src/app.go", "docs/plan.md#intro", "src/app.go#L0", "https://x.dev/a.go#L3", "src/app.go:0"] {
            #expect(FileLink.line(of: href) == nil, "\(href)")
        }
        #expect(FileLink.line(of: nil) == nil)
        // A number too long to be a line is none.
        #expect(FileLink.line(of: "a.go:99999999999999999999") == nil)
    }

    @Test func aLinkInsideAFileIsReadFromThatFilesFolder() {
        #expect(FileLink.rebase("other.md#L3", onto: "docs/plan.md") == "docs/other.md#L3")
        #expect(FileLink.rebase("../src/app.go:4", onto: "docs/plan.md") == "docs/../src/app.go:4")
        #expect(FileLink.rebase("b.md", onto: "/Users/me/proj/docs/plan.md") == "/Users/me/proj/docs/b.md")
        // A file at the top of the folder has nothing to add.
        #expect(FileLink.rebase("b.md", onto: "plan.md") == "b.md")
        // What says where it is, and what is no file, stays as written.
        for link in ["/abs/a.md", "file:///abs/a.md", "https://x.dev/a.md", "#top", "mailto:a@b.dev", ""] {
            #expect(FileLink.rebase(link, onto: "docs/plan.md") == link, "\(link)")
        }
    }

    @Test func rejectsMalformedEncodedPaths() {
        #expect(FileLink.path(of: "docs/%E0%A4.pdf") == nil)
        #expect(FileLink.path(of: "file://%zz") == nil)
    }

    @Test func picksHowToShowAFile() {
        #expect(FileLink.kind(of: "a/B.PNG") == .image)
        #expect(FileLink.kind(of: "x.webp") == .image)
        #expect(FileLink.kind(of: "README.md") == .markdown)
        #expect(FileLink.kind(of: "notes.txt") == .text)
        #expect(FileLink.kind(of: "main.go") == .text)
        #expect(FileLink.kind(of: "icon.svg") == .download)
        #expect(FileLink.kind(of: "report.pdf") == .download)
        #expect(FileLink.kind(of: "dist/app.tar.gz") == .download)
        #expect(FileLink.kind(of: "docs/intro.mdx") == .markdown)
    }

    @Test func previewsConfigFilesAndWebSources() {
        for path in [
            "Makefile", "src/Dockerfile", ".gitignore", ".env.example", "page.html", "a.scss", "App.vue",
            "schema.graphql", "tsconfig.jsonc", "LICENSE", "go.sum", "notes.weird", "bin/tool",
        ] {
            #expect(FileLink.kind(of: path) == .text, "\(path)")
        }
    }

    @Test func knowsTheLanguageOfCodeFiles() {
        #expect(FileLink.language(of: "main.go") == "go")
        #expect(FileLink.language(of: "x.tsx") == "tsx")
        #expect(FileLink.language(of: "notes.txt") == nil)
        #expect(FileLink.language(of: "build/Makefile") == "makefile")
        #expect(FileLink.language(of: "Dockerfile") == "dockerfile")
        #expect(FileLink.language(of: "index.html") == "html")
        #expect(FileLink.language(of: "a.scss") == "css")
        #expect(FileLink.language(of: "App.vue") == "html")
        #expect(FileLink.language(of: "q.gql") == "graphql")
        #expect(FileLink.language(of: "tsconfig.jsonc") == "jsonc")
        // Known by their whole name, or told to have none.
        #expect(FileLink.language(of: "go.sum") == nil)
        #expect(FileLink.language(of: ".editorconfig") == "ini")
        #expect(FileLink.language(of: ".env") == nil)
        #expect(FileLink.language(of: ".env.local") == nil)
        #expect(FileLink.language(of: "Sources/App.swift") == "swift")
    }

    @Test func spotsBinaryContentByANulByteNearTheStart() {
        #expect(FileLink.looksBinary(Data([104, 105, 0, 1])))
        #expect(!FileLink.looksBinary(Data("plain текст".utf8)))
        // Past the first 8000 bytes nobody looks.
        #expect(!FileLink.looksBinary(Data(repeating: 65, count: 8000) + Data([0])))
        #expect(FileLink.looksBinary(Data(repeating: 65, count: 7999) + Data([0])))
    }

    @Test func aPreviewIsTheHeadOfAFile() {
        #expect(FilePreview.read(Data("hello".utf8), size: nil) == .text("hello", truncated: false, size: 5))
        let big = Data(repeating: 120, count: FilePreview.limit + 10)
        #expect(
            FilePreview.read(big, size: big.count)
                == .text(String(repeating: "x", count: FilePreview.limit), truncated: true, size: big.count))
        // The server said how long the file is; only its head was read.
        #expect(
            FilePreview.read(Data(repeating: 120, count: FilePreview.limit), size: 9_000_000)
                == .text(String(repeating: "x", count: FilePreview.limit), truncated: true, size: 9_000_000))
        #expect(FilePreview.read(Data([0x7f, 0x45, 0, 0]), size: 4) == .binary)
        // A letter cut in half by the limit is not shown as rubbish.
        var cut = Data(repeating: 120, count: FilePreview.limit - 1)
        cut.append(contentsOf: Array("я".utf8))
        guard case .text(let text, let truncated, _) = FilePreview.read(cut, size: nil) else {
            Issue.record("not text")
            return
        }
        #expect(truncated)
        #expect(text.count == FilePreview.limit - 1)
        #expect(!text.contains("\u{FFFD}"))
    }
}
