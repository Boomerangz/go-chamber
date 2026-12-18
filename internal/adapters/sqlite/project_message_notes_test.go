package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/fsys"
	"github.com/igorzygin/go-chamber/internal/app"
	appknowledge "github.com/igorzygin/go-chamber/internal/app/knowledge"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestProjectNoteSourceSurvivesEditsAndClearsWhenTheSessionIsDeleted(t *testing.T) {
	ctx := t.Context()
	file := filepath.Join(t.TempDir(), "message-notes.db")
	store, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	session, err := domain.NewSession("source", domain.AgentNative, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Sessions().Save(ctx, session.Snapshot()); err != nil {
		t.Fatal(err)
	}
	item := &domain.Item{ID: "reply", SessionID: "source", Kind: domain.ItemAssistantMessage, Status: domain.ItemCompleted, Text: "# Decision\n\nUse the same project store."}
	if err := store.Events().Append(ctx, domain.Event{Type: domain.EventItemUpdated, SessionID: "source", Seq: 1, Item: item}); err != nil {
		t.Fatal(err)
	}
	service := func(db *Store) *appknowledge.ProjectKnowledge {
		return appknowledge.NewProjectKnowledge(db.ProjectKnowledge(), func(context.Context, string) (string, error) {
			return "", app.ErrNotRepository
		}, fsys.Reader{}, time.Now).
			WithSessions(db.Sessions()).WithMessageSources(db.HandoffSources())
	}
	knowledge := service(store)
	if _, _, err := knowledge.SaveMessageNote(ctx, "source", "missing"); !errors.Is(err, appknowledge.ErrProjectNoteMessage) {
		t.Fatalf("missing source message = %v", err)
	}
	note, scope, err := knowledge.SaveMessageNote(ctx, "source", "reply")
	if err != nil || note.Source == nil || note.Source.SessionID != "source" || note.Source.ItemID != "reply" || note.Title != "Decision" || note.Body != item.Text {
		t.Fatalf("saved source = %+v, %v", note, err)
	}
	edited, err := knowledge.Save(ctx, scope, domain.ProjectEntry{ID: note.ID, Kind: domain.ProjectNote, Title: "Edited", Body: "Updated body", Revision: note.Revision}, false)
	if err != nil || edited.Source == nil || *edited.Source != *note.Source {
		t.Fatalf("edited source = %+v, %v", edited, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	knowledge = service(store)
	persisted, err := knowledge.Get(ctx, scope, edited.ID)
	if err != nil || persisted.Source == nil || *persisted.Source != *note.Source {
		t.Fatalf("persisted source = %+v, %v", persisted, err)
	}
	if err := store.EraseSession(ctx, "source"); err != nil {
		t.Fatal(err)
	}
	cleared, err := knowledge.Get(ctx, scope, edited.ID)
	if err != nil || cleared.Source != nil || cleared.Revision != edited.Revision+1 || cleared.Body != edited.Body {
		t.Fatalf("cleared source = %+v, %v", cleared, err)
	}
}
