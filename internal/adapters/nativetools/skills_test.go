package nativetools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestDiscoverSkillsFrontmatterPriorityAndLimits(t *testing.T) {
	cwd := t.TempDir()
	userAgents := filepath.Join(t.TempDir(), ".agents/skills")
	userClaude := filepath.Join(t.TempDir(), ".claude/skills")

	writeSkill := func(root, dirName, content string) {
		t.Helper()
		p := filepath.Join(root, dirName, "SKILL.md")
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}

	// Project agents wins over project claude and user agents.
	writeSkill(filepath.Join(cwd, ".agents/skills"), "alpha", "---\nname: alpha\ndescription: \"Project agents alpha\"\n---\n# Alpha\nBody A")
	writeSkill(filepath.Join(cwd, ".claude/skills"), "alpha", "---\ndescription: Project claude alpha\n---\nBody B")
	writeSkill(userAgents, "alpha", "---\ndescription: User alpha\n---\nBody C")

	// Frontmatter name overrides directory name; multiline description works.
	writeSkill(filepath.Join(cwd, ".claude/skills"), "dir-name", "---\nname: custom-skill\ndescription: >\n  Multi line\n  description here\n---\nCustom body")

	// No frontmatter: fallback description to first non-empty line.
	writeSkill(filepath.Join(cwd, ".codex/skills"), "plain-skill", "# Plain Heading\nFirst useful line\nMore text")

	// Broken YAML: skipped without hiding others.
	writeSkill(filepath.Join(cwd, ".agents/skills"), "broken-yaml", "---\nname: [unclosed\n---\nbody")

	// Reserved names: compact, goal, handoff-review are excluded.
	writeSkill(filepath.Join(cwd, ".agents/skills"), "goal", "---\ndescription: nope\n---\nbody")

	// Oversized (> 128 KiB): excluded.
	writeSkill(filepath.Join(cwd, ".agents/skills"), "too-big", "---\ndescription: big\n---\n"+strings.Repeat("x", 129<<10))

	// Symlinked skill directory: skipped.
	target := filepath.Join(t.TempDir(), "sym")
	if err := os.MkdirAll(target, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "SKILL.md"), []byte("---\ndescription: sym\n---\nbody"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(cwd, ".agents/skills/sym-skill")); err != nil {
		t.Fatal(err)
	}

	// User claude skill not shadowed by project.
	writeSkill(userClaude, "user-only", "---\ndescription: From user claude\n---\nUser body")

	skills, err := DiscoverSkills(cwd, []string{userAgents, userClaude})
	if err != nil {
		t.Fatalf("DiscoverSkills failed: %v", err)
	}

	byName := map[string]extensions.Skill{}
	for _, s := range skills {
		byName[s.Name] = s
	}

	if got := byName["alpha"]; got.Description != "Project agents alpha" || got.Scope != "project" || got.Source != "agents" {
		t.Fatalf("alpha = %+v", got)
	}
	if got := byName["custom-skill"]; got.Description != "Multi line description here" || got.Source != "claude" {
		t.Fatalf("custom-skill = %+v", got)
	}
	if got := byName["plain-skill"]; got.Description != "Plain Heading" || got.Source != "codex" {
		t.Fatalf("plain-skill = %+v", got)
	}
	if got := byName["user-only"]; got.Scope != "user" || got.Source != "claude" {
		t.Fatalf("user-only = %+v", got)
	}
	for _, excluded := range []string{"broken-yaml", "goal", "too-big", "sym-skill", "dir-name"} {
		if _, ok := byName[excluded]; ok {
			t.Fatalf("unexpected skill %q in catalog", excluded)
		}
	}
}

func TestSkillToolLoadsContentAndRejectsTraversal(t *testing.T) {
	cwd := t.TempDir()
	skillDir := filepath.Join(cwd, ".agents/skills/my-skill")
	if err := os.MkdirAll(skillDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: my-skill\ndescription: My skill\n---\nStep 1\nStep 2\n"), 0644); err != nil {
		t.Fatal(err)
	}

	reg := extensions.NewToolRegistry()
	if err := reg.RegisterProvider(SkillsProvider{}); err != nil {
		t.Fatal(err)
	}
	tools, err := reg.Build(context.Background(), extensions.ToolBuild{
		Request: app.StartRequest{Cwd: cwd},
	}, extensions.ToolSelection{})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	if tools.NeedsApproval(domain.ModelToolCall{Name: "skill"}) {
		t.Fatal("skill tool must not require approval")
	}

	raw, _ := json.Marshal(map[string]string{"name": "my-skill"})
	out, err := tools.Execute(context.Background(), domain.ModelToolCall{Name: "skill", Arguments: raw})
	if err != nil {
		t.Fatalf("skill execute failed: %v", err)
	}
	for _, want := range []string{`<skill_content name="my-skill">`, skillDir, "Step 1\nStep 2", `</skill_content>`} {
		if !strings.Contains(out, want) {
			t.Fatalf("output %q missing %q", out, want)
		}
	}

	// Freshness: adding a new skill is visible on next Execute call.
	newDir := filepath.Join(cwd, ".agents/skills/fresh-skill")
	if err := os.MkdirAll(newDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(newDir, "SKILL.md"), []byte("---\ndescription: Fresh\n---\nFresh body"), 0644); err != nil {
		t.Fatal(err)
	}
	rawFresh, _ := json.Marshal(map[string]string{"name": "fresh-skill"})
	outFresh, err := tools.Execute(context.Background(), domain.ModelToolCall{Name: "skill", Arguments: rawFresh})
	if err != nil || !strings.Contains(outFresh, "Fresh body") {
		t.Fatalf("fresh skill failed: %q %v", outFresh, err)
	}

	// Rejects traversal and unknown names.
	for _, bad := range []string{"../secret", "/etc/passwd", "nonexistent"} {
		arg, _ := json.Marshal(map[string]string{"name": bad})
		if _, err := tools.Execute(context.Background(), domain.ModelToolCall{Name: "skill", Arguments: arg}); err == nil {
			t.Fatalf("expected error for skill name %q", bad)
		}
	}
}
