package nativetools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
	"go.yaml.in/yaml/v3"
	"golang.org/x/sys/unix"
)

const (
	maxSkillFileBytes        = 128 << 10
	maxSkillFrontmatterBytes = 8 << 10
	maxSkillDescriptionRunes = 500
)

var (
	skillNamePattern   = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	reservedSkillNames = map[string]bool{
		"compact":        true,
		"goal":           true,
		"handoff-review": true,
	}
)

type skillRootSpec struct {
	dir    string
	scope  string
	source string
}

// DiscoverSkills scans project (.agents/.claude/.codex) and user extraRoots
// for SKILL.md files, parsing YAML frontmatter and deduplicating by priority.
func DiscoverSkills(cwd string, extraRoots []string) ([]extensions.Skill, error) {
	var roots []skillRootSpec
	if cwd != "" {
		roots = append(roots,
			skillRootSpec{dir: filepath.Join(cwd, ".agents", "skills"), scope: "project", source: "agents"},
			skillRootSpec{dir: filepath.Join(cwd, ".claude", "skills"), scope: "project", source: "claude"},
			skillRootSpec{dir: filepath.Join(cwd, ".codex", "skills"), scope: "project", source: "codex"},
		)
	}
	for _, dir := range extraRoots {
		if dir == "" {
			continue
		}
		roots = append(roots, skillRootSpec{dir: dir, scope: "user", source: inferSkillSource(dir)})
	}

	seen := map[string]bool{}
	var out []extensions.Skill
	for _, r := range roots {
		entries, err := os.ReadDir(r.dir)
		if err != nil {
			continue // Missing or unreadable root does not hide others.
		}
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() {
				continue
			}
			skillDir := filepath.Join(r.dir, entry.Name())
			skill, _, ok := readSkillFromDir(skillDir, entry.Name(), r.scope, r.source)
			if !ok {
				continue
			}
			if reservedSkillNames[skill.Name] || seen[skill.Name] {
				continue
			}
			seen[skill.Name] = true
			out = append(out, skill)
		}
	}
	return out, nil
}

func inferSkillSource(dir string) string {
	slash := filepath.ToSlash(dir)
	switch {
	case strings.Contains(slash, "/.claude/"):
		return "claude"
	case strings.Contains(slash, "/.codex/"):
		return "codex"
	default:
		return "agents"
	}
}

func readSkillFromDir(skillDir, fallbackName, scope, source string) (extensions.Skill, string, bool) {
	root, err := os.OpenRoot(skillDir)
	if err != nil {
		return extensions.Skill{}, "", false
	}
	defer root.Close() //nolint:errcheck // Read-only root handle.

	f, err := root.OpenFile("SKILL.md", os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return extensions.Skill{}, "", false
	}
	defer f.Close() //nolint:errcheck // Read-only handle.

	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return extensions.Skill{}, "", false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSkillFileBytes+1))
	if err != nil || len(data) > maxSkillFileBytes {
		return extensions.Skill{}, "", false
	}
	raw := string(data)
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return extensions.Skill{}, "", false
	}

	name, desc, body, ok := parseSkillContent(raw, fallbackName)
	if !ok {
		return extensions.Skill{}, "", false
	}
	return extensions.Skill{
		Name:        name,
		Description: desc,
		Path:        filepath.Join(skillDir, "SKILL.md"),
		Dir:         skillDir,
		Scope:       scope,
		Source:      source,
		BodySize:    len(body),
		Enabled:     true,
		Editable:    source == "agents",
	}, body, true
}

func parseSkillContent(raw, fallbackName string) (name, description, body string, ok bool) {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	body = normalized
	if strings.HasPrefix(normalized, "---\n") {
		rest := normalized[4:]
		if len(rest) > maxSkillFrontmatterBytes {
			rest = rest[:maxSkillFrontmatterBytes]
		}
		endIdx := strings.Index(rest, "\n---")
		if endIdx < 0 {
			return "", "", "", false
		}
		fmText := rest[:endIdx]
		after := normalized[4+endIdx+4:]
		after = strings.TrimPrefix(after, "\n")
		body = after

		var fm struct {
			Name        string `yaml:"name"`
			Description string `yaml:"description"`
		}
		if err := yaml.Unmarshal([]byte(fmText), &fm); err != nil {
			return "", "", "", false
		}
		name = strings.TrimSpace(fm.Name)
		description = strings.TrimSpace(fm.Description)
	}
	if name == "" {
		name = fallbackName
	}
	if len(name) == 0 || len(name) > 64 || !skillNamePattern.MatchString(name) {
		return "", "", "", false
	}
	if description == "" {
		description = fallbackSkillDescription(body)
	}
	description = truncateRunes(strings.Join(strings.Fields(description), " "), maxSkillDescriptionRunes)
	body = strings.TrimLeft(body, "\n")
	return name, description, body, true
}

func fallbackSkillDescription(body string) string {
	for line := range strings.SplitSeq(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		trimmed = strings.TrimLeft(trimmed, "#-* ")
		trimmed = strings.TrimSpace(trimmed)
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func truncateRunes(s string, limit int) string {
	if limit <= 0 || len(s) <= limit {
		return s
	}
	count := 0
	for idx := range s {
		if count == limit {
			return s[:idx]
		}
		count++
	}
	return s
}

// SkillsProvider supplies the `skill` tool (skills group).
type SkillsProvider struct {
	ExtraRoots  []string
	Prefs       extensions.SkillPrefRepo
	DisabledFor func(ctx context.Context, req app.StartRequest) (map[string]bool, error)
}

func (SkillsProvider) Name() string { return "skills" }

func (p SkillsProvider) Build(_ context.Context, build extensions.ToolBuild) (extensions.ToolBinding, error) {
	cwd := build.Request.Cwd
	roots := append([]string(nil), p.ExtraRoots...)
	return skillBinding{cwd: cwd, req: build.Request, extraRoots: roots, prefs: p.Prefs, disabledFor: p.DisabledFor}, nil
}

type skillBinding struct {
	cwd         string
	req         app.StartRequest
	extraRoots  []string
	prefs       extensions.SkillPrefRepo
	disabledFor func(ctx context.Context, req app.StartRequest) (map[string]bool, error)
}

func (b skillBinding) Tools() []extensions.Tool {
	return []extensions.Tool{{
		Spec: domain.ModelTool{
			Name:        "skill",
			Description: "Load the full instructions of a skill by name. Use when a task matches a listed skill.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"}},"required":["name"],"additionalProperties":false}`),
		},
		Group:         "skills",
		Timeout:       60 * time.Second,
		NeedsApproval: func(domain.ModelToolCall) bool { return false },
		Execute:       b.execute,
	}}
}

func (b skillBinding) execute(ctx context.Context, call domain.ModelToolCall) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var args struct {
		Name string `json:"name"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(call.Arguments)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&args); err != nil {
		return "", fmt.Errorf("invalid tool arguments: %w", err)
	}
	name := strings.TrimSpace(args.Name)
	if len(name) == 0 || len(name) > 64 || !skillNamePattern.MatchString(name) {
		return "", fmt.Errorf("invalid skill name %q", args.Name)
	}
	skills, err := DiscoverSkills(b.cwd, b.extraRoots)
	if err != nil {
		return "", err
	}
	var disabled map[string]bool
	if b.disabledFor != nil {
		disabled, _ = b.disabledFor(ctx, b.req)
	} else if b.prefs != nil {
		disabled, _ = b.prefs.DisabledSkills(ctx)
	}
	var matched *extensions.Skill
	available := make([]string, 0, min(len(skills), 20))
	for i := range skills {
		if disabled[skills[i].Name] {
			continue
		}
		if len(available) < 20 {
			available = append(available, skills[i].Name)
		}
		if skills[i].Name == name {
			matched = &skills[i]
			break
		}
	}
	if matched == nil {
		if len(available) == 0 {
			return "", fmt.Errorf("unknown skill %q (no skills available)", name)
		}
		return "", fmt.Errorf("unknown skill %q; available: %s", name, strings.Join(available, ", "))
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	_, body, ok := readSkillFromDir(matched.Dir, filepath.Base(matched.Dir), matched.Scope, matched.Source)
	if !ok {
		return "", fmt.Errorf("skill %q could not be read", name)
	}
	return fmt.Sprintf("<skill_content name=%q>\n<skill_resources>\n- %s\n</skill_resources>\n<skill_instructions>\n%s\n</skill_instructions>\n</skill_content>", matched.Name, matched.Dir, strings.TrimRight(body, "\n")), nil
}
