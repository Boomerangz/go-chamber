package extensions

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	ErrInvalidAgentPreset = domain.ErrInvalidAgentPreset
	ErrPresetUnsupported  = app.ErrPresetUnsupported
	ErrPresetNotFound     = app.ErrPresetNotFound
	ErrInvalidPreset      = errors.New("invalid stored agent preset")
)

type AgentPresetRepo interface {
	ListAgentPresets(context.Context, string) ([]domain.AgentPreset, error)
	SaveAgentPreset(context.Context, string, domain.AgentPreset) error
	DeleteAgentPreset(context.Context, string, string) error
}

type AgentPresetEntry struct {
	domain.AgentPreset
	Scope   string `json:"scope"`
	BuiltIn bool   `json:"builtIn"`
}

type AgentPresetList struct {
	Project string             `json:"project,omitempty"`
	Presets []AgentPresetEntry `json:"presets"`
}

type PresetHookFactory func(domain.PresetHook) Hook

type RuntimeProfile struct {
	Preset        domain.AgentPreset
	Instructions  string
	ToolSelection ToolSelection
	Selection     ResolvedToolSelection
	ToolPolicy    ToolPolicy
	Hooks         *HookRunner
	Commands      *CommandRegistry
}

const reviewerInstructions = "You are a code reviewer. Inspect the code, changes and relevant context, then report concrete findings, risks and suggested fixes. Do not modify files, run write commands or change repository state."

func BuiltinAgentPresets() []domain.AgentPreset {
	defaultPreset := domain.AgentPreset{
		ID: "default", Name: "Default", Description: "Standard Native tools and behaviour", Agent: domain.AgentNative,
		ToolSets: []string{"default"},
	}
	reviewer := domain.AgentPreset{
		ID: "reviewer", Name: "Reviewer", Description: "Read-only code review with a reviewer persona", Agent: domain.AgentNative,
		Instructions: reviewerInstructions, ToolSets: []string{"read-only"},
	}
	return []domain.AgentPreset{defaultPreset, reviewer}
}

func clonePreset(p domain.AgentPreset) domain.AgentPreset {
	p.ToolSets = append([]string(nil), p.ToolSets...)
	p.ExcludeTools = append([]string(nil), p.ExcludeTools...)
	p.Commands = append([]domain.PresetCommand(nil), p.Commands...)
	hooks := p.Hooks
	p.Hooks = make([]domain.PresetHook, len(hooks))
	for i, hook := range hooks {
		hook.Args = append([]string(nil), hook.Args...)
		p.Hooks[i] = hook
	}
	return p
}

func builtinPreset(id string) (domain.AgentPreset, bool) {
	for _, preset := range BuiltinAgentPresets() {
		if string(preset.ID) == id {
			return clonePreset(preset), true
		}
	}
	return domain.AgentPreset{}, false
}

func isBuiltinPresetID(id string) bool {
	_, ok := builtinPreset(id)
	return ok
}

type AgentPresets struct {
	repo        AgentPresetRepo
	sessions    app.SessionRepo
	projectRoot func(context.Context, string) (string, error)
	resolvePath func(string) (string, error)
	tools       *ToolRegistry
	commands    *CommandRegistry
	hooks       *HookRunner
	hookFactory PresetHookFactory
	logf        func(string, ...any)
}

func NewAgentPresets(repo AgentPresetRepo, sessions app.SessionRepo, projectRoot func(context.Context, string) (string, error), tools *ToolRegistry) *AgentPresets {
	return &AgentPresets{repo: repo, sessions: sessions, projectRoot: projectRoot, tools: tools}
}

func (s *AgentPresets) WithCommands(commands *CommandRegistry) *AgentPresets {
	s.commands = commands
	return s
}

func (s *AgentPresets) WithHooks(hooks *HookRunner) *AgentPresets {
	s.hooks = hooks
	return s
}

func (s *AgentPresets) WithHookFactory(factory PresetHookFactory) *AgentPresets {
	s.hookFactory = factory
	return s
}

func (s *AgentPresets) WithLogger(logf func(string, ...any)) *AgentPresets {
	s.logf = logf
	return s
}

// WithPathResolver canonicalizes project folders (for example with
// filepath.EvalSymlinks), matching Native permission rule scopes.
func (s *AgentPresets) WithPathResolver(resolve func(string) (string, error)) *AgentPresets {
	s.resolvePath = resolve
	return s
}

func (s *AgentPresets) projectForSnapshot(ctx context.Context, snap domain.SessionSnapshot) (string, error) {
	if snap.ChatWorkspace != "" {
		return "", nil
	}
	dir := snap.Cwd
	if snap.Worktree != nil && snap.Worktree.Repo != "" {
		dir = snap.Worktree.Repo
	}
	return s.projectForCwd(ctx, dir)
}

func (s *AgentPresets) projectForCwd(ctx context.Context, cwd string) (string, error) {
	if strings.TrimSpace(cwd) == "" {
		return "", nil
	}
	cwd = filepath.Clean(cwd)
	if s.projectRoot != nil {
		if root, err := s.projectRoot(ctx, cwd); err == nil && root != "" {
			cwd = root
		}
	}
	if s.resolvePath != nil {
		if resolved, err := s.resolvePath(cwd); err == nil && resolved != "" {
			cwd = resolved
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return filepath.Clean(cwd), nil
}

func (s *AgentPresets) locationProject(ctx context.Context, sessionID domain.SessionID, cwd string) (string, error) {
	if sessionID != "" {
		if s.sessions == nil {
			return "", app.ErrSessionNotFound
		}
		snapshot, err := s.sessions.Get(ctx, sessionID)
		if err != nil {
			return "", err
		}
		return s.projectForSnapshot(ctx, snapshot)
	}
	return s.projectForCwd(ctx, cwd)
}

func (s *AgentPresets) scopeProject(ctx context.Context, sessionID domain.SessionID, cwd, scope string) (string, error) {
	switch scope {
	case "personal":
		return "", nil
	case "project":
		project, err := s.locationProject(ctx, sessionID, cwd)
		if err != nil {
			return "", err
		}
		if project == "" {
			return "", fmt.Errorf("%w: select Personal or open a project session or folder", ErrInvalidAgentPreset)
		}
		return project, nil
	default:
		return "", fmt.Errorf("%w: scope must be personal or project", ErrInvalidAgentPreset)
	}
}

func (s *AgentPresets) validatePreset(preset domain.AgentPreset, reserveBuiltin bool) error {
	if err := preset.Validate(); err != nil {
		return err
	}
	if reserveBuiltin && isBuiltinPresetID(string(preset.ID)) {
		return fmt.Errorf("%w: built-in preset %q is reserved", ErrInvalidAgentPreset, preset.ID)
	}
	if s.tools != nil {
		for _, name := range preset.ToolSets {
			if _, ok := s.tools.ToolSet(name); !ok {
				return fmt.Errorf("%w: unknown tool set %q", ErrInvalidAgentPreset, name)
			}
		}
	}
	return nil
}

func (s *AgentPresets) List(ctx context.Context, sessionID domain.SessionID, cwd string) (AgentPresetList, error) {
	project, err := s.locationProject(ctx, sessionID, cwd)
	if err != nil {
		return AgentPresetList{}, err
	}
	list := AgentPresetList{Project: project, Presets: []AgentPresetEntry{}}
	for _, preset := range BuiltinAgentPresets() {
		list.Presets = append(list.Presets, AgentPresetEntry{AgentPreset: preset, Scope: "builtin", BuiltIn: true})
	}
	if s.repo == nil {
		return list, nil
	}
	personal, err := s.repo.ListAgentPresets(ctx, "")
	if err != nil {
		return AgentPresetList{}, err
	}
	for _, preset := range personal {
		list.Presets = append(list.Presets, AgentPresetEntry{AgentPreset: clonePreset(preset), Scope: "personal"})
	}
	if project != "" {
		entries, err := s.repo.ListAgentPresets(ctx, project)
		if err != nil {
			return AgentPresetList{}, err
		}
		for _, preset := range entries {
			list.Presets = append(list.Presets, AgentPresetEntry{AgentPreset: clonePreset(preset), Scope: "project"})
		}
	}
	return list, nil
}

func (s *AgentPresets) Save(ctx context.Context, sessionID domain.SessionID, cwd, scope string, preset domain.AgentPreset) error {
	project, err := s.scopeProject(ctx, sessionID, cwd, scope)
	if err != nil {
		return err
	}
	if err := s.validatePreset(preset, true); err != nil {
		return err
	}
	if s.repo == nil {
		return errors.New("agent preset repository is unavailable")
	}
	return s.repo.SaveAgentPreset(ctx, project, clonePreset(preset))
}

func (s *AgentPresets) Delete(ctx context.Context, sessionID domain.SessionID, cwd, scope, id string) error {
	project, err := s.scopeProject(ctx, sessionID, cwd, scope)
	if err != nil {
		return err
	}
	if !domain.ValidPresetID(id) {
		return fmt.Errorf("%w: invalid preset id %q", ErrInvalidAgentPreset, id)
	}
	if isBuiltinPresetID(id) {
		return fmt.Errorf("%w: built-in preset %q cannot be deleted", ErrInvalidAgentPreset, id)
	}
	if s.repo == nil {
		return errors.New("agent preset repository is unavailable")
	}
	return s.repo.DeleteAgentPreset(ctx, project, id)
}

func (s *AgentPresets) find(ctx context.Context, project, id string) (domain.AgentPreset, bool, error) {
	if s.repo == nil {
		return domain.AgentPreset{}, false, nil
	}
	presets, err := s.repo.ListAgentPresets(ctx, project)
	if err != nil {
		return domain.AgentPreset{}, false, err
	}
	for _, preset := range presets {
		if string(preset.ID) == id {
			return clonePreset(preset), true, nil
		}
	}
	return domain.AgentPreset{}, false, nil
}

func (s *AgentPresets) resolveAtProject(ctx context.Context, project, id string) (domain.AgentPreset, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return domain.AgentPreset{}, nil
	}
	if !domain.ValidPresetID(id) {
		return domain.AgentPreset{}, fmt.Errorf("%w: invalid preset id %q", ErrInvalidAgentPreset, id)
	}
	validateStored := func(preset domain.AgentPreset) (domain.AgentPreset, error) {
		if err := s.validatePreset(preset, true); err != nil {
			return domain.AgentPreset{}, fmt.Errorf("%w: preset %q: %v", ErrInvalidPreset, id, err)
		}
		return preset, nil
	}
	if project != "" {
		if preset, ok, err := s.find(ctx, project, id); err != nil {
			return domain.AgentPreset{}, err
		} else if ok {
			return validateStored(preset)
		}
	}
	if preset, ok, err := s.find(ctx, "", id); err != nil {
		return domain.AgentPreset{}, err
	} else if ok {
		return validateStored(preset)
	}
	if preset, ok := builtinPreset(id); ok {
		return preset, nil
	}
	return domain.AgentPreset{}, fmt.Errorf("%w: %s", ErrPresetNotFound, id)
}

func (s *AgentPresets) ResolveFor(ctx context.Context, snapshot domain.SessionSnapshot, id string) (domain.AgentPreset, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return domain.AgentPreset{}, nil
	}
	project, err := s.projectForSnapshot(ctx, snapshot)
	if err != nil {
		return domain.AgentPreset{}, err
	}
	return s.resolveAtProject(ctx, project, id)
}

func (s *AgentPresets) ResolveAt(ctx context.Context, cwd, id string) (domain.AgentPreset, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return domain.AgentPreset{}, nil
	}
	project, err := s.projectForCwd(ctx, cwd)
	if err != nil {
		return domain.AgentPreset{}, err
	}
	return s.resolveAtProject(ctx, project, id)
}

func (s *AgentPresets) Profile(ctx context.Context, snapshot domain.SessionSnapshot, presetID string) (RuntimeProfile, error) {
	preset, err := s.ResolveFor(ctx, snapshot, presetID)
	if err != nil {
		return RuntimeProfile{}, err
	}
	return s.ProfileOf(preset)
}

func (s *AgentPresets) ProfileOf(preset domain.AgentPreset) (RuntimeProfile, error) {
	return BuildRuntimeProfile(preset, s.tools, s.hooks, s.commands, s.hookFactory)
}

func BuildRuntimeProfile(preset domain.AgentPreset, tools *ToolRegistry, hooks *HookRunner, commands *CommandRegistry, hookFactory PresetHookFactory) (RuntimeProfile, error) {
	if preset.ID != "" {
		if err := preset.Validate(); err != nil {
			return RuntimeProfile{}, fmt.Errorf("%w: %v", ErrInvalidPreset, err)
		}
	}
	selection := SelectionFromPreset(preset)
	var resolved ResolvedToolSelection
	var policy ToolPolicy
	if tools != nil {
		var err error
		resolved, err = tools.ResolveSelection(selection)
		if err != nil {
			return RuntimeProfile{}, fmt.Errorf("%w: %v", ErrInvalidPreset, err)
		}
		policy = PolicyForSelection(resolved)
	}
	if hooks == nil {
		hooks = NewHookRunner()
	}
	if hookFactory != nil && len(preset.Hooks) > 0 {
		tail := make([]Hook, 0, len(preset.Hooks))
		for _, hook := range preset.Hooks {
			if !hook.IsEnabled() {
				continue
			}
			tail = append(tail, hookFactory(hook))
		}
		if len(tail) > 0 {
			hooks = hooks.WithTail(tail...)
		}
	}
	effective, err := EffectiveCommands(commands, preset)
	if err != nil {
		return RuntimeProfile{}, err
	}
	return RuntimeProfile{
		Preset:        preset,
		Instructions:  preset.Instructions,
		ToolSelection: selection,
		Selection:     resolved,
		ToolPolicy:    policy,
		Hooks:         hooks,
		Commands:      effective,
	}, nil
}
