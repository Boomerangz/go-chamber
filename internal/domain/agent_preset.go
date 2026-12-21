package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
)

var (
	ErrInvalidAgentPreset = errors.New("invalid agent preset")
	ErrPresetUnsupported  = errors.New("agent presets are only supported for Native")
)

// HookEvent names a point in the Native turn lifecycle where a hook runs.
type HookEvent string

const (
	HookTurnBefore HookEvent = "turn.before"
	HookTurnAfter  HookEvent = "turn.after"
	HookStepBefore HookEvent = "step.before"
	HookStepAfter  HookEvent = "step.after"
	HookToolBefore HookEvent = "tool.before"
	HookToolAfter  HookEvent = "tool.after"
)

func (e HookEvent) Valid() bool {
	switch e {
	case HookTurnBefore, HookTurnAfter, HookStepBefore, HookStepAfter, HookToolBefore, HookToolAfter:
		return true
	}
	return false
}

type PresetID string

var (
	presetIDPattern     = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)
	presetToolName      = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	presetCommandName   = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)
	presetMaxTotalBytes = 64 << 10
)

const (
	PresetNameLimit        = 80
	PresetInstructionsMax  = 32 << 10
	PresetCommandsMax      = 32
	PresetCommandPromptMax = 16 << 10
	PresetHooksMax         = 16
	PresetHookArgsMax      = 32
	PresetHookToolsMax     = 32
	PresetHookTimeoutMax   = 60
)

// ValidPresetID reports whether id can name a stored preset.
func ValidPresetID(id string) bool { return presetIDPattern.MatchString(id) }

// ReservedCommand reports whether name is handled by the runtime itself and
// may not be claimed by a preset or registry.
func ReservedCommand(name string) bool {
	switch name {
	case "compact", "goal", "handoff-review":
		return true
	}
	return false
}

type PresetCommand struct {
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
	ArgumentHint string `json:"argumentHint,omitempty"`
	Prompt       string `json:"prompt"`
}

type PresetHook struct {
	ID             string    `json:"id,omitempty"`
	Name           string    `json:"name,omitempty"`
	Event          HookEvent `json:"event"`
	Command        string    `json:"command"`
	Args           []string  `json:"args,omitempty"`
	TimeoutSeconds int       `json:"timeoutSeconds,omitempty"` // 1..60, default 10
	Tools          []string  `json:"tools,omitempty"`          // optional glob filters for tool.before/tool.after
	Enabled        *bool     `json:"enabled,omitempty"`        // nil = enabled
}

// IsEnabled reports whether the hook is active (nil defaults to true).
func (h PresetHook) IsEnabled() bool {
	return h.Enabled == nil || *h.Enabled
}

// MatchesTool reports whether a tool.before/tool.after hook applies to toolName.
// An empty Tools list matches every tool.
func (h PresetHook) MatchesTool(toolName string) bool {
	if len(h.Tools) == 0 {
		return true
	}
	for _, pattern := range h.Tools {
		if matched, err := path.Match(pattern, toolName); err == nil && matched {
			return true
		}
	}
	return false
}

// ValidateHook checks the value invariants of a command hook definition.
func ValidateHook(hook PresetHook) error {
	if hook.ID != "" && !presetIDPattern.MatchString(hook.ID) {
		return errors.New("id must use 1-32 lowercase letters, digits, hyphens or underscores")
	}
	if !hook.Event.Valid() {
		return fmt.Errorf("unknown event %q", hook.Event)
	}
	if hook.Command == "" || strings.TrimSpace(hook.Command) != hook.Command {
		return errors.New("needs a command without surrounding spaces")
	}
	if len(hook.Args) > PresetHookArgsMax {
		return errors.New("too many arguments")
	}
	for _, arg := range hook.Args {
		if len(arg) > 4096 || strings.ContainsRune(arg, 0) {
			return errors.New("invalid argument")
		}
	}
	if hook.TimeoutSeconds < 0 || hook.TimeoutSeconds > PresetHookTimeoutMax {
		return fmt.Errorf("timeout must be 1-%d seconds", PresetHookTimeoutMax)
	}
	if len(hook.Name) > PresetNameLimit {
		return errors.New("name is too long")
	}
	if len(hook.Tools) > PresetHookToolsMax {
		return fmt.Errorf("at most %d tool patterns are allowed", PresetHookToolsMax)
	}
	for _, pattern := range hook.Tools {
		if pattern == "" || strings.TrimSpace(pattern) != pattern || len(pattern) > 64 || strings.ContainsRune(pattern, '/') {
			return fmt.Errorf("invalid tool pattern %q", pattern)
		}
		if _, err := path.Match(pattern, "tool"); err != nil {
			return fmt.Errorf("invalid tool glob pattern %q: %w", pattern, err)
		}
	}
	return nil
}

type AgentPreset struct {
	ID           PresetID        `json:"id"`
	Name         string          `json:"name"`
	Description  string          `json:"description,omitempty"`
	Agent        AgentKind       `json:"agent"` // v1: only "native"
	Instructions string          `json:"instructions,omitempty"`
	ToolSets     []string        `json:"toolSets,omitempty"`
	ExcludeTools []string        `json:"excludeTools,omitempty"`
	Commands     []PresetCommand `json:"commands,omitempty"`
	Hooks        []PresetHook    `json:"hooks,omitempty"`
}

// Validate checks the preset's value invariants. Tool set existence is
// checked by the app service against the tool registry.
func (p AgentPreset) Validate() error {
	switch {
	case !ValidPresetID(string(p.ID)):
		return fmt.Errorf("%w: use 1-32 lowercase letters, digits, hyphens or underscores for the id", ErrInvalidAgentPreset)
	case strings.TrimSpace(p.Name) != p.Name || p.Name == "" || len(p.Name) > PresetNameLimit:
		return fmt.Errorf("%w: name must be 1-%d characters without surrounding spaces", ErrInvalidAgentPreset, PresetNameLimit)
	case len(p.Description) > 1024:
		return fmt.Errorf("%w: description exceeds 1024 bytes", ErrInvalidAgentPreset)
	case p.Agent != AgentNative:
		return fmt.Errorf("%w: agent must be native", ErrInvalidAgentPreset)
	case len(p.Instructions) > PresetInstructionsMax:
		return fmt.Errorf("%w: instructions exceed %d bytes", ErrInvalidAgentPreset, PresetInstructionsMax)
	case len(p.ToolSets) > 32:
		return fmt.Errorf("%w: too many tool sets", ErrInvalidAgentPreset)
	case len(p.ExcludeTools) > 256:
		return fmt.Errorf("%w: too many excluded tools", ErrInvalidAgentPreset)
	}
	seenSets := map[string]bool{}
	for _, name := range p.ToolSets {
		if !presetIDPattern.MatchString(name) || seenSets[name] {
			return fmt.Errorf("%w: invalid or duplicate tool set %q", ErrInvalidAgentPreset, name)
		}
		seenSets[name] = true
	}
	seenTools := map[string]bool{}
	for _, name := range p.ExcludeTools {
		if !presetToolName.MatchString(name) || seenTools[name] {
			return fmt.Errorf("%w: invalid or duplicate excluded tool %q", ErrInvalidAgentPreset, name)
		}
		seenTools[name] = true
	}
	if len(p.Commands) > PresetCommandsMax {
		return fmt.Errorf("%w: at most %d commands are allowed", ErrInvalidAgentPreset, PresetCommandsMax)
	}
	seenCommands := map[string]bool{}
	for _, cmd := range p.Commands {
		if !presetCommandName.MatchString(cmd.Name) || ReservedCommand(cmd.Name) || seenCommands[cmd.Name] {
			return fmt.Errorf("%w: invalid, reserved or duplicate command %q", ErrInvalidAgentPreset, cmd.Name)
		}
		seenCommands[cmd.Name] = true
		if strings.TrimSpace(cmd.Prompt) == "" || len(cmd.Prompt) > PresetCommandPromptMax {
			return fmt.Errorf("%w: command %q needs a prompt of at most %d bytes", ErrInvalidAgentPreset, cmd.Name, PresetCommandPromptMax)
		}
		if len(cmd.Description) > 1024 || len(cmd.ArgumentHint) > 256 {
			return fmt.Errorf("%w: command %q description or argument hint is too long", ErrInvalidAgentPreset, cmd.Name)
		}
	}
	if len(p.Hooks) > PresetHooksMax {
		return fmt.Errorf("%w: at most %d hooks are allowed", ErrInvalidAgentPreset, PresetHooksMax)
	}
	for i, hook := range p.Hooks {
		if err := ValidateHook(hook); err != nil {
			return fmt.Errorf("%w: hook %d %v", ErrInvalidAgentPreset, i, err)
		}
	}
	raw, err := json.Marshal(p)
	if err != nil || len(raw) > presetMaxTotalBytes {
		return fmt.Errorf("%w: preset exceeds %d bytes", ErrInvalidAgentPreset, presetMaxTotalBytes)
	}
	return nil
}

func (s *Session) Preset() string { return string(s.preset) }

// SetPreset records the session's agent preset. An empty value restores the
// runtime's standard behaviour; non-Native sessions cannot select presets.
func (s *Session) SetPreset(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		s.preset = ""
		return nil
	}
	if s.agent != AgentNative {
		return fmt.Errorf("%w: session agent is %s", ErrPresetUnsupported, s.agent)
	}
	if !ValidPresetID(id) {
		return fmt.Errorf("%w: invalid preset id %q", ErrInvalidAgentPreset, id)
	}
	s.preset = PresetID(id)
	return nil
}
