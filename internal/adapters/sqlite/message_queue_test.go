package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestMessageQueueSurvivesReopenAndDoesNotReplayAnInterruptedClaim(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "queue.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	saved := domain.SessionSnapshot{ID: "s", Agent: domain.AgentNative, Cwd: "/repo"}
	if err := store.Sessions().Save(ctx, saved); err != nil {
		t.Fatal(err)
	}
	queue := store.MessageQueue()
	for _, message := range []app.QueuedMessage{
		{ID: "first", Text: "First", Images: []app.Image{{ID: "reference.png", Path: "/test/image.png", MimeType: "image/png"}}},
		{ID: "second", Text: "Second"},
	} {
		if err := queue.AddQueuedMessage(ctx, saved.ID, message); err != nil {
			t.Fatal(err)
		}
	}
	claimed, err := queue.ClaimQueuedMessage(ctx, saved.ID)
	if err != nil || claimed == nil || claimed.ID != "first" || len(claimed.Images) != 1 || claimed.Images[0].ID != "reference.png" {
		t.Fatalf("claimed %+v, %v", claimed, err)
	}
	if _, err := queue.TakeQueuedMessage(ctx, saved.ID, claimed.ID); !errors.Is(err, app.ErrQueuedMessageSending) {
		t.Fatalf("take during delivery returned %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	queue = store.MessageQueue()
	if err := queue.RecoverQueuedMessages(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err := queue.ListQueuedMessages(ctx, saved.ID)
	if err != nil || len(rows) != 2 || rows[0].State != app.QueueFailed || rows[0].Error == "" || rows[1].State != app.QueueWaiting {
		t.Fatalf("loaded rows %+v, %v", rows, err)
	}
	if claimed, err := queue.ClaimQueuedMessage(ctx, saved.ID); err != nil || claimed != nil {
		t.Fatalf("replayed an uncertain message or skipped it out of order: %+v, %v", claimed, err)
	}
	if removed, err := queue.TakeQueuedMessage(ctx, saved.ID, "first"); err != nil || removed == nil || removed.Text != "First" || len(removed.Images) != 1 {
		t.Fatalf("edited message %+v, %v", removed, err)
	}
	if claimed, err := queue.ClaimQueuedMessage(ctx, saved.ID); err != nil || claimed == nil || claimed.ID != "second" {
		t.Fatalf("claim after resolving first %+v, %v", claimed, err)
	}
}
