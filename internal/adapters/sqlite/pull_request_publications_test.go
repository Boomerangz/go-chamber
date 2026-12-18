package sqlite

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app/githost"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestPullRequestPublicationReservationSurvivesConcurrentRequestsAndRestart(t *testing.T) {
	store := openTest(t)
	ctx := context.Background()
	id := domain.SessionID("publication-owner")
	if err := store.Sessions().Save(ctx, domain.SessionSnapshot{ID: id, Agent: domain.AgentNative, Cwd: "/tmp"}); err != nil {
		t.Fatal(err)
	}
	journal := store.PullRequestPublications()
	var group sync.WaitGroup
	var claimed atomic.Int32
	for range 8 {
		group.Go(func() {
			won, err := journal.Reserve(ctx, id, "one", "fingerprint")
			if err != nil {
				t.Error(err)
			}
			if won {
				claimed.Add(1)
			}
		})
	}
	group.Wait()
	if claimed.Load() != 1 {
		t.Fatalf("claimed %d publications", claimed.Load())
	}
	want := githost.PullRequestPublicationReceipt{Status: "partial", URL: "https://gitlab.com/acme/repo/-/merge_requests/1", CanRetryComment: true}
	if err := journal.Finish(ctx, id, "one", want); err != nil {
		t.Fatal(err)
	}
	if _, err := journal.Reserve(ctx, id, "two", "fingerprint"); err != nil {
		t.Fatal(err)
	}
	if err := store.InterruptPullRequestPublications(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := journal.Load(ctx, id, "one"); err != nil || got == nil || got.Receipt != want {
		t.Fatalf("completed receipt %+v, %v", got, err)
	}
	if got, err := journal.Load(ctx, id, "two"); err != nil || got == nil || got.Receipt.Status != "unknown" {
		t.Fatalf("interrupted receipt %+v, %v", got, err)
	}
}

func TestBoardPublicationIsScopedToTheItemAndIndependentOfSessions(t *testing.T) {
	store := openTest(t)
	ctx := t.Context()
	journal := store.GitBoardPublications()
	first := "https://github.com/acme/service/issues/1"
	other := "https://github.com/acme/service/pull/2"
	for _, scope := range []string{first, other} {
		if claimed, err := journal.Reserve(ctx, scope, "id", "body"); !claimed || err != nil {
			t.Fatalf("reserve for %s: %v, %v", scope, claimed, err)
		}
	}
	want := githost.PullRequestPublicationReceipt{Status: "published", URL: first + "#issuecomment-4"}
	if err := journal.Finish(ctx, first, "id", want); err != nil {
		t.Fatal(err)
	}
	if err := store.InterruptPullRequestPublications(ctx); err != nil {
		t.Fatal(err)
	}
	if result, err := journal.Load(ctx, first, "id"); err != nil || result == nil || result.Receipt != want {
		t.Fatalf("published receipt %+v, %v", result, err)
	}
	if result, err := journal.Load(ctx, other, "id"); err != nil || result == nil || result.Receipt.Status != "unknown" {
		t.Fatalf("interrupted receipt %+v, %v", result, err)
	}
}
