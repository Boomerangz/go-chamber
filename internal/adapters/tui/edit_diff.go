package tui

import (
	"encoding/json"
	"strings"

	"github.com/igorzygin/dsx/internal/domain"
)

func fileDiff(item domain.Item) string {
	if item.Diff != "" {
		return item.Diff
	}
	if item.Status != domain.ItemCompleted || item.Decision == domain.DecisionDenied {
		return ""
	}
	type edit struct {
		Old *string `json:"old_string"`
		New *string `json:"new_string"`
	}
	var input struct {
		edit
		Edits []edit `json:"edits"`
	}
	if json.Unmarshal(item.Input, &input) != nil {
		return ""
	}
	edits := input.Edits
	if len(edits) == 0 {
		edits = []edit{input.edit}
	}
	var out strings.Builder
	for _, e := range edits {
		if e.Old == nil || e.New == nil {
			return ""
		}
		if *e.Old != *e.New {
			writeEditDiff(&out, editLines(*e.Old), editLines(*e.New))
		}
	}
	return strings.TrimSuffix(out.String(), "\n")
}

func editLines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n")
}

func writeEditDiff(out *strings.Builder, before, after []string) {
	write := func(prefix byte, lines []string) {
		for _, line := range lines {
			out.WriteByte(prefix)
			out.WriteString(line)
			out.WriteByte('\n')
		}
	}
	out.WriteString("@@ Edit @@\n")
	for len(before) > 0 && len(after) > 0 && before[0] == after[0] {
		write(' ', before[:1])
		before, after = before[1:], after[1:]
	}
	common := 0
	for common < min(len(before), len(after)) && before[len(before)-1-common] == after[len(after)-1-common] {
		common++
	}
	suffix := before[len(before)-common:]
	before, after = before[:len(before)-common], after[:len(after)-common]
	n, m := len(before), len(after)
	// shortcut: large replacements display the changed region whole, upgrade to a linear-space diff if needed.
	if n > 0 && m > 0 && n <= 1_000_000/m {
		stride := m + 1
		lcs := make([]int, (n+1)*stride)
		for i := n - 1; i >= 0; i-- {
			for j := m - 1; j >= 0; j-- {
				at := i*stride + j
				if before[i] == after[j] {
					lcs[at] = 1 + lcs[at+stride+1]
				} else {
					lcs[at] = max(lcs[at+stride], lcs[at+1])
				}
			}
		}
		i, j := 0, 0
		for i < n && j < m {
			switch at := i*stride + j; {
			case before[i] == after[j]:
				write(' ', before[i:i+1])
				i++
				j++
			case lcs[at+stride] >= lcs[at+1]:
				write('-', before[i:i+1])
				i++
			default:
				write('+', after[j:j+1])
				j++
			}
		}
		before, after = before[i:], after[j:]
	}
	write('-', before)
	write('+', after)
	write(' ', suffix)
}
