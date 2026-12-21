package nativetools

import (
	"context"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestChildShellRaisesBudgetOnlyAfterSameCommandWasCut(t *testing.T) {
	for _, mode := range []string{"ordinary", "persistent", "read-only"} {
		if mode == "read-only" && runtime.GOOS != "darwin" {
			continue
		}
		tools := &Tools{Cwd: t.TempDir(), OutputDir: t.TempDir(), UsePersistentShell: func(context.Context) (bool, error) { return mode == "persistent", nil }}
		t.Cleanup(func() { _ = tools.Close() })
		provider := Provider{NewTools: func(app.StartRequest) *Tools { return tools }}
		_, err := provider.Build(t.Context(), extensions.ToolBuild{Conversation: extensions.ConversationMeta{Parent: "child", Depth: 2}})
		if err != nil {
			t.Fatal(err)
		}
		execute := tools.Execute
		if mode == "read-only" {
			execute = tools.ExecuteReadOnlyShell
		}
		for _, tc := range []struct {
			command string
			cut     bool
		}{
			{"printf '%016384d' 1", true},
			{"printf '%016384d' 2", true},
			{"printf '%016384d' 2", false},
			{"printf '%016384d' 2", true},
		} {
			out, err := execute(t.Context(), domain.ModelToolCall{Name: "bash", Arguments: []byte(`{"command":"` + tc.command + `","max_output_bytes":16384}`)})
			if err != nil || strings.Contains(out, "8192 bytes omitted") != tc.cut || !tc.cut && len(out) != 16384 {
				t.Fatalf("mode=%s command=%q want cut=%v got %d bytes, err=%v", mode, tc.command, tc.cut, len(out), err)
			}
		}
	}
}

func TestProviderBuildsWorkspaceToolsWithGroups(t *testing.T) {
	registry := extensions.NewToolRegistry()
	provider := Provider{NewTools: func(req app.StartRequest) *Tools {
		return &Tools{Cwd: req.Cwd, StandaloneChat: req.ChatWorkspace != ""}
	}}
	if err := registry.RegisterProvider(provider); err != nil {
		t.Fatal(err)
	}
	tools, err := registry.Build(context.Background(), extensions.ToolBuild{Request: app.StartRequest{Cwd: t.TempDir()}}, extensions.ToolSelection{})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, def := range tools.Definitions() {
		names = append(names, def.Name)
	}
	for _, want := range []string{"read", "write", "edit", "bash", "ls", "find", "grep"} {
		if !slices.Contains(names, want) {
			t.Errorf("workspace tool %q missing: %v", want, names)
		}
	}
	if shell := tools.(interface {
		ReadOnlyShell() app.NativeReadOnlyShell
	}).ReadOnlyShell(); shell == nil {
		t.Fatal("workspace read-only shell capability lost")
	}

	readOnly, err := registry.Build(context.Background(), extensions.ToolBuild{Request: app.StartRequest{Cwd: t.TempDir()}}, extensions.ToolSelection{ToolSets: []string{"read-only"}})
	if err != nil {
		t.Fatal(err)
	}
	names = nil
	for _, def := range readOnly.Definitions() {
		names = append(names, def.Name)
	}
	if !slices.Equal(names, []string{"read", "ls", "find", "grep"}) {
		t.Fatalf("read-only tools = %v", names)
	}
	if _, err := readOnly.Execute(context.Background(), domain.ModelToolCall{Name: "write", Arguments: []byte(`{"path":"x","content":"y"}`)}); err == nil {
		t.Fatal("write executed in read-only selection")
	}
}
