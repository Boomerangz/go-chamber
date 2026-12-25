package nativetools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/igorzygin/dsx/internal/domain"
)

// A case-insensitive volume can only store one of the two local spellings.
func writeInstructionFixtures(t *testing.T, dir, rule string) []string {
	t.Helper()
	var blocks []string
	for _, name := range []string{"AGENTS.md", "AGENTS.local.md", "agents.local.md"} {
		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if name == "agents.local.md" && errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		body := rule + " " + name
		_, writeErr := f.WriteString(body)
		if err := errors.Join(writeErr, f.Close()); err != nil {
			t.Fatal(err)
		}
		blocks = append(blocks, "Instructions from "+path+":\n"+body+"\n")
	}
	return blocks
}

func TestLocalInstructionsPrecedence(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(root, "project")
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	want := writeInstructionFixtures(t, root, "root-rule")
	want = append(want, writeInstructionFixtures(t, cwd, "project-rule")...)
	text, err := Instructions(cwd)
	if err != nil {
		t.Fatal(err)
	}
	last := -1
	for _, block := range want {
		at := strings.Index(text, block)
		if at <= last {
			t.Fatalf("missing or out-of-order instruction %q in %q", block, text)
		}
		last = at
	}
	if !strings.Contains(text, "more specific AGENTS.md, AGENTS.local.md and agents.local.md files") {
		t.Fatalf("missing nested local instruction guidance: %q", text)
	}
}

func TestLocalInstructionsWithoutAGENTS(t *testing.T) {
	for _, name := range []string{"AGENTS.local.md", "agents.local.md"} {
		t.Run(name, func(t *testing.T) {
			cwd := t.TempDir()
			path := filepath.Join(cwd, name)
			if err := os.WriteFile(path, []byte("local-only-rule"), 0600); err != nil {
				t.Fatal(err)
			}
			text, err := ChatInstructionsWithSkills(cwd, nil)
			if err != nil || !strings.Contains(text, "Instructions from "+path+":\nlocal-only-rule\n") {
				t.Fatalf("instructions %q, err %v", text, err)
			}
		})
	}
}

func TestLocalInstructionsErrors(t *testing.T) {
	for _, name := range []string{"AGENTS.local.md", "agents.local.md"} {
		for _, failure := range []string{"read", "file limit", "total limit"} {
			t.Run(name+"/"+failure, func(t *testing.T) {
				cwd := t.TempDir()
				path := filepath.Join(cwd, name)
				if failure == "read" {
					if err := os.Mkdir(path, 0700); err != nil {
						t.Fatal(err)
					}
				} else {
					size := 128<<10 + 1
					if failure == "total limit" {
						size = 128 << 10
						if err := os.WriteFile(filepath.Join(cwd, "AGENTS.md"), []byte(strings.Repeat("a", size)), 0600); err != nil {
							t.Fatal(err)
						}
					}
					if err := os.WriteFile(path, []byte(strings.Repeat("b", size)), 0600); err != nil {
						t.Fatal(err)
					}
				}
				text, err := ChatInstructionsWithSkills(cwd, nil)
				if err == nil || text != "" {
					t.Fatalf("expected error and no partial instructions, got %d bytes, %v", len(text), err)
				}
			})
		}
	}
}

func TestChatInstructionsIgnoreParentProject(t *testing.T) {
	root := t.TempDir()
	chat := filepath.Join(root, "chat")
	if err := os.Mkdir(chat, 0700); err != nil {
		t.Fatal(err)
	}
	writeInstructionFixtures(t, root, "parent-project-rule")
	want := writeInstructionFixtures(t, chat, "private-chat-rule")
	text, err := ChatInstructionsWithSkills(chat, nil)
	if err != nil || !strings.Contains(text, "private-chat-rule") || strings.Contains(text, "parent-project-rule") {
		t.Fatalf("chat instructions %q, %v", text, err)
	}
	for _, block := range want {
		if !strings.Contains(text, block) {
			t.Fatalf("missing chat instruction %q in %q", block, text)
		}
	}
}

func TestChatShellDoesNotDiscoverParentRepository(t *testing.T) {
	root := t.TempDir()
	if output, err := exec.CommandContext(t.Context(), "git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %s: %v", output, err)
	}
	chat := filepath.Join(root, "chat")
	if err := os.Mkdir(chat, 0700); err != nil {
		t.Fatal(err)
	}
	tools := &Tools{Cwd: chat, StandaloneChat: true}
	output, err := tools.shell(t.Context(), "git rev-parse --show-toplevel", 0, shellOutputLimit, false)
	if err == nil || !strings.Contains(output, "not a git repository") {
		t.Fatalf("git discovered parent repository: %q, %v", output, err)
	}
}

func TestGrepGroupsMatchingLinesByFile(t *testing.T) {
	tools := &Tools{Cwd: t.TempDir()}
	for name, text := range map[string]string{"a.go": "needle\nother\n  needle\n", "b.go": "other", "c.go": "needle:2"} {
		if err := os.WriteFile(filepath.Join(tools.Cwd, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := tools.Execute(t.Context(), domain.ModelToolCall{Name: "grep", Arguments: []byte(`{"pattern":"needle"}`)})
	if err != nil || got != "a.go\n1:needle\n3:  needle\nc.go\n1:needle:2\n" {
		t.Fatalf("grep: %q %v", got, err)
	}
}

func TestDiscoveryAndWorkspaceInstructions(t *testing.T) {
	root := t.TempDir()
	for name, text := range map[string]string{"AGENTS.md": "Use Go tests.", "main.go": "package main\n// needle\n", ".agents/skills/check/SKILL.md": "---\nname: check\ndescription: Run checks\n---\nCheck carefully."} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	instructions, err := Instructions(root)
	if err != nil || !strings.Contains(instructions, "Use Go tests.") || !strings.Contains(instructions, "check/SKILL.md") {
		t.Fatalf("%s %v", instructions, err)
	}
	tools := &Tools{Cwd: root}
	for _, tc := range []struct{ name, args, want string }{{"ls", `{"path":"."}`, "main.go"}, {"find", `{"pattern":"*.go"}`, "main.go"}, {"grep", `{"pattern":"needle"}`, "main.go\n2:"}} {
		out, err := tools.Execute(context.Background(), domain.ModelToolCall{Name: tc.name, Arguments: json.RawMessage(tc.args)})
		if err != nil || !strings.Contains(out, tc.want) {
			t.Fatalf("%s: %s %v", tc.name, out, err)
		}
		if tools.NeedsApproval(domain.ModelToolCall{Name: tc.name}) {
			t.Fatal("read-only tool asked permission")
		}
	}
}

func TestSkillCommandsMatchInstructionsAndDeduplicate(t *testing.T) {
	root, global := t.TempDir(), t.TempDir()
	for name, body := range map[string]string{
		".agents/skills/chart/SKILL.md":          "---\nname: chart\ndescription: Plot metrics\n---\nprimary",
		".claude/skills/chart/SKILL.md":          "---\ndescription: Other chart\n---\nsecondary",
		".codex/skills/compact/SKILL.md":         "reserved",
		".agents/skills/handoff-review/SKILL.md": "reserved review handoff",
	} {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	p := filepath.Join(global, "review", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("---\ndescription: Review changes\n---\nreview"), 0644); err != nil {
		t.Fatal(err)
	}
	commands, err := SkillCommands(root, []string{global})
	if err != nil || len(commands) != 2 {
		t.Fatalf("commands=%+v err=%v", commands, err)
	}
	if commands[0].Name != "chart" || commands[0].Insert != "/chart" || commands[0].Description != "Plot metrics" || commands[1].Insert != "/review" {
		t.Fatalf("%+v", commands)
	}
	instructions, err := InstructionsWithSkills(root, []string{global})
	if err != nil || !strings.Contains(instructions, "/chart") || strings.Contains(instructions, "Other chart") || strings.Contains(instructions, "/handoff-review") || !strings.Contains(instructions, p) {
		t.Fatalf("instructions=%s err=%v", instructions, err)
	}
}

func TestUnreadableSkillDoesNotHideOthers(t *testing.T) {
	cwd := t.TempDir()
	good := filepath.Join(cwd, ".claude/skills/good")
	broken := filepath.Join(cwd, ".claude/skills/broken")
	for _, dir := range []string{good, broken} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(good, "SKILL.md"), []byte("description: works\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(cwd, "missing"), filepath.Join(broken, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	commands, err := SkillCommands(cwd, nil)
	if err != nil || len(commands) != 1 || commands[0].Name != "good" {
		t.Fatalf("commands = %+v, err = %v", commands, err)
	}
}
