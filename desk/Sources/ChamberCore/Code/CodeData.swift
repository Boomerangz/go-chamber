// Texts that are data or are read by the line: JSON, YAML, TOML and INI,
// a diff, markdown, a makefile, a Dockerfile.

extension CodeScanner {
    // MARK: - JSON

    /// JSON, with the comments some of its files carry. A string before a
    /// colon is a key.
    mutating func json() {
        while i < n {
            let c = u[i]
            if has(Mark.slashes, i) {
                take(lineEnd(i), .comment)
            } else if has(Mark.blockOpen, i) {
                take(closing(Mark.blockClose, from: i + 2, escapes: false, lines: true), .comment)
            } else if c == Sign.quote {
                let end = closing([Sign.quote], from: i + 1, escapes: true, lines: false)
                var next = end
                while next < n, Sign.isSpace(u[next]) { next += 1 }
                take(end, next < n && u[next] == Sign.colon ? .constant : .string)
            } else if Sign.isDigit(c) {
                take(numberEnd(i), .constant)
            } else if c == Sign.minus, i + 1 < n, Sign.isDigit(u[i + 1]) {
                take(numberEnd(i + 1), .constant)
            } else if Sign.isLetter(c) {
                let end = wordEnd(i)
                if Mark.jsonWords.contains(text(i, end)) { mark(i, end, .constant) }
                i = end
            } else {
                i += 1
            }
        }
    }

    // MARK: - YAML

    mutating func yaml() {
        // The column of the key a block of text hangs from.
        var block: Int?
        var p = 0
        while p < n {
            let end = lineEnd(p)
            var a = p
            while a < end, u[a] == Sign.space { a += 1 }
            if let depth = block, a == end || a - p > depth {
                mark(a, trimEnd(a, end), .string)
            } else {
                block = yamlLine(a, end).map { $0 - p }
            }
            p = end + 1
        }
    }

    /// Colours a line. When it opens a block of text, returns where its key
    /// stands: the block is every line that starts further in than that,
    /// and a key beside this one ends it.
    private mutating func yamlLine(_ from: Int, _ end: Int) -> Int? {
        var a = from
        let stop = trimEnd(a, end)
        guard a < stop else { return nil }
        if u[a] == Sign.hash {
            mark(a, stop, .comment)
            return nil
        }
        // The line between two documents.
        if stop - a == 3, has(Mark.dashes, a) { return nil }
        while a < stop, u[a] == Sign.minus, a + 1 == stop || u[a + 1] == Sign.space {
            a = skipBlanks(a + 1, stop)
        }
        let key = a
        if let colon = yamlKey(a, end) {
            mark(a, trimEnd(a, colon), .tag)
            a = colon + 1
        }
        return yamlValue(a, end) ? key : nil
    }

    /// The colon that ends the key a line starts with.
    private func yamlKey(_ a: Int, _ end: Int) -> Int? {
        guard a < end, u[a] != Sign.brace, u[a] != Sign.bracket else { return nil }
        var p = a
        if u[p] == Sign.quote || u[p] == Sign.tick {
            p = skipBlanks(closing([u[p]], from: p + 1, escapes: false, lines: false), end)
            return p < end && u[p] == Sign.colon && (p + 1 == end || Sign.isSpace(u[p + 1])) ? p : nil
        }
        while p < end {
            if u[p] == Sign.colon, p + 1 == end || Sign.isSpace(u[p + 1]) { return p > a ? p : nil }
            if u[p] == Sign.hash, p > a, u[p - 1] == Sign.space { return nil }
            p += 1
        }
        return nil
    }

    /// Colours the value of a line; true when it opens a block of text.
    private mutating func yamlValue(_ from: Int, _ end: Int) -> Bool {
        let a = skipBlanks(from, end)
        let stop = trimEnd(a, end)
        guard a < stop else { return false }
        let c = u[a]
        if c == Sign.hash {
            mark(a, stop, .comment)
        } else if c == Sign.pipe || c == Sign.greater {
            return true
        } else if c == Sign.quote || c == Sign.tick {
            let close = closing([c], from: a + 1, escapes: c == Sign.quote, lines: false)
            mark(a, close, .string)
            yamlRest(close, stop)
        } else if c == Sign.bracket || c == Sign.brace {
            yamlRest(a + 1, stop)
        } else if c == Sign.amp || c == Sign.star || c == Sign.bang {
            // An anchor, an alias or a tag stands before the value.
            var p = a
            while p < stop, u[p] != Sign.space { p += 1 }
            return yamlValue(p, end)
        } else {
            var cut = a + 1
            while cut < stop, !(u[cut] == Sign.hash && u[cut - 1] == Sign.space) { cut += 1 }
            let last = trimEnd(a, cut)
            mark(a, last, yamlConstant(a, last) ? .constant : .string)
            mark(cut, stop, .comment)
        }
        return false
    }

    /// What follows a value on its line: the quoted pieces of a list written
    /// in one line, and a comment.
    private mutating func yamlRest(_ from: Int, _ stop: Int) {
        var p = from
        while p < stop {
            let c = u[p]
            if c == Sign.hash, u[p - 1] == Sign.space {
                mark(p, stop, .comment)
                return
            }
            if c == Sign.quote || c == Sign.tick {
                let close = closing([c], from: p + 1, escapes: c == Sign.quote, lines: false)
                mark(p, close, .string)
                p = close
            } else {
                p += 1
            }
        }
    }

    private func yamlConstant(_ a: Int, _ end: Int) -> Bool {
        if Mark.yamlWords.contains(text(a, end).lowercased()) { return true }
        let digits = u[a] == Sign.minus || u[a] == Sign.plus ? a + 1 : a
        return digits < end && Sign.isDigit(u[digits]) && numberEnd(digits) == end
    }

    // MARK: - TOML and INI

    /// Settings by the line: `[section]`, `key = value`. INI also takes a
    /// colon after a key and a semicolon before a comment, and has no
    /// strings of single quotes or of several lines.
    mutating func settings(ini: Bool) {
        // The quote of a string of several lines that is still open.
        var open: [UInt16]?
        var p = 0
        while p < n {
            let end = lineEnd(p)
            let a = skipBlanks(p, end)
            if let quote = open {
                if let close = find(quote, p, end) {
                    mark(p, close + 3, .string)
                    open = settingsValues(close + 3, end, ini: ini)
                } else {
                    mark(p, end, .string)
                }
            } else if a < end, u[a] == Sign.bracket {
                var from = a
                while from < end, u[from] == Sign.bracket { from += 1 }
                var to = from
                while to < end, u[to] != Sign.unbracket { to += 1 }
                mark(from, to, .entity)
                open = settingsValues(to, end, ini: ini)
            } else {
                var key = a
                while key < end, !settingsKeyEnd(key, ini) { key += 1 }
                let keyed = key < end && (u[key] == Sign.equals || u[key] == Sign.colon) && !settingsComment(a, ini)
                if keyed { mark(a, trimEnd(a, key), .constant) }
                open = settingsValues(keyed ? key + 1 : a, end, ini: ini)
            }
            p = end + 1
        }
    }

    /// True where the search for a key's end stops: at what assigns, or at
    /// what cannot be part of a bare key.
    private func settingsKeyEnd(_ p: Int, _ ini: Bool) -> Bool {
        let c = u[p]
        return c == Sign.equals || (ini && c == Sign.colon) || c == Sign.hash || c == Sign.quote || c == Sign.tick
    }

    private func settingsComment(_ p: Int, _ ini: Bool) -> Bool {
        u[p] == Sign.hash || (ini && u[p] == Sign.semicolon)
    }

    /// Colours the values of a line; returns the quote of a string of
    /// several lines the line leaves open.
    private mutating func settingsValues(_ from: Int, _ end: Int, ini: Bool) -> [UInt16]? {
        var p = from
        while p < end {
            let c = u[p]
            if settingsComment(p, ini), p == from || Sign.isSpace(u[p - 1]) {
                mark(p, end, .comment)
                return nil
            }
            if !ini, has(Mark.tripleDouble, p) || has(Mark.tripleSingle, p) {
                let quote = Array(u[p..<p + 3])
                guard let close = find(quote, p + 3, end) else {
                    mark(p, end, .string)
                    return quote
                }
                mark(p, close + 3, .string)
                p = close + 3
            } else if c == Sign.quote || (c == Sign.tick && !ini) {
                let close = closing([c], from: p + 1, escapes: c == Sign.quote, lines: false)
                mark(p, close, .string)
                p = close
            } else if Sign.isDigit(c) || ((c == Sign.minus || c == Sign.plus) && p + 1 < end && Sign.isDigit(u[p + 1]))
            {
                var close = numberEnd(Sign.isDigit(c) ? p : p + 1)
                // A date and a time are numbers joined by dashes and colons.
                while close + 1 < end, u[close] == Sign.minus || u[close] == Sign.colon, Sign.isDigit(u[close + 1]) {
                    close = numberEnd(close + 1)
                }
                mark(p, close, .constant)
                p = close
            } else if Sign.isLetter(c) {
                let close = wordEnd(p)
                if text(p, close) == "true" || text(p, close) == "false" { mark(p, close, .constant) }
                p = close
            } else {
                p += 1
            }
        }
        return nil
    }

    // MARK: - Diff

    mutating func diff() {
        var p = 0
        // Where the line before starts; past the text when there is none.
        var before = n
        while p < n {
            let end = lineEnd(p)
            if has(Mark.hunk, p) {
                mark(p, end, .entity)
            } else if has(Mark.dashes, p), has(Mark.pluses, end + 1) {
                // The two lines that name the files stand together; alone,
                // such a line is one that was taken out or put in.
                mark(p, end, .constant)
            } else if has(Mark.pluses, p), has(Mark.dashes, before) {
                mark(p, end, .constant)
            } else if u[p] == Sign.plus {
                mark(p, end, .added)
            } else if u[p] == Sign.minus {
                mark(p, end, .removed)
            } else if u[p] == Sign.backslash {
                mark(p, end, .comment)
            } else if Mark.diffHeads.contains(where: { has($0, p) }) {
                mark(p, end, .constant)
            }
            before = p
            p = end + 1
        }
    }

    // MARK: - Markdown

    /// Markdown as a source: headings, quotes, the marks of lists, code in a
    /// line and the address of a link. What is fenced is left as written.
    mutating func markdown() {
        var fence: [UInt16]?
        var p = 0
        while p < n {
            let end = lineEnd(p)
            let a = skipBlanks(p, end)
            if has(Mark.backticks, a) || has(Mark.tildes, a) {
                let opened = Array(u[a..<a + 3])
                if fence == nil { fence = opened } else if fence == opened { fence = nil }
            } else if fence == nil, a < end {
                if u[a] == Sign.hash, isHeading(a, end) {
                    mark(a, end, .heading)
                } else if u[a] == Sign.greater {
                    mark(a, end, .tag)
                } else {
                    markdownInline(listMarker(a, end), end)
                }
            }
            p = end + 1
        }
    }

    private func isHeading(_ a: Int, _ end: Int) -> Bool {
        var p = a
        while p < end, u[p] == Sign.hash { p += 1 }
        return p - a <= 6 && (p == end || u[p] == Sign.space)
    }

    /// Colours the mark of a list item and returns where its text starts.
    private mutating func listMarker(_ a: Int, _ end: Int) -> Int {
        if a + 1 < end, u[a + 1] == Sign.space, u[a] == Sign.minus || u[a] == Sign.star || u[a] == Sign.plus {
            mark(a, a + 1, .variable)
            return a + 2
        }
        var p = a
        while p < end, Sign.isDigit(u[p]) { p += 1 }
        if p > a, p + 1 < end, u[p] == Sign.dot || u[p] == Sign.close, u[p + 1] == Sign.space {
            mark(a, p + 1, .variable)
            return p + 2
        }
        return a
    }

    private mutating func markdownInline(_ from: Int, _ end: Int) {
        var p = from
        while p < end {
            if u[p] == Sign.backtick {
                var after = p
                while after < end, u[after] == Sign.backtick { after += 1 }
                let ticks = Array(u[p..<after])
                if let close = find(ticks, after, end) {
                    mark(p, close + ticks.count, .constant)
                    p = close + ticks.count
                } else {
                    p = after
                }
            } else if u[p] == Sign.unbracket, p + 1 < end, u[p + 1] == Sign.open {
                let close = closing([Sign.close], from: p + 2, escapes: false, lines: false)
                if u[close - 1] == Sign.close { mark(p + 2, close - 1, .string) }
                p = close
            } else {
                p += 1
            }
        }
    }

    // MARK: - Makefile

    mutating func makefile() {
        var p = 0
        while p < n {
            let end = lineEnd(p)
            let a = skipBlanks(p, end)
            // A line that starts with a tab is a command of a recipe.
            if u[p] == Sign.tab || a == end { makeRest(p, end) } else { makeLine(a, end) }
            p = end + 1
        }
    }

    private mutating func makeLine(_ a: Int, _ end: Int) {
        var word = a
        while word < end, !Sign.isSpace(u[word]), u[word] != Sign.colon, u[word] != Sign.equals { word += 1 }
        if Mark.makeWords.contains(text(a, word)) {
            mark(a, word, .keyword)
            makeRest(word, end)
            return
        }
        // The first colon or equals sign outside a variable says what the
        // line is: a rule or an assignment.
        var p = a
        var depth = 0
        while p < end {
            let c = u[p]
            if c == Sign.dollar, p + 1 < end, u[p + 1] == Sign.open || u[p + 1] == Sign.brace {
                depth += 1
                p += 2
            } else if depth > 0 {
                if c == Sign.close || c == Sign.unbrace { depth -= 1 }
                p += 1
            } else if c == Sign.equals || c == Sign.colon || c == Sign.hash {
                break
            } else {
                p += 1
            }
        }
        let rule = p < end && u[p] == Sign.colon && !has(Mark.assign, p) && !has(Mark.assignPosix, p)
        if rule { mark(a, trimEnd(a, p), .entity) }
        makeRest(rule ? p : a, end)
    }

    /// Colours the variables and the comment of the rest of a line.
    private mutating func makeRest(_ from: Int, _ end: Int) {
        var p = from
        while p < end {
            let c = u[p]
            if c == Sign.hash, p == from || Sign.isSpace(u[p - 1]) {
                mark(p, end, .comment)
                return
            }
            if c == Sign.dollar, p + 1 < end {
                let next = u[p + 1]
                if next == Sign.open || next == Sign.brace {
                    let close = makeClose(p + 2, end)
                    mark(p, close, .variable)
                    p = close
                } else {
                    // `$$` is a dollar for the shell, not a variable.
                    if next != Sign.dollar, !Sign.isSpace(next) { mark(p, p + 2, .variable) }
                    p += 2
                }
            } else {
                p += 1
            }
        }
    }

    /// Where a variable opened before a place closes, counting those inside it.
    private func makeClose(_ from: Int, _ end: Int) -> Int {
        var p = from
        var depth = 1
        while p < end {
            if u[p] == Sign.open || u[p] == Sign.brace { depth += 1 }
            if u[p] == Sign.close || u[p] == Sign.unbrace { depth -= 1 }
            p += 1
            if depth == 0 { return p }
        }
        return end
    }

    // MARK: - Dockerfile

    mutating func dockerfile() {
        var p = 0
        while p < n {
            let end = lineEnd(p)
            let a = skipBlanks(p, end)
            if a < end, u[a] == Sign.hash {
                mark(a, end, .comment)
            } else {
                let word = wordEnd(a)
                let name = text(a, word).uppercased()
                let known = Mark.dockerWords.contains(name) && (word == end || Sign.isSpace(u[word]))
                if known { mark(a, word, .keyword) }
                dockerRest(known ? word : a, end, stage: known && name == "FROM")
            }
            p = end + 1
        }
    }

    /// stage: the line names a stage, so its `AS` is a word of the language.
    private mutating func dockerRest(_ from: Int, _ end: Int, stage: Bool) {
        var p = from
        while p < end {
            let c = u[p]
            let next = p + 1 < end ? u[p + 1] : 0
            if c == Sign.quote || c == Sign.tick {
                let close = closing([c], from: p + 1, escapes: c == Sign.quote, lines: false)
                mark(p, close, .string)
                p = close
            } else if c == Sign.dollar, next == Sign.brace {
                let close = closing([Sign.unbrace], from: p + 2, escapes: false, lines: false)
                mark(p, close, .variable)
                p = close
            } else if c == Sign.dollar, Sign.isLetter(next) {
                let close = wordEnd(p + 1)
                mark(p, close, .variable)
                p = close
            } else if Sign.isLetter(c) {
                let close = wordEnd(p)
                if stage, text(p, close).lowercased() == "as" { mark(p, close, .keyword) }
                p = close
            } else {
                p += 1
            }
        }
    }
}
