package tui

import (
	"bytes"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/formatters"
	"github.com/alecthomas/chroma/v2/lexers"
	chstyles "github.com/alecthomas/chroma/v2/styles"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// padRight truncates s to at most colWidth visual terminal cells (handling
// Cyrillic, CJK, emoji, and ANSI escapes accurately) and right-pads with spaces.
func padRight(s string, colWidth int) string {
	if colWidth <= 0 {
		return ""
	}
	s = strings.Join(strings.Fields(s), " ")
	w := lipgloss.Width(s)
	if w > colWidth {
		s = ansi.Truncate(s, colWidth, "…")
		w = lipgloss.Width(s)
	}
	if w < colWidth {
		s += strings.Repeat(" ", colWidth-w)
	}
	return s
}

// truncateVisual truncates a single-line string by visual terminal cell width.
func truncateVisual(s string, maxCols int) string {
	s = strings.Join(strings.Fields(s), " ")
	if maxCols <= 0 || lipgloss.Width(s) <= maxCols {
		return s
	}
	return ansi.Truncate(s, maxCols, "…")
}

// wrapVisual wraps text at visual terminal cell width (fixing Cyrillic/UTF-8
// half-width wrapping caused by byte-length checks).
func wrapVisual(s string, width int) string {
	if width <= 10 || s == "" {
		return s
	}
	return ansi.Wordwrap(s, width, "")
}

// RenderMarkdown renders rich terminal Markdown: headings, inline bold/italic/code/links,
// bullet & numbered lists with hanging indent, blockquotes, horizontal rules,
// Unicode box-drawn tables, and Chroma syntax-highlighted fenced code blocks.
func RenderMarkdown(text string, width int, st styles) string {
	if text == "" {
		return ""
	}
	if width < 20 {
		width = 80
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var out []string

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)

		// Fenced code block
		if strings.HasPrefix(trimmed, "```") {
			lang := strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
			var codeLines []string
			for i++; i < len(lines); i++ {
				if strings.HasPrefix(strings.TrimSpace(lines[i]), "```") {
					break
				}
				codeLines = append(codeLines, lines[i])
			}
			out = append(out, renderCodeBlock(lang, strings.Join(codeLines, "\n"), width, st))
			continue
		}

		// Markdown table (header row + separator row like |---|---|)
		if isTableRow(trimmed) && i+1 < len(lines) && isTableSep(strings.TrimSpace(lines[i+1])) {
			var tblLines []string
			tblLines = append(tblLines, trimmed)
			i++ // skip separator
			for i+1 < len(lines) && isTableRow(strings.TrimSpace(lines[i+1])) {
				i++
				tblLines = append(tblLines, strings.TrimSpace(lines[i]))
			}
			out = append(out, renderMarkdownTable(tblLines, width, st))
			continue
		}

		// Horizontal rule
		if trimmed == "---" || trimmed == "***" || trimmed == "___" {
			out = append(out, st.rule.Render(strings.Repeat("─", min(width, 60))))
			continue
		}

		// Headings
		if strings.HasPrefix(trimmed, "# ") {
			h := strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
			out = append(out, st.title.Render(h))
			out = append(out, st.rule.Render(strings.Repeat("─", min(width, max(8, lipgloss.Width(h))))))
			continue
		}
		if strings.HasPrefix(trimmed, "## ") {
			out = append(out, st.title.Render(strings.TrimSpace(strings.TrimPrefix(trimmed, "## "))))
			continue
		}
		if strings.HasPrefix(trimmed, "### ") || strings.HasPrefix(trimmed, "#### ") {
			out = append(out, st.sectionHdr.Render(strings.TrimLeft(trimmed, "# ")))
			continue
		}

		// Blockquote
		if strings.HasPrefix(trimmed, ">") {
			qText := strings.TrimSpace(strings.TrimPrefix(trimmed, ">"))
			wrapped := wrapVisual(renderInline(qText, st), max(16, width-3))
			out = append(out, st.blockquote.Render(wrapped))
			continue
		}

		// Bullet list with hanging indent
		if bullet, rest, ok := splitListPrefix(line); ok {
			indent := lipgloss.Width(bullet)
			wrapped := wrapVisual(renderInline(rest, st), max(16, width-indent))
			wLines := strings.Split(wrapped, "\n")
			pad := strings.Repeat(" ", indent)
			for j, wl := range wLines {
				if j == 0 {
					out = append(out, bullet+wl)
				} else {
					out = append(out, pad+wl)
				}
			}
			continue
		}

		if trimmed == "" {
			out = append(out, "")
			continue
		}
		out = append(out, wrapVisual(renderInline(line, st), width))
	}
	return strings.Join(out, "\n")
}

func splitListPrefix(line string) (prefix, rest string, ok bool) {
	leading := len(line) - len(strings.TrimLeft(line, " "))
	trimmed := line[leading:]
	indent := strings.Repeat(" ", min(leading, 6))
	for _, marker := range []string{"- ", "* ", "+ "} {
		if strings.HasPrefix(trimmed, marker) {
			return indent + "• ", strings.TrimPrefix(trimmed, marker), true
		}
	}
	// Numbered list: "1. foo"
	dot := strings.Index(trimmed, ". ")
	if dot > 0 && dot <= 3 {
		allDigits := true
		for _, r := range trimmed[:dot] {
			if r < '0' || r > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			return indent + trimmed[:dot+2], trimmed[dot+2:], true
		}
	}
	return "", "", false
}

// renderInline styles `code`, **bold**, *italic*, and [label](url) spans.
func renderInline(s string, st styles) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		switch {
		case s[i] == '`':
			if end := strings.IndexByte(s[i+1:], '`'); end >= 0 {
				code := s[i+1 : i+1+end]
				b.WriteString(st.inlineCode.Render(code))
				i += end + 2
				continue
			}
		case strings.HasPrefix(s[i:], "**"):
			if end := strings.Index(s[i+2:], "**"); end > 0 {
				b.WriteString(st.bold.Render(s[i+2 : i+2+end]))
				i += end + 4
				continue
			}
		case s[i] == '*' && !strings.HasPrefix(s[i:], "**"):
			if end := strings.IndexByte(s[i+1:], '*'); end > 0 && s[i+1] != ' ' {
				b.WriteString(st.italic.Render(s[i+1 : i+1+end]))
				i += end + 2
				continue
			}
		case s[i] == '[':
			if mid := strings.Index(s[i+1:], "]("); mid > 0 {
				rest := s[i+1+mid+2:]
				if closeParen := strings.IndexByte(rest, ')'); closeParen > 0 {
					label := s[i+1 : i+1+mid]
					b.WriteString(st.accent.Render(label))
					i += 1 + mid + 2 + closeParen + 1
					continue
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func renderCodeBlock(lang, code string, width int, st styles) string {
	if width < 20 {
		width = 80
	}
	highlighted := highlightCode(lang, code)
	boxW := max(20, width-2)
	label := lang
	if label == "" {
		label = "code"
	}
	header := st.codeHeader.Width(boxW).Render(" " + label)
	body := st.codeBlock.Width(boxW).Render(strings.TrimRight(highlighted, "\n"))
	return header + "\n" + body
}

func highlightCode(lang, code string) string {
	if strings.TrimSpace(code) == "" {
		return code
	}
	var lexer chroma.Lexer
	if lang != "" {
		lexer = lexers.Get(lang)
	}
	if lexer == nil {
		return code
	}
	lexer = chroma.Coalesce(lexer)
	style := chstyles.Get("onedark")
	if style == nil {
		style = chstyles.Fallback
	}
	formatter := formatters.Get("terminal256")
	if formatter == nil {
		return code
	}
	it, err := lexer.Tokenise(nil, code)
	if err != nil {
		return code
	}
	var buf bytes.Buffer
	if err := formatter.Format(&buf, style, it); err != nil {
		return code
	}
	return buf.String()
}

func isTableRow(s string) bool {
	return strings.HasPrefix(s, "|") && strings.HasSuffix(s, "|") && strings.Count(s, "|") >= 2
}

func isTableSep(s string) bool {
	if !isTableRow(s) {
		return false
	}
	for _, r := range s {
		if r != '|' && r != '-' && r != ':' && r != ' ' {
			return false
		}
	}
	return strings.Contains(s, "-")
}

func parseTableCells(row string) []string {
	inner := strings.TrimSuffix(strings.TrimPrefix(row, "|"), "|")
	parts := strings.Split(inner, "|")
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = strings.TrimSpace(p)
	}
	return out
}

func renderMarkdownTable(rows []string, width int, st styles) string {
	parsed := make([][]string, len(rows))
	cols := 0
	for i, r := range rows {
		parsed[i] = parseTableCells(r)
		if len(parsed[i]) > cols {
			cols = len(parsed[i])
		}
	}
	if cols == 0 {
		return strings.Join(rows, "\n")
	}

	widths := make([]int, cols)
	for _, r := range parsed {
		for c := 0; c < len(r); c++ {
			if w := lipgloss.Width(r[c]); w > widths[c] {
				widths[c] = w
			}
		}
	}

	// Shrink wide columns proportionally to fit terminal width.
	budget := max(cols*4, width-(cols*3+1))
	sum := 0
	for _, w := range widths {
		sum += w
	}
	if sum > budget {
		for c := range widths {
			widths[c] = max(4, widths[c]*budget/sum)
		}
	}

	borderLine := func(left, mid, right string) string {
		segs := make([]string, cols)
		for c, w := range widths {
			segs[c] = strings.Repeat("─", w+2)
		}
		return st.rule.Render(left + strings.Join(segs, mid) + right)
	}

	var b strings.Builder
	b.WriteString(borderLine("┌", "┬", "┐") + "\n")
	for rIdx, r := range parsed {
		b.WriteString(st.rule.Render("│"))
		for c := 0; c < cols; c++ {
			cell := ""
			if c < len(r) {
				cell = r[c]
			}
			padded := " " + padRight(cell, widths[c]) + " "
			if rIdx == 0 {
				b.WriteString(st.bold.Render(padded))
			} else {
				b.WriteString(padded)
			}
			b.WriteString(st.rule.Render("│"))
		}
		b.WriteString("\n")
		if rIdx == 0 {
			b.WriteString(borderLine("├", "┼", "┤") + "\n")
		}
	}
	b.WriteString(borderLine("└", "┴", "┘"))
	return b.String()
}
