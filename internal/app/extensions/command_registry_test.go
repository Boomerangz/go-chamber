package extensions

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestCommandRegistryValidationAndLookup(t *testing.T) {
	registry := NewCommandRegistry()
	handler := func(context.Context, CommandInput) (CommandResult, error) {
		return CommandResult{Handled: true, Reply: "ok"}, nil
	}
	if err := registry.RegisterCommand(CommandRegistration{Command: app.Command{Name: "review"}, Handler: handler}); err != nil {
		t.Fatal(err)
	}
	listed := registry.Commands()
	if len(listed) != 1 || listed[0].Name != "review" || listed[0].Insert != "/review" {
		t.Fatalf("commands = %+v", listed)
	}
	if reg, ok := registry.Lookup("review"); !ok || reg.Handler == nil {
		t.Fatal("registered command not found")
	}
	for _, tc := range []struct {
		name string
		reg  CommandRegistration
	}{
		{"bad name", CommandRegistration{Command: app.Command{Name: "Bad Name"}, Handler: handler}},
		{"duplicate", CommandRegistration{Command: app.Command{Name: "review"}, Handler: handler}},
		{"reserved", CommandRegistration{Command: app.Command{Name: "compact"}, Handler: handler}},
		{"reserved goal", CommandRegistration{Command: app.Command{Name: "goal"}, Handler: handler}},
		{"no handler", CommandRegistration{Command: app.Command{Name: "empty"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := registry.RegisterCommand(tc.reg); err == nil {
				t.Fatal("invalid command accepted")
			}
		})
	}
	if reg, ok := registry.Lookup("missing"); ok || reg.Name != "" {
		t.Fatal("unknown command found")
	}
}

func TestPresetCommandExpansionAndDelivery(t *testing.T) {
	registry := NewCommandRegistry()
	cmds := []domain.PresetCommand{
		{Name: "explain", Description: "Explain", ArgumentHint: "<file>", Prompt: "Explain $ARGUMENTS in detail."},
		{Name: "summarize", Prompt: "Summarize this."},
	}
	preset := domain.AgentPreset{ID: "p", Name: "P", Agent: domain.AgentNative, Commands: cmds}
	effective, err := EffectiveCommands(registry, preset)
	if err != nil {
		t.Fatal(err)
	}
	meta := effective.Commands()
	if len(meta) != 2 || meta[0].Insert != "/explain" || meta[1].ArgumentHint != "" {
		t.Fatalf("metadata = %+v", meta)
	}
	reg, _ := effective.Lookup("explain")
	result, err := reg.Handler(context.Background(), CommandInput{Args: "main.go"})
	if err != nil || result.Handled || result.Prompt != "Explain main.go in detail." {
		t.Fatalf("explain result = %+v, %v", result, err)
	}
	reg, _ = effective.Lookup("summarize")
	result, _ = reg.Handler(context.Background(), CommandInput{Args: "these notes"})
	if result.Prompt != "Summarize this.\n\nthese notes" {
		t.Fatalf("summarize prompt = %q", result.Prompt)
	}
	result, _ = reg.Handler(context.Background(), CommandInput{})
	if result.Prompt != "Summarize this." {
		t.Fatalf("empty args prompt = %q", result.Prompt)
	}
	if _, err := PresetCommandRegistration(domain.PresetCommand{Name: "goal", Prompt: "x"}); !errors.Is(err, ErrCommandReserved) {
		t.Fatalf("reserved preset command err = %v", err)
	}
}

func TestEffectiveCommandsOverrideAndParseSlash(t *testing.T) {
	global := NewCommandRegistry()
	hostCalled := false
	if err := global.RegisterCommand(CommandRegistration{Command: app.Command{Name: "review"}, Handler: func(context.Context, CommandInput) (CommandResult, error) {
		hostCalled = true
		return CommandResult{Reply: "host"}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	effective, err := EffectiveCommands(global, domain.AgentPreset{Commands: []domain.PresetCommand{{Name: "review", Prompt: "preset prompt"}}})
	if err != nil {
		t.Fatal(err)
	}
	reg, _ := effective.Lookup("review")
	result, _ := reg.Handler(context.Background(), CommandInput{})
	if result.Prompt != "preset prompt" || hostCalled {
		t.Fatalf("preset command did not override: %+v hostCalled=%v", result, hostCalled)
	}
	if _, ok := global.Lookup("review"); !ok {
		t.Fatal("global registry was mutated")
	}
	reg, _ = global.Lookup("review")
	result, _ = reg.Handler(context.Background(), CommandInput{})
	if result.Reply != "host" || !hostCalled {
		t.Fatalf("global handler lost: %+v", result)
	}

	name, args, ok := ParseSlashCommand("/explain file.go now\nmore")
	if !ok || name != "explain" || args != "file.go now\nmore" {
		t.Fatalf("parse = %q %q %v", name, args, ok)
	}
	if _, _, ok := ParseSlashCommand("plain text"); ok {
		t.Fatal("plain text parsed as command")
	}
	if name, args, ok := ParseSlashCommand("/compact"); !ok || name != "compact" || args != "" {
		t.Fatalf("compact parse = %q %q %v", name, args, ok)
	}
}

type nativePresetLookup map[domain.SessionID]domain.SessionSnapshot

func (f nativePresetLookup) Get(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	s, ok := f[id]
	if !ok {
		return domain.SessionSnapshot{}, app.ErrSessionNotFound
	}
	return s, nil
}

type sliceCommandCatalog struct{ commands []app.Command }

func (c sliceCommandCatalog) Commands(context.Context, domain.AgentKind, string) ([]app.Command, error) {
	return c.commands, nil
}

func TestCompleterCommandsIncludePresetAndRegisteredForNativeOnly(t *testing.T) {
	global := NewCommandRegistry()
	_ = global.RegisterCommand(CommandRegistration{Command: app.Command{Name: "host", Description: "Host command"}, Handler: func(context.Context, CommandInput) (CommandResult, error) {
		return CommandResult{}, nil
	}})
	var logs []string
	presets := NewAgentPresets(nil, nil, nil, NewToolRegistry()).WithLogger(func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	})
	extensions := &Extensions{Commands: global, Presets: presets}
	lookup := nativePresetLookup{
		"native": {ID: "native", Agent: domain.AgentNative, Cwd: "/repo", Preset: "reviewer"},
		"claude": {ID: "claude", Agent: domain.AgentClaude, Cwd: "/repo"},
	}
	catalog := sliceCommandCatalog{commands: []app.Command{
		{Name: "compact", Insert: "/compact"},
		{Name: "explain", Description: "skill explain", Insert: "/explain"},
		{Name: "skill", Description: "A skill", Insert: "/skill"},
	}}
	c := app.NewCompleter(app.CompleterConfig{Sessions: lookup, Files: &fakeFileLister{}, Commands: catalog, Extensions: extensions})
	got, err := c.Commands(context.Background(), "native")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, cmd := range got {
		names = append(names, cmd.Name)
	}
	if strings.Join(names, ",") != "compact,explain,skill,host" {
		t.Fatalf("native commands = %v", names)
	}
	claude, err := c.Commands(context.Background(), "claude")
	if err != nil || len(claude) != 3 || claude[0].Name != "compact" || claude[2].Name != "skill" {
		t.Fatalf("claude commands changed: %+v %v", claude, err)
	}
	// A preset command replaces a discovered skill of the same name.
	memory := newMemoryPresetRepo()
	if err := memory.SaveAgentPreset(context.Background(), "", domain.AgentPreset{
		ID: "custom", Name: "Custom", Agent: domain.AgentNative,
		Commands: []domain.PresetCommand{{Name: "explain", Description: "preset explain", Prompt: "Explain $ARGUMENTS"}},
	}); err != nil {
		t.Fatal(err)
	}
	extensions.Presets = NewAgentPresets(memory, nil, nil, NewToolRegistry()).WithLogger(func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	})
	lookup["custom"] = domain.SessionSnapshot{ID: "custom", Agent: domain.AgentNative, Cwd: "/repo", Preset: "custom"}
	got, err = c.Commands(context.Background(), "custom")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, cmd := range got {
		if cmd.Name == "explain" {
			if cmd.Description != "preset explain" {
				t.Fatalf("skill was not replaced by preset command: %+v", cmd)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("preset command missing: %+v", got)
	}
	if len(logs) == 0 || !strings.Contains(strings.Join(logs, "\n"), "explain") || !strings.Contains(strings.Join(logs, "\n"), "shadows skill") {
		t.Fatalf("collision was not logged: %v", logs)
	}
}
