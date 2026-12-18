package sqlite

import (
	"context"
	"database/sql"
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/review"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestWalkthroughScopeMigrationKeepsTheLatestLegacyResult(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	old := fstest.MapFS{}
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if name >= "migrations/0025_" {
			continue
		}
		body, err := fs.ReadFile(migrations, name)
		if err != nil {
			t.Fatal(err)
		}
		old[name] = &fstest.MapFile{Data: body}
	}
	if err := migrate(db, old); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	id := domain.SessionID("legacy")
	if _, err := db.ExecContext(ctx, `INSERT INTO sessions (id, agent, cwd, status) VALUES (?, ?, ?, ?)`, id, domain.AgentNative, "/tmp", domain.StatusDetached); err != nil {
		t.Fatal(err)
	}
	for _, digest := range []string{"one", "two"} {
		_, err := db.Exec(`INSERT INTO walkthroughs (session_id, model, digest, body) VALUES (?, ?, ?, ?)`,
			id, "test:model", digest, `{"status":"ready","model":"test:model"}`)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := migrate(db, migrations); err != nil {
		t.Fatal(err)
	}
	cache := walkthroughRepo{db}
	got, err := cache.LoadWalkthrough(ctx, id, review.WalkthroughLookup{})
	if err != nil || got == nil || got.Digest != "two" || got.State.Language != "en" {
		t.Fatalf("latest migrated record = %+v, %v", got, err)
	}
	got, err = cache.LoadWalkthrough(ctx, id, review.WalkthroughLookup{Scope: app.ChangeStaged})
	if err != nil || got != nil {
		t.Fatalf("legacy record appeared in staged scope: %+v, %v", got, err)
	}
}

func TestWalkthroughCacheKeepsDiffVersionsAndFollowsSessionDeletion(t *testing.T) {
	store := openTest(t)
	cache := store.Walkthroughs()
	ctx := context.Background()
	id := domain.SessionID("session")
	if err := store.Sessions().Save(ctx, domain.SessionSnapshot{ID: id, Agent: domain.AgentNative, Cwd: "/tmp"}); err != nil {
		t.Fatal(err)
	}
	choice := review.WalkthroughChoice{Model: "provider:model", Language: "en"}
	for _, url := range []string{"https://github.com/acme/service/pull/17", "https://github.com/acme/service/pull/18"} {
		state := review.WalkthroughState{Status: "ready", Scope: app.ChangePullRequest, WalkthroughChoice: choice,
			PullRequest: &app.PullRequestSubject{PullRequestRef: app.PullRequestRef{URL: url}}}
		if err := cache.SaveWalkthrough(ctx, id, review.WalkthroughRecord{Digest: "same-diff", State: state}); err != nil {
			t.Fatal(err)
		}
	}
	for _, url := range []string{"https://github.com/acme/service/pull/17", "https://github.com/acme/service/pull/18"} {
		got, err := cache.LoadWalkthrough(ctx, id, review.WalkthroughLookup{Scope: app.ChangePullRequest, PullRequestURL: url, Digest: "same-diff"})
		if err != nil || got == nil || got.State.PullRequest == nil || got.State.PullRequest.URL != url {
			t.Fatalf("pull request %s returned %+v, %v", url, got, err)
		}
	}
	for _, digest := range []string{"first", "second"} {
		if err := cache.SaveWalkthrough(ctx, id, review.WalkthroughRecord{Digest: digest, State: review.WalkthroughState{Status: "ready", WalkthroughChoice: choice}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, scope := range []app.ChangeScope{app.ChangeStaged, app.ChangeBranch} {
		record := review.WalkthroughRecord{Digest: "first", State: review.WalkthroughState{Scope: scope, Status: "ready", WalkthroughChoice: choice}}
		if err := cache.SaveWalkthrough(ctx, id, record); err != nil {
			t.Fatal(err)
		}
	}
	for _, scope := range []app.ChangeScope{app.ChangeStaged, app.ChangeBranch} {
		got, err := cache.LoadWalkthrough(ctx, id, review.WalkthroughLookup{Scope: scope, WalkthroughChoice: choice, Digest: "first"})
		if err != nil || got == nil || got.State.Scope != scope {
			t.Fatalf("scope %q: %+v, %v", scope, got, err)
		}
	}
	translated := review.WalkthroughChoice{Model: choice.Model, Language: "ru"}
	record := review.WalkthroughRecord{Digest: "first", State: review.WalkthroughState{
		Status: "ready", Scope: app.ChangeStaged, WalkthroughChoice: translated,
	}}
	if err := cache.SaveWalkthrough(ctx, id, record); err != nil {
		t.Fatal(err)
	}
	for _, want := range []review.WalkthroughChoice{choice, translated} {
		got, err := cache.LoadWalkthrough(ctx, id, review.WalkthroughLookup{Scope: app.ChangeStaged, WalkthroughChoice: want, Digest: "first"})
		if err != nil || got == nil || got.State.WalkthroughChoice != want {
			t.Fatalf("lookup for %+v returned %+v, %v", want, got, err)
		}
	}
	for _, c := range []struct{ model, digest, want string }{{"", "", "second"}, {"provider:model", "first", "first"}} {
		got, err := cache.LoadWalkthrough(ctx, id, review.WalkthroughLookup{WalkthroughChoice: review.WalkthroughChoice{Model: c.model}, Digest: c.digest})
		if err != nil || got == nil || got.Digest != c.want || got.State.Status != "ready" {
			t.Fatalf("got %+v, want %s, err %v", got, c.want, err)
		}
	}
	if err := store.EraseSession(ctx, id); err != nil {
		t.Fatal(err)
	}
	if got, err := cache.LoadWalkthrough(ctx, id, review.WalkthroughLookup{}); err != nil || got != nil {
		t.Fatalf("deleted session kept walkthrough %+v, %v", got, err)
	}
}
