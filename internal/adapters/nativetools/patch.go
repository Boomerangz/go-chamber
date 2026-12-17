package nativetools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/igorzygin/go-chamber/internal/domain"
	"golang.org/x/sys/unix"
)

const (
	maxPatchInputBytes = 512 << 10
	maxPatchFiles      = 50
	maxPatchFileBytes  = 4 << 20
)

type patchOpKind int

const (
	patchAdd patchOpKind = iota
	patchUpdate
	patchDelete
)

type patchHunk struct {
	lineNum int
	anchor  string
	old     []string
	new     []string
	eof     bool
}

type patchOp struct {
	kind    patchOpKind
	path    string
	moveTo  string
	addBody []string
	hunks   []patchHunk
}

type plannedPatch struct {
	kind       patchOpKind
	path       string
	moveTo     string
	data       []byte
	added      int
	removed    int
	summary    string
	diffHeader string
	diffBody   string
}

func (t *Tools) executeApplyPatch(ctx context.Context, call domain.ModelToolCall) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var args struct {
		Input  *string `json:"input"`
		DryRun bool    `json:"dry_run"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(call.Arguments)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&args); err != nil {
		return "", fmt.Errorf("invalid tool arguments: %w", err)
	}
	if args.Input == nil || strings.TrimSpace(*args.Input) == "" {
		return "", errors.New("patch input is required")
	}
	if len(*args.Input) > maxPatchInputBytes {
		return "", fmt.Errorf("patch input exceeds %d KiB", maxPatchInputBytes>>10)
	}
	ops, err := parsePatch(*args.Input)
	if err != nil {
		return "", err
	}
	if len(ops) > maxPatchFiles {
		return "", fmt.Errorf("patch touches %d files (max %d)", len(ops), maxPatchFiles)
	}
	root, err := os.OpenRoot(t.Cwd)
	if err != nil {
		return "", err
	}
	defer root.Close() //nolint:errcheck // Workspace root handle.

	plans, err := planPatch(ctx, root, ops)
	if err != nil {
		return "", err
	}
	if args.DryRun {
		return formatDryRun(plans), nil
	}
	return applyPlannedPatch(ctx, root, plans)
}

func parsePatch(input string) ([]patchOp, error) {
	rawLines := strings.Split(input, "\n")
	lines := make([]string, len(rawLines))
	for i, l := range rawLines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	start := 0
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	if start >= len(lines) || lines[start] != "*** Begin Patch" {
		return nil, fmt.Errorf("line %d: patch must start with *** Begin Patch", start+1)
	}
	i := start + 1
	var ops []patchOp
	seen := map[string]bool{}
	deleted := map[string]bool{}

	for i < len(lines) {
		line := lines[i]
		if line == "*** End Patch" {
			for j := i + 1; j < len(lines); j++ {
				if strings.TrimSpace(lines[j]) != "" {
					return nil, fmt.Errorf("line %d: unexpected content after *** End Patch", j+1)
				}
			}
			if len(ops) == 0 {
				return nil, errors.New("patch contains no file operations")
			}
			// Check move targets against seen paths (allowing move into a deleted path).
			for _, op := range ops {
				if op.moveTo != "" && op.moveTo != op.path && seen[op.moveTo] && !deleted[op.moveTo] {
					return nil, fmt.Errorf("duplicate path in patch: %s", op.moveTo)
				}
			}
			return ops, nil
		}
		switch {
		case strings.HasPrefix(line, "*** Add File: "):
			p, err := cleanPatchPath(strings.TrimPrefix(line, "*** Add File: "), i+1)
			if err != nil {
				return nil, err
			}
			if seen[p] {
				return nil, fmt.Errorf("line %d: duplicate path %q", i+1, p)
			}
			seen[p] = true
			i++
			var body []string
			for i < len(lines) && !strings.HasPrefix(lines[i], "*** ") {
				if !strings.HasPrefix(lines[i], "+") {
					return nil, fmt.Errorf("line %d: Add File lines must start with '+'", i+1)
				}
				body = append(body, lines[i][1:])
				i++
			}
			ops = append(ops, patchOp{kind: patchAdd, path: p, addBody: body})

		case strings.HasPrefix(line, "*** Delete File: "):
			p, err := cleanPatchPath(strings.TrimPrefix(line, "*** Delete File: "), i+1)
			if err != nil {
				return nil, err
			}
			if seen[p] {
				return nil, fmt.Errorf("line %d: duplicate path %q", i+1, p)
			}
			seen[p] = true
			deleted[p] = true
			i++
			ops = append(ops, patchOp{kind: patchDelete, path: p})

		case strings.HasPrefix(line, "*** Update File: "):
			p, err := cleanPatchPath(strings.TrimPrefix(line, "*** Update File: "), i+1)
			if err != nil {
				return nil, err
			}
			if seen[p] {
				return nil, fmt.Errorf("line %d: duplicate path %q", i+1, p)
			}
			seen[p] = true
			i++
			op := patchOp{kind: patchUpdate, path: p}
			if i < len(lines) && strings.HasPrefix(lines[i], "*** Move to: ") {
				dst, err := cleanPatchPath(strings.TrimPrefix(lines[i], "*** Move to: "), i+1)
				if err != nil {
					return nil, err
				}
				op.moveTo = dst
				i++
			}
			for i < len(lines) {
				if lines[i] == "*** End Patch" ||
					strings.HasPrefix(lines[i], "*** Add File: ") ||
					strings.HasPrefix(lines[i], "*** Delete File: ") ||
					strings.HasPrefix(lines[i], "*** Update File: ") {
					break
				}
				if lines[i] != "@@" && !strings.HasPrefix(lines[i], "@@ ") {
					return nil, fmt.Errorf("line %d: expected @@ hunk header, got %q", i+1, lines[i])
				}
				hunk := patchHunk{lineNum: i + 1, anchor: strings.TrimSpace(strings.TrimPrefix(lines[i], "@@"))}
				i++
				for i < len(lines) {
					cur := lines[i]
					if cur == "*** End of File" {
						hunk.eof = true
						i++
						break
					}
					if strings.HasPrefix(cur, "*** ") || cur == "@@" || strings.HasPrefix(cur, "@@ ") {
						break
					}
					switch {
					case cur == "":
						hunk.old = append(hunk.old, "")
						hunk.new = append(hunk.new, "")
					case cur[0] == ' ':
						hunk.old = append(hunk.old, cur[1:])
						hunk.new = append(hunk.new, cur[1:])
					case cur[0] == '-':
						hunk.old = append(hunk.old, cur[1:])
					case cur[0] == '+':
						hunk.new = append(hunk.new, cur[1:])
					default:
						return nil, fmt.Errorf("line %d: invalid hunk line prefix %q", i+1, cur)
					}
					i++
				}
				if len(hunk.old) == 0 && len(hunk.new) == 0 {
					return nil, fmt.Errorf("line %d: empty hunk", hunk.lineNum)
				}
				op.hunks = append(op.hunks, hunk)
			}
			if len(op.hunks) == 0 && op.moveTo == "" {
				return nil, fmt.Errorf("Update File %q has no hunks or Move to", p)
			}
			ops = append(ops, op)

		default:
			return nil, fmt.Errorf("line %d: unknown patch directive %q", i+1, line)
		}
	}
	return nil, errors.New("patch missing *** End Patch")
}

func cleanPatchPath(raw string, lineNum int) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", fmt.Errorf("line %d: empty file path", lineNum)
	}
	if filepath.IsAbs(p) {
		return "", fmt.Errorf("line %d: absolute path %q is not allowed", lineNum, p)
	}
	cleaned := filepath.Clean(p)
	if cleaned == "." || !filepath.IsLocal(cleaned) {
		return "", fmt.Errorf("line %d: path %q is outside workspace", lineNum, p)
	}
	return cleaned, nil
}

func planPatch(ctx context.Context, root *os.Root, ops []patchOp) ([]plannedPatch, error) {
	deleted := map[string]bool{}
	for _, op := range ops {
		if op.kind == patchDelete {
			deleted[op.path] = true
		}
	}

	plans := make([]plannedPatch, 0, len(ops))
	for _, op := range ops {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		switch op.kind {
		case patchAdd:
			if _, err := root.Stat(op.path); err == nil {
				return nil, fmt.Errorf("Add File %q: file already exists", op.path)
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("Add File %q: %w", op.path, err)
			}
			var content string
			if len(op.addBody) > 0 {
				content = strings.Join(op.addBody, "\n") + "\n"
			}
			if len(content) > maxPatchFileBytes {
				return nil, fmt.Errorf("Add File %q: exceeds %d MiB", op.path, maxPatchFileBytes>>20)
			}
			plans = append(plans, plannedPatch{
				kind:       patchAdd,
				path:       op.path,
				data:       []byte(content),
				added:      len(op.addBody),
				summary:    "A " + op.path,
				diffHeader: fmt.Sprintf("--- /dev/null\n+++ b/%s", filepath.ToSlash(op.path)),
				diffBody:   formatAddedDiff(op.addBody),
			})

		case patchDelete:
			if _, err := readRegularUTF8(root, op.path); err != nil {
				return nil, fmt.Errorf("Delete File %q: %w", op.path, err)
			}
			plans = append(plans, plannedPatch{
				kind:       patchDelete,
				path:       op.path,
				summary:    "D " + op.path,
				diffHeader: fmt.Sprintf("--- a/%s\n+++ /dev/null", filepath.ToSlash(op.path)),
			})

		case patchUpdate:
			raw, err := readRegularUTF8(root, op.path)
			if err != nil {
				return nil, fmt.Errorf("Update File %q: %w", op.path, err)
			}
			if op.moveTo != "" && op.moveTo != op.path && !deleted[op.moveTo] {
				if _, err := root.Stat(op.moveTo); err == nil {
					return nil, fmt.Errorf("Move to %q: target already exists", op.moveTo)
				} else if !errors.Is(err, os.ErrNotExist) {
					return nil, fmt.Errorf("Move to %q: %w", op.moveTo, err)
				}
			}
			updated, added, removed, diffBody, err := applyHunks(op.path, raw, op.hunks)
			if err != nil {
				return nil, err
			}
			if len(updated) > maxPatchFileBytes {
				return nil, fmt.Errorf("Update File %q: result exceeds %d MiB", op.path, maxPatchFileBytes>>20)
			}
			summary := fmt.Sprintf("M %s (+%d -%d)", op.path, added, removed)
			dst := op.path
			if op.moveTo != "" && op.moveTo != op.path {
				summary = fmt.Sprintf("R %s -> %s (+%d -%d)", op.path, op.moveTo, added, removed)
				dst = op.moveTo
			}
			plans = append(plans, plannedPatch{
				kind:       patchUpdate,
				path:       op.path,
				moveTo:     op.moveTo,
				data:       updated,
				added:      added,
				removed:    removed,
				summary:    summary,
				diffHeader: fmt.Sprintf("--- a/%s\n+++ b/%s", filepath.ToSlash(op.path), filepath.ToSlash(dst)),
				diffBody:   diffBody,
			})
		}
	}
	return plans, nil
}

func readRegularUTF8(root *os.Root, path string) (string, error) {
	f, err := root.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close() //nolint:errcheck // Read-only handle.
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("not a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxPatchFileBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxPatchFileBytes {
		return "", fmt.Errorf("file exceeds %d MiB", maxPatchFileBytes>>20)
	}
	s := string(data)
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return "", errors.New("file is not UTF-8 text")
	}
	return s, nil
}

func applyHunks(path, raw string, hunks []patchHunk) (out []byte, added, removed int, diffBody string, err error) {
	eol := "\n"
	if strings.Contains(raw, "\r\n") {
		eol = "\r\n"
	}
	hasTrailingNL := strings.HasSuffix(raw, "\n")
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	var fileLines []string
	if normalized != "" {
		fileLines = strings.Split(normalized, "\n")
		if hasTrailingNL {
			fileLines = fileLines[:len(fileLines)-1]
		}
	}

	cursor := 0
	var diffParts []string
	for _, h := range hunks {
		pos, err := findHunkMatch(path, fileLines, cursor, h)
		if err != nil {
			return nil, 0, 0, "", err
		}
		fileLines = slices.Replace(fileLines, pos, pos+len(h.old), h.new...)
		cursor = pos + len(h.new)

		var hb strings.Builder
		fmt.Fprintf(&hb, "@@ -%d +%d @@\n", pos+1, pos+1)
		// Emit compact diff lines for dry-run.
		for _, l := range h.old {
			hb.WriteByte('-')
			hb.WriteString(l)
			hb.WriteByte('\n')
		}
		for _, l := range h.new {
			hb.WriteByte('+')
			hb.WriteString(l)
			hb.WriteByte('\n')
		}
		diffParts = append(diffParts, strings.TrimSuffix(hb.String(), "\n"))
		added += len(h.new)
		removed += len(h.old)
	}

	var result strings.Builder
	if len(fileLines) > 0 {
		result.WriteString(strings.Join(fileLines, eol))
		if hasTrailingNL || len(hunks) > 0 && raw == "" {
			result.WriteString(eol)
		}
	}
	return []byte(result.String()), added, removed, strings.Join(diffParts, "\n"), nil
}

func findHunkMatch(path string, fileLines []string, cursor int, h patchHunk) (int, error) {
	if len(h.old) == 0 {
		if h.eof {
			return len(fileLines), nil
		}
		if h.anchor != "" {
			var anchors []int
			for i := cursor; i < len(fileLines); i++ {
				if strings.TrimSpace(fileLines[i]) == h.anchor {
					anchors = append(anchors, i+1)
				}
			}
			if len(anchors) == 0 {
				return 0, fmt.Errorf("%s (hunk line %d): anchor %q not found", path, h.lineNum, h.anchor)
			}
			if len(anchors) > 1 {
				return 0, fmt.Errorf("%s (hunk line %d): anchor %q is ambiguous", path, h.lineNum, h.anchor)
			}
			return anchors[0], nil
		}
		return cursor, nil
	}

	if h.eof {
		pos := len(fileLines) - len(h.old)
		if pos < cursor || !linesEqual(fileLines[pos:pos+len(h.old)], h.old) {
			return 0, fmt.Errorf("%s (hunk line %d): End of File hunk did not match", path, h.lineNum)
		}
		return pos, nil
	}

	searchFrom := cursor
	if h.anchor != "" {
		anchorPos := -1
		for i := cursor; i < len(fileLines); i++ {
			if strings.TrimSpace(fileLines[i]) == h.anchor {
				anchorPos = i + 1
				break
			}
		}
		if anchorPos < 0 {
			return 0, fmt.Errorf("%s (hunk line %d): anchor %q not found", path, h.lineNum, h.anchor)
		}
		searchFrom = anchorPos
	}

	var matches []int
	for i := searchFrom; i+len(h.old) <= len(fileLines); i++ {
		if linesEqual(fileLines[i:i+len(h.old)], h.old) {
			matches = append(matches, i)
		}
	}
	if len(matches) == 0 {
		return 0, fmt.Errorf("%s (hunk line %d): hunk context not found", path, h.lineNum)
	}
	if len(matches) > 1 {
		return 0, fmt.Errorf("%s (hunk line %d): hunk matched %d locations (ambiguous)", path, h.lineNum, len(matches))
	}
	return matches[0], nil
}

func linesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func formatAddedDiff(lines []string) string {
	var sb strings.Builder
	for _, l := range lines {
		sb.WriteByte('+')
		sb.WriteString(l)
		sb.WriteByte('\n')
	}
	return strings.TrimSuffix(sb.String(), "\n")
}

func formatDryRun(plans []plannedPatch) string {
	var sb strings.Builder
	sb.WriteString("dry run:\n")
	for _, p := range plans {
		sb.WriteString(p.summary)
		sb.WriteByte('\n')
	}
	for _, p := range plans {
		if p.diffHeader != "" {
			sb.WriteByte('\n')
			sb.WriteString(p.diffHeader)
			sb.WriteByte('\n')
		}
		if p.diffBody != "" {
			sb.WriteString(p.diffBody)
			sb.WriteByte('\n')
		}
	}
	out := sb.String()
	if len(out) > maxOutput {
		return out[:maxOutput] + "\n[truncated]"
	}
	return strings.TrimSuffix(out, "\n")
}

func applyPlannedPatch(ctx context.Context, root *os.Root, plans []plannedPatch) (string, error) {
	// Execute deletes before adds/updates/moves so moving into a path deleted
	// in the same patch works regardless of section order.
	ordered := make([]plannedPatch, 0, len(plans))
	for _, p := range plans {
		if p.kind == patchDelete {
			ordered = append(ordered, p)
		}
	}
	for _, p := range plans {
		if p.kind != patchDelete {
			ordered = append(ordered, p)
		}
	}
	applied := make([]string, 0, len(ordered))
	remaining := make([]string, 0, len(ordered))
	for _, p := range ordered {
		remaining = append(remaining, p.summary)
	}

	for idx, p := range ordered {
		if err := ctx.Err(); err != nil {
			return "", fmt.Errorf("patch cancelled (applied: %v, remaining: %v): %w", applied, remaining[idx:], err)
		}
		var err error
		switch p.kind {
		case patchAdd:
			err = writeAtomic(root, p.path, p.data)
		case patchDelete:
			err = root.Remove(p.path)
		case patchUpdate:
			if p.moveTo != "" && p.moveTo != p.path {
				err = writeAtomic(root, p.moveTo, p.data)
				if err == nil {
					err = root.Remove(p.path)
				}
			} else {
				err = writeAtomic(root, p.path, p.data)
			}
		}
		if err != nil {
			return "", fmt.Errorf("patch failed on %s (applied: %v, remaining: %v): %w", p.path, applied, remaining[idx:], err)
		}
		applied = append(applied, p.summary)
	}
	return strings.Join(applied, "\n"), nil
}
