package native

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakeNativeSessionDeps struct {
	sessions map[domain.SessionID]domain.SessionSnapshot
	events   map[domain.SessionID][]domain.Event
	steered  []string
}

func (f *fakeNativeSessionDeps) Get(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	s, ok := f.sessions[id]
	if !ok {
		return domain.SessionSnapshot{}, app.ErrSessionNotFound
	}
	return s, nil
}
func (f *fakeNativeSessionDeps) List(context.Context) ([]domain.SessionSnapshot, error) {
	var out []domain.SessionSnapshot
	for _, s := range f.sessions {
		out = append(out, s)
	}
	return out, nil
}
func (f *fakeNativeSessionDeps) GetSession(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	return f.Get(ctx, id)
}
func (f *fakeNativeSessionDeps) Steer(_ context.Context, _ domain.SessionID, text string) error {
	f.steered = append(f.steered, text)
	return nil
}
func (f *fakeNativeSessionDeps) LastSeq(id domain.SessionID) domain.Seq {
	evs := f.events[id]
	if len(evs) == 0 {
		return 0
	}
	return evs[len(evs)-1].Seq
}
func (f *fakeNativeSessionDeps) ReadEvents(_ context.Context, id domain.SessionID, after domain.Seq, limit int) ([]domain.Event, error) {
	var out []domain.Event
	for _, ev := range f.events[id] {
		if ev.Seq > after {
			out = append(out, ev)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}
func (f *fakeNativeSessionDeps) SearchSessions(_ context.Context, req app.SearchRequest) ([]app.SearchHit, error) {
	return []app.SearchHit{{SessionID: "other", ItemID: "i1", Snippet: "[[match]]", Kind: domain.ItemAssistantMessage, Seq: 2}}, nil
}
func (f *fakeNativeSessionDeps) SearchSession(_ context.Context, req app.SearchRequest) ([]app.SearchHit, error) {
	return []app.SearchHit{{SessionID: req.SessionID, ItemID: "i1", Snippet: "[[match]]", Kind: domain.ItemAssistantMessage, Seq: 2}}, nil
}

func TestSessionToolsSearchReadAndSendMessage(t *testing.T) {
	deps := &fakeNativeSessionDeps{
		sessions: map[domain.SessionID]domain.SessionSnapshot{
			"cur":   {ID: "cur", Agent: domain.AgentNative, PermissionMode: "auto"},
			"other": {ID: "other", Agent: domain.AgentNative, Title: "Other", PermissionMode: "auto"},
		},
		events: map[domain.SessionID][]domain.Event{
			"other": {
				{Seq: 1, SessionID: "other", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "u1", Kind: domain.ItemUserMessage, Text: "hi"}},
				{Seq: 2, SessionID: "other", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "a1", Kind: domain.ItemAssistantMessage, Text: "hello back"}},
			},
		},
	}
	sm := app.NewSessionMessages(deps, func() string { return "msg-1" }, time.Now)
	st := &sessionTools{
		session:  "cur",
		search:   deps,
		sessions: deps,
		pages:    deps,
		lastSeq:  deps,
		messages: sm,
	}

	if len(st.Definitions()) != 3 {
		t.Fatalf("expected 3 tool definitions, got %d", len(st.Definitions()))
	}
	if st.NeedsApproval(domain.ModelToolCall{Name: "session_search"}) || st.NeedsApproval(domain.ModelToolCall{Name: "session_send_message"}) {
		t.Fatalf("expected NeedsApproval=false for session tools")
	}

	res, err := st.Execute(context.Background(), domain.ModelToolCall{Name: "session_search", Arguments: json.RawMessage(`{"query":"match"}`)})
	if err != nil || !strings.Contains(res, `"Other"`) {
		t.Fatalf("session_search = %q err=%v", res, err)
	}

	res, err = st.Execute(context.Background(), domain.ModelToolCall{Name: "session_read", Arguments: json.RawMessage(`{"session_id":"other"}`)})
	if err != nil || !strings.Contains(res, "hello back") {
		t.Fatalf("session_read = %q err=%v", res, err)
	}

	res, err = st.Execute(context.Background(), domain.ModelToolCall{Name: "session_send_message", Arguments: json.RawMessage(`{"session_id":"other","message":"ping"}`)})
	if err != nil {
		t.Fatalf("session_send_message: %v", err)
	}
	var out struct {
		MessageID string `json:"message_id"`
	}
	if err := json.Unmarshal([]byte(res), &out); err != nil || out.MessageID != "msg-1" {
		t.Fatalf("unexpected send output: %q", res)
	}
	if len(deps.steered) != 1 || !strings.Contains(deps.steered[0], "Session cur sent a message:") {
		t.Fatalf("unexpected steered: %+v", deps.steered)
	}
}
