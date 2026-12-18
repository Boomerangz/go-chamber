package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	ErrInvalidModelProfile = errors.New("invalid native model profile")
	ErrModelProfileNotFound = errors.New("native model profile not found")
	profileIDPattern        = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)
)

type NativeModelProfile struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Model     string `json:"model"`
	Effort    string `json:"effort,omitempty"`
	StepLimit int    `json:"stepLimit,omitempty"`
	Preferred bool   `json:"preferred,omitempty"`
}

type NativeModelDefault struct {
	Project   string `json:"project,omitempty"`
	Model     string `json:"model,omitempty"`
	Effort    string `json:"effort,omitempty"`
	StepLimit int    `json:"stepLimit,omitempty"`
}

type NativeModelSettingsRepo interface {
	ListProfiles(ctx context.Context) ([]NativeModelProfile, error)
	SaveProfile(ctx context.Context, p NativeModelProfile) error
	DeleteProfile(ctx context.Context, id string) error
	GetDefault(ctx context.Context, project string) (NativeModelDefault, error)
	SetDefault(ctx context.Context, d NativeModelDefault) error
	DeleteDefault(ctx context.Context, project string) error
}

type NativeModelCatalog interface {
	Models(ctx context.Context, agent domain.AgentKind) ([]ModelInfo, error)
}

type NativeModelSettings struct {
	repo        NativeModelSettingsRepo
	catalog     NativeModelCatalog
	projectRoot func(ctx context.Context, cwd string) string
}

func NewNativeModelSettings(repo NativeModelSettingsRepo, catalog NativeModelCatalog, projectRoot func(context.Context, string) string) *NativeModelSettings {
	return &NativeModelSettings{repo: repo, catalog: catalog, projectRoot: projectRoot}
}

func (s *NativeModelSettings) NormalizeProject(ctx context.Context, cwd string) string {
	if strings.TrimSpace(cwd) == "" {
		return ""
	}
	if s.projectRoot != nil {
		if root := s.projectRoot(ctx, cwd); root != "" {
			return filepath.Clean(root)
		}
	}
	return filepath.Clean(cwd)
}

func (s *NativeModelSettings) ListProfiles(ctx context.Context) ([]NativeModelProfile, error) {
	list, err := s.repo.ListProfiles(ctx)
	if err != nil {
		return nil, err
	}
	if list == nil {
		list = []NativeModelProfile{}
	}
	slices.SortStableFunc(list, func(a, b NativeModelProfile) int {
		if a.Preferred != b.Preferred {
			if a.Preferred {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return list, nil
}

func (s *NativeModelSettings) SaveProfile(ctx context.Context, p NativeModelProfile) (NativeModelProfile, error) {
	p.ID = strings.TrimSpace(p.ID)
	p.Name = strings.TrimSpace(p.Name)
	p.Model = strings.TrimSpace(p.Model)
	p.Effort = strings.TrimSpace(p.Effort)
	if !profileIDPattern.MatchString(p.ID) {
		return NativeModelProfile{}, fmt.Errorf("%w: id must match [a-z0-9_-]{1,32}", ErrInvalidModelProfile)
	}
	if p.Name == "" || len(p.Name) > 80 {
		return NativeModelProfile{}, fmt.Errorf("%w: name must be 1..80 characters", ErrInvalidModelProfile)
	}
	if p.Model == "" {
		return NativeModelProfile{}, fmt.Errorf("%w: model is required", ErrInvalidModelProfile)
	}
	if err := domain.ValidateModelChoice(domain.AgentNative, p.Model, p.Effort); err != nil {
		return NativeModelProfile{}, err
	}
	if err := domain.ValidateStepLimit(p.StepLimit); err != nil {
		return NativeModelProfile{}, err
	}
	if err := s.repo.SaveProfile(ctx, p); err != nil {
		return NativeModelProfile{}, err
	}
	return p, nil
}

func (s *NativeModelSettings) DeleteProfile(ctx context.Context, id string) error {
	if !profileIDPattern.MatchString(id) {
		return ErrInvalidModelProfile
	}
	return s.repo.DeleteProfile(ctx, id)
}

func (s *NativeModelSettings) GetDefault(ctx context.Context, project string) (NativeModelDefault, error) {
	return s.repo.GetDefault(ctx, project)
}

func (s *NativeModelSettings) SetDefault(ctx context.Context, scope, cwd string, d NativeModelDefault) (NativeModelDefault, error) {
	key := ""
	switch scope {
	case "personal":
		key = ""
	case "project":
		key = s.NormalizeProject(ctx, cwd)
		if key == "" {
			return NativeModelDefault{}, fmt.Errorf("%w: project folder is required", ErrInvalidModelProfile)
		}
	default:
		return NativeModelDefault{}, fmt.Errorf("%w: unknown scope %q", ErrInvalidModelProfile, scope)
	}
	d.Project = key
	d.Model = strings.TrimSpace(d.Model)
	d.Effort = strings.TrimSpace(d.Effort)
	if d.Model == "" && d.Effort == "" && d.StepLimit == 0 {
		if err := s.repo.DeleteDefault(ctx, key); err != nil {
			return NativeModelDefault{}, err
		}
		return NativeModelDefault{Project: key}, nil
	}
	if err := domain.ValidateModelChoice(domain.AgentNative, d.Model, d.Effort); err != nil {
		return NativeModelDefault{}, err
	}
	if err := domain.ValidateStepLimit(d.StepLimit); err != nil {
		return NativeModelDefault{}, err
	}
	if err := s.repo.SetDefault(ctx, d); err != nil {
		return NativeModelDefault{}, err
	}
	return d, nil
}

func (s *NativeModelSettings) ProfileByID(ctx context.Context, id string) (NativeModelProfile, error) {
	list, err := s.repo.ListProfiles(ctx)
	if err != nil {
		return NativeModelProfile{}, err
	}
	for _, p := range list {
		if p.ID == id {
			return p, nil
		}
	}
	return NativeModelProfile{}, ErrModelProfileNotFound
}

type ResolvedNativeChoice struct {
	Model     string
	Effort    string
	StepLimit int
}

// ResolveForNewSession applies profile -> chat/project/personal defaults with fresh-catalog fallback.
func (s *NativeModelSettings) ResolveForNewSession(ctx context.Context, cwd string, isChat bool, explicit ResolvedNativeChoice, profileID string) (ResolvedNativeChoice, error) {
	var freshCatalog []ModelInfo
	if s.catalog != nil {
		if models, err := s.catalog.Models(ctx, domain.AgentNative); err == nil && len(models) > 0 && !models[0].Stale {
			freshCatalog = models
		}
	}
	validInCatalog := func(model, effort string) bool {
		if model == "" {
			return false
		}
		if len(freshCatalog) == 0 {
			return true
		}
		for _, m := range freshCatalog {
			if m.ID == model {
				return effort == "" || len(m.Efforts) == 0 || slices.Contains(m.Efforts, effort)
			}
		}
		return false
	}

	out := explicit
	if profileID != "" {
		if prof, err := s.ProfileByID(ctx, profileID); err == nil {
			if out.Model == "" {
				out.Model = prof.Model
				out.Effort = prof.Effort
			}
			if out.StepLimit == 0 {
				out.StepLimit = prof.StepLimit
			}
		}
	}

	if out.Model == "" || (explicit.Model == "" && !validInCatalog(out.Model, out.Effort)) {
		out.Model = ""
		out.Effort = ""
		if !isChat && cwd != "" {
			projKey := s.NormalizeProject(ctx, cwd)
			if projDef, err := s.repo.GetDefault(ctx, projKey); err == nil && projDef.Model != "" && validInCatalog(projDef.Model, projDef.Effort) {
				out.Model = projDef.Model
				out.Effort = projDef.Effort
				if out.StepLimit == 0 {
					out.StepLimit = projDef.StepLimit
				}
			}
		}
		if out.Model == "" {
			if persDef, err := s.repo.GetDefault(ctx, ""); err == nil && persDef.Model != "" && validInCatalog(persDef.Model, persDef.Effort) {
				out.Model = persDef.Model
				out.Effort = persDef.Effort
				if out.StepLimit == 0 {
					out.StepLimit = persDef.StepLimit
				}
			}
		}
		if out.Model == "" && len(freshCatalog) > 0 {
			out.Model = freshCatalog[0].ID
		}
	}
	return out, nil
}
