package githost

import (
	"context"
	"sync"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type memSessionRepo struct {
	mu       sync.Mutex
	sessions map[domain.SessionID]domain.SessionSnapshot
}

func newMemSessionRepo() *memSessionRepo {
	return &memSessionRepo{sessions: map[domain.SessionID]domain.SessionSnapshot{}}
}

func (r *memSessionRepo) Save(_ context.Context, s domain.SessionSnapshot) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sessions[s.ID] = s
	return nil
}

func (r *memSessionRepo) Get(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[id]
	if !ok {
		return domain.SessionSnapshot{}, app.ErrSessionNotFound
	}
	return s, nil
}

func (r *memSessionRepo) List(_ context.Context) ([]domain.SessionSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.SessionSnapshot, 0, len(r.sessions))
	for _, s := range r.sessions {
		out = append(out, s)
	}
	return out, nil
}

type nopBus struct{}

func (nopBus) Publish(ev domain.Event) domain.Event { return ev }

func newArchiveManager(t *testing.T) (*app.Manager, *memSessionRepo, nopBus, struct{}) {
	t.Helper()
	repo := newMemSessionRepo()
	m := app.NewManager(app.ManagerConfig{Repo: repo, Bus: nopBus{}})
	t.Cleanup(m.Close)
	return m, repo, nopBus{}, struct{}{}
}

type stubGitRepo struct {
	top             string
	removed         []domain.Worktree
	deletedBranches []string
}

func (g *stubGitRepo) Toplevel(_ context.Context, dir string) (string, error) {
	if g.top != "" {
		return g.top, nil
	}
	return dir, nil
}
func (g *stubGitRepo) AddWorktree(_ context.Context, repo, path, branch string) (domain.Worktree, error) {
	return domain.Worktree{Repo: repo, Path: path, Branch: branch}, nil
}
func (g *stubGitRepo) ContinueWorktree(_ context.Context, repo, path, branch string) (domain.Worktree, error) {
	return domain.Worktree{Repo: repo, Path: path, Branch: branch}, nil
}
func (g *stubGitRepo) RemoveWorktree(_ context.Context, wt domain.Worktree, _ bool) error {
	g.removed = append(g.removed, wt)
	return nil
}
func (g *stubGitRepo) DeleteBranch(_ context.Context, _, branch string) error {
	g.deletedBranches = append(g.deletedBranches, branch)
	return nil
}
func (g *stubGitRepo) ChangesInScope(_ context.Context, _, _ string, _ app.ChangeScope) ([]app.FileChange, error) {
	return nil, nil
}
func (g *stubGitRepo) FileDiffInScope(_ context.Context, _, _, _ string, _ app.ChangeScope) (string, error) {
	return "", nil
}
func (g *stubGitRepo) ChangeLocation(_ context.Context, _ string) app.ChangeLocation {
	return app.ChangeLocation{}
}
func (g *stubGitRepo) Commits(_ context.Context, _, _ string) (int, error) { return 0, nil }
func (g *stubGitRepo) Ahead(_ context.Context, _, _ string) (int, string, error) {
	return 0, "", nil
}

func newTestWorktrees(t *testing.T) (*app.Worktrees, *app.Manager, *stubGitRepo, *memSessionRepo) {
	t.Helper()
	m, repo, _, _ := newArchiveManager(t)
	g := &stubGitRepo{top: "/repo"}
	return app.NewWorktrees(app.WorktreesConfig{Sessions: m, Git: g, Root: t.TempDir()}), m, g, repo
}

type testReviewLinks struct {
	links []app.NativeReviewLink
}

func (l *testReviewLinks) SaveNativeReview(_ context.Context, link app.NativeReviewLink) error {
	l.links = append(l.links, link)
	return nil
}

func (l *testReviewLinks) NativeReviewsFor(_ context.Context, id domain.SessionID) ([]app.NativeReviewLink, error) {
	var out []app.NativeReviewLink
	for _, link := range l.links {
		if link.SourceID == id || link.ReviewID == id {
			out = append(out, link)
		}
	}
	return out, nil
}

func (l *testReviewLinks) SaveNativeAutoReview(_ context.Context, _ domain.SessionID, _ app.NativeAutoReview) error {
	return nil
}
