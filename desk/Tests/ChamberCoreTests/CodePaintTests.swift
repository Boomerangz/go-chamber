import Foundation
import Testing

@testable import ChamberCore

/// What is coloured in a text, as "tone:letters", in the order it stands.
private func painted(_ text: String, _ language: String) -> [String] {
    let units = Array(text.utf16)
    return (CodePaint.spans(of: text, in: language) ?? []).map {
        "\($0.tone):" + String(decoding: units[$0.range], as: UTF16.self)
    }
}

@Suite struct ColouringCode {
    // MARK: - Names

    @Test func aLanguageIsKnownByItsNameOrItsShortName() {
        #expect(CodePaint.language("go") == "go")
        #expect(CodePaint.language("Go") == "go")
        #expect(CodePaint.language("ts") == "typescript")
        #expect(CodePaint.language("c++") == "cpp")
        #expect(CodePaint.language("sh") == "bash")
        #expect(CodePaint.language("zsh") == "bash")
        #expect(CodePaint.language("yml") == "yaml")
        #expect(CodePaint.language("docker") == "dockerfile")
        #expect(CodePaint.language("protobuf") == "proto")
        // What follows the name in a fence is not part of it.
        #expect(CodePaint.language("go title=main.go") == "go")
        #expect(CodePaint.language(" python ") == "python")
        for unknown in ["text", "", "klingon", "plaintext"] {
            #expect(CodePaint.language(unknown) == nil, "\(unknown)")
        }
    }

    @Test func aTextInNoKnownLanguageIsLeftAlone() {
        #expect(CodePaint.spans(of: "let x = 1", in: "klingon") == nil)
        #expect(CodePaint.spans(of: "let x = 1", in: "") == nil)
        #expect(CodePaint.spans(of: "", in: "go") == [])
    }

    @Test func everyLanguageOfTheWebClientIsKnown() {
        let names = [
            "bash", "c", "cpp", "css", "diff", "dockerfile", "go", "graphql", "html", "ini", "java", "javascript",
            "json", "jsonc", "jsx", "kotlin", "lua", "makefile", "markdown", "php", "proto", "python", "ruby", "rust",
            "sql", "swift", "toml", "tsx", "typescript", "xml", "yaml",
        ]
        let short = [
            "ts", "js", "py", "sh", "shell", "zsh", "shellscript", "yml", "md", "rs", "kt", "c++", "docker", "make",
            "rb", "protobuf",
        ]
        for name in names + short {
            #expect(CodePaint.spans(of: "x", in: name) != nil, "\(name)")
        }
    }

    // MARK: - Languages of one grammar

    @Test func goIsColoured() {
        let text = """
            // A server.
            type Server struct{}

            func (s *Server) Run(port int) error {
            \tname := `raw
            string`
            \tr := 'x'
            \tif name == nil { return nil }
            \treturn fmt.Errorf("bad %d", 0x1F)
            }
            """
        #expect(
            painted(text, "go") == [
                "comment:// A server.", "keyword:type", "entity:Server", "keyword:struct", "keyword:func",
                "entity:Run", "keyword:int", "keyword:error", "string:`raw\nstring`", "string:'x'", "keyword:if",
                "constant:nil", "keyword:return", "constant:nil", "keyword:return", "entity:Errorf",
                "string:\"bad %d\"", "constant:0x1F",
            ])
    }

    @Test func aCommentOrAStringLeftOpenEndsWhereItCan() {
        #expect(painted("a /* one\n two */ b /* open", "c") == ["comment:/* one\n two */", "comment:/* open"])
        // A string of one line ends with the line when nothing closes it.
        #expect(painted("x = \"abc\nreturn", "go") == ["string:\"abc", "keyword:return"])
        #expect(painted("s = \"a \\\" b\" + c", "go") == ["string:\"a \\\" b\""])
        #expect(painted("s = \"ends in a slash\\", "go") == ["string:\"ends in a slash\\"])
    }

    @Test func numbersAreReadWhole() {
        #expect(
            painted("1_000 3.14f 1e-9 0xFF 1..2 x1 2.method 1e+x", "rust") == [
                "constant:1_000", "constant:3.14f", "constant:1e-9", "constant:0xFF", "constant:1", "constant:2",
                "constant:2", "constant:1e",
            ])
    }

    @Test func javascriptAndTypescriptAreColoured() {
        let text = """
            import { a } from "./a"
            class Foo extends Bar {
              run() { if (this.on) return `a
            ${b}`; else return null }
            }
            """
        #expect(
            painted(text, "js") == [
                "keyword:import", "keyword:from", "string:\"./a\"", "keyword:class", "entity:Foo", "keyword:extends",
                "entity:run", "keyword:if", "constant:this", "keyword:return", "string:`a\n${b}`", "keyword:else",
                "keyword:return", "constant:null",
            ])
        #expect(
            painted("@Component()\ninterface User { name: string; n?: void }\ntype Id = number", "tsx") == [
                "entity:@Component", "keyword:interface", "entity:User", "constant:string", "constant:void",
                "keyword:type", "entity:Id", "constant:number",
            ])
        #expect(painted("void 0", "jsx") == ["keyword:void", "constant:0"])
    }

    @Test func pythonIsColoured() {
        let text = """
            @cache
            def name(self, n=None):
                \"\"\"Says
                it's.\"\"\"
                return f'{n}' if True else len(x)  # why
            """
        #expect(
            painted(text, "py") == [
                "entity:@cache", "keyword:def", "entity:name", "constant:self", "constant:None",
                "string:\"\"\"Says\n    it's.\"\"\"", "keyword:return", "string:'{n}'", "keyword:if", "constant:True",
                "keyword:else", "entity:len", "comment:# why",
            ])
    }

    @Test func rustTellsALetterFromALifetime() {
        let text = """
            fn first<'a>(x: &'a str) -> char { 'x' }
            let s = r#"a "q" b"#; let t = r"c";
            println!("{}", '\\n'); let e = '\\u{1F600}'; let q = '\\'';
            impl Shape for Square {}
            let r = radius; vec![1];
            """
        #expect(
            painted(text, "rs") == [
                "keyword:fn", "entity:first", "keyword:str", "keyword:char", "string:'x'", "keyword:let",
                "string:r#\"a \"q\" b\"#", "keyword:let", "string:r\"c\"", "entity:println!", "string:\"{}\"",
                "string:'\\n'", "keyword:let", "string:'\\u{1F600}'", "keyword:let", "string:'\\''", "keyword:impl",
                "entity:Shape", "keyword:for", "keyword:let", "entity:vec!", "constant:1",
            ])
        // A letter that is two units of the text.
        #expect(painted("'😀' 'ab'", "rust") == ["string:'😀'"])
    }

    @Test func cReadsItsPreprocessor() {
        let text = """
            #include <stdio.h>
              # define N 10
            #include "own.h"
            struct point p; int x = a # b; char c = '\\0';
            if (p == NULL) puts("no");
            """
        #expect(
            painted(text, "c") == [
                "keyword:#include", "string:<stdio.h>", "keyword:# define", "constant:10", "keyword:#include",
                "string:\"own.h\"", "keyword:struct", "entity:point", "keyword:int", "keyword:char", "string:'\\0'",
                "keyword:if", "constant:NULL", "entity:puts", "string:\"no\"",
            ])
        #expect(
            painted("namespace app { class Model final {}; auto p = nullptr; }", "c++") == [
                "keyword:namespace", "entity:app", "keyword:class", "entity:Model", "keyword:final", "keyword:auto",
                "constant:nullptr",
            ])
    }

    @Test func swiftKotlinAndJavaAreColoured() {
        #expect(
            painted(
                "@MainActor final class Model {\n  let text = \"\"\"\n  two\n  \"\"\"\n  init() { self.go() }\n}",
                "swift")
                == [
                    "keyword:@MainActor", "keyword:final", "keyword:class", "entity:Model", "keyword:let",
                    "string:\"\"\"\n  two\n  \"\"\"", "keyword:init", "constant:self", "entity:go",
                ])
        #expect(
            painted("@Composable\nfun greet(name: String) = println(\"hi $name\") // done", "kt") == [
                "entity:@Composable", "keyword:fun", "entity:greet", "entity:println", "string:\"hi $name\"",
                "comment:// done",
            ])
        #expect(
            painted("@Override public record Point(int x) { char c = 'a'; Object o = null; }", "java") == [
                "keyword:@Override", "keyword:public", "keyword:record", "entity:Point", "keyword:int",
                "keyword:char", "string:'a'", "constant:null",
            ])
    }

    @Test func shellIsColoured() {
        let text = """
            #!/bin/sh
            if [ "$#" -gt 0 ]; then echo $HOME ${name:-x} a#b $1 $; fi # done
            cat <<'EOF' | tee out
            Don't $expand
            EOF
            docker-compose --for x <<< "in"
            n=$(( 1 << n )); cat <<-END
            \tbody
            \tEND
            echo 'one
            two'
            """
        #expect(
            painted(text, "bash") == [
                "comment:#!/bin/sh", "keyword:if", "string:\"$#\"", "keyword:then", "constant:echo", "variable:$HOME",
                "variable:${name:-x}", "variable:$1", "keyword:fi", "comment:# done", "string:Don't $expand",
                "string:\"in\"", "string:\tbody", "constant:echo", "string:'one\ntwo'",
            ])
        // A heredoc that never ends is none; neither is one with no word.
        #expect(painted("cat <<EOF\nit's", "sh") == ["string:'s"])
        #expect(painted("a << 2", "shell") == [])
        #expect(painted("cat <<A\nx\n\nA\ndone", "zsh") == ["string:x\n", "keyword:done"])
    }

    @Test func rubyLuaAndPhpAreColoured() {
        #expect(
            painted("class Dog < Animal\n  def bark(n) = puts(:loud, Foo::Bar, nil) # woof\nend", "rb") == [
                "keyword:class", "entity:Dog", "keyword:def", "entity:bark", "entity:puts", "constant::loud",
                "constant:nil", "comment:# woof", "keyword:end",
            ])
        #expect(
            painted("--[[ long\nnote ]] local function f() return [[a\nb]] end -- tail", "lua") == [
                "comment:--[[ long\nnote ]]", "keyword:local", "keyword:function", "entity:f", "keyword:return",
                "string:[[a\nb]]", "keyword:end", "comment:-- tail",
            ])
        #expect(
            painted("<?php\nfunction name($x) { return 'a' . \"b\"; } # c\n// d", "php") == [
                "keyword:function", "entity:name", "keyword:return", "string:'a'", "string:\"b\"", "comment:# c",
                "comment:// d",
            ])
    }

    @Test func sqlKeywordsAreReadInEitherCase() {
        #expect(
            painted("SELECT count(*) FROM users where name = 'O''Brien' AND n > 2 -- all\n/* x */", "sql") == [
                "keyword:SELECT", "entity:count", "keyword:FROM", "keyword:where", "string:'O'", "string:'Brien'",
                "keyword:AND", "constant:2", "comment:-- all", "comment:/* x */",
            ])
    }

    @Test func graphqlAndProtoAreColoured() {
        #expect(
            painted("query Find($id: ID!) @live { user(id: $id) { name } } # q\ntype User { ok: Boolean }", "graphql")
                == [
                    "keyword:query", "entity:Find", "variable:$id", "entity:@live", "variable:$id", "comment:# q",
                    "keyword:type", "entity:User",
                ])
        #expect(
            painted("syntax = \"proto3\";\nmessage Point { repeated int32 x = 1; } // p", "protobuf") == [
                "keyword:syntax", "string:\"proto3\"", "keyword:message", "entity:Point", "keyword:repeated",
                "keyword:int32", "constant:1", "comment:// p",
            ])
    }

    // MARK: - Data

    @Test func jsonTellsAKeyFromAValue() {
        let text = """
            {
              // note
              "name": "desk", "n": -1.5e3, "ok": true, "none": null,
              "list" : ["a", 2, word] /* end */
            }
            """
        #expect(
            painted(text, "jsonc") == [
                "comment:// note", "constant:\"name\"", "string:\"desk\"", "constant:\"n\"", "constant:-1.5e3",
                "constant:\"ok\"", "constant:true", "constant:\"none\"", "constant:null", "constant:\"list\"",
                "string:\"a\"", "constant:2", "comment:/* end */",
            ])
        #expect(painted("{\"a\\\"b\": \"c", "json") == ["constant:\"a\\\"b\"", "string:\"c"])
    }

    @Test func yamlIsColoured() {
        let text = """
            # build
            ---
            name: desk # the app
            "quoted key": 'it''s'
            count: 12
            on: true
            url: http://x.dev:80/a
            empty:
            steps:
              - run: |
                  echo "a: b"

                  # not a comment
                shell: bash
              - uses: &anchor actions/checkout@v4
              - - nested
              - plain item
            list: [a, "b", 'c'] # flow
            map: {a: 1}
            {flow: 1}
            - "said" # after
            """
        #expect(
            painted(text, "yaml") == [
                "comment:# build", "tag:name", "string:desk", "comment:# the app", "tag:\"quoted key\"",
                "string:'it'", "string:'s'", "tag:count", "constant:12", "tag:on", "constant:true", "tag:url",
                "string:http://x.dev:80/a", "tag:empty", "tag:steps", "tag:run", "string:echo \"a: b\"",
                "string:# not a comment", "tag:shell", "string:bash", "tag:uses", "string:actions/checkout@v4",
                "string:nested",
                "string:plain item", "tag:list", "string:\"b\"", "string:'c'", "comment:# flow", "tag:map",
                "string:\"said\"", "comment:# after",
            ])
        #expect(
            painted("a: -1.5\nb: ~\nc: 1.2.3x\r\nd: No\r\n", "yml") == [
                "tag:a", "constant:-1.5", "tag:b", "constant:~", "tag:c", "constant:1.2.3x", "tag:d", "constant:No",
            ])
        #expect(painted("'k' : v\n'open: v\n: v", "yaml") == ["tag:'k'", "string:v", "string:'open: v", "string:: v"])
        #expect(painted("key: # only a note", "yaml") == ["tag:key", "comment:# only a note"])
    }

    @Test func tomlAndIniAreColoured() {
        let text = """
            # top
            [package]
            name = "desk" # inline
            n = -3
            when = 1979-05-27
            ok = true
            path = 'C:\\x'
            text = \"\"\"
            two # lines
            \"\"\" # after
            one = '''x''' # here
            [[bin]]
            list = [
              "a", other,
            ]
            """
        #expect(
            painted(text, "toml") == [
                "comment:# top", "entity:package", "constant:name", "string:\"desk\"", "comment:# inline",
                "constant:n", "constant:-3", "constant:when", "constant:1979-05-27",
                "constant:ok", "constant:true", "constant:path", "string:'C:\\x'", "constant:text",
                "string:\"\"\"", "string:two # lines", "string:\"\"\"", "comment:# after", "constant:one",
                "string:'''x'''", "comment:# here", "entity:bin", "constant:list", "string:\"a\"",
            ])
        #expect(
            painted("; note\n[core]\nname: Bob's \"x\" ; why\nport = 8080;no\n", "ini") == [
                "comment:; note", "entity:core", "constant:name", "string:\"x\"", "comment:; why", "constant:port",
                "constant:8080",
            ])
        // A semicolon is nothing in TOML.
        #expect(painted("; x = 1", "toml") == ["constant:; x", "constant:1"])
    }

    // MARK: - Markup

    @Test func htmlAndXmlAreColoured() {
        let text = """
            <!DOCTYPE html>
            <!-- a
            note -->
            <a href="x.html" class='b' data-n=3 hidden @click="go">T&amp;C &copy 1 < 2</a>
            <script type="module">if (a < b) { "x" }</script>
            <style>a { color: red }</STYLE><br/>
            """
        #expect(
            painted(text, "html") == [
                "tag:DOCTYPE", "entity:html", "comment:<!-- a\nnote -->", "tag:a", "entity:href",
                "string:\"x.html\"", "entity:class", "string:'b'", "entity:data-n", "string:3", "entity:hidden",
                "entity:@click", "string:\"go\"", "constant:&amp;", "tag:a", "tag:script", "entity:type",
                "string:\"module\"", "tag:script", "tag:style", "tag:STYLE", "tag:br",
            ])
        #expect(
            painted("<?xml version=\"1.0\"?>\n<ns:item id=\"1\"><script>x</script><open a", "xml") == [
                "tag:xml", "entity:version", "string:\"1.0\"", "tag:ns:item", "entity:id", "string:\"1\"",
                "tag:script", "tag:script", "tag:open", "entity:a",
            ])
        #expect(painted("<a <b>", "html") == ["tag:a", "tag:b"])
        // What a CDATA section holds is text, whatever it looks like.
        #expect(painted("<x><![CDATA[ <b a=\"1\"> &amp; ]]></x>", "xml") == ["tag:x", "tag:x"])
        #expect(painted("<script>never closed", "html") == ["tag:script"])
    }

    @Test func cssIsColoured() {
        let text = """
            /* base */
            @import "a.css";
            :root { --gap: 4px; }
            a.link:hover, #main > li[data-x="1"]::before, li:nth-child(2n) {
              color: #fff !important; // scss
              margin: -1.5em .5rem 50% auto;
              background: url(img/a;b.png) no-repeat, url("c.png");
              padding: var(--gap) $pad
            }
            @media (min-width: 600px) { .a { top: 0 } }
            $pad: 2px;
            a { b: #{$x}; c: 1 }
            """
        #expect(
            painted(text, "css") == [
                "comment:/* base */", "keyword:@import", "string:\"a.css\"", "entity::root", "variable:--gap",
                "constant:4px", "tag:a", "entity:.link", "entity::hover", "entity:#main", "tag:li",
                "string:\"1\"", "entity:::before", "tag:li", "entity::nth-child", "constant:color", "constant:#fff",
                "keyword:!important", "comment:// scss", "constant:margin", "constant:-1.5em", "constant:.5rem",
                "constant:50%", "constant:auto", "constant:background", "constant:url", "string:img/a;b.png",
                "constant:no-repeat", "constant:url", "string:\"c.png\"", "constant:padding", "constant:var",
                "variable:--gap", "variable:$pad", "keyword:@media", "constant:600px", "entity:.a", "constant:top",
                "constant:0", "variable:$pad", "constant:2px", "tag:a", "constant:b", "variable:$x", "constant:c",
                "constant:1",
            ])
        #expect(painted("a { b: 'open", "css") == ["tag:a", "constant:b", "string:'open"])
        #expect(
            painted("a /* all */ \"s\" b {}", "css") == ["tag:a", "comment:/* all */", "string:\"s\"", "tag:b"])
    }

    // MARK: - Texts read by the line

    @Test func aDiffIsColouredByItsLines() {
        let text = """
            diff --git a/x.go b/x.go
            index 1..2 100644
            --- a/x.go
            +++ b/x.go
            @@ -1,3 +1,3 @@ func main
             same
            -old
            --- a comment taken out
            +new
            +++ not a heading
            \\ No newline at end of file
            """
        #expect(
            painted(text, "diff") == [
                "constant:diff --git a/x.go b/x.go", "constant:index 1..2 100644", "constant:--- a/x.go",
                "constant:+++ b/x.go", "entity:@@ -1,3 +1,3 @@ func main", "removed:-old",
                "removed:--- a comment taken out", "added:+new", "added:+++ not a heading",
                "comment:\\ No newline at end of file",
            ])
    }

    @Test func markdownIsColoured() {
        let text = """
            # Title
            #not a heading
            ####### seven
            > said
            - an `item` and ``a ` tick``
              2. [link](http://x.dev) and [open](y
            ```go
            # code
            ~~~
            ```
            a ` lone tick
            ~~~
            # inside
            ~~~
            """
        #expect(
            painted(text, "md") == [
                "heading:# Title", "tag:> said", "variable:-", "constant:`item`", "constant:``a ` tick``",
                "variable:2.", "string:http://x.dev",
            ])
    }

    @Test func aMakefileIsColoured() {
        let text = """
            # build
            BIN := $(shell pwd)/bin # where
            include other.mk
            .PHONY: all
            all: $(BIN) deps ## help
            \t@echo $@ $$HOME ${X} # said
            $(BIN)/x: a
            FLAGS ?= -j 4
            ifeq ($(OS),Darwin)
            endif
            plain words
            a::= b
            open: $(never
            """
        #expect(
            painted(text, "make") == [
                "comment:# build", "variable:$(shell pwd)", "comment:# where", "keyword:include", "entity:.PHONY",
                "entity:all", "variable:$(BIN)", "comment:## help", "variable:$@", "variable:${X}", "comment:# said",
                "entity:$(BIN)/x", "keyword:ifeq", "variable:$(OS)", "keyword:endif", "entity:open",
                "variable:$(never",
            ])
    }

    @Test func aDockerfileIsColoured() {
        let text = """
            # syntax=docker/dockerfile:1
            FROM golang:1.23 AS build
            run echo "$HOME" ${X} $Y '$1' as
              --mount=type=cache go build # not a comment
            COPYX a b
            ENV A=$
            """
        #expect(
            painted(text, "dockerfile") == [
                "comment:# syntax=docker/dockerfile:1", "keyword:FROM", "keyword:AS", "keyword:run",
                "string:\"$HOME\"", "variable:${X}", "variable:$Y", "string:'$1'", "keyword:ENV",
            ])
    }

    // MARK: - Places

    @Test func aPlaceIsCountedInTheUnitsATextViewCounts() {
        // An emoji is two units, a Cyrillic letter one.
        let spans = CodePaint.spans(of: "s := \"😀я\" // да", in: "go")
        #expect(spans == [CodeSpan(range: 5..<10, tone: .string), CodeSpan(range: 11..<16, tone: .comment)])
        #expect(painted("имя := значение(1)", "go") == ["entity:значение", "constant:1"])
    }

    @Test func coloursAreCutToTheLinesOfTheText() {
        let text = "a /* one\n\n two */ b\n\"x\""
        let spans = [CodeSpan(range: 2..<17, tone: .comment), CodeSpan(range: 20..<23, tone: .string)]
        #expect(CodePaint.spans(of: text, in: "go") == spans)
        #expect(
            CodePaint.lines(spans, of: text) == [
                [CodeSpan(range: 2..<8, tone: .comment)],
                [],
                [CodeSpan(range: 0..<7, tone: .comment)],
                [CodeSpan(range: 0..<3, tone: .string)],
            ])
        #expect(CodePaint.lines([], of: "") == [[]])
        #expect(
            CodePaint.lines([CodeSpan(range: 0..<1, tone: .constant)], of: "1\n") == [
                [CodeSpan(range: 0..<1, tone: .constant)], [],
            ])
    }

    /// Whatever the text, the colours stand in order, apart and inside it:
    /// the views lay them over the text without looking.
    @Test func coloursNeverOverlapOrLeaveTheText() {
        let names = [
            "bash", "c", "cpp", "css", "diff", "dockerfile", "go", "graphql", "html", "ini", "java", "javascript",
            "json", "jsonc", "jsx", "kotlin", "lua", "makefile", "markdown", "php", "proto", "python", "ruby", "rust",
            "sql", "swift", "toml", "tsx", "typescript", "xml", "yaml",
        ]
        let nasty = [
            "\"", "'", "`", "/*", "<!--", "<", "<a b=", "$", "${", "$(", "@", "#", "r#\"", "'\\", "<<", "<<E", "[",
            "[[", "\"\"\"", "'''", "a:", "a: |", "- ", "&", "&x", "1e", "0x", "-", "--", "```", "`a", "](", "@media",
            "a{", "a{b:", "a{b:url(", "\t$", "x:\n\t$(", "#include <", "FROM", "\\", ":", "\n", "\r\n", "😀",
            "key = \"\"\"\n", "a {\n b: c;\n", "x = 'y' # z\n[s]\n", "@@ -1 +1 @@\n-a\n+b",
            "/* 😀 */ \"я\" 'x' 1.5 f(x)",
        ]
        for name in names {
            for piece in nasty {
                for text in [piece, "x " + piece, piece + "\nnext line 1", piece + piece] {
                    let length = text.utf16.count
                    let spans = CodePaint.spans(of: text, in: name) ?? []
                    var last = 0
                    for span in spans {
                        let fits = span.range.lowerBound >= last && span.range.upperBound <= length
                        #expect(fits && !span.range.isEmpty, "\(name): \(text.debugDescription) \(span)")
                        last = span.range.upperBound
                    }
                    let lines = CodePaint.lines(spans, of: text)
                    #expect(lines.count == text.utf16.split(separator: 10, omittingEmptySubsequences: false).count)
                }
            }
        }
    }
}
