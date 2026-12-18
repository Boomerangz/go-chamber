package review

import (
	"slices"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"
)

type WalkthroughHunk struct {
	Path     string `json:"path"`
	Diff     string `json:"diff"`
	Outdated bool   `json:"outdated,omitempty"`
}

type walkthroughInputHunk struct {
	ID int `json:"id"`
	WalkthroughHunk
}

func walkthroughHunks(files []app.ChangeSnapshotFile) []walkthroughInputHunk {
	var hunks []walkthroughInputHunk
	for _, file := range files {
		lines := strings.SplitAfter(file.Diff, "\n")
		appendHunk := func(patch string) {
			hunks = append(hunks, walkthroughInputHunk{ID: len(hunks) + 1, WalkthroughHunk: WalkthroughHunk{Path: file.Path, Diff: patch}})
		}
		start := -1
		for i, line := range lines {
			if !strings.HasPrefix(line, "@@ ") {
				continue
			}
			if start >= 0 {
				appendHunk(strings.Join(lines[start:i], ""))
			} else if meta := walkthroughMetadata(lines[:i]); meta != "" {
				appendHunk(meta)
			}
			start = i
		}
		if start == -1 {
			appendHunk(file.Diff)
		} else {
			appendHunk(strings.Join(lines[start:], ""))
		}
	}
	return hunks
}

// A mode change or rename can accompany a textual patch. Keep that Git
// operation independently of the line changes and blob hashes.
func walkthroughMetadata(lines []string) string {
	var meta strings.Builder
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "old mode "), strings.HasPrefix(line, "new mode "),
			strings.HasPrefix(line, "rename from "), strings.HasPrefix(line, "rename to "),
			strings.HasPrefix(line, "copy from "), strings.HasPrefix(line, "copy to "):
			meta.WriteString(line)
		}
	}
	if meta.Len() > 0 {
		return lines[0] + meta.String()
	}
	return ""
}

type walkthroughHunkKey struct {
	path, text string
}

func (h WalkthroughHunk) key() walkthroughHunkKey {
	text := h.Diff
	if header, body, ok := strings.Cut(text, "\n"); ok && strings.HasPrefix(header, "@@ ") {
		// The hunk body and section stay meaningful when the line numbers move.
		if _, section, ok := strings.Cut(header[3:], " @@"); ok {
			text = section + "\n" + body
		}
	}
	return walkthroughHunkKey{h.Path, text}
}

func recheckWalkthroughHunks(state WalkthroughState, current []walkthroughInputHunk) WalkthroughState {
	currentByKey := make(map[walkthroughHunkKey][]int, len(current))
	for index, hunk := range current {
		key := hunk.key()
		currentByKey[key] = append(currentByKey[key], index)
	}
	previousCounts := make(map[walkthroughHunkKey]int)
	for _, step := range state.Steps {
		for _, hunk := range step.Hunks {
			previousCounts[hunk.key()]++
		}
	}
	for _, hunk := range state.UncoveredHunks {
		previousCounts[hunk.key()]++
	}
	covered := make([]bool, len(current))
	state.Steps = slices.Clone(state.Steps)
	for i := range state.Steps {
		step := &state.Steps[i]
		step.Hunks = slices.Clone(step.Hunks)
		for j, saved := range step.Hunks {
			key := saved.key()
			index := matchingWalkthroughHunk(saved, current, currentByKey[key], covered, previousCounts[key])
			if index < 0 {
				step.Hunks[j].Outdated, step.Outdated = true, true
				continue
			}
			step.Hunks[j] = current[index].WalkthroughHunk
			covered[index] = true
		}
	}
	state.UncoveredHunks = uncoveredWalkthroughHunks(current, covered)
	state.Uncovered = walkthroughPaths(state.UncoveredHunks)
	return state
}

func matchingWalkthroughHunk(saved WalkthroughHunk, current []walkthroughInputHunk, matches []int, covered []bool, previousCount int) int {
	if len(matches) != previousCount {
		return -1 // Identical copies appeared or disappeared.
	}
	for _, i := range matches {
		if !covered[i] && (previousCount == 1 || current[i].Diff == saved.Diff) {
			return i
		}
	}
	return -1
}

func uncoveredWalkthroughHunks(hunks []walkthroughInputHunk, covered []bool) []WalkthroughHunk {
	var remaining []WalkthroughHunk
	for i, hunk := range hunks {
		if !covered[i] {
			remaining = append(remaining, hunk.WalkthroughHunk)
		}
	}
	return remaining
}

func walkthroughPaths(hunks []WalkthroughHunk) []string {
	var paths []string
	seen := make(map[string]bool)
	for _, hunk := range hunks {
		if !seen[hunk.Path] {
			paths = append(paths, hunk.Path)
			seen[hunk.Path] = true
		}
	}
	return paths
}
