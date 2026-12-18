package knowledge

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakeFeedbackStore struct {
	sessions map[domain.SessionID]domain.SessionSnapshot
	entries  []domain.FeedbackEntry
	items    map[domain.ItemID]*domain.Item
}

func (f *fakeFeedbackStore) Get(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	s, ok := f.sessions[id]
	if !ok {
		return domain.SessionSnapshot{}, app.ErrSessionNotFound
	}
	return s, nil
}

func (f *fakeFeedbackStore) List(_ context.Context, _ domain.SessionID) ([]domain.FeedbackEntry, error) {
	return append([]domain.FeedbackEntry(nil), f.entries...), nil
}

func (f *fakeFeedbackStore) Put(_ context.Context, entry domain.FeedbackEntry) (domain.FeedbackEntry, error) {
	for i, e := range f.entries {
		if e.SessionID == entry.SessionID && e.Target == entry.Target && e.ItemID == entry.ItemID {
			entry.CreatedAt = e.CreatedAt
			f.entries[i] = entry
			return entry, nil
		}
	}
	f.entries = append(f.entries, entry)
	return entry, nil
}

func (f *fakeFeedbackStore) Delete(_ context.Context, sid domain.SessionID, target domain.FeedbackTarget, itemID domain.ItemID) error {
	var out []domain.FeedbackEntry
	for _, e := range f.entries {
		if e.SessionID == sid && e.Target == target && e.ItemID == itemID {
			continue
		}
		out = append(out, e)
	}
	f.entries = out
	return nil
}

func (f *fakeFeedbackStore) LatestItem(_ context.Context, _ domain.SessionID, itemID domain.ItemID) (*domain.Item, error) {
	return f.items[itemID], nil
}

func TestFeedbackUseCases(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	st := &fakeFeedbackStore{
		sessions: map[domain.SessionID]domain.SessionSnapshot{
			"s1": {ID: "s1", Agent: domain.AgentNative, Cwd: "/tmp"},
		},
		items: map[domain.ItemID]*domain.Item{
			"a1": {ID: "a1", Kind: domain.ItemAssistantMessage, Status: domain.ItemCompleted},
			"u1": {ID: "u1", Kind: domain.ItemUserMessage, Status: domain.ItemCompleted},
		},
	}
	fb := NewFeedback(st, st, st, func() time.Time { return now })

	if _, err := fb.PutMessage(context.Background(), "s1", "u1", domain.RatingUp, "hi"); !errors.Is(err, ErrFeedbackTarget) {
		t.Fatalf("expected ErrFeedbackTarget for user_message, got %v", err)
	}
	if _, err := fb.PutMessage(context.Background(), "s1", "a1", domain.RatingUp, strings.Repeat("x", MaxFeedbackNoteBytes+1)); !errors.Is(err, ErrFeedbackNoteTooLarge) {
		t.Fatalf("expected ErrFeedbackNoteTooLarge, got %v", err)
	}
	if _, err := fb.PutMessage(context.Background(), "s1", "a1", domain.RatingUp, " great "); err != nil {
		t.Fatalf("PutMessage: %v", err)
	}
	if _, err := fb.PutSession(context.Background(), "s1", domain.RatingNone, ""); !errors.Is(err, ErrFeedbackInvalid) {
		t.Fatalf("expected ErrFeedbackInvalid for empty session feedback, got %v", err)
	}
	if _, err := fb.PutSession(context.Background(), "s1", domain.RatingNone, "helpful"); err != nil {
		t.Fatalf("PutSession note-only: %v", err)
	}
	b, err := fb.List(context.Background(), "s1")
	if err != nil || len(b.Messages) != 1 || b.Session == nil || b.Session.Note != "helpful" {
		t.Fatalf("unexpected bundle: %+v err=%v", b, err)
	}
	if err := fb.DeleteMessage(context.Background(), "s1", "a1"); err != nil {
		t.Fatalf("DeleteMessage: %v", err)
	}
	if err := fb.DeleteSession(context.Background(), "s1"); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
}
