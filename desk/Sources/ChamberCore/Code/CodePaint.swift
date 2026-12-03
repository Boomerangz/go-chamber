/// What a piece of code is, for the colour it is set in. The tones are the
/// ones the web client's theme tells apart, not those of any one language.
public enum CodeTone: Equatable, Sendable {
    case comment
    case string
    /// A number, a constant of the language, a key of data.
    case constant
    case keyword
    /// A name being given or called: a function, a type, an attribute.
    case entity
    case tag
    case variable
    case heading
    case added
    case removed
}

/// A run of one tone. The range counts UTF-16 units, as a text view does.
public struct CodeSpan: Equatable, Sendable {
    public var range: Range<Int>
    public var tone: CodeTone

    public init(range: Range<Int>, tone: CodeTone) {
        self.range = range
        self.tone = tone
    }
}

/// Finds what to colour in a piece of code.
///
/// The reading is our own and deliberately shallow: comments, strings,
/// numbers, the words of a language and the names it gives. It never guesses
/// at what it cannot tell from the letters alone, so a text is at worst
/// under-coloured, and a mistake ends with the line or the text it is in.
public enum CodePaint {
    /// The name a language is read under, from what a fence or a file calls
    /// it; nil for a language that is not read.
    public static func language(_ name: String) -> String? {
        let word = name.lowercased().split(whereSeparator: { " \t,{".contains($0) }).first.map(String.init) ?? ""
        let known = short[word] ?? word
        return readers[known] == nil ? nil : known
    }

    /// The coloured runs of a text, in the order they stand and apart from
    /// each other; nil when the language is not read.
    public static func spans(of text: String, in language: String) -> [CodeSpan]? {
        guard let name = self.language(language), let read = readers[name] else { return nil }
        var scanner = CodeScanner(text)
        read(&scanner)
        return scanner.out
    }

    /// The runs of every line of the text, counted from the line's start: a
    /// view that sets a line as a paragraph of its own colours it by these.
    public static func lines(_ spans: [CodeSpan], of text: String) -> [[CodeSpan]] {
        var starts = [0]
        var length = 0
        for unit in text.utf16 {
            length += 1
            if unit == Sign.newline { starts.append(length) }
        }
        var out = [[CodeSpan]](repeating: [], count: starts.count)
        var line = 0
        for span in spans {
            while line + 1 < starts.count, starts[line + 1] <= span.range.lowerBound { line += 1 }
            var at = line
            while at < starts.count, starts[at] < span.range.upperBound {
                // A line ends before the letter that ends it.
                let end = at + 1 < starts.count ? starts[at + 1] - 1 : length
                let from = max(span.range.lowerBound, starts[at]) - starts[at]
                let to = min(span.range.upperBound, end) - starts[at]
                if to > from { out[at].append(CodeSpan(range: from..<to, tone: span.tone)) }
                at += 1
            }
        }
        return out
    }

    /// The short names of the web client's list.
    private static let short: [String: String] = [
        "ts": "typescript", "js": "javascript", "py": "python", "sh": "bash", "shell": "bash", "zsh": "bash",
        "shellscript": "bash", "yml": "yaml", "md": "markdown", "rs": "rust", "kt": "kotlin", "c++": "cpp",
        "docker": "dockerfile", "make": "makefile", "rb": "ruby", "protobuf": "proto",
    ]

    private static let readers: [String: @Sendable (inout CodeScanner) -> Void] = {
        var all: [String: @Sendable (inout CodeScanner) -> Void] = [
            "json": { $0.json() },
            "jsonc": { $0.json() },
            "yaml": { $0.yaml() },
            "toml": { $0.settings(ini: false) },
            "ini": { $0.settings(ini: true) },
            "html": { $0.markup(html: true) },
            "xml": { $0.markup(html: false) },
            "css": { $0.css() },
            "diff": { $0.diff() },
            "markdown": { $0.markdown() },
            "makefile": { $0.makefile() },
            "dockerfile": { $0.dockerfile() },
        ]
        for (name, grammar) in Grammar.all {
            all[name] = { $0.code(grammar) }
        }
        return all
    }()
}
