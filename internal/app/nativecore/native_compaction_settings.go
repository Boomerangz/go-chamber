package nativecore

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

var ErrNativeCompactionScope = errors.New("select Personal or a project with an open session or folder")

// NativeCompactionRepo persists personal (project="") and project compaction settings.
type NativeCompactionRepo interface {
	LoadNativeCompaction(ctx context.Context, project string) (*domain.NativeCompactionOverride, error)
	SaveNativeCompaction(ctx context.Context, project string, override domain.NativeCompactionOverride) error
	DeleteNativeCompaction(ctx context.Context, project string) error
}

// NativeCompactionView reports the layered compaction configuration for Settings UI.
type NativeCompactionView struct {
	Project   string                           `json:"project,omitempty"`
	Defaults  domain.NativeCompactionConfig    `json:"defaults"`
	Personal  domain.NativeCompactionConfig    `json:"personal"`
	Override  *domain.NativeCompactionOverride `json:"projectOverride,omitempty"`
	Effective domain.NativeCompactionConfig    `json:"effective"`
}

// NativeCompactionSettings resolves personal and project auto-compaction settings.
type NativeCompactionSettings struct {
	repo        NativeCompactionRepo
	sessions    app.SessionRepo
	projectRoot func(context.Context, string) (string, error)
	onChange    func(domain.SessionID)
}

func NewNativeCompactionSettings(repo NativeCompactionRepo, sessions app.SessionRepo, projectRoot func(context.Context, string) (string, error)) *NativeCompactionSettings {
	return &NativeCompactionSettings{repo: repo, sessions: sessions, projectRoot: projectRoot}
}

func (s *NativeCompactionSettings) WithOnChange(fn func(domain.SessionID)) *NativeCompactionSettings {
	s.onChange = fn
	return s
}

func (s *NativeCompactionSettings) Get(ctx context.Context, id domain.SessionID, cwd string) (NativeCompactionView, error) {
	project, err := resolveNativeProject(ctx, s.sessions, s.projectRoot, id, cwd)
	if err != nil {
		return NativeCompactionView{}, err
	}
	return s.getProject(ctx, project)
}

func (s *NativeCompactionSettings) getProject(ctx context.Context, project string) (NativeCompactionView, error) {
	defaults := domain.DefaultNativeCompactionConfig()
	personalOv, err := s.repo.LoadNativeCompaction(ctx, "")
	if err != nil {
		return NativeCompactionView{}, err
	}
	personal := defaults.Apply(personalOv)
	effective := personal
	var projectOv *domain.NativeCompactionOverride
	if project != "" {
		projectOv, err = s.repo.LoadNativeCompaction(ctx, project)
		if err != nil {
			return NativeCompactionView{}, err
		}
		if projectOv != nil && !projectOv.IsEmpty() {
			effective = personal.Apply(projectOv)
		} else {
			projectOv = nil
		}
	}
	return NativeCompactionView{
		Project:   project,
		Defaults:  defaults,
		Personal:  personal,
		Override:  projectOv,
		Effective: effective,
	}, nil
}

func (s *NativeCompactionSettings) Effective(ctx context.Context, id domain.SessionID, cwd string) (domain.NativeCompactionConfig, error) {
	view, err := s.Get(ctx, id, cwd)
	if err != nil {
		return domain.DefaultNativeCompactionConfig(), err
	}
	return view.Effective, nil
}

func (s *NativeCompactionSettings) Save(ctx context.Context, id domain.SessionID, cwd, scope string, override domain.NativeCompactionOverride) (NativeCompactionView, error) {
	if err := override.Validate(); err != nil {
		return NativeCompactionView{}, err
	}
	project, err := s.scopeProject(ctx, id, cwd, scope)
	if err != nil {
		return NativeCompactionView{}, err
	}
	if override.IsEmpty() {
		if err := s.repo.DeleteNativeCompaction(ctx, project); err != nil {
			return NativeCompactionView{}, err
		}
	} else {
		if err := s.repo.SaveNativeCompaction(ctx, project, override); err != nil {
			return NativeCompactionView{}, err
		}
	}
	if s.onChange != nil {
		s.onChange("")
	}
	return s.Get(ctx, id, cwd)
}

func (s *NativeCompactionSettings) scopeProject(ctx context.Context, id domain.SessionID, cwd, scope string) (string, error) {
	switch scope {
	case "personal":
		return "", nil
	case "project":
		project, err := resolveNativeProject(ctx, s.sessions, s.projectRoot, id, cwd)
		if err != nil {
			return "", err
		}
		if project == "" {
			return "", fmt.Errorf("%w: %v", domain.ErrInvalidNativeCompaction, ErrNativeCompactionScope)
		}
		return project, nil
	default:
		return "", fmt.Errorf("%w: %v", domain.ErrInvalidNativeCompaction, ErrNativeCompactionScope)
	}
}

// resolveNativeProject determines the canonical project root from a session or cwd.
// Standalone chat workspaces have no project scope.
func resolveNativeProject(ctx context.Context, sessions app.SessionRepo, projectRoot func(context.Context, string) (string, error), id domain.SessionID, cwd string) (string, error) {
	snap := domain.SessionSnapshot{Cwd: cwd}
	if id != "" && sessions != nil {
		var err error
		snap, err = sessions.Get(ctx, id)
		if err != nil {
			return "", err
		}
	}
	return nativeProjectForSnapshot(ctx, projectRoot, snap)
}

func nativeProjectForSnapshot(ctx context.Context, projectRoot func(context.Context, string) (string, error), snap domain.SessionSnapshot) (string, error) {
	if snap.ChatWorkspace != "" {
		return "", nil
	}
	dir := snap.Cwd
	if snap.Worktree != nil && snap.Worktree.Repo != "" {
		dir = snap.Worktree.Repo
	}
	if dir == "" {
		return "", nil
	}
	if projectRoot != nil {
		if root, err := projectRoot(ctx, dir); err == nil && root != "" {
			return filepath.Clean(root), nil
		}
	}
	return filepath.Clean(dir), ctx.Err()
}
