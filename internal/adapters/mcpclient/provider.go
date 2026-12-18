package mcpclient

import (
	"context"
	"errors"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
)

// Provider exposes configured MCP servers as dynamic mcp-group tools. The
// connections are opened lazily in Prepare and skipped entirely when the mcp
// tool group is not selected.
type Provider struct {
	Load  func(context.Context, app.StartRequest) ([]Config, error)
	OAuth *OAuthManager
}

func (Provider) Name() string { return "mcp" }

func (p Provider) Build(_ context.Context, build extensions.ToolBuild) (extensions.ToolBinding, error) {
	if !build.Selected.GroupAllowed("mcp") {
		return emptyBinding{}, nil
	}
	req := build.Request
	load := p.Load
	if load == nil {
		load = func(context.Context, app.StartRequest) ([]Config, error) { return nil, nil }
	}
	dynamic := NewDynamic(providerBaseTools{}, req.Cwd, func(ctx context.Context) ([]Config, error) {
		return load(ctx, req)
	}).WithOAuth(p.OAuth)
	return &dynamicBinding{dynamic: dynamic}, nil
}

type emptyBinding struct{}

func (emptyBinding) Tools() []extensions.Tool { return nil }

type providerBaseTools struct{}

func (providerBaseTools) Definitions() []domain.ModelTool         { return nil }
func (providerBaseTools) NeedsApproval(domain.ModelToolCall) bool { return false }
func (providerBaseTools) Execute(context.Context, domain.ModelToolCall) (string, error) {
	return "", errors.New("unknown tool")
}

type dynamicBinding struct{ dynamic *Dynamic }

func (b *dynamicBinding) Tools() []extensions.Tool {
	definitions := b.dynamic.Definitions()
	out := make([]extensions.Tool, 0, len(definitions))
	for _, spec := range definitions {
		out = append(out, extensions.Tool{
			Spec:          spec,
			Group:         "mcp",
			NeedsApproval: func(domain.ModelToolCall) bool { return true },
			Execute:       b.dynamic.Execute,
		})
	}
	return out
}

func (b *dynamicBinding) Prepare(ctx context.Context) ([]string, error) {
	return b.dynamic.Prepare(ctx)
}
func (b *dynamicBinding) Close() error { return b.dynamic.Close() }
