package review

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type testReviewLinks struct {
	links   []app.NativeReviewLink
	saveErr error
}

func (r *testReviewLinks) SaveNativeReview(_ context.Context, link app.NativeReviewLink) error {
	if r.saveErr != nil {
		return r.saveErr
	}
	r.links = append(r.links, link)
	return nil
}

func (r *testReviewLinks) NativeReviewsFor(context.Context, domain.SessionID) ([]app.NativeReviewLink, error) {
	return r.links, nil
}

func (r *testReviewLinks) SaveNativeAutoReview(_ context.Context, id domain.SessionID, state app.NativeAutoReview) error {
	for index := range r.links {
		if r.links[index].ReviewID == id {
			r.links[index].Auto = &state
			return nil
		}
	}
	return ErrAutoReviewNotFound
}

func TestNativeReviewRejectsUnsupportedInputBeforeCreatingSession(t *testing.T) {
	ctx := context.Background()
	m, _, _, factory := newArchiveManager(t)
	source, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	git := &fakeGit{}
	wt := app.NewWorktrees(app.WorktreesConfig{Sessions: m, Git: git})
	links := &testReviewLinks{}
	reviews := NewNativeReviews(ctx, m, wt, walkthroughCatalog{{ID: "router:tiny", ContextWindow: 64}}, links)
	if _, err := reviews.Start(ctx, source.ID, NativeReviewInput{}); !errors.Is(err, app.ErrInvalidNativeReview) || !strings.Contains(err.Error(), "no changes") {
		t.Fatalf("empty diff: %v", err)
	}
	git.changes = []app.FileChange{{Path: "a.go"}}
	for _, tc := range []struct {
		input NativeReviewInput
		want  string
	}{
		{NativeReviewInput{Scope: "other"}, "unknown change scope"},
		{NativeReviewInput{Focus: strings.Repeat("a", 9000)}, "review focus"},
		{NativeReviewInput{Model: "router:missing"}, "model"},
		{NativeReviewInput{Model: "router:tiny"}, "too large"},
	} {
		if _, err := reviews.Start(ctx, source.ID, tc.input); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: %v", tc.want, err)
		}
	}
	sessions, err := m.ListSessions(ctx)
	if err != nil || len(sessions) != 1 || len(links.links) != 0 || len(factory.requests()) != 0 {
		t.Fatalf("invalid start left sessions %v, links %v, runtimes %v, error %v", sessions, links.links, factory.requests(), err)
	}
}

func TestNativeReviewStartsInAReadOnlySessionAndStoresItsLink(t *testing.T) {
	ctx := context.Background()
	m, _, _, factory := newArchiveManager(t)
	source, err := m.CreateSession(ctx, domain.AgentNative, "/repo/subdir")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.SetModel(ctx, source.ID, "router:one", "high"); err != nil {
		t.Fatal(err)
	}
	git := &fakeGit{top: "/repo", changes: []app.FileChange{{Path: "a.go"}}}
	wt := app.NewWorktrees(app.WorktreesConfig{Sessions: m, Git: git})
	links := &testReviewLinks{}
	reviews := NewNativeReviews(ctx, m, wt, walkthroughCatalog{{ID: "router:one"}, {ID: "router:two"}}, links)
	runtime := newFakeRuntime("review")
	factory.next = runtime
	result, err := reviews.Start(ctx, source.ID, NativeReviewInput{Scope: app.ChangeStaged, Model: "router:two"})
	if err != nil || result.StartError != "" || result.Session.ID == source.ID || result.Session.Cwd != git.top ||
		result.Session.Model != "router:two" || result.Session.Effort != "" || result.Session.PermissionMode != "read-only" {
		t.Fatalf("review %+v, %v", result, err)
	}
	if got := runtime.sentMessages(); len(got) != 1 || !strings.Contains(got[0].text, `"scope":"staged"`) || !strings.Contains(got[0].text, `"path":"a.go","diff":"diff a.go"`) {
		t.Fatalf("sent messages %+v", got)
	}
	if len(links.links) != 1 || links.links[0].SourceID != source.ID || links.links[0].ReviewID != result.Session.ID || links.links[0].Scope != app.ChangeStaged {
		t.Fatalf("review links %+v", links.links)
	}
	factory.err = errors.New("provider offline")
	failed, err := reviews.Start(ctx, source.ID, NativeReviewInput{})
	if err != nil || !strings.Contains(failed.StartError, "provider offline") || failed.Session.Model != "router:one" ||
		failed.Session.Effort != "high" || !strings.Contains(failed.Draft, `"scope":"uncommitted"`) || len(links.links) != 2 {
		t.Fatalf("review retry %+v, links %+v, err %v", failed, links.links, err)
	}
	links.saveErr = errors.New("save review link failed")
	if _, err := reviews.Start(ctx, source.ID, NativeReviewInput{}); !errors.Is(err, links.saveErr) {
		t.Fatalf("failed link: %v", err)
	}
	if sessions, err := m.ListSessions(ctx); err != nil || len(sessions) != 3 {
		t.Fatalf("failed link left an orphan session: %v, %v", sessions, err)
	}
}

func TestNativeReviewDoesNotLaunchReviewerWhenHandoffFails(t *testing.T) {
	ctx := context.Background()
	m, _, _, factory := newArchiveManager(t)
	source, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	model := nativeModelFunc(func(_ context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		if len(req.Tools) == 0 {
			return domain.ModelResult{}, errors.New("handoff provider unavailable")
		}
		return domain.ModelResult{Message: domain.ModelMessage{Text: "Implementation context"}}, nil
	})
	factory.next = nativecore.NewNativeRuntime(nativecore.NativeRuntimeConfig{
		SessionID: source.ID, Conversation: domain.Conversation{ID: "implementation", Model: "router:one"},
		Model: model, Tools: &nativeTestTools{}, Repo: &nativeMemory{},
	})
	if err := m.SendMessage(ctx, source.ID, "Implement the wording change."); err != nil {
		t.Fatal(err)
	}
	eventually(t, "implementation turn is idle", func() bool {
		snapshot, err := m.GetSession(ctx, source.ID)
		return err == nil && snapshot.Status == domain.StatusIdle && snapshot.NativeID != ""
	})
	git := &fakeGit{top: "/repo", changes: []app.FileChange{{Path: "a.go"}}}
	links := &testReviewLinks{}
	reviews := NewNativeReviews(ctx, m, app.NewWorktrees(app.WorktreesConfig{Sessions: m, Git: git}), walkthroughCatalog{{ID: "router:one"}}, links)
	if _, err := reviews.Start(ctx, source.ID, NativeReviewInput{Handoff: true}); err == nil || !strings.Contains(err.Error(), "handoff provider unavailable") {
		t.Fatalf("handoff returned %v", err)
	}
	if sessions, err := m.ListSessions(ctx); err != nil || len(sessions) != 1 || len(links.links) != 0 {
		t.Fatalf("failed handoff left reviewer state: %v, %+v, %v", sessions, links.links, err)
	}
}
