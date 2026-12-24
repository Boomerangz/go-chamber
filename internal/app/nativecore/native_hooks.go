package nativecore

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

var ErrNativeHookNotFound = errors.New("native hook not found")

// NativeHookEntry is a standalone hook annotated with its storage scope.
type NativeHookEntry struct {
	domain.NativeHook
	Scope string `json:"scope"` // personal | project
}

// NativeHookList is returned by NativeHooksSettings.List.
type NativeHookList struct {
	Project string            `json:"project,omitempty"`
	Hooks   []NativeHookEntry `json:"hooks"`
}

// NativeHooksRepo stores standalone personal (project="") and project hooks.
type NativeHooksRepo interface {
	ListNativeHooks(ctx context.Context, project string) ([]domain.NativeHook, error)
	SaveNativeHook(ctx context.Context, project string, hook domain.NativeHook) error
	DeleteNativeHook(ctx context.Context, project, id string) error
}

// NativeHooksSettings manages standalone personal and project command hooks.
type NativeHooksSettings struct {
	repo        NativeHooksRepo
	sessions    app.SessionRepo
	projectRoot func(context.Context, string) (string, error)
	onChange    func(domain.SessionID)
}

func NewNativeHooksSettings(repo NativeHooksRepo, sessions app.SessionRepo, projectRoot func(context.Context, string) (string, error)) *NativeHooksSettings {
	return &NativeHooksSettings{repo: repo, sessions: sessions, projectRoot: projectRoot}
}

func (s *NativeHooksSettings) WithOnChange(fn func(domain.SessionID)) *NativeHooksSettings {
	s.onChange = fn
	return s
}

func (s *NativeHooksSettings) List(ctx context.Context, id domain.SessionID, cwd string) (NativeHookList, error) {
	project, err := resolveNativeProject(ctx, s.sessions, s.projectRoot, id, cwd)
	if err != nil {
		return NativeHookList{}, err
	}
	return s.listProject(ctx, project)
}

func (s *NativeHooksSettings) listProject(ctx context.Context, project string) (NativeHookList, error) {
	list := NativeHookList{Project: project, Hooks: []NativeHookEntry{}}
	personal, err := s.repo.ListNativeHooks(ctx, "")
	if err != nil {
		return NativeHookList{}, err
	}
	sortHooks(personal)
	for _, h := range personal {
		list.Hooks = append(list.Hooks, NativeHookEntry{NativeHook: h, Scope: "personal"})
	}
	if project != "" {
		projHooks, err := s.repo.ListNativeHooks(ctx, project)
		if err != nil {
			return NativeHookList{}, err
		}
		sortHooks(projHooks)
		for _, h := range projHooks {
			list.Hooks = append(list.Hooks, NativeHookEntry{NativeHook: h, Scope: "project"})
		}
	}
	return list, nil
}

// Effective returns merged personal and project hooks in execution order
// (personal first, then project; a project hook with the same ID overrides
// the personal hook). Disabled hooks are included so session overrides can
// inspect or enable them.
func (s *NativeHooksSettings) Effective(ctx context.Context, id domain.SessionID, cwd string) ([]NativeHookEntry, error) {
	list, err := s.List(ctx, id, cwd)
	return effectiveHooks(list, err)
}

func (s *NativeHooksSettings) effectiveForSnapshot(ctx context.Context, snap domain.SessionSnapshot) ([]NativeHookEntry, error) {
	project, err := nativeProjectForSnapshot(ctx, s.projectRoot, snap)
	if err != nil {
		return nil, err
	}
	list, err := s.listProject(ctx, project)
	return effectiveHooks(list, err)
}

func effectiveHooks(list NativeHookList, err error) ([]NativeHookEntry, error) {
	if err != nil {
		return nil, err
	}
	overridden := map[string]bool{}
	for _, entry := range list.Hooks {
		if entry.Scope == "project" {
			overridden[entry.ID] = true
		}
	}
	out := make([]NativeHookEntry, 0, len(list.Hooks))
	for _, entry := range list.Hooks {
		if entry.Scope == "personal" && overridden[entry.ID] {
			continue
		}
		out = append(out, entry)
	}
	return out, nil
}

func (s *NativeHooksSettings) Save(ctx context.Context, id domain.SessionID, cwd, scope string, hook domain.NativeHook) (NativeHookList, error) {
	if err := hook.Validate(); err != nil {
		return NativeHookList{}, err
	}
	project, err := s.scopeProject(ctx, id, cwd, scope)
	if err != nil {
		return NativeHookList{}, err
	}
	existing, err := s.repo.ListNativeHooks(ctx, project)
	if err != nil {
		return NativeHookList{}, err
	}
	found := false
	for _, cur := range existing {
		if cur.ID == hook.ID {
			found = true
			break
		}
	}
	if !found && len(existing) >= domain.NativeHooksMaxPerScope {
		return NativeHookList{}, fmt.Errorf("%w: at most %d hooks per scope are allowed", domain.ErrInvalidNativeHook, domain.NativeHooksMaxPerScope)
	}
	if err := s.repo.SaveNativeHook(ctx, project, hook); err != nil {
		return NativeHookList{}, err
	}
	if s.onChange != nil {
		s.onChange("")
	}
	return s.List(ctx, id, cwd)
}

func (s *NativeHooksSettings) Delete(ctx context.Context, id domain.SessionID, cwd, scope, hookID string) (NativeHookList, error) {
	if !domain.ValidNativeHookID(hookID) {
		return NativeHookList{}, fmt.Errorf("%w: invalid hook id", domain.ErrInvalidNativeHook)
	}
	project, err := s.scopeProject(ctx, id, cwd, scope)
	if err != nil {
		return NativeHookList{}, err
	}
	if err := s.repo.DeleteNativeHook(ctx, project, hookID); err != nil {
		return NativeHookList{}, err
	}
	if s.onChange != nil {
		s.onChange("")
	}
	return s.List(ctx, id, cwd)
}

func (s *NativeHooksSettings) scopeProject(ctx context.Context, id domain.SessionID, cwd, scope string) (string, error) {
	switch scope {
	case "personal":
		return "", nil
	case "project":
		project, err := resolveNativeProject(ctx, s.sessions, s.projectRoot, id, cwd)
		if err != nil {
			return "", err
		}
		if project == "" {
			return "", fmt.Errorf("%w: select Personal or a project with an open session or folder", domain.ErrInvalidNativeHook)
		}
		return project, nil
	default:
		return "", fmt.Errorf("%w: select Personal or a project with an open session or folder", domain.ErrInvalidNativeHook)
	}
}

func sortHooks(hooks []domain.NativeHook) {
	sort.Slice(hooks, func(i, j int) bool { return hooks[i].ID < hooks[j].ID })
}
