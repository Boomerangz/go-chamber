package mcpclient

import (
	"context"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
)

func TestProviderSkipsDisabledMCPGroupAndLoadsLazily(t *testing.T) {
	registry := extensions.NewToolRegistry()
	loads := 0
	provider := Provider{Load: func(context.Context, app.StartRequest) ([]Config, error) {
		loads++
		return nil, nil
	}}
	if err := registry.RegisterProvider(provider); err != nil {
		t.Fatal(err)
	}
	// read-only does not include the mcp group: no connections, no load.
	readOnly, err := registry.Build(context.Background(), extensions.ToolBuild{Request: app.StartRequest{Cwd: t.TempDir()}}, extensions.ToolSelection{ToolSets: []string{"read-only"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readOnly.(interface {
		Prepare(context.Context) ([]string, error)
	}).Prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	if loads != 0 || len(readOnly.Definitions()) != 0 {
		t.Fatalf("disabled mcp loaded %d times with %d definitions", loads, len(readOnly.Definitions()))
	}

	// The default selection includes mcp; connections open on Prepare, not Build.
	all, err := registry.Build(context.Background(), extensions.ToolBuild{Request: app.StartRequest{Cwd: t.TempDir()}}, extensions.ToolSelection{})
	if err != nil {
		t.Fatal(err)
	}
	if loads != 0 {
		t.Fatalf("load ran during Build: %d", loads)
	}
	if _, err := all.(interface {
		Prepare(context.Context) ([]string, error)
	}).Prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	if loads != 1 {
		t.Fatalf("loads after Prepare = %d", loads)
	}
}
