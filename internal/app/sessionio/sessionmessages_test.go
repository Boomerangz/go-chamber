package sessionio

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakeMsgTargets struct {
	sessions map[domain.SessionID]domain.SessionSnapshot
	review   map[domain.SessionID]bool
	steered  []struct {
		id     domain.SessionID
		text   string
		origin domain.Origin
		sender domain.SessionID
	}
	steerErr error
}

func (f *fakeMsgTargets) GetSession(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	s, ok := f.sessions[id]
	if !ok {
		return domain.SessionSnapshot{}, app.ErrSessionNotFound
	}
	return s, nil
}

func (f *fakeMsgTargets) IsAutoReviewed(id domain.SessionID) bool {
	return f.review[id]
}

func (f *fakeMsgTargets) Steer(ctx context.Context, id domain.SessionID, text string) error {
	if f.steerErr != nil {
		return f.steerErr
	}
	f.steered = append(f.steered, struct {
		id     domain.SessionID
		text   string
		origin domain.Origin
		sender domain.SessionID
	}{id: id, text: text, origin: app.OriginOf(ctx), sender: app.SenderOf(ctx)})
	return nil
}

func TestSessionMessagesValidationAndRateLimit(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	targets := &fakeMsgTargets{
		sessions: map[domain.SessionID]domain.SessionSnapshot{
			"from":     {ID: "from", Agent: domain.AgentNative, PermissionMode: "auto"},
			"ro":       {ID: "ro", Agent: domain.AgentNative, PermissionMode: "read-only"},
			"to":       {ID: "to", Agent: domain.AgentNative, PermissionMode: "auto"},
			"arch":     {ID: "arch", Agent: domain.AgentNative, ArchivedAt: now},
			"sub":      {ID: "sub", Agent: domain.AgentNative, ParentID: "from"},
			"reviewed": {ID: "reviewed", Agent: domain.AgentNative},
			"gone":     {ID: "gone", Agent: domain.AgentNative, FolderGone: true},
		},
		review: map[domain.SessionID]bool{"reviewed": true},
	}

	sm := NewSessionMessages(targets, func() string { return "item-1" }, func() time.Time { return now })

	if _, err := sm.Send(context.Background(), "from", "from", "hi"); !errors.Is(err, ErrSessionMessageSelf) {
		t.Fatalf("expected ErrSessionMessageSelf, got %v", err)
	}
	if _, err := sm.Send(context.Background(), "ro", "to", "hi"); !errors.Is(err, ErrSessionMessageReadOnly) {
		t.Fatalf("expected ErrSessionMessageReadOnly, got %v", err)
	}
	if _, err := sm.Send(context.Background(), "from", "missing", "hi"); !errors.Is(err, ErrSessionMessageTargetNotFound) {
		t.Fatalf("expected ErrSessionMessageTargetNotFound, got %v", err)
	}
	if _, err := sm.Send(context.Background(), "from", "arch", "hi"); !errors.Is(err, ErrSessionMessageArchived) {
		t.Fatalf("expected ErrSessionMessageArchived, got %v", err)
	}
	if _, err := sm.Send(context.Background(), "from", "sub", "hi"); !errors.Is(err, ErrSessionMessageSubagent) {
		t.Fatalf("expected ErrSessionMessageSubagent, got %v", err)
	}
	if _, err := sm.Send(context.Background(), "from", "reviewed", "hi"); !errors.Is(err, app.ErrAutoReviewOwnsSession) {
		t.Fatalf("expected app.ErrAutoReviewOwnsSession, got %v", err)
	}
	if _, err := sm.Send(context.Background(), "from", "gone", "hi"); !errors.Is(err, domain.ErrFolderGone) {
		t.Fatalf("expected ErrFolderGone, got %v", err)
	}
	if _, err := sm.Send(context.Background(), "from", "to", strings.Repeat("a", 9000)); err == nil {
		t.Fatalf("expected error for >8KiB message")
	}

	// Burst of 5 succeeds, 6th at same timestamp is rate-limited.
	for i := 0; i < 5; i++ {
		id, err := sm.Send(context.Background(), "from", "to", "hello")
		if err != nil || id == "" {
			t.Fatalf("send %d failed: %v", i, err)
		}
	}
	if len(targets.steered) != 5 || targets.steered[0].origin != domain.OriginSession || targets.steered[0].sender != "from" {
		t.Fatalf("unexpected steered: %+v", targets.steered)
	}
	if _, err := sm.Send(context.Background(), "from", "to", "hello"); !errors.Is(err, ErrSessionMessageRateLimited) {
		t.Fatalf("expected ErrSessionMessageRateLimited, got %v", err)
	}
}
