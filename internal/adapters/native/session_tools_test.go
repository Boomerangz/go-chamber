package native

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/app/sessionio"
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
func (f *fakeNativeSessionDeps) SearchSessions(_ context.Context, req sessionio.SearchRequest) ([]app.SearchHit, error) {
	return []app.SearchHit{{SessionID: "other", ItemID: "i1", Snippet: "[[match]]", Kind: domain.ItemAssistantMessage, Seq: 2}}, nil
}
func (f *fakeNativeSessionDeps) SearchSession(_ context.Context, req sessionio.SearchRequest) ([]app.SearchHit, error) {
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
	sm := sessionio.NewSessionMessages(deps, func() string { return "msg-1" }, time.Now)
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
	if st.NeedsApproval(domain.ModelToolCall{Name: "session_search"}) || st.NeedsApproval(domain.ModelToolCall{Name: "session_read"}) {
		t.Fatalf("expected NeedsApproval=false for read-only session tools")
	}
	if !st.NeedsApproval(domain.ModelToolCall{Name: "session_send_message"}) {
		t.Fatalf("expected NeedsApproval=true for session_send_message")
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

type capabilityModel struct {
	requests []domain.ModelRequest
}

func (m *capabilityModel) ListModels(context.Context) ([]app.ModelInfo, error) {
	yes := true
	return []app.ModelInfo{{ID: "vision", Name: "Vision", Images: &yes}}, nil
}

func (m *capabilityModel) Stream(_ context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
	m.requests = append(m.requests, req)
	if len(m.requests) == 1 {
		return domain.ModelResult{Message: domain.ModelMessage{Role: "assistant", ToolCalls: []domain.ModelToolCall{
			{ID: "c1", Name: "read_image", Arguments: json.RawMessage(`{}`)},
			{ID: "c2", Name: "slow_read", Arguments: json.RawMessage(`{}`)},
		}}}, nil
	}
	return domain.ModelResult{Message: domain.ModelMessage{Role: "assistant", Text: "done"}}, nil
}

type fakeOfficeEngine struct{}

func (fakeOfficeEngine) Available() bool { return true }
func (fakeOfficeEngine) Version() string { return "test" }
func (fakeOfficeEngine) Render(context.Context, []byte, string, string) ([]byte, error) {
	return []byte("%PDF-1.4"), nil
}

type fakeOfficeStore struct{}

func (fakeOfficeStore) GetPDF(domain.SessionID, string) ([]byte, bool) { return nil, false }
func (fakeOfficeStore) PutPDF(domain.SessionID, string, []byte) error  { return nil }
func (fakeOfficeStore) SaveArtifact(_ domain.SessionID, baseName, ext string, _ []byte) (string, error) {
	return baseName + "." + ext, nil
}

func TestFactoryRegistryPreservesImageTimeoutAndPresetForSessionAndOfficeTools(t *testing.T) {
	registry := extensions.NewToolRegistry()
	_ = registry.RegisterProvider(presetToolProvider{name: "workspace", tools: []extensions.Tool{
		{
			Spec:          domain.ModelTool{Name: "read_image", Description: "read image", Parameters: json.RawMessage(`{"type":"object"}`)},
			Group:         "files",
			NeedsApproval: func(domain.ModelToolCall) bool { return false },
			Execute:       func(context.Context, domain.ModelToolCall) (string, error) { return "fallback-text-only", nil },
			ExecuteImage: func(context.Context, domain.ModelToolCall) (string, domain.ModelImage, error) {
				return "image-ok", domain.ModelImage{URL: "data:image/png;base64,UE5H"}, nil
			},
		},
		{
			Spec:          domain.ModelTool{Name: "slow_read", Description: "slow", Parameters: json.RawMessage(`{"type":"object"}`)},
			Group:         "knowledge",
			Timeout:       25 * time.Millisecond,
			NeedsApproval: func(domain.ModelToolCall) bool { return false },
			Execute: func(ctx context.Context, _ domain.ModelToolCall) (string, error) {
				select {
				case <-ctx.Done():
					return "", ctx.Err()
				case <-time.After(150 * time.Millisecond):
					return "no-timeout", nil
				}
			},
		},
	}})

	deps := &fakeNativeSessionDeps{
		sessions: map[domain.SessionID]domain.SessionSnapshot{
			"cur": {ID: "cur", Agent: domain.AgentNative, PermissionMode: "full-access"},
		},
	}
	model := &capabilityModel{}
	repo := newTestPresetRepo()
	service := extensions.NewAgentPresets(repo, nil, func(context.Context, string) (string, error) { return "", app.ErrNotRepository }, registry).
		WithHooks(extensions.NewHookRunner())
	preset := domain.AgentPreset{
		ID: "restricted", Name: "Restricted", Agent: domain.AgentNative,
		ToolSets:     []string{"read-only"},
		ExcludeTools: []string{"session_search"},
	}
	if err := service.Save(context.Background(), "", t.TempDir(), "personal", preset); err != nil {
		t.Fatal(err)
	}
	f := &Factory{
		Repo:            &memory{values: map[string]domain.Conversation{}},
		Providers:       map[string]Provider{"codex": {Client: model, Catalog: model}},
		Extensions:      &extensions.Extensions{Tools: registry, Hooks: extensions.NewHookRunner(), Commands: extensions.NewCommandRegistry(), Presets: service},
		SessionSearch:   deps,
		SessionReader:   deps,
		SessionPages:    deps,
		SessionLastSeq:  deps,
		SessionMessages: sessionio.NewSessionMessages(deps, func() string { return "m1" }, time.Now),
		OfficeDocuments: sessionio.NewOfficeDocuments(fakeOfficeEngine{}, fakeOfficeStore{}),
	}
	if err := f.RegisterProviders(registry); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })

	ctx := context.Background()
	rt, err := f.Start(ctx, app.StartRequest{
		SessionID: "cur", Agent: domain.AgentNative, Cwd: t.TempDir(),
		PresetID: "restricted", PermissionMode: "full-access",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Send(ctx, "t1", "inspect"); err != nil {
		t.Fatal(err)
	}
	for ev := range rt.Events() {
		if ev.Type == domain.EventTurnEnded {
			break
		}
	}
	if len(model.requests) < 2 {
		t.Fatalf("expected 2 model requests, got %d", len(model.requests))
	}
	// Check preset filtering on tool definitions.
	names := map[string]bool{}
	for _, tool := range model.requests[0].Tools {
		names[tool.Name] = true
	}
	if !names["session_read"] {
		t.Fatalf("expected session_read to be allowed in read-only preset, got %v", names)
	}
	for _, forbidden := range []string{"session_search", "session_send_message", "document_convert", "document_recalculate"} {
		if names[forbidden] {
			t.Fatalf("expected %s to be excluded by preset, got %v", forbidden, names)
		}
	}
	// Check read_image delivered an image AND slow_read timed out via ToolTimeout.
	var sawImage, sawTimeout bool
	for _, msg := range model.requests[1].Messages {
		if len(msg.Images) == 1 && msg.Images[0].URL == "data:image/png;base64,UE5H" {
			sawImage = true
		}
		if msg.CallID == "c2" && strings.Contains(msg.Text, "timed out") {
			sawTimeout = true
		}
	}
	if !sawImage {
		t.Fatalf("expected read_image tool result to include image, messages=%+v", model.requests[1].Messages)
	}
	if !sawTimeout {
		t.Fatalf("expected slow_read to fail with ToolTimeout, messages=%+v", model.requests[1].Messages)
	}
}
