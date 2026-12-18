package extensions

import (
	"context"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// Extensions is the composition facade passed from cmd to the Native factory
// and the app.Completer. Registries are populated in the composition root (or by
// adapters registering providers), not loaded as dynamic plugins.
type Extensions struct {
	Tools    *ToolRegistry
	Hooks    *HookRunner
	Commands *CommandRegistry
	Presets  *AgentPresets
}

func NewExtensions() *Extensions {
	return &Extensions{Tools: NewToolRegistry(), Hooks: NewHookRunner(), Commands: NewCommandRegistry()}
}

// CommandsForSession returns the global and session-preset slash commands plus the preset logger.
func (e *Extensions) CommandsForSession(ctx context.Context, s domain.SessionSnapshot) ([]app.Command, func(string, ...any)) {
	if e == nil {
		return nil, nil
	}
	var extras []app.Command
	if e.Commands != nil {
		extras = append(extras, e.Commands.Commands()...)
	}
	if e.Presets != nil && s.Preset != "" {
		if preset, resolveErr := e.Presets.ResolveFor(ctx, s, s.Preset); resolveErr == nil {
			extras = append(extras, PresetCommandsMetadata(preset.Commands)...)
		}
	}
	var logf func(string, ...any)
	if e.Presets != nil {
		logf = e.Presets.logf
	}
	return extras, logf
}
