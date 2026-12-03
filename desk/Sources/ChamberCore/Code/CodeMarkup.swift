// HTML and XML, and style sheets.

extension CodeScanner {
    // MARK: - Markup

    /// Tags, their attributes and values, comments and entities. In HTML
    /// what a script or a style holds is another language and is left as
    /// written.
    mutating func markup(html: Bool) {
        while i < n {
            let c = u[i]
            if has(Mark.commentOpen, i) {
                take(closing(Mark.commentClose, from: i + 4, escapes: false, lines: true), .comment)
            } else if has(Mark.dataOpen, i) {
                i = closing(Mark.dataClose, from: i + 9, escapes: false, lines: true)
            } else if c == Sign.less, i + 1 < n, opensTag(u[i + 1]) {
                tag(html: html)
            } else if c == Sign.amp {
                var p = i + 1
                while p < n, p < i + 12, Sign.isWord(u[p]) || u[p] == Sign.hash { p += 1 }
                if p > i + 1, p < n, u[p] == Sign.semicolon { take(p + 1, .constant) } else { i += 1 }
            } else {
                i += 1
            }
        }
    }

    /// A `<` opens a tag only before a name: `a < b` is text.
    private func opensTag(_ c: UInt16) -> Bool {
        Sign.isLetter(c) || c == Sign.slash || c == Sign.bang || c == Sign.question
    }

    private func isName(_ c: UInt16) -> Bool {
        Sign.isWord(c) || c == Sign.colon || c == Sign.minus || c == Sign.dot
    }

    private mutating func tag(html: Bool) {
        var p = i + 1
        let closes = u[p] == Sign.slash
        if !Sign.isLetter(u[p]) { p += 1 }
        let start = p
        while p < n, isName(u[p]) { p += 1 }
        mark(start, p, .tag)
        let name = u[start..<p].map { $0 | 0x20 }
        // A tag ends at its `>`; one that meets another `<` first was never closed.
        while p < n, u[p] != Sign.greater, u[p] != Sign.less {
            let c = u[p]
            if c == Sign.quote || c == Sign.tick {
                let close = closing([c], from: p + 1, escapes: false, lines: true)
                mark(p, close, .string)
                p = close
            } else if c == Sign.equals {
                // A value written without quotes.
                let value = p + 1
                p = value
                while p < n, !Sign.isSpace(u[p]), u[p] != Sign.greater, u[p] != Sign.quote, u[p] != Sign.tick {
                    p += 1
                }
                mark(value, p, .string)
            } else if Sign.isLetter(c) || c == Sign.colon || c == Sign.at {
                let attribute = p
                p += 1
                while p < n, isName(u[p]) { p += 1 }
                mark(attribute, p, .entity)
            } else {
                p += 1
            }
        }
        let whole = p < n && u[p] == Sign.greater
        let empty = whole && u[p - 1] == Sign.slash
        i = whole ? p + 1 : p
        if html, whole, !closes, !empty, name == Mark.script || name == Mark.style {
            i = closingTag(name, from: i)
        }
    }

    /// Where the tag that closes a script or a style opens, in either case
    /// of its letters; the end of the text when nothing closes it.
    private func closingTag(_ name: [UInt16], from: Int) -> Int {
        var p = from
        while p + 2 + name.count <= n {
            if u[p] == Sign.less, u[p + 1] == Sign.slash,
                (0..<name.count).allSatisfy({ u[p + 2 + $0] | 0x20 == name[$0] })
            {
                return p
            }
            p += 1
        }
        return n
    }

    // MARK: - Style sheets

    /// A style sheet, with the nesting, variables and line comments of its
    /// dialects. What stands before a `{` is a selector, what ends with a
    /// `;` or a `}` is a declaration: the reading looks ahead to tell.
    mutating func css() {
        while i < n {
            let c = u[i]
            if Sign.isSpace(c) || c == Sign.brace || c == Sign.unbrace || c == Sign.semicolon {
                i += 1
            } else if let end = cssComment(i) {
                take(end, .comment)
            } else {
                let stop = cssStop(i)
                if stop < n, u[stop] == Sign.brace { cssSelector(stop) } else { cssDeclaration(stop) }
                i = stop
            }
        }
    }

    /// Where the comment that opens at a place ends. A line comment needs
    /// room before it: `//` also stands inside an address.
    private func cssComment(_ p: Int) -> Int? {
        if has(Mark.blockOpen, p) { return closing(Mark.blockClose, from: p + 2, escapes: false, lines: true) }
        if has(Mark.slashes, p), p == 0 || Sign.isSpace(u[p - 1]) { return lineEnd(p) }
        return nil
    }

    /// The `{`, `;` or `}` that ends what starts at a place, outside
    /// strings, comments and brackets; the end of the text with none.
    private func cssStop(_ from: Int) -> Int {
        var p = from
        var depth = 0
        while p < n {
            let c = u[p]
            if let end = cssComment(p) {
                p = end
            } else if c == Sign.quote || c == Sign.tick {
                p = closing([c], from: p + 1, escapes: true, lines: false)
            } else if c == Sign.hash, p + 1 < n, u[p + 1] == Sign.brace {
                // `#{…}` puts a value into a name.
                p = closing([Sign.unbrace], from: p + 2, escapes: false, lines: false)
            } else if depth == 0, c == Sign.brace || c == Sign.unbrace || c == Sign.semicolon {
                return p
            } else {
                if c == Sign.open { depth += 1 }
                if c == Sign.close, depth > 0 { depth -= 1 }
                p += 1
            }
        }
        return n
    }

    private func cssWordEnd(_ from: Int, _ stop: Int) -> Int {
        var p = from
        while p < stop, Sign.isCSS(u[p]) { p += 1 }
        return p
    }

    /// Colours the string that opens at a place and returns its end.
    private mutating func cssString(_ p: Int) -> Int {
        let close = closing([u[p]], from: p + 1, escapes: true, lines: false)
        mark(p, close, .string)
        return close
    }

    private mutating func cssSelector(_ stop: Int) {
        if u[i] == Sign.at {
            cssRule(stop)
            return
        }
        var p = i
        while p < stop {
            let c = u[p]
            let next = p + 1 < stop ? u[p + 1] : 0
            if let end = cssComment(p) {
                mark(p, end, .comment)
                p = end
            } else if c == Sign.quote || c == Sign.tick {
                p = cssString(p)
            } else if c == Sign.bracket {
                // `[name="value"]`: only the value is told apart.
                p += 1
                while p < stop, u[p] != Sign.unbracket {
                    p = u[p] == Sign.quote || u[p] == Sign.tick ? cssString(p) : p + 1
                }
            } else if c == Sign.dot || c == Sign.hash || c == Sign.colon, Sign.isCSS(next) || next == Sign.colon {
                var end = p + 1
                while end < stop, u[end] == Sign.colon { end += 1 }
                end = cssWordEnd(end, stop)
                mark(p, end, .entity)
                p = end
            } else if Sign.isLetter(c) {
                let end = cssWordEnd(p, stop)
                mark(p, end, .tag)
                p = end
            } else if Sign.isDigit(c) {
                p = numberEnd(p)
            } else {
                p += 1
            }
        }
    }

    /// `@media …`, `@import …`: the word, then values.
    private mutating func cssRule(_ stop: Int) {
        let end = cssWordEnd(i + 1, stop)
        mark(i, end, .keyword)
        cssValues(end, stop, words: false)
    }

    private mutating func cssDeclaration(_ stop: Int) {
        if u[i] == Sign.at {
            cssRule(stop)
            return
        }
        var colon = i
        while colon < stop, u[colon] != Sign.colon { colon += 1 }
        guard colon < stop else {
            // Not a declaration yet: a selector still being written.
            cssValues(i, stop, words: false)
            return
        }
        mark(i, trimEnd(i, colon), has(Mark.dashes2, i) || u[i] == Sign.dollar ? .variable : .constant)
        cssValues(colon + 1, stop, words: true)
    }

    /// words: the bare words are values of a property and are coloured.
    private mutating func cssValues(_ from: Int, _ stop: Int, words: Bool) {
        var p = from
        while p < stop {
            let c = u[p]
            let next = p + 1 < stop ? u[p + 1] : 0
            let signed = c == Sign.minus || c == Sign.plus
            if let end = cssComment(p) {
                mark(p, end, .comment)
                p = end
            } else if c == Sign.quote || c == Sign.tick {
                p = cssString(p)
            } else if Sign.isDigit(c) || ((signed || c == Sign.dot) && Sign.isDigit(next))
                || (signed && next == Sign.dot)
            {
                var end = numberEnd(Sign.isDigit(c) ? p : p + 1)
                if end < stop, u[end] == Sign.percent { end += 1 }
                mark(p, end, .constant)
                p = end
            } else if c == Sign.hash, Sign.isHex(next) {
                let end = cssWordEnd(p + 1, stop)
                mark(p, end, .constant)
                p = end
            } else if c == Sign.bang, Sign.isLetter(next) {
                let end = cssWordEnd(p + 1, stop)
                mark(p, end, .keyword)
                p = end
            } else if c == Sign.dollar || has(Mark.dashes2, p) {
                let end = cssWordEnd(p + 1, stop)
                mark(p, end, .variable)
                p = end
            } else if Sign.isLetter(c) || (c == Sign.minus && Sign.isLetter(next)) {
                let end = cssWordEnd(p + 1, stop)
                if words { mark(p, end, .constant) }
                p = cssAddress(p, end, stop)
            } else {
                p += 1
            }
        }
    }

    /// After the word `url`, the address in its brackets when it is written
    /// without quotes: it holds letters that mean something elsewhere.
    private mutating func cssAddress(_ word: Int, _ end: Int, _ stop: Int) -> Int {
        guard end - word == 3, has(Mark.url, word), end + 1 < stop, u[end] == Sign.open else { return end }
        guard u[end + 1] != Sign.quote, u[end + 1] != Sign.tick else { return end }
        let close = closing([Sign.close], from: end + 1, escapes: false, lines: false)
        mark(end + 1, u[close - 1] == Sign.close ? close - 1 : close, .string)
        return close
    }
}
