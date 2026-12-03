import Foundation

/// How a file an agent mentions is shown.
public enum FileKind: Equatable, Sendable {
    case image, markdown, text
    /// Never worth reading as text: handed to the system instead.
    case download
}

/// Links to files in what an agent says: `[plan](/Users/me/proj/plan.md)`,
/// `[app.go:42](src/app.go#L42)`. The server serves only files inside the
/// session's folder; here a link is only told from a web link and read.
/// The rules are those of the web client (web/src/lib/files.ts).
public enum FileLink {
    /// The file a link points at, or nil for a web link.
    public static func path(of href: String?) -> String? {
        guard var path = href, !path.isEmpty else { return nil }
        if path.hasPrefix("file://") {
            // What follows the host; a query is not part of the path.
            let rest = path.dropFirst("file://".count)
            guard let slash = rest.firstIndex(of: "/") else { return nil }
            path = String(rest[slash...].prefix { $0 != "?" })
        } else if path.hasPrefix("//") || path.hasPrefix("#") || hasScheme(path) {
            return nil
        }
        if let anchor = path.firstIndex(of: "#") { path = String(path[..<anchor]) }
        path = withoutPlace(path)
        guard let decoded = path.removingPercentEncoding, !decoded.isEmpty else { return nil }
        return decoded
    }

    /// The line a file link points at (`#L42` or `:42`), if any.
    public static func line(of href: String?) -> Int? {
        guard let href, path(of: href) != nil else { return nil }
        let line: Int?
        if let anchored = anchoredLine(href) {
            line = anchored
        } else {
            let plain = href.firstIndex(of: "#").map { String(href[..<$0]) } ?? href
            line = places(plain).first
        }
        guard let line, line > 0 else { return nil }
        return line
    }

    /// A link written inside a file, as a link from the session's folder: a
    /// path that does not say where it starts is taken from the file's own
    /// folder. Anything else stays as written.
    public static func rebase(_ href: String, onto file: String) -> String {
        guard path(of: href) != nil, !href.hasPrefix("/"), !href.hasPrefix("file://"),
            let slash = file.lastIndex(of: "/")
        else { return href }
        return file[...slash] + href
    }

    /// Anything not known to be binary is previewed as text; the content is
    /// still checked when it is read.
    public static func kind(of path: String) -> FileKind {
        let ext = fileExtension(path)
        if images.contains(ext) { return .image }
        if markdown.contains(ext) { return .markdown }
        if binary.contains(ext) { return .download }
        return .text
    }

    /// The language a file is written in, for colouring it.
    public static func language(of path: String) -> String? {
        let name = fileName(path)
        if let known = names[name] { return known }
        if name == ".env" || name.hasPrefix(".env.") { return nil }
        return languages[fileExtension(path)]
    }

    /// Git's test: a NUL byte in the first 8000 bytes.
    public static func looksBinary(_ bytes: Data) -> Bool {
        bytes.prefix(8000).contains(0)
    }

    // MARK: - Reading a link

    /// `^[a-z][a-z0-9+.-]*:`, letters of either case.
    private static func hasScheme(_ text: String) -> Bool {
        guard let first = text.unicodeScalars.first, isLetter(first) else { return false }
        for scalar in text.unicodeScalars.dropFirst() {
            if scalar == ":" { return true }
            guard isLetter(scalar) || isDigit(scalar) || scalar == "+" || scalar == "." || scalar == "-" else {
                return false
            }
        }
        return false
    }

    private static func isLetter(_ scalar: Unicode.Scalar) -> Bool {
        ("a"..."z").contains(scalar) || ("A"..."Z").contains(scalar)
    }

    private static func isDigit(_ scalar: Unicode.Scalar) -> Bool {
        ("0"..."9").contains(scalar)
    }

    /// The numbers of a `:line` or `:line:column` at the end of the text,
    /// and where they start. A third number before them is part of the name.
    private static func place(in text: String) -> (start: String.Index, numbers: [Int?])? {
        var numbers: [Int?] = []
        var end = text.endIndex
        while numbers.count < 2 {
            var start = end
            while start > text.startIndex, isNumber(text[text.index(before: start)..<start]) {
                start = text.index(before: start)
            }
            guard start < end, start > text.startIndex, text[text.index(before: start)] == ":" else { break }
            numbers.insert(Int(text[start..<end]), at: 0)
            end = text.index(before: start)
        }
        return numbers.isEmpty ? nil : (end, numbers)
    }

    private static func withoutPlace(_ text: String) -> String {
        place(in: text).map { String(text[..<$0.start]) } ?? text
    }

    /// The line first, then the column; a number too long to be one is left out.
    private static func places(_ text: String) -> [Int] {
        guard let place = place(in: text), let line = place.numbers[0] else { return [] }
        return [line]
    }

    /// `#L12`, `#L12-L20`, `#L12-20` at the end of the link.
    private static func anchoredLine(_ href: String) -> Int? {
        guard let mark = href.range(of: "#L", options: .backwards) else { return nil }
        let said = href[mark.upperBound...]
        let parts = said.split(separator: "-", maxSplits: 1, omittingEmptySubsequences: false)
        guard let first = parts.first, isNumber(first) else { return nil }
        if parts.count == 2 {
            let second = parts[1].hasPrefix("L") ? parts[1].dropFirst() : parts[1]
            guard isNumber(second) else { return nil }
        }
        return Int(first) ?? 0
    }

    private static func isNumber(_ text: Substring) -> Bool {
        !text.isEmpty && text.unicodeScalars.allSatisfy(isDigit)
    }

    // MARK: - Reading a name

    private static func fileName(_ path: String) -> String {
        (path.split(separator: "/", omittingEmptySubsequences: false).last.map(String.init) ?? "").lowercased()
    }

    private static func fileExtension(_ path: String) -> String {
        let name = fileName(path)
        guard let dot = name.lastIndex(of: "."), name.index(after: dot) < name.endIndex else { return "" }
        return String(name[name.index(after: dot)...])
    }

    private static let images: Set<String> = ["png", "jpg", "jpeg", "gif", "webp"]
    private static let markdown: Set<String> = ["md", "markdown", "mdx"]

    private static let languages: [String: String] = [
        "go": "go", "ts": "typescript", "tsx": "tsx", "js": "javascript", "jsx": "jsx", "mjs": "javascript",
        "cjs": "javascript", "mts": "typescript", "cts": "typescript", "py": "python", "php": "php", "rs": "rust",
        "java": "java", "kt": "kotlin", "swift": "swift", "c": "c", "h": "c", "cpp": "cpp", "cc": "cpp",
        "hpp": "cpp", "rb": "ruby", "sh": "bash", "bash": "bash", "zsh": "bash", "lua": "lua", "proto": "proto",
        "css": "css", "scss": "css", "sass": "css", "less": "css", "json": "json", "jsonc": "jsonc",
        "json5": "jsonc", "yaml": "yaml", "yml": "yaml", "toml": "toml", "ini": "ini", "cfg": "ini",
        "conf": "ini", "xml": "xml", "sql": "sql", "diff": "diff", "patch": "diff", "html": "html",
        "htm": "html", "vue": "html", "svelte": "html", "graphql": "graphql", "gql": "graphql", "mk": "makefile",
        "dockerfile": "dockerfile",
    ]

    /// Files known by their whole name; nil for those in no language.
    private static let names: [String: String?] = [
        "makefile": "makefile", "gnumakefile": "makefile", "dockerfile": "dockerfile",
        "containerfile": "dockerfile", ".gitignore": nil, ".dockerignore": nil, ".gitattributes": nil,
        ".editorconfig": "ini", ".npmrc": "ini", "license": nil, "readme": nil, "procfile": nil,
        "gemfile": "ruby", "rakefile": "ruby", "go.sum": nil,
    ]

    /// Extensions that are never worth reading as text.
    private static let binary: Set<String> = [
        "svg", "pdf", "zip", "gz", "tgz", "bz2", "xz", "zst", "7z", "rar", "tar", "jar", "war", "class", "exe",
        "dll", "so", "dylib", "o", "a", "wasm", "bin", "dmg", "iso", "img", "woff", "woff2", "ttf", "otf", "eot",
        "ico", "icns", "bmp", "tif", "tiff", "psd", "heic", "avif", "mp3", "mp4", "m4a", "mov", "avi", "mkv",
        "webm", "wav", "flac", "ogg", "sqlite", "db", "pyc", "doc", "docx", "xls", "xlsx", "ppt", "pptx", "key",
        "numbers", "pages",
    ]
}

/// What the viewer shows of a file: its head as text, or that it is not
/// text at all.
public enum FilePreview: Equatable, Sendable {
    /// size is the whole file's, truncated says the text is only its head.
    case text(String, truncated: Bool, size: Int)
    case binary

    /// How much of a file is read: the rest is a download away, so a huge
    /// log does not hold the window up.
    public static let limit = 512 * 1024

    /// bytes: what was read, the head of the file or a little more. size:
    /// how long the server said the file is, if it said.
    public static func read(_ bytes: Data, size: Int?) -> FilePreview {
        if FileLink.looksBinary(bytes) { return .binary }
        let whole = size.flatMap { $0 > 0 ? $0 : nil } ?? bytes.count
        let truncated = bytes.count > limit || whole > limit
        var head = bytes.prefix(limit)
        if truncated { head = head.prefix(head.count - cutLetter(at: head)) }
        return .text(String(decoding: head, as: UTF8.self), truncated: truncated, size: whole)
    }

    /// How many bytes at the end belong to a letter the cut went through.
    private static func cutLetter(at head: Data) -> Int {
        for back in 1...3 where back <= head.count {
            let byte = head[head.index(head.endIndex, offsetBy: -back)]
            // A byte that continues a letter: look further back for its start.
            if byte & 0xC0 == 0x80 { continue }
            let length = byte >= 0xF0 ? 4 : byte >= 0xE0 ? 3 : byte >= 0xC0 ? 2 : 1
            return length > back ? back : 0
        }
        return 0
    }
}

/// What a server gave of a file: its first bytes, and how long the whole
/// file is when the server said.
public struct FileHead: Equatable, Sendable {
    public var bytes: Data
    public var size: Int?

    public init(bytes: Data, size: Int?) {
        self.bytes = bytes
        self.size = size
    }
}
