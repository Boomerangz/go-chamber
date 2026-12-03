/// The letters a reading looks for, as units of the text.
enum Sign {
    static let tab: UInt16 = 0x09
    static let newline: UInt16 = 0x0A
    static let carriage: UInt16 = 0x0D
    static let space: UInt16 = 0x20
    static let bang: UInt16 = 0x21
    static let quote: UInt16 = 0x22
    static let hash: UInt16 = 0x23
    static let dollar: UInt16 = 0x24
    static let percent: UInt16 = 0x25
    static let amp: UInt16 = 0x26
    static let tick: UInt16 = 0x27
    static let open: UInt16 = 0x28
    static let close: UInt16 = 0x29
    static let star: UInt16 = 0x2A
    static let plus: UInt16 = 0x2B
    static let minus: UInt16 = 0x2D
    static let dot: UInt16 = 0x2E
    static let slash: UInt16 = 0x2F
    static let zero: UInt16 = 0x30
    static let colon: UInt16 = 0x3A
    static let semicolon: UInt16 = 0x3B
    static let less: UInt16 = 0x3C
    static let equals: UInt16 = 0x3D
    static let greater: UInt16 = 0x3E
    static let question: UInt16 = 0x3F
    static let at: UInt16 = 0x40
    static let bracket: UInt16 = 0x5B
    static let backslash: UInt16 = 0x5C
    static let unbracket: UInt16 = 0x5D
    static let underscore: UInt16 = 0x5F
    static let backtick: UInt16 = 0x60
    static let brace: UInt16 = 0x7B
    static let pipe: UInt16 = 0x7C
    static let unbrace: UInt16 = 0x7D
    static let tilde: UInt16 = 0x7E

    static func isSpace(_ c: UInt16) -> Bool {
        c == space || c == tab || c == newline || c == carriage
    }

    static func isDigit(_ c: UInt16) -> Bool {
        c >= 0x30 && c <= 0x39
    }

    /// A letter a name may start with. Every letter beyond ASCII counts:
    /// names are written in any script.
    static func isLetter(_ c: UInt16) -> Bool {
        let lower = c | 0x20
        return (lower >= 0x61 && lower <= 0x7A) || c == underscore || c >= 0x80
    }

    static func isWord(_ c: UInt16) -> Bool {
        isLetter(c) || isDigit(c)
    }

    static func isHex(_ c: UInt16) -> Bool {
        let lower = c | 0x20
        return isDigit(c) || (lower >= 0x61 && lower <= 0x66)
    }

    /// A letter of a name in a style sheet.
    static func isCSS(_ c: UInt16) -> Bool {
        isWord(c) || c == minus
    }
}

/// The runs of letters a reading looks for.
enum Mark {
    static func units(_ text: String) -> [UInt16] { Array(text.utf16) }

    static let slashes = units("//")
    static let blockOpen = units("/*")
    static let blockClose = units("*/")
    static let tripleDouble = units("\"\"\"")
    static let tripleSingle = units("'''")
    static let here = units("<<")
    static let hereString = units("<<<")
    static let dashes = units("---")
    static let dashes2 = units("--")
    static let pluses = units("+++")
    static let hunk = units("@@")
    static let backticks = units("```")
    static let tildes = units("~~~")
    static let assign = units(":=")
    static let assignPosix = units("::=")
    static let commentOpen = units("<!--")
    static let commentClose = units("-->")
    static let dataOpen = units("<![CDATA[")
    static let dataClose = units("]]>")
    static let script = units("script")
    static let style = units("style")
    static let url = units("url")

    /// `$@`, `$1` and the like in a shell.
    static let shellNames = Set(units("@*#?!$-0123456789"))
    static let shellLead = Set(units("-./~"))
    static let shellMore = Set(units("-./:+@%,=~"))
    /// What a macro of Rust is called with.
    static let openers: Set<UInt16> = [Sign.open, Sign.bracket, Sign.brace]

    static let jsonWords: Set<String> = ["true", "false", "null"]
    static let yamlWords: Set<String> = ["true", "false", "null", "yes", "no", "on", "off", "~"]
    static let diffHeads = [
        "diff ", "index ", "new file", "deleted file", "similarity ", "rename ", "old mode", "new mode",
        "Binary files", "copy ",
    ].map(units)
    static let makeWords: Set<String> = [
        "include", "-include", "sinclude", "ifeq", "ifneq", "ifdef", "ifndef", "else", "endif", "define", "endef",
        "export", "unexport", "override", "vpath",
    ]
    static let dockerWords: Set<String> = [
        "FROM", "RUN", "CMD", "LABEL", "MAINTAINER", "EXPOSE", "ENV", "ADD", "COPY", "ENTRYPOINT", "VOLUME", "USER",
        "WORKDIR", "ARG", "ONBUILD", "STOPSIGNAL", "HEALTHCHECK", "SHELL",
    ]
}

/// A text being read for its colours.
struct CodeScanner {
    let u: [UInt16]
    let n: Int
    /// Where the reading stands.
    var i = 0
    var out: [CodeSpan] = []

    init(_ text: String) {
        u = Array(text.utf16)
        n = u.count
    }

    mutating func mark(_ from: Int, _ to: Int, _ tone: CodeTone) {
        if to > from { out.append(CodeSpan(range: from..<to, tone: tone)) }
    }

    /// Colours what stands from here to end and goes on after it.
    mutating func take(_ end: Int, _ tone: CodeTone) {
        mark(i, end, tone)
        i = end
    }

    func has(_ run: [UInt16], _ p: Int) -> Bool {
        guard p >= 0, p + run.count <= n else { return false }
        for k in 0..<run.count where u[p + k] != run[k] { return false }
        return true
    }

    /// Where the run first stands between two places.
    func find(_ run: [UInt16], _ from: Int, _ to: Int) -> Int? {
        var p = from
        while p + run.count <= to {
            if has(run, p) { return p }
            p += 1
        }
        return nil
    }

    func text(_ from: Int, _ to: Int) -> String {
        String(decoding: u[from..<to], as: UTF16.self)
    }

    /// The end of the line a place is on: its newline, or the end of the text.
    func lineEnd(_ from: Int) -> Int {
        var p = from
        while p < n, u[p] != Sign.newline { p += 1 }
        return p
    }

    func skipBlanks(_ from: Int, _ end: Int) -> Int {
        var p = from
        while p < end, u[p] == Sign.space || u[p] == Sign.tab { p += 1 }
        return p
    }

    /// The end without the spaces before it.
    func trimEnd(_ from: Int, _ end: Int) -> Int {
        var p = end
        while p > from, Sign.isSpace(u[p - 1]) { p -= 1 }
        return p
    }

    func wordEnd(_ from: Int) -> Int {
        var p = from
        while p < n, Sign.isWord(u[p]) { p += 1 }
        return p
    }

    /// True when only blanks stand before a place on its line.
    func leads(_ at: Int) -> Bool {
        var p = at
        while p > 0, u[p - 1] == Sign.space || u[p - 1] == Sign.tab { p -= 1 }
        return p == 0 || u[p - 1] == Sign.newline
    }

    /// Where a piece that was opened ends: after what closes it, at the end
    /// of its line when it may not run over lines, or with the text.
    func closing(_ close: [UInt16], from: Int, escapes: Bool, lines: Bool) -> Int {
        var p = from
        while p < n {
            if escapes, u[p] == Sign.backslash {
                p = min(n, p + 2)
            } else if has(close, p) {
                return p + close.count
            } else if !lines, u[p] == Sign.newline {
                return p
            } else {
                p += 1
            }
        }
        return n
    }

    /// Where the number that starts at a digit ends. It takes the letters
    /// that follow it too: a suffix, a unit, the digits of a hex number.
    func numberEnd(_ start: Int) -> Int {
        var p = start + 1
        let hex = u[start] == Sign.zero && p < n && u[p] | 0x20 == 0x78
        while p < n {
            let c = u[p]
            if Sign.isWord(c) {
                p += 1
                let signed = p + 1 < n && (u[p] == Sign.plus || u[p] == Sign.minus) && Sign.isDigit(u[p + 1])
                if !hex, c | 0x20 == 0x65, signed { p += 1 }
            } else if c == Sign.dot, p + 1 < n, Sign.isDigit(u[p + 1]) {
                p += 1
            } else {
                break
            }
        }
        return p
    }
}
