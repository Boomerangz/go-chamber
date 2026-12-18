package knowledge

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	ErrProjectEntryMissing    = errors.New("project knowledge entry not found")
	ErrProjectEntryChanged    = errors.New("entry changed; open the latest revision and try again")
	ErrProjectKnowledgeFolder = errors.New("choose a project folder that exists")
)

type ProjectKnowledgeScope struct {
	Folder string `json:"folder"`
	Git    bool   `json:"git"`
}

type ProjectKnowledgeRepo interface {
	ListProjectEntries(context.Context, string) ([]domain.ProjectEntry, error)
	GetProjectEntry(context.Context, string, string) (domain.ProjectEntry, error)
	SaveProjectEntry(context.Context, string, domain.ProjectEntry) (domain.ProjectEntry, error)
	DeleteProjectEntry(context.Context, string, string, int64, time.Time) error
	ListProjectPins(context.Context, string, domain.SessionID) ([]domain.ProjectEntry, error)
	SetProjectPin(context.Context, string, domain.SessionID, string, bool) error
	LinkProjectPlanSession(context.Context, string, string, int64, domain.SessionID, time.Time) (domain.ProjectEntry, error)
}

type ProjectKnowledge struct {
	repo        ProjectKnowledgeRepo
	projectRoot func(context.Context, string) (string, error)
	folders     app.FolderProbe
	now         func() time.Time
	sessions    app.SessionRepo
	messages    app.HandoffSourceReader
}

func NewProjectKnowledge(repo ProjectKnowledgeRepo, projectRoot func(context.Context, string) (string, error), folders app.FolderProbe, now func() time.Time) *ProjectKnowledge {
	return &ProjectKnowledge{repo: repo, projectRoot: projectRoot, folders: folders, now: now}
}

func (k *ProjectKnowledge) Resolve(ctx context.Context, folder string) (ProjectKnowledgeScope, error) {
	if !filepath.IsAbs(folder) {
		return ProjectKnowledgeScope{}, ErrProjectKnowledgeFolder
	}
	if exists, err := k.folders.FolderExists(folder); err != nil || !exists {
		if err != nil {
			return ProjectKnowledgeScope{}, err
		}
		return ProjectKnowledgeScope{}, ErrProjectKnowledgeFolder
	}
	root, err := k.projectRoot(ctx, folder)
	if err != nil && !errors.Is(err, app.ErrNotRepository) {
		return ProjectKnowledgeScope{}, err
	}
	if err != nil {
		root = folder
	}
	return ProjectKnowledgeScope{Folder: app.CanonicalWorktreePath(root), Git: err == nil}, nil
}

func (k *ProjectKnowledge) List(ctx context.Context, scope ProjectKnowledgeScope) ([]domain.ProjectEntry, error) {
	return k.repo.ListProjectEntries(ctx, scope.Folder)
}

func (k *ProjectKnowledge) Get(ctx context.Context, scope ProjectKnowledgeScope, id string) (domain.ProjectEntry, error) {
	return k.repo.GetProjectEntry(ctx, scope.Folder, id)
}

func (k *ProjectKnowledge) Save(ctx context.Context, scope ProjectKnowledgeScope, entry domain.ProjectEntry, fromAgent bool) (domain.ProjectEntry, error) {
	entry.Title = strings.TrimSpace(entry.Title)
	if err := entry.Validate(); err != nil {
		return domain.ProjectEntry{}, err
	}
	if entry.ID == "" {
		entry.ID = app.RandomID()
		entry.FromAgent = fromAgent
	}
	entry.UpdatedAt = k.now().UTC()
	return k.repo.SaveProjectEntry(ctx, scope.Folder, entry)
}

func (k *ProjectKnowledge) Delete(ctx context.Context, scope ProjectKnowledgeScope, id string, revision int64) error {
	if revision < 1 || id == "" {
		return fmt.Errorf("%w: entry ID and revision are required", domain.ErrInvalidProjectEntry)
	}
	return k.repo.DeleteProjectEntry(ctx, scope.Folder, id, revision, k.now().UTC())
}
