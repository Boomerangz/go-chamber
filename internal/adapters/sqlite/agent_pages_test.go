package sqlite

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestAgentPagesRepoCRUDAndEraseSession(t *testing.T) {
	ctx := t.Context()
	store, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	sess, _ := domain.NewSession("s1", domain.AgentNative, t.TempDir())
	if err := store.Sessions().Save(ctx, sess.Snapshot()); err != nil {
		t.Fatal(err)
	}

	repo := store.AgentPages()
	empty, err := repo.ListAgentPages(ctx, "s1")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty list = (%#v, %v)", empty, err)
	}

	p, err := domain.NewAgentPage(domain.AgentPage{
		ID: "pg1", SessionID: "s1", TurnID: "t1", RequestID: "r1",
		Title: "Layout Picker", Kind: domain.AgentPageHTML, Body: "<button>A</button>",
		Schema: json.RawMessage(`{"type":"object"}`), WaitForResponse: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveAgentPage(ctx, p); err != nil {
		t.Fatalf("SaveAgentPage: %v", err)
	}

	got, err := repo.GetAgentPage(ctx, "pg1")
	if err != nil || got.Title != "Layout Picker" || !got.WaitForResponse || got.RequestID != "r1" {
		t.Fatalf("GetAgentPage = (%+v, %v)", got, err)
	}

	if err := got.Submit(json.RawMessage(`{"pick":"A"}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdateAgentPage(ctx, got); err != nil {
		t.Fatalf("UpdateAgentPage: %v", err)
	}
	list, err := repo.ListAgentPages(ctx, "s1")
	if err != nil || len(list) != 1 || list[0].Status != domain.AgentPageSubmitted || string(list[0].Response) != `{"pick":"A"}` || list[0].AnsweredAt == nil {
		t.Fatalf("ListAgentPages = (%+v, %v)", list, err)
	}

	if err := store.EraseSession(ctx, "s1"); err != nil {
		t.Fatalf("EraseSession: %v", err)
	}
	if _, err := repo.GetAgentPage(ctx, "pg1"); !errors.Is(err, nativecore.ErrAgentPageNotFound) {
		t.Fatalf("after EraseSession err = %v", err)
	}
}
