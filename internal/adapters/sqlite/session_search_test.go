package sqlite

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/igorzygin/go-chamber/internal/app/sessionio"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestSQLiteSessionSearchKindsFiltersAndReadEvents(t *testing.T) {
	store := openTest(t)
	ctx := context.Background()

	s1, err := domain.NewSession("s1", domain.AgentNative, "/tmp/proj1")
	if err != nil {
		t.Fatal(err)
	}
	s2, err := domain.NewSession("s2", domain.AgentClaude, "/tmp/proj2")
	if err != nil {
		t.Fatal(err)
	}
	if err := s2.Archive(time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := store.Sessions().Save(ctx, s1.Snapshot()); err != nil {
		t.Fatal(err)
	}
	if err := store.Sessions().Save(ctx, s2.Snapshot()); err != nil {
		t.Fatal(err)
	}

	el := store.Events()
	events := []domain.Event{
		{Seq: 1, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{
			ID: "u1", Kind: domain.ItemUserMessage, Status: domain.ItemCompleted, Text: "needle in message",
		}},
		{Seq: 2, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{
			ID: "c1", Kind: domain.ItemCommand, Name: "bash", Input: []byte(`{"command":"grep needle"}`), Text: "found needle", Status: domain.ItemCompleted,
		}},
		{Seq: 3, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{
			ID: "f1", Kind: domain.ItemFileChange, Path: "needle.go", Diff: "+needle", Status: domain.ItemCompleted,
		}},
		{Seq: 1, SessionID: "s2", Type: domain.EventItemUpdated, Item: &domain.Item{
			ID: "u2", Kind: domain.ItemUserMessage, Status: domain.ItemCompleted, Text: "archived needle",
		}},
	}
	for _, ev := range events {
		if err := el.Append(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}

	// Legacy MessageSearch still finds only messages.
	legacyHits, err := el.Search(ctx, "needle", 10)
	if err != nil || len(legacyHits) != 2 {
		t.Fatalf("legacy Search = %+v, err=%v", legacyHits, err)
	}

	ss := store.SessionSearch()
	// Archived excluded by default.
	hits, err := ss.SearchSessions(ctx, sessionio.SearchRequest{Query: "needle"})
	if err != nil || len(hits) != 1 || hits[0].SessionID != "s1" {
		t.Fatalf("SearchSessions = %+v, err=%v", hits, err)
	}

	// IncludeArchived finds both.
	hitsAll, err := ss.SearchSessions(ctx, sessionio.SearchRequest{Query: "needle", IncludeArchived: true})
	if err != nil || len(hitsAll) != 2 {
		t.Fatalf("SearchSessions archived = %+v, err=%v", hitsAll, err)
	}

	// SearchSession inside s1 finds command and file_change too.
	inSess, err := ss.SearchSession(ctx, sessionio.SearchRequest{Query: "needle", SessionID: "s1"})
	if err != nil || len(inSess) != 3 {
		t.Fatalf("SearchSession = %+v, err=%v", inSess, err)
	}

	// ReadEvents paging.
	page1, err := store.LogPages().ReadEvents(ctx, "s1", 0, 2)
	if err != nil || len(page1) != 2 || page1[1].Seq != 2 {
		t.Fatalf("ReadEvents page1 = %+v, err=%v", page1, err)
	}
	page2, err := store.LogPages().ReadEvents(ctx, "s1", 2, 2)
	if err != nil || len(page2) != 1 || page2[0].Seq != 3 {
		t.Fatalf("ReadEvents page2 = %+v, err=%v", page2, err)
	}
}

func TestSessionSearchIndexesFailedItemsAndValidUTF8Cap(t *testing.T) {
	store := openTest(t)
	ctx := context.Background()

	s1, _ := domain.NewSession("s1", domain.AgentNative, "/work/app_100%")
	if err := store.Sessions().Save(ctx, s1.Snapshot()); err != nil {
		t.Fatal(err)
	}
	s2, _ := domain.NewSession("s2", domain.AgentNative, "/work/appX100Y/sub")
	if err := store.Sessions().Save(ctx, s2.Snapshot()); err != nil {
		t.Fatal(err)
	}
	evLog := store.Events()
	if err := evLog.Append(ctx, domain.Event{
		SessionID: "s1", Seq: 1, Type: domain.EventItemUpdated,
		Item: &domain.Item{ID: "e1", Kind: domain.ItemError, Status: domain.ItemFailed, Text: "fatalcrashboom"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := evLog.Append(ctx, domain.Event{
		SessionID: "s2", Seq: 1, Type: domain.EventItemUpdated,
		Item: &domain.Item{ID: "e2", Kind: domain.ItemCommand, Status: domain.ItemFailed, Name: "bash", Text: "fatalcrashboom"},
	}); err != nil {
		t.Fatal(err)
	}

	hits, err := store.SessionSearch().SearchSessions(ctx, sessionio.SearchRequest{Query: "fatalcrashboom", Cwd: "/work/app_100%"})
	if err != nil || len(hits) != 1 || hits[0].SessionID != "s1" {
		t.Fatalf("expected only s1 matched with escaped LIKE and ItemFailed, got %+v err=%v", hits, err)
	}

	// Ensure capHeadTailBytes never produces invalid UTF-8.
	cyr := strings.Repeat("Приветмир", 100)
	capped := capHeadTailBytes(cyr, 21)
	if !utf8.ValidString(capped) {
		t.Fatalf("capHeadTailBytes produced invalid UTF-8: %q", capped)
	}
}

func TestTrajectoryReaderTurnStartSeqs(t *testing.T) {
	store := openTest(t)
	ctx := context.Background()

	s1, _ := domain.NewSession("s1", domain.AgentNative, "/work")
	if err := store.Sessions().Save(ctx, s1.Snapshot()); err != nil {
		t.Fatal(err)
	}
	evLog := store.Events()
	for _, ev := range []domain.Event{
		{SessionID: "s1", Seq: 1, Type: domain.EventTurnStarted},
		{SessionID: "s1", Seq: 2, Type: domain.EventTurnEnded},
		{SessionID: "s1", Seq: 3, Type: domain.EventTurnStarted},
		{SessionID: "s1", Seq: 4, Type: domain.EventTurnEnded},
	} {
		if err := evLog.Append(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}

	seqs, err := store.TrajectoryReader().TurnStartSeqs(ctx, "s1", 0, 5)
	if err != nil {
		t.Fatalf("TurnStartSeqs(before=0): %v", err)
	}
	if len(seqs) != 2 || seqs[0] != 3 || seqs[1] != 1 {
		t.Fatalf("TurnStartSeqs(before=0) = %v, want [3 1]", seqs)
	}
	older, err := store.TrajectoryReader().TurnStartSeqs(ctx, "s1", 3, 5)
	if err != nil {
		t.Fatalf("TurnStartSeqs(before=3): %v", err)
	}
	if len(older) != 1 || older[0] != 1 {
		t.Fatalf("TurnStartSeqs(before=3) = %v, want [1]", older)
	}
}
