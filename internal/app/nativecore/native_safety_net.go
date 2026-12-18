package nativecore

import (
	"encoding/json"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type safetyNetVerdict struct {
	needsApproval bool
	reason        string
	approvedHost  string
}

// evaluateSafetyNet decides whether a tool call can execute automatically
// under the "safety-net" permission mode or must prompt the owner with an
// explicit reason badge.
func (r *NativeRuntime) evaluateSafetyNet(call domain.ModelToolCall, defaultNeedsApproval bool) safetyNetVerdict {
	switch call.Name {
	case "bash":
		var args struct {
			Command string `json:"command"`
		}
		if json.Unmarshal(call.Arguments, &args) != nil {
			return safetyNetVerdict{needsApproval: true, reason: "Safety Net: malformed bash arguments"}
		}
		res := domain.ClassifyShellCommand(args.Command)
		if res.Level == domain.ShellSafetySafe {
			return safetyNetVerdict{needsApproval: false}
		}
		return safetyNetVerdict{needsApproval: true, reason: "Safety Net: " + res.Reason}

	case "write", "edit":
		var args struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(call.Arguments, &args) != nil || strings.TrimSpace(args.Path) == "" {
			return safetyNetVerdict{needsApproval: true, reason: "Safety Net: malformed file path"}
		}
		if r.pathInsideWorkspace(args.Path) {
			return safetyNetVerdict{needsApproval: false}
		}
		return safetyNetVerdict{needsApproval: true, reason: "Safety Net: file write outside workspace"}

	case "apply_patch":
		var args struct {
			Input string `json:"input"`
		}
		if json.Unmarshal(call.Arguments, &args) != nil {
			return safetyNetVerdict{needsApproval: true, reason: "Safety Net: malformed patch arguments"}
		}
		paths := patchTargetPaths(args.Input)
		if len(paths) == 0 {
			return safetyNetVerdict{needsApproval: true, reason: "Safety Net: patch target could not be verified"}
		}
		for _, p := range paths {
			if !r.pathInsideWorkspace(p) {
				return safetyNetVerdict{needsApproval: true, reason: "Safety Net: patch writes outside workspace"}
			}
		}
		return safetyNetVerdict{needsApproval: false}

	case "web_fetch":
		var args struct {
			URL string `json:"url"`
		}
		if json.Unmarshal(call.Arguments, &args) != nil {
			return safetyNetVerdict{needsApproval: true, reason: "Safety Net: malformed web_fetch URL"}
		}
		u, err := url.Parse(strings.TrimSpace(args.URL))
		host := strings.ToLower(strings.TrimSpace(u.Hostname()))
		if err != nil || host == "" {
			return safetyNetVerdict{needsApproval: true, reason: "Safety Net: invalid web_fetch URL"}
		}
		r.mu.Lock()
		known := r.approvedHosts[host]
		r.mu.Unlock()
		if known {
			return safetyNetVerdict{needsApproval: false, approvedHost: host}
		}
		return safetyNetVerdict{
			needsApproval: true,
			reason:        "Safety Net: web_fetch to new host " + host,
			approvedHost:  host,
		}

	case "spawn_agent":
		var args struct {
			Worktree bool `json:"worktree"`
		}
		if json.Unmarshal(call.Arguments, &args) == nil && args.Worktree {
			return safetyNetVerdict{needsApproval: true, reason: "Safety Net: worktree creation requires approval"}
		}
		if defaultNeedsApproval {
			return safetyNetVerdict{needsApproval: true, reason: "Safety Net: spawn_agent requires approval"}
		}
		return safetyNetVerdict{needsApproval: false}

	case "workflow":
		var args struct {
			Steps []struct {
				Worktree bool `json:"worktree"`
			} `json:"steps"`
		}
		if json.Unmarshal(call.Arguments, &args) == nil {
			for _, st := range args.Steps {
				if st.Worktree {
					return safetyNetVerdict{needsApproval: true, reason: "Safety Net: workflow worktree step requires approval"}
				}
			}
		}
		if defaultNeedsApproval {
			return safetyNetVerdict{needsApproval: true, reason: "Safety Net: workflow requires approval"}
		}
		return safetyNetVerdict{needsApproval: false}

	default:
		if defaultNeedsApproval {
			return safetyNetVerdict{needsApproval: true, reason: "Safety Net: " + call.Name + " requires approval"}
		}
		return safetyNetVerdict{needsApproval: false}
	}
}

func (r *NativeRuntime) pathInsideWorkspace(raw string) bool {
	cwd := strings.TrimSpace(r.cfg.Cwd)
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsRune(trimmed, 0) {
		return false
	}
	if cwd == "" {
		// Without an explicit workspace root, allow only strictly local relative paths.
		if filepath.IsAbs(trimmed) {
			return false
		}
		return filepath.IsLocal(filepath.Clean(trimmed))
	}
	cleanCwd := filepath.Clean(cwd)
	target := trimmed
	if !filepath.IsAbs(target) {
		target = filepath.Join(cleanCwd, target)
	}
	target = filepath.Clean(target)
	rel, err := filepath.Rel(cleanCwd, target)
	if err != nil {
		return false
	}
	return filepath.IsLocal(rel)
}

func patchTargetPaths(input string) []string {
	var out []string
	for line := range strings.SplitSeq(input, "\n") {
		line = strings.TrimSuffix(line, "\r")
		for _, prefix := range []string{"*** Add File: ", "*** Update File: ", "*** Move to: ", "*** Delete File: "} {
			if rest, ok := strings.CutPrefix(line, prefix); ok {
				p := strings.TrimSpace(rest)
				if p != "" {
					out = append(out, p)
				}
			}
		}
	}
	return out
}
