package nativetools

import (
	"context"
	"errors"

	"github.com/igorzygin/go-chamber/internal/app"
)

var toolGroups = map[string]string{
	"read": "files", "read_image": "files", "write": "files", "edit": "files", "apply_patch": "files", "ls": "files", "find": "files", "grep": "files",
	"bash": "shell",
}

// Provider registers the workspace filesystem and shell tools.
type Provider struct {
	NewTools func(app.StartRequest) *Tools
}

func (Provider) Name() string { return "workspace" }

func (p Provider) Build(_ context.Context, build app.ToolBuild) (app.ToolBinding, error) {
	if p.NewTools == nil {
		return nil, errors.New("workspace tools provider is not configured")
	}
	tools := p.NewTools(build.Request)
	if tools == nil {
		return nil, errors.New("workspace tools provider returned no tools")
	}
	tools.DisableReadImage = !build.ModelSupportsImages
	return app.LegacyBinding(tools, toolGroups, nil), nil
}
