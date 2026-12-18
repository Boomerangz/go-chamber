package sessionio

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestSessionLogEncodeDecodeAndVersioning(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	snap := domain.SessionSnapshot{
		ID:     "sess-1",
		Agent:  domain.AgentNative,
		Cwd:    "/tmp/proj",
		Title:  "My Session",
		Status: domain.StatusIdle,
	}
	events := []domain.Event{
		{Seq: 1, SessionID: "sess-1", Type: domain.EventTurnStarted},
		{Seq: 2, SessionID: "sess-1", Type: domain.EventItemUpdated, Item: &domain.Item{
			ID: "u1", Kind: domain.ItemUserMessage, Status: domain.ItemCompleted, Text: "hello",
		}},
		{Seq: 3, SessionID: "sess-1", Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "hi"}},
	}

	var buf bytes.Buffer
	if err := EncodeSessionLog(&buf, snap, events, now); err != nil {
		t.Fatalf("EncodeSessionLog: %v", err)
	}
	encoded := buf.String()

	decoded, err := DecodeSessionLog(strings.NewReader(encoded))
	if err != nil {
		t.Fatalf("DecodeSessionLog: %v", err)
	}
	if decoded.Header.Version != SessionLogVersion || decoded.Header.EventCount != 3 || decoded.Header.Session.ID != "sess-1" {
		t.Fatalf("unexpected header: %+v", decoded.Header)
	}
	if len(decoded.Events) != 3 || decoded.Events[1].Item == nil || decoded.Events[1].Item.Text != "hello" {
		t.Fatalf("unexpected events: %+v", decoded.Events)
	}

	// Future version -> ErrUnsupportedLogVersion
	future := `{"type":"session","format":"go-chamber-session","version":999,"exportedAt":"2026-12-18T10:00:00Z","eventCount":0,"session":{"id":"s1","agent":"native","cwd":"/tmp"}}` + "\n"
	if _, err := DecodeSessionLog(strings.NewReader(future)); !errors.Is(err, ErrUnsupportedLogVersion) {
		t.Fatalf("expected ErrUnsupportedLogVersion, got %v", err)
	}

	// Synthetic v0 migration -> v1
	v0 := `{"type":"session","format":"go-chamber-session","version":0,"exportedAt":"2026-12-18T10:00:00Z","eventCount":1,"sessionId":"s0","agent":"native","cwd":"/tmp"}` + "\n" +
		`{"seq":1,"sessionId":"s0","type":"turn.started"}` + "\n"
	migrated, err := DecodeSessionLog(strings.NewReader(v0))
	if err != nil {
		t.Fatalf("DecodeSessionLog v0: %v", err)
	}
	if migrated.Header.Version != SessionLogVersion || migrated.Header.Session.ID != "s0" {
		t.Fatalf("unexpected migrated header: %+v", migrated.Header)
	}

	// Unknown event type inside v1 is preserved as raw/ignorable or decoded cleanly without failing
	rawWithExtra := encoded + `{"seq":4,"sessionId":"sess-1","type":"future.custom","extra":{"x":1}}` + "\n"
	var dummy json.RawMessage
	_ = dummy
	dec2, err := DecodeSessionLog(strings.NewReader(rawWithExtra))
	if err != nil || len(dec2.Events) != 4 {
		t.Fatalf("DecodeSessionLog with future event type: len=%d err=%v", len(dec2.Events), err)
	}
}
