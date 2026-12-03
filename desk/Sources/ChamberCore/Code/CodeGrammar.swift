/// What a language of comments, strings and words is made of. One reading
/// serves all of them; a language is a row of this table.
struct Grammar: Sendable {
    struct Quote: Sendable {
        var open: [UInt16]
        var close: [UInt16]
        var escapes = true
        /// The string may run over lines.
        var lines = false

        init(_ open: String, _ close: String? = nil, escapes: Bool = true, lines: Bool = false) {
            self.open = Mark.units(open)
            self.close = Mark.units(close ?? open)
            self.escapes = escapes
            self.lines = lines
        }

        static let double = Quote("\"")
        static let single = Quote("'")
        static let doubleLines = Quote("\"", lines: true)
        static let tripleDouble = Quote("\"\"\"", lines: true)
        static let tripleSingle = Quote("'''", lines: true)
        static let template = Quote("`", lines: true)
        static let rawLines = Quote("`", escapes: false, lines: true)
    }

    /// What opens a comment that ends with its line.
    var line: [[UInt16]]
    var block: (open: [UInt16], close: [UInt16])?
    /// The longer openings first: `"""` before `"`.
    var quotes: [Quote]
    var keywords: Set<String>
    var constants: Set<String>
    /// Keywords that name what follows them: `class Model`.
    var namers: Set<String>
    /// Words are known in either case.
    var caseless = false
    /// A word before `(` is the name of what is called.
    var calls = true
    /// The tone of `@name`.
    var at: CodeTone?
    /// `$name` is a variable.
    var dollar = false
    /// A shell: words hold dashes and slashes, a comment needs room before
    /// it, a heredoc is a string.
    var shell = false
    /// `'` holds one letter, as in C; anything else after it is no string.
    var chars = false
    /// `#word` at the start of a line is a directive, as in C.
    var hashes = false
    /// `name!(` calls a macro, as in Rust.
    var bang = false
    /// `:name` is a constant, as in Ruby.
    var symbols = false
    /// `r#"…"#` is a string, as in Rust.
    var raw = false

    init(
        line: String = "//", block: Bool = true, quotes: [Quote], keywords: String, constants: String = "",
        namers: String = ""
    ) {
        self.line = line.split(separator: " ").map { Mark.units(String($0)) }
        self.block = block ? (Mark.blockOpen, Mark.blockClose) : nil
        self.quotes = quotes
        self.keywords = Grammar.words(keywords)
        self.constants = Grammar.words(constants)
        self.namers = Grammar.words(namers)
    }

    static func words(_ list: String) -> Set<String> {
        Set(list.split(separator: " ").map(String.init))
    }

    func with(_ change: (inout Grammar) -> Void) -> Grammar {
        var copy = self
        change(&copy)
        return copy
    }

    // MARK: - The languages

    static let all: [String: Grammar] = {
        let c = Grammar(
            quotes: [.double],
            keywords: "auto bool break case char const continue default do double else enum extern float for goto if"
                + " inline int long register restrict return short signed sizeof size_t static struct switch typedef"
                + " union unsigned void volatile while",
            constants: "NULL true false", namers: "struct enum union"
        ).with {
            $0.chars = true
            $0.hashes = true
        }
        let cpp = c.with {
            $0.keywords.formUnion(
                words(
                    "alignas alignof and catch class concept consteval constexpr constinit const_cast co_await"
                        + " co_return co_yield decltype delete dynamic_cast explicit export final friend mutable"
                        + " namespace new noexcept not operator or override private protected public"
                        + " reinterpret_cast requires static_assert static_cast template thread_local throw try"
                        + " typeid typename using virtual wchar_t xor"))
            $0.constants.formUnion(["nullptr", "this"])
            $0.namers.formUnion(["class", "namespace"])
        }
        let javascript = Grammar(
            quotes: [.template, .double, .single],
            keywords: "as async await break case catch class const continue debugger default delete do else export"
                + " extends finally for from function if import in instanceof let new of return static switch throw"
                + " try typeof var void while with yield",
            constants: "true false null undefined NaN Infinity this super", namers: "class function"
        ).with { $0.at = .entity }
        let typescript = javascript.with {
            $0.keywords.remove("void")
            $0.keywords.formUnion(
                words(
                    "abstract asserts declare enum implements infer interface is keyof module namespace override"
                        + " private protected public readonly satisfies type unique"))
            $0.constants.formUnion(
                words("any bigint boolean never number object string symbol unknown void"))
            $0.namers.formUnion(["interface", "type", "enum", "namespace"])
        }
        return [
            "c": c,
            "cpp": cpp,
            "javascript": javascript,
            "jsx": javascript,
            "typescript": typescript,
            "tsx": typescript,
            "go": Grammar(
                quotes: [.rawLines, .double],
                keywords: "break case chan const continue default defer else fallthrough for func go goto if import"
                    + " interface map package range return select struct switch type var any bool byte complex64"
                    + " complex128 error float32 float64 int int8 int16 int32 int64 rune string uint uint8 uint16"
                    + " uint32 uint64 uintptr",
                constants: "true false nil iota", namers: "func type"
            ).with { $0.chars = true },
            "java": Grammar(
                quotes: [.tripleDouble, .double],
                keywords: "abstract assert boolean break byte case catch char class const continue default do double"
                    + " else enum extends final finally float for goto if implements import instanceof int interface"
                    + " long native new package permits private protected public record return sealed short static"
                    + " strictfp switch synchronized throw throws transient try var void volatile while yield",
                constants: "true false null this super", namers: "class interface enum record"
            ).with {
                $0.chars = true
                $0.at = .keyword
            },
            "kotlin": Grammar(
                quotes: [.tripleDouble, .double],
                keywords: "abstract actual annotation as break by catch class companion const constructor continue"
                    + " crossinline data do else enum expect external final finally for fun if import in infix init"
                    + " inline inner interface internal is lateinit noinline object open operator out override"
                    + " package private protected public reified return sealed suspend tailrec throw try typealias"
                    + " val var vararg when where while",
                constants: "true false null this super", namers: "class interface object fun typealias"
            ).with {
                $0.chars = true
                $0.at = .entity
            },
            "swift": Grammar(
                quotes: [.tripleDouble, .double],
                keywords: "actor any as associatedtype async await break case catch class continue convenience"
                    + " default defer deinit do else enum extension fallthrough fileprivate final for func guard if"
                    + " import in indirect infix init inout internal is lazy let mutating nonisolated nonmutating"
                    + " open operator override postfix prefix private protocol public repeat required rethrows"
                    + " return some static struct subscript switch throw throws try typealias unowned var weak"
                    + " where while",
                constants: "true false nil self Self super",
                namers: "class struct enum protocol extension actor func typealias"
            ).with { $0.at = .keyword },
            "rust": Grammar(
                quotes: [.doubleLines],
                keywords: "as async await break const continue crate dyn else enum extern fn for if impl in let loop"
                    + " macro_rules match mod move mut pub ref return static struct trait type union unsafe use"
                    + " where while bool char f32 f64 i8 i16 i32 i64 i128 isize str u8 u16 u32 u64 u128 usize",
                constants: "true false self Self super None Some Ok Err",
                namers: "fn struct enum trait mod type union impl"
            ).with {
                $0.chars = true
                $0.raw = true
                $0.bang = true
            },
            "python": Grammar(
                line: "#", block: false, quotes: [.tripleDouble, .tripleSingle, .double, .single],
                keywords: "and as assert async await break case class continue def del elif else except finally for"
                    + " from global if import in is lambda match nonlocal not or pass raise return try while with"
                    + " yield",
                constants: "True False None self cls", namers: "class def"
            ).with { $0.at = .entity },
            "ruby": Grammar(
                line: "#", block: false, quotes: [.double, .single, .template],
                keywords: "alias and begin break case class def do else elsif end ensure for if in module next not"
                    + " or redo rescue retry return then undef unless until when while yield require"
                    + " require_relative include extend attr_accessor attr_reader attr_writer private protected"
                    + " public raise",
                constants: "nil true false self super", namers: "class module def"
            ).with { $0.symbols = true },
            "php": Grammar(
                line: "// #", quotes: [.doubleLines, Quote("'", lines: true)],
                keywords: "abstract and array as break callable case catch class clone const continue declare"
                    + " default do echo else elseif empty enum extends final finally fn for foreach function global"
                    + " goto if implements include include_once instanceof insteadof interface isset list match"
                    + " namespace new or print private protected public readonly require require_once return"
                    + " static switch throw trait try unset use var while xor yield",
                constants: "true false null TRUE FALSE NULL self parent",
                namers: "class interface trait enum function namespace"),
            "lua": Grammar(
                line: "--", block: false, quotes: [Quote("[[", "]]", escapes: false, lines: true), .double, .single],
                keywords: "and break do else elseif end for function goto if in local not or repeat return then"
                    + " until while",
                constants: "nil true false self", namers: "function"
            ).with { $0.block = (Mark.units("--[["), Mark.units("]]")) },
            "sql": Grammar(
                line: "--",
                quotes: [
                    Quote("'", escapes: false, lines: true), Quote("\"", escapes: false), Quote("`", escapes: false),
                ],
                keywords: "add all alter and any as asc begin between by cascade case check column commit constraint"
                    + " create cross database default delete desc distinct drop else end except exists foreign from"
                    + " full function group having if in index inner insert intersect into is join key left like"
                    + " limit not offset on or order outer primary procedure references returning right rollback"
                    + " select set table then to transaction trigger truncate union unique update using values view"
                    + " when where with bigint blob boolean char date decimal double float int integer json jsonb"
                    + " numeric real serial smallint text time timestamp uuid varchar",
                constants: "null true false"
            ).with { $0.caseless = true },
            "bash": Grammar(
                line: "#", block: false, quotes: [.doubleLines, Quote("'", escapes: false, lines: true)],
                keywords: "if then else elif fi for while until do done case esac in function select time return"
                    + " local export readonly declare typeset unset break continue exit",
                constants: "echo cd printf read source eval exec set shift trap test alias true false pwd wait kill"
            ).with {
                $0.shell = true
                $0.dollar = true
                $0.calls = false
            },
            "graphql": Grammar(
                line: "#", block: false, quotes: [.tripleDouble, .double],
                keywords: "query mutation subscription fragment on type interface union enum input scalar schema"
                    + " extend implements directive repeatable",
                constants: "true false null",
                namers: "query mutation subscription fragment type interface union enum input scalar"
            ).with {
                $0.dollar = true
                $0.at = .entity
                $0.calls = false
            },
            "proto": Grammar(
                quotes: [.double, .single],
                keywords: "syntax package import option message enum service rpc returns repeated optional required"
                    + " oneof map reserved stream extend extensions to public weak group double float int32 int64"
                    + " uint32 uint64 sint32 sint64 fixed32 fixed64 sfixed32 sfixed64 bool string bytes",
                constants: "true false", namers: "message enum service rpc"
            ).with { $0.calls = false },
        ]
    }()
}

extension CodeScanner {
    /// Reads a language of comments, strings and words.
    mutating func code(_ grammar: Grammar) {
        // Where the body of a heredoc ends and the text goes on after it.
        var heredoc: (end: Int, resume: Int)?
        while i < n {
            let c = u[i]
            if c == Sign.newline, let body = heredoc {
                mark(i + 1, body.end, .string)
                i = body.resume
                heredoc = nil
            } else if Sign.isSpace(c) {
                i += 1
            } else if comment(grammar) || rawString(grammar) || quoted(grammar) || letter(grammar) {
                continue
            } else if number(grammar) || variable(grammar) || named(grammar) || symbol(grammar) {
                continue
            } else if directive(grammar) || word(grammar) {
                continue
            } else if grammar.shell, has(Mark.here, i) {
                let found = opensHeredoc()
                heredoc = heredoc ?? found
            } else {
                i += 1
            }
        }
    }

    private mutating func comment(_ grammar: Grammar) -> Bool {
        if let block = grammar.block, has(block.open, i) {
            take(closing(block.close, from: i + block.open.count, escapes: false, lines: true), .comment)
            return true
        }
        guard grammar.line.contains(where: { has($0, i) }) else { return false }
        // In a shell a `#` inside a word is part of the word.
        if grammar.shell, i > 0, !Sign.isSpace(u[i - 1]), u[i - 1] != Sign.semicolon { return false }
        take(lineEnd(i), .comment)
        return true
    }

    private mutating func rawString(_ grammar: Grammar) -> Bool {
        guard grammar.raw, u[i] == 0x72, i == 0 || !Sign.isWord(u[i - 1]) else { return false }
        var p = i + 1
        while p < n, u[p] == Sign.hash { p += 1 }
        guard p < n, u[p] == Sign.quote else { return false }
        let close = [Sign.quote] + [UInt16](repeating: Sign.hash, count: p - i - 1)
        take(closing(close, from: p + 1, escapes: false, lines: true), .string)
        return true
    }

    private mutating func quoted(_ grammar: Grammar) -> Bool {
        guard let quote = grammar.quotes.first(where: { has($0.open, i) }) else { return false }
        take(closing(quote.close, from: i + quote.open.count, escapes: quote.escapes, lines: quote.lines), .string)
        return true
    }

    /// `'x'`: one letter or one escape between two ticks. A tick with
    /// anything else after it is a lifetime or an apostrophe, and is left.
    private mutating func letter(_ grammar: Grammar) -> Bool {
        guard grammar.chars, u[i] == Sign.tick else { return false }
        var p = i + 1
        if p < n, u[p] == Sign.backslash {
            p += 2
            while p < n, p < i + 12, u[p] != Sign.tick, u[p] != Sign.newline { p += 1 }
        } else if p < n {
            // A letter beyond the first plane is two units.
            p += u[p] & 0xFC00 == 0xD800 ? 2 : 1
        }
        if p < n, u[p] == Sign.tick { take(p + 1, .string) } else { i += 1 }
        return true
    }

    private mutating func number(_ grammar: Grammar) -> Bool {
        guard !grammar.shell, Sign.isDigit(u[i]) else { return false }
        take(numberEnd(i), .constant)
        return true
    }

    private mutating func variable(_ grammar: Grammar) -> Bool {
        guard grammar.dollar, u[i] == Sign.dollar, i + 1 < n else { return false }
        let next = u[i + 1]
        if next == Sign.brace {
            take(closing([Sign.unbrace], from: i + 2, escapes: false, lines: false), .variable)
        } else if Sign.isLetter(next) {
            take(wordEnd(i + 1), .variable)
        } else if grammar.shell, Mark.shellNames.contains(next) {
            take(i + 2, .variable)
        } else {
            return false
        }
        return true
    }

    private mutating func named(_ grammar: Grammar) -> Bool {
        guard let tone = grammar.at, u[i] == Sign.at, i + 1 < n, Sign.isLetter(u[i + 1]) else { return false }
        take(wordEnd(i + 1), tone)
        return true
    }

    private mutating func symbol(_ grammar: Grammar) -> Bool {
        guard grammar.symbols, u[i] == Sign.colon, i + 1 < n, Sign.isLetter(u[i + 1]) else { return false }
        // `Foo::Bar` names a constant inside another.
        guard i == 0 || u[i - 1] != Sign.colon else { return false }
        take(wordEnd(i + 1), .constant)
        return true
    }

    private mutating func directive(_ grammar: Grammar) -> Bool {
        guard grammar.hashes, u[i] == Sign.hash, leads(i) else { return false }
        let start = skipBlanks(i + 1, n)
        var end = wordEnd(start)
        mark(i, end, .keyword)
        let file = skipBlanks(end, n)
        if text(start, end) == "include", file < n, u[file] == Sign.less {
            end = closing([Sign.greater], from: file + 1, escapes: false, lines: false)
            mark(file, end, .string)
        }
        i = end
        return true
    }

    private mutating func word(_ grammar: Grammar) -> Bool {
        let c = u[i]
        guard Sign.isLetter(c) || (grammar.shell && (Sign.isDigit(c) || Mark.shellLead.contains(c))) else {
            return false
        }
        let start = i
        i += 1
        while i < n, Sign.isWord(u[i]) || (grammar.shell && Mark.shellMore.contains(u[i])) { i += 1 }
        let key = grammar.caseless ? text(start, i).lowercased() : text(start, i)
        if grammar.keywords.contains(key) {
            mark(start, i, .keyword)
            if grammar.namers.contains(key) { name(grammar) }
        } else if grammar.constants.contains(key) {
            mark(start, i, .constant)
        } else if grammar.calls, i < n, u[i] == Sign.open {
            mark(start, i, .entity)
        } else if grammar.bang, i + 1 < n, u[i] == Sign.bang, Mark.openers.contains(u[i + 1]) {
            i += 1
            mark(start, i, .entity)
        }
        return true
    }

    /// The name a keyword gives: the word after it on its line, unless that
    /// is a keyword itself, as in `class func`.
    private mutating func name(_ grammar: Grammar) {
        let start = skipBlanks(i, n)
        guard start > i, start < n, Sign.isLetter(u[start]) else { return }
        let end = wordEnd(start)
        guard !grammar.keywords.contains(text(start, end)) else { return }
        mark(start, end, .entity)
        i = end
    }

    /// Reads what opens a heredoc at `<<` and goes on after it. The body is
    /// everything up to the line that is the word alone; with no such line
    /// this was a shift of bits, not a heredoc.
    private mutating func opensHeredoc() -> (end: Int, resume: Int)? {
        if has(Mark.hereString, i) {
            i += 3
            return nil
        }
        i += 2
        var p = i
        if p < n, u[p] == Sign.minus || u[p] == Sign.tilde { p += 1 }
        p = skipBlanks(p, n)
        let quote: UInt16? = p < n && (u[p] == Sign.tick || u[p] == Sign.quote) ? u[p] : nil
        if quote != nil { p += 1 }
        let start = p
        while p < n, Sign.isLetter(u[p]) || (p > start && Sign.isDigit(u[p])) { p += 1 }
        guard p > start else { return nil }
        let word = Array(u[start..<p])
        var line = lineEnd(p) + 1
        while line < n {
            let end = lineEnd(line)
            let from = skipBlanks(line, end)
            if trimEnd(from, end) - from == word.count, has(word, from) {
                i = p < n && u[p] == quote ? p + 1 : p
                return (line - 1, end)
            }
            line = end + 1
        }
        return nil
    }
}
