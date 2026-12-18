package extensions

import (
	"context"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestExtensionsFacadeCloneNamesAndDelete(t *testing.T) {
	ext := NewExtensions()
	if ext.Tools == nil || ext.Hooks == nil || ext.Commands == nil {
		t.Fatalf("NewExtensions returned nil registry: %+v", ext)
	}
	if err := ext.Commands.RegisterCommand(CommandRegistration{
		Command: app.Command{Name: "alpha", Description: "a"},
		Handler: func(context.Context, CommandInput) (CommandResult, error) { return CommandResult{}, nil },
	}); err != nil {
		t.Fatal(err)
	}
	if err := ext.Commands.RegisterCommand(CommandRegistration{
		Command: app.Command{Name: "beta", Description: "b"},
		Handler: func(context.Context, CommandInput) (CommandResult, error) { return CommandResult{}, nil },
	}); err != nil {
		t.Fatal(err)
	}
	names := ext.Commands.Names()
	if len(names) != 2 || names[0] != "alpha" || names[1] != "beta" {
		t.Fatalf("Names() = %v", names)
	}

	// HookRunner.Clone preserves registered hooks independently.
	called := 0
	if err := ext.Hooks.Register(Hook{
		Name: "count",
		TurnBefore: func(context.Context, TurnBeforeEvent) (TurnDecision, error) {
			called++
			return TurnDecision{}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	cloned := ext.Hooks.Clone()
	_, _ = cloned.RunTurnBefore(context.Background(), TurnBeforeEvent{SessionID: "s1"})
	if called != 1 {
		t.Fatalf("cloned hook called = %d, want 1", called)
	}

	// CommandsForSession on nil and populated Extensions.
	var nilExt *Extensions
	if cmds, logf := nilExt.CommandsForSession(context.Background(), domain.SessionSnapshot{}); cmds != nil || logf != nil {
		t.Fatalf("nil Extensions CommandsForSession = %v, logf!=nil:%v", cmds, logf != nil)
	}
	repo := newMemoryPresetRepo()
	presets := NewAgentPresets(repo, newMemRepo(), func(context.Context, string) (string, error) {
		return "/repo", nil
	}, ext.Tools)
	ext.Presets = presets
	custom := domain.AgentPreset{
		ID: "custom-ext", Name: "Custom", Agent: domain.AgentNative,
		ToolSets: []string{"read-only"},
		Commands: []domain.PresetCommand{{Name: "hello", Prompt: "Hi $ARGUMENTS"}},
	}
	if err := presets.Save(context.Background(), "", "/repo", "personal", custom); err != nil {
		t.Fatal(err)
	}
	cmds, _ := ext.CommandsForSession(context.Background(), domain.SessionSnapshot{Agent: domain.AgentNative, Cwd: "/repo", Preset: "custom-ext"})
	if len(cmds) != 3 {
		t.Fatalf("CommandsForSession = %+v, want 3", cmds)
	}
	if _, err := presets.ResolveAt(context.Background(), "/repo", "custom-ext"); err != nil {
		t.Fatalf("ResolveAt: %v", err)
	}
	if err := presets.Delete(context.Background(), "", "/repo", "personal", "custom-ext"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := presets.Delete(context.Background(), "", "/repo", "personal", "missing"); err == nil {
		t.Fatal("expected error deleting missing preset")
	}

	// HookRunner.RunStepBefore and HookName helper.
	if HookName("") != "hook" || HookName("my-hook") != "my-hook" {
		t.Fatalf("unexpected HookName")
	}
	if err := ext.Hooks.Register(Hook{
		Name: "step-hook",
		StepBefore: func(context.Context, StepBeforeEvent) (StepDecision, error) {
			return StepDecision{Instructions: "be careful"}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	stepDec, stepFails := ext.Hooks.RunStepBefore(context.Background(), StepBeforeEvent{SessionID: "s1", Step: 1})
	if len(stepFails) != 0 || stepDec.Instructions != "be careful" {
		t.Fatalf("RunStepBefore = %+v, %+v", stepDec, stepFails)
	}

	// ToolRegistry ExecuteImage and DelegateNative paths.
	imgReg := NewToolRegistry()
	if err := imgReg.RegisterProvider(imgTestProvider{
		name: "img",
		tools: []Tool{{
			Spec:  domain.ModelTool{Name: "read_image"},
			Group: "files",
			ExecuteImage: func(context.Context, domain.ModelToolCall) (string, domain.ModelImage, error) {
				return "img-ok", domain.ModelImage{URL: "data:image/png;base64,abc"}, nil
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	built, err := imgReg.Build(context.Background(), ToolBuild{}, ToolSelection{})
	if err != nil {
		t.Fatal(err)
	}
	imgExec := built.(app.NativeImageExecutor)
	txt, img, err := imgExec.ExecuteImage(context.Background(), domain.ModelToolCall{Name: "read_image"})
	if err != nil || txt != "img-ok" || img.URL != "data:image/png;base64,abc" {
		t.Fatalf("ExecuteImage = %q %+v %v", txt, img, err)
	}
	if _, _, err := imgExec.ExecuteImage(context.Background(), domain.ModelToolCall{Name: "missing"}); err == nil {
		t.Fatal("expected error for unknown image tool")
	}
	if delegator, ok := built.(app.NativeDelegationRuntime); ok {
		if _, err := delegator.DelegateNative(context.Background(), app.NativeDelegationInput{}, "t"); err == nil {
			t.Fatal("expected ErrNativeDelegationUnavailable")
		}
	}
}

type imgTestProvider struct {
	name  string
	tools []Tool
}

func (p imgTestProvider) Name() string { return p.name }
func (p imgTestProvider) Build(context.Context, ToolBuild) (ToolBinding, error) {
	return imgTestBinding{tools: p.tools}, nil
}

type imgTestBinding struct{ tools []Tool }

func (b imgTestBinding) Tools() []Tool { return b.tools }
