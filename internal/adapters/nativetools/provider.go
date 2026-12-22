package nativetools

import (
	"context"
	"errors"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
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

func (p Provider) Build(_ context.Context, build extensions.ToolBuild) (extensions.ToolBinding, error) {
	if p.NewTools == nil {
		return nil, errors.New("workspace tools provider is not configured")
	}
	tools := p.NewTools(build.Request)
	if tools == nil {
		return nil, errors.New("workspace tools provider returned no tools")
	}
	tools.DisableReadImage = !build.ModelSupportsImages
	tools.subagent = build.Conversation.Parent != "" || build.Conversation.Depth > 0
	if tools.SessionID == "" {
		tools.SessionID = build.Request.SessionID
	}
	return workspaceBinding{inner: extensions.LegacyBinding(tools, toolGroups, nil)}, nil
}

type workspaceBinding struct {
	inner extensions.ToolBinding
}

func (b workspaceBinding) Tools() []extensions.Tool {
	tools := b.inner.Tools()
	for i := range tools {
		if tools[i].Spec.Name != "bash" {
			tools[i].Timeout = 60 * time.Second
		}
	}
	return tools
}

func (b workspaceBinding) Close() error {
	if closer, ok := b.inner.(interface{ Close() error }); ok {
		return closer.Close()
	}
	return nil
}

func (b workspaceBinding) ReadOnlyShell() app.NativeReadOnlyShell {
	if shell, ok := b.inner.(interface {
		ReadOnlyShell() app.NativeReadOnlyShell
	}); ok {
		return shell.ReadOnlyShell()
	}
	return nil
}
