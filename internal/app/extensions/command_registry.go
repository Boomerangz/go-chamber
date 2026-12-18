package extensions

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	ErrInvalidCommand  = errors.New("invalid command")
	ErrCommandReserved = errors.New("command name is reserved")
)

var commandNamePattern = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

type CommandInput struct {
	SessionID domain.SessionID
	TurnID    domain.TurnID
	Cwd       string
	PresetID  string
	Args      string // everything after the command name
}

type CommandResult struct {
	Handled bool   `json:"handled,omitempty"`
	Reply   string `json:"reply,omitempty"`
	Prompt  string `json:"prompt,omitempty"`
}

type CommandHandler func(context.Context, CommandInput) (CommandResult, error)

type CommandRegistration struct {
	app.Command
	Handler CommandHandler
}

type CommandRegistry struct {
	mu     sync.RWMutex
	byName map[string]CommandRegistration
	order  []string
}

func NewCommandRegistry() *CommandRegistry {
	return &CommandRegistry{byName: map[string]CommandRegistration{}}
}

func (r *CommandRegistry) RegisterCommand(reg CommandRegistration) error {
	if r == nil {
		return errors.New("nil command registry")
	}
	if err := validateCommandRegistration(reg); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.byName[reg.Name]; exists {
		return fmt.Errorf("%w: command %q is already registered", ErrInvalidCommand, reg.Name)
	}
	r.insertLocked(reg)
	return nil
}

func validateCommandRegistration(reg CommandRegistration) error {
	switch {
	case !commandNamePattern.MatchString(reg.Name):
		return fmt.Errorf("%w: use 1-32 lowercase letters, digits, hyphens or underscores", ErrInvalidCommand)
	case domain.ReservedCommand(reg.Name):
		return fmt.Errorf("%w: %s", ErrCommandReserved, reg.Name)
	case reg.Handler == nil:
		return fmt.Errorf("%w: command %q needs a handler", ErrInvalidCommand, reg.Name)
	}
	return nil
}

func (r *CommandRegistry) insertLocked(reg CommandRegistration) {
	if reg.Insert == "" {
		reg.Insert = "/" + reg.Name
	}
	r.byName[reg.Name] = reg
	r.order = append(r.order, reg.Name)
}

// override registers a preset command, replacing a same-named host command.
func (r *CommandRegistry) override(reg CommandRegistration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.byName[reg.Name]; exists {
		r.byName[reg.Name] = reg
		return
	}
	if reg.Insert == "" {
		reg.Insert = "/" + reg.Name
	}
	r.byName[reg.Name] = reg
	r.order = append(r.order, reg.Name)
}

func (r *CommandRegistry) Commands() []app.Command {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]app.Command, 0, len(r.order))
	for _, name := range r.order {
		out = append(out, r.byName[name].Command)
	}
	return out
}

func (r *CommandRegistry) Lookup(name string) (CommandRegistration, bool) {
	if r == nil {
		return CommandRegistration{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	reg, ok := r.byName[name]
	return reg, ok
}

func (r *CommandRegistry) Names() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]string(nil), r.order...)
}

func (r *CommandRegistry) Clone() *CommandRegistry {
	out := NewCommandRegistry()
	if r == nil {
		return out
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out.order = append([]string(nil), r.order...)
	for name, reg := range r.byName {
		out.byName[name] = reg
	}
	return out
}

// PresetCommandRegistration converts a declarative prompt command into a
// registration whose handler expands $ARGUMENTS or appends the arguments.
func PresetCommandRegistration(cmd domain.PresetCommand) (CommandRegistration, error) {
	switch {
	case !commandNamePattern.MatchString(cmd.Name):
		return CommandRegistration{}, fmt.Errorf("%w: use 1-32 lowercase letters, digits, hyphens or underscores", ErrInvalidCommand)
	case domain.ReservedCommand(cmd.Name):
		return CommandRegistration{}, fmt.Errorf("%w: %s", ErrCommandReserved, cmd.Name)
	case strings.TrimSpace(cmd.Prompt) == "":
		return CommandRegistration{}, fmt.Errorf("%w: command %q needs a prompt", ErrInvalidCommand, cmd.Name)
	case len(cmd.Prompt) > domain.PresetCommandPromptMax:
		return CommandRegistration{}, fmt.Errorf("%w: command %q prompt exceeds %d bytes", ErrInvalidCommand, cmd.Name, domain.PresetCommandPromptMax)
	}
	name := cmd.Name
	prompt := cmd.Prompt
	registration := CommandRegistration{
		Command: app.Command{Name: name, Description: cmd.Description, ArgumentHint: cmd.ArgumentHint, Insert: "/" + name},
		Handler: func(_ context.Context, input CommandInput) (CommandResult, error) {
			text := prompt
			if strings.Contains(text, "$ARGUMENTS") {
				text = strings.ReplaceAll(text, "$ARGUMENTS", input.Args)
			} else if input.Args != "" {
				text += "\n\n" + input.Args
			}
			return CommandResult{Prompt: text}, nil
		},
	}
	return registration, nil
}

// PresetCommandsMetadata returns the display metadata for a preset's commands.
func PresetCommandsMetadata(commands []domain.PresetCommand) []app.Command {
	out := make([]app.Command, 0, len(commands))
	for _, cmd := range commands {
		out = append(out, app.Command{Name: cmd.Name, Description: cmd.Description, ArgumentHint: cmd.ArgumentHint, Insert: "/" + cmd.Name})
	}
	return out
}

// EffectiveCommands returns a copy of global with the preset's prompt
// commands registered; preset commands take precedence on a name collision.
func EffectiveCommands(global *CommandRegistry, preset domain.AgentPreset) (*CommandRegistry, error) {
	out := global.Clone()
	for _, cmd := range preset.Commands {
		registration, err := PresetCommandRegistration(cmd)
		if err != nil {
			return nil, err
		}
		out.override(registration)
	}
	return out, nil
}

// ParseSlashCommand splits "/name args" into name and trimmed arguments.
func ParseSlashCommand(text string) (name, args string, ok bool) {
	if !strings.HasPrefix(text, "/") || len(text) < 2 {
		return "", "", false
	}
	rest := text[1:]
	if index := strings.IndexAny(rest, " \t\r\n"); index >= 0 {
		name, args = rest[:index], strings.TrimSpace(rest[index+1:])
	} else {
		name = rest
	}
	if name == "" {
		return "", "", false
	}
	return name, args, true
}
