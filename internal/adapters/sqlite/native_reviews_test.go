package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativeReviewLinksPersistAndAreRemovedWithEitherSession(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "reviews.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []domain.SessionID{"implementation", "review-one", "review-two"} {
		if err := store.Sessions().Save(ctx, domain.SessionSnapshot{ID: id, Agent: domain.AgentNative, Cwd: "/repo", Title: string(id)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []domain.SessionID{"review-one", "review-two"} {
		link := app.NativeReviewLink{SourceID: "implementation", ReviewID: id, Scope: app.ChangeStaged}
		if id == "review-one" {
			link.Auto = &app.NativeAutoReview{Status: app.AutoReviewReviewing}
		} else {
			link.Scope = app.ChangePullRequest
			link.PullRequest = &app.PullRequestSubject{
				PullRequestRef:      app.PullRequestRef{Host: "github.com", Repository: "repo/project", Number: 17, URL: "https://github.com/repo/project/pull/17"},
				PullRequestMetadata: app.PullRequestMetadata{Head: "pinned-head", Base: "pinned-base"},
			}
		}
		if err := store.NativeReviews().SaveNativeReview(ctx, link); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.NativeReviews().SaveNativeAutoReview(ctx, "review-one", app.NativeAutoReview{Status: app.AutoReviewImplementing,
		Rounds: []app.AutoReviewRound{{Findings: "Keep the partial findings"}}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.InterruptNativeAutoReviews(ctx); err != nil {
		t.Fatal(err)
	}
	links, err := store.NativeReviews().NativeReviewsFor(ctx, "implementation")
	if err != nil || len(links) != 2 || links[0].ReviewID != "review-two" || links[0].ReviewTitle != "review-two" || links[0].Scope != app.ChangePullRequest {
		t.Fatalf("implementation links %+v, %v", links, err)
	}
	if pr := links[0].PullRequest; pr == nil || pr.Head != "pinned-head" || pr.Base != "pinned-base" || pr.Number != 17 {
		t.Fatalf("saved hosted review %+v", pr)
	}
	if links[0].Auto != nil || links[1].Auto == nil || links[1].Auto.Status != app.AutoReviewInterrupted ||
		len(links[1].Auto.Rounds) != 1 || links[1].Auto.Rounds[0].Findings != "Keep the partial findings" {
		t.Fatalf("saved auto-review %+v", links[1].Auto)
	}
	if links, err := store.NativeReviews().NativeReviewsFor(ctx, "review-one"); err != nil || len(links) != 1 || links[0].SourceTitle != "implementation" {
		t.Fatalf("review links %+v, %v", links, err)
	}
	if err := store.EraseSession(ctx, "review-two"); err != nil {
		t.Fatal(err)
	}
	if links, err := store.NativeReviews().NativeReviewsFor(ctx, "implementation"); err != nil || len(links) != 1 || links[0].ReviewID != "review-one" {
		t.Fatalf("review deletion left links %+v, %v", links, err)
	}
	if err := store.EraseSession(ctx, "implementation"); err != nil {
		t.Fatal(err)
	}
	if links, err := store.NativeReviews().NativeReviewsFor(ctx, "review-one"); err != nil || len(links) != 0 {
		t.Fatalf("source deletion left links %+v, %v", links, err)
	}
	if _, err := store.Sessions().Get(ctx, "review-one"); err != nil {
		t.Fatalf("source deletion removed review history: %v", err)
	}
}
