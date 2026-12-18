package nativetools

import (
	"context"
	"slices"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
)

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
