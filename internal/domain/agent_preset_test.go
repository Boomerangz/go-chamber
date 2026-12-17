package domain

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func validPreset() AgentPreset {
	return AgentPreset{
		ID: "custom", Name: "Custom", Agent: AgentNative,
		Instructions: "Be careful.",
		ToolSets:     []string{"read-only"},
		ExcludeTools: []string{"bash", "mcp_server_tool"},
		Commands: []PresetCommand{{
			Name: "explain", Description: "Explain code", ArgumentHint: "<file>", Prompt: "Explain $ARGUMENTS carefully.",
		}},
		Hooks: []PresetHook{{Name: "guard", Event: HookToolBefore, Command: "/bin/echo", Args: []string{"{}"}, TimeoutSeconds: 5}},
	}
}

func TestAgentPresetValidate(t *testing.T) {
	if err := validPreset().Validate(); err != nil {
		t.Fatalf("valid preset rejected: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*AgentPreset)
	}{
		{"bad id", func(p *AgentPreset) { p.ID = "Bad ID" }},
		{"empty name", func(p *AgentPreset) { p.Name = "" }},
		{"padded name", func(p *AgentPreset) { p.Name = " name" }},
		{"long name", func(p *AgentPreset) { p.Name = strings.Repeat("a", PresetNameLimit+1) }},
		{"wrong agent", func(p *AgentPreset) { p.Agent = AgentClaude }},
		{"long instructions", func(p *AgentPreset) { p.Instructions = strings.Repeat("x", PresetInstructionsMax+1) }},
		{"bad tool set", func(p *AgentPreset) { p.ToolSets = []string{"Bad Set"} }},
		{"duplicate tool set", func(p *AgentPreset) { p.ToolSets = []string{"default", "default"} }},
		{"bad excluded tool", func(p *AgentPreset) { p.ExcludeTools = []string{"bad tool"} }},
		{"duplicate excluded tool", func(p *AgentPreset) { p.ExcludeTools = []string{"read", "read"} }},
		{"too many commands", func(p *AgentPreset) {
			var commands []PresetCommand
			for i := range PresetCommandsMax + 1 {
				commands = append(commands, PresetCommand{Name: "cmd" + string(rune('a'+i%26)) + string(rune('a'+i/26)), Prompt: "p"})
			}
			p.Commands = commands
		}},
		{"reserved command", func(p *AgentPreset) { p.Commands = []PresetCommand{{Name: "goal", Prompt: "x"}} }},
		{"duplicate command", func(p *AgentPreset) {
			p.Commands = []PresetCommand{{Name: "one", Prompt: "a"}, {Name: "one", Prompt: "b"}}
		}},
		{"empty prompt", func(p *AgentPreset) { p.Commands = []PresetCommand{{Name: "one", Prompt: " "}} }},
		{"long prompt", func(p *AgentPreset) {
			p.Commands = []PresetCommand{{Name: "one", Prompt: strings.Repeat("x", PresetCommandPromptMax+1)}}
		}},
		{"bad hook event", func(p *AgentPreset) { p.Hooks = []PresetHook{{Event: "turn.unknown", Command: "/bin/true"}} }},
		{"padded hook command", func(p *AgentPreset) { p.Hooks = []PresetHook{{Event: HookTurnBefore, Command: " /bin/true "}} }},
		{"hook timeout", func(p *AgentPreset) {
			p.Hooks = []PresetHook{{Event: HookTurnBefore, Command: "/bin/true", TimeoutSeconds: 61}}
		}},
		{"too many hook args", func(p *AgentPreset) {
			args := make([]string, PresetHookArgsMax+1)
			p.Hooks = []PresetHook{{Event: HookTurnBefore, Command: "/bin/true", Args: args}}
		}},
		{"too many hooks", func(p *AgentPreset) {
			hooks := make([]PresetHook, PresetHooksMax+1)
			for i := range hooks {
				hooks[i] = PresetHook{Event: HookTurnBefore, Command: "/bin/true"}
			}
			p.Hooks = hooks
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			preset := validPreset()
			tc.mutate(&preset)
			if err := preset.Validate(); !errors.Is(err, ErrInvalidAgentPreset) {
				t.Fatalf("Validate() = %v, want ErrInvalidAgentPreset", err)
			}
		})
	}
}

func TestHookEventValid(t *testing.T) {
	for _, event := range []HookEvent{HookTurnBefore, HookTurnAfter, HookStepBefore, HookStepAfter, HookToolBefore, HookToolAfter} {
		if !event.Valid() {
			t.Errorf("%q is invalid", event)
		}
	}
	if HookEvent("other").Valid() {
		t.Fatal("unknown hook event accepted")
	}
}

func TestSessionPresetSnapshotForkAndRestore(t *testing.T) {
	s, err := NewSession("s1", AgentNative, "/p")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetPreset("reviewer"); err != nil {
		t.Fatal(err)
	}
	if s.Preset() != "reviewer" || s.Snapshot().Preset != "reviewer" {
		t.Fatalf("preset not set: %q %+v", s.Preset(), s.Snapshot())
	}
	raw, err := json.Marshal(s.Snapshot())
	if err != nil || !strings.Contains(string(raw), `"preset":"reviewer"`) {
		t.Fatalf("snapshot JSON = %s, %v", raw, err)
	}
	restored, err := RestoreSession(s.Snapshot())
	if err != nil || restored.Preset() != "reviewer" {
		t.Fatalf("restored preset = %q, %v", restored.Preset(), err)
	}
	if err := s.RuntimeAttached("journal"); err != nil {
		t.Fatal(err)
	}
	fork, err := NewForkSession("f1", s)
	if err != nil || fork.Preset() != "reviewer" {
		t.Fatalf("fork preset = %q, %v", fork.Preset(), err)
	}
	cross, err := NewForkSession("f2", s, AgentCodex)
	if err != nil || cross.Preset() != "" {
		t.Fatalf("cross-agent fork preset = %q, %v", cross.Preset(), err)
	}
	if err := s.SetPreset(""); err != nil || s.Preset() != "" {
		t.Fatalf("clearing preset: %q %v", s.Preset(), err)
	}
	if err := s.SetPreset("Invalid ID"); !errors.Is(err, ErrInvalidAgentPreset) {
		t.Fatalf("invalid preset err = %v", err)
	}
	claude, _ := NewSession("c", AgentClaude, "/p")
	if err := claude.SetPreset("reviewer"); !errors.Is(err, ErrPresetUnsupported) {
		t.Fatalf("non-native preset err = %v", err)
	}
	var legacy SessionSnapshot
	if err := json.Unmarshal([]byte(`{"id":"old","agent":"claude","cwd":"/p"}`), &legacy); err != nil || legacy.Preset != "" {
		t.Fatalf("legacy snapshot = %+v, %v", legacy, err)
	}
}
