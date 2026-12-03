package sqlite

import (
	"path/filepath"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestChatDefaultsPersistAcrossRestart(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "go-chamber.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.ChatDefaults().LoadChatDefaults(ctx); err != nil || got != (app.ChatDefaults{}) {
		t.Fatalf("initial defaults = %+v, %v", got, err)
	}
	if err := s.ChatDefaults().SaveChatDefaults(ctx, app.ChatDefaults{Agent: domain.AgentClaude}); err != nil {
		t.Fatal(err)
	}
	want := app.ChatDefaults{Agent: domain.AgentCodex, Model: "chat-model", Effort: "high"}
	if err := s.ChatDefaults().SaveChatDefaults(ctx, want); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if got, err := s.ChatDefaults().LoadChatDefaults(ctx); err != nil || got != want {
		t.Fatalf("restored defaults = %+v, %v", got, err)
	}
}
