package acp_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/acp"
	"github.com/igorzygin/go-chamber/internal/adapters/hub"
	"github.com/igorzygin/go-chamber/internal/adapters/jsonrpc"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakeACPSessions struct {
	mu          sync.Mutex
	sessions    map[domain.SessionID]domain.SessionSnapshot
	created     []domain.SessionSnapshot
	sendFn      func(ctx context.Context, id domain.SessionID, text string) error
	interruptFn func(ctx context.Context, id domain.SessionID) error
	respondFn   func(ctx context.Context, id domain.SessionID, reqID domain.RequestID, ans app.RequestAnswer) error
	pending     []domain.Request
}

func newFakeACPSessions() *fakeACPSessions {
	return &fakeACPSessions{
		sessions: make(map[domain.SessionID]domain.SessionSnapshot),
	}
}

func (f *fakeACPSessions) CreateSession(_ context.Context, agent domain.AgentKind, cwd string) (domain.SessionSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := domain.SessionID("sess-" + string(agent))
	snap := domain.SessionSnapshot{
		ID:     id,
		Agent:  agent,
		Cwd:    cwd,
		Status: domain.StatusIdle,
	}
	f.sessions[id] = snap
	f.created = append(f.created, snap)
	return snap, nil
}

func (f *fakeACPSessions) GetSession(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	snap, ok := f.sessions[id]
	if !ok {
		return domain.SessionSnapshot{}, app.ErrSessionNotFound
	}
	return snap, nil
}

func (f *fakeACPSessions) SetModel(_ context.Context, id domain.SessionID, model, effort string) (domain.SessionSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	snap := f.sessions[id]
	snap.Model = model
	snap.Effort = effort
	f.sessions[id] = snap
	return snap, nil
}

func (f *fakeACPSessions) SetPermissionMode(_ context.Context, id domain.SessionID, mode string) (domain.SessionSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	snap := f.sessions[id]
	snap.PermissionMode = mode
	f.sessions[id] = snap
	return snap, nil
}

func (f *fakeACPSessions) SendMessage(ctx context.Context, id domain.SessionID, text string) error {
	if f.sendFn != nil {
		return f.sendFn(ctx, id, text)
	}
	return nil
}

func (f *fakeACPSessions) Interrupt(ctx context.Context, id domain.SessionID) error {
	if f.interruptFn != nil {
		return f.interruptFn(ctx, id)
	}
	return nil
}

func (f *fakeACPSessions) RespondRequest(ctx context.Context, sid domain.SessionID, rid domain.RequestID, ans app.RequestAnswer) error {
	if f.respondFn != nil {
		return f.respondFn(ctx, sid, rid, ans)
	}
	return nil
}

func (f *fakeACPSessions) PendingRequests(_ context.Context) []domain.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]domain.Request(nil), f.pending...)
}

type acpHarness struct {
	client *jsonrpc.Peer
	srv    *acp.Server
	hub    *hub.Hub
	sess   *fakeACPSessions

	mu      sync.Mutex
	updates []map[string]any
	permFn  func(params json.RawMessage) (any, *jsonrpc.Error)
	cancel  context.CancelFunc
	done    chan error
}

func startACPTest(t *testing.T, opts acp.Options) *acpHarness {
	t.Helper()
	h := hub.New()
	sess := newFakeACPSessions()
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()

	ctx, cancel := context.WithCancel(context.Background())
	srv := acp.NewServer(sess, h, opts)
	srvPeer := jsonrpc.NewPeer(c2sR, s2cW, srv.Handle)
	srv.AttachPeer(srvPeer)

	harness := &acpHarness{
		srv:    srv,
		hub:    h,
		sess:   sess,
		cancel: cancel,
		done:   make(chan error, 1),
	}

	clientPeer := jsonrpc.NewPeer(s2cR, c2sW, func(_ context.Context, req jsonrpc.Request) (any, error) {
		switch req.Method {
		case "session/update":
			var p map[string]any
			if err := json.Unmarshal(req.Params, &p); err == nil {
				harness.mu.Lock()
				harness.updates = append(harness.updates, p)
				harness.mu.Unlock()
			}
			return nil, nil
		case "session/request_permission":
			if harness.permFn != nil {
				res, rpcErr := harness.permFn(req.Params)
				if rpcErr != nil {
					return res, rpcErr
				}
				return res, nil
			}
			return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil
		default:
			return nil, jsonrpc.NewError(jsonrpc.CodeMethodNotFound, "unknown method", nil)
		}
	})
	harness.client = clientPeer

	go func() {
		harness.done <- srvPeer.Serve(ctx)
		_ = s2cW.Close()
	}()
	go func() {
		_ = clientPeer.Serve(ctx)
	}()

	t.Cleanup(func() {
		cancel()
		_ = c2sW.Close()
		_ = s2cR.Close()
		<-harness.done
	})

	return harness
}

func (h *acpHarness) snapshotUpdates() []map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]map[string]any, len(h.updates))
	copy(out, h.updates)
	return out
}

func TestACPInitializeAndSessionNew(t *testing.T) {
	dir := t.TempDir()
	h := startACPTest(t, acp.Options{
		Version:      "vtest",
		DefaultAgent: domain.AgentNative,
		Model:        "gpt-5",
	})

	var initRes map[string]any
	if err := h.client.Call(context.Background(), "initialize", map[string]any{
		"protocolVersion": 1,
	}, &initRes); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	if initRes["protocolVersion"] != float64(1) {
		t.Fatalf("protocolVersion = %v", initRes["protocolVersion"])
	}
	caps := initRes["agentCapabilities"].(map[string]any)
	if caps["loadSession"] != true {
		t.Fatalf("loadSession = %v", caps["loadSession"])
	}

	var authRes map[string]any
	if err := h.client.Call(context.Background(), "authenticate", map[string]any{}, &authRes); err != nil {
		t.Fatalf("authenticate: %v", err)
	}

	// Non-empty mcpServers must fail with invalid params.
	err := h.client.Call(context.Background(), "session/new", map[string]any{
		"cwd":        dir,
		"mcpServers": []any{map[string]any{"name": "x"}},
	}, nil)
	var rpcErr *jsonrpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != jsonrpc.CodeInvalidParams {
		t.Fatalf("expected -32602 for mcpServers, got %v", err)
	}

	var newRes struct {
		SessionID string `json:"sessionId"`
	}
	if err := h.client.Call(context.Background(), "session/new", map[string]any{
		"cwd": dir,
	}, &newRes); err != nil {
		t.Fatalf("session/new: %v", err)
	}
	if newRes.SessionID == "" {
		t.Fatalf("empty sessionId")
	}
	snap, err := h.sess.GetSession(context.Background(), domain.SessionID(newRes.SessionID))
	if err != nil || snap.Model != "gpt-5" {
		t.Fatalf("snap = %+v, err = %v", snap, err)
	}
}

func TestACPLoadReplaysHistoryAndChecksCwd(t *testing.T) {
	dir := t.TempDir()
	otherDir := t.TempDir()
	h := startACPTest(t, acp.Options{DefaultAgent: domain.AgentNative})
	sid := domain.SessionID("sess-hist")
	h.sess.sessions[sid] = domain.SessionSnapshot{ID: sid, Agent: domain.AgentNative, Cwd: dir}

	h.hub.Publish(domain.Event{
		Type:      domain.EventItemUpdated,
		SessionID: sid,
		Item: &domain.Item{
			ID:     "u1",
			Kind:   domain.ItemUserMessage,
			Status: domain.ItemCompleted,
			Text:   "hello",
		},
	})
	h.hub.Publish(domain.Event{
		Type:      domain.EventItemUpdated,
		SessionID: sid,
		Item: &domain.Item{
			ID:     "a1",
			Kind:   domain.ItemAssistantMessage,
			Status: domain.ItemCompleted,
			Text:   "world",
		},
	})

	// Wrong cwd -> -32602
	err := h.client.Call(context.Background(), "session/load", map[string]any{
		"sessionId": string(sid),
		"cwd":       otherDir,
	}, nil)
	var rpcErr *jsonrpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != jsonrpc.CodeInvalidParams {
		t.Fatalf("expected -32602 on cwd mismatch, got %v", err)
	}

	var loadRes map[string]any
	if err := h.client.Call(context.Background(), "session/load", map[string]any{
		"sessionId": string(sid),
		"cwd":       dir,
	}, &loadRes); err != nil {
		t.Fatalf("session/load: %v", err)
	}

	// Give client reader a moment to process notifications.
	deadline := time.Now().Add(time.Second)
	for len(h.snapshotUpdates()) < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	ups := h.snapshotUpdates()
	if len(ups) != 2 {
		t.Fatalf("replayed updates = %d, want 2", len(ups))
	}
	firstUpdate := ups[0]["update"].(map[string]any)
	secondUpdate := ups[1]["update"].(map[string]any)
	if firstUpdate["sessionUpdate"] != "user_message_chunk" {
		t.Fatalf("first update = %v", firstUpdate["sessionUpdate"])
	}
	if secondUpdate["sessionUpdate"] != "agent_message_chunk" {
		t.Fatalf("second update = %v", secondUpdate["sessionUpdate"])
	}
}

func TestACPPromptStreamingAndPermission(t *testing.T) {
	dir := t.TempDir()
	h := startACPTest(t, acp.Options{DefaultAgent: domain.AgentNative})
	sid := domain.SessionID("sess-prompt")
	h.sess.sessions[sid] = domain.SessionSnapshot{ID: sid, Agent: domain.AgentNative, Cwd: dir}

	var gotAns app.RequestAnswer
	answered := make(chan struct{})
	h.sess.respondFn = func(_ context.Context, _ domain.SessionID, _ domain.RequestID, ans app.RequestAnswer) error {
		gotAns = ans
		close(answered)
		return nil
	}
	h.permFn = func(params json.RawMessage) (any, *jsonrpc.Error) {
		return map[string]any{
			"outcome": map[string]any{
				"outcome":  "selected",
				"optionId": "allow_once",
			},
		}, nil
	}
	h.sess.sendFn = func(_ context.Context, id domain.SessionID, text string) error {
		go func() {
			h.hub.Publish(domain.Event{
				Type:      domain.EventTextDelta,
				SessionID: id,
				Delta:     &domain.Delta{ItemID: "msg-1", Text: "hi "},
			})
			h.hub.Publish(domain.Event{
				Type:      domain.EventItemUpdated,
				SessionID: id,
				Item: &domain.Item{
					ID:     "msg-1",
					Kind:   domain.ItemAssistantMessage,
					Status: domain.ItemCompleted,
					Text:   "hi there",
				},
			})
			h.hub.Publish(domain.Event{
				Type:      domain.EventRequestOpened,
				SessionID: id,
				Request: &domain.Request{
					ID:     "req-1",
					Kind:   domain.RequestPermission,
					ItemID: "tool-1",
					Title:  "Run ls",
				},
			})
			<-answered
			h.hub.Publish(domain.Event{
				Type:      domain.EventTurnEnded,
				SessionID: id,
				Result:    &domain.TurnResult{Text: "hi there"},
			})
		}()
		return nil
	}

	// Unsupported image content -> -32602
	err := h.client.Call(context.Background(), "session/prompt", map[string]any{
		"sessionId": string(sid),
		"prompt":    []any{map[string]any{"type": "image", "data": "abc"}},
	}, nil)
	var rpcErr *jsonrpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != jsonrpc.CodeInvalidParams {
		t.Fatalf("expected -32602 for image content, got %v", err)
	}

	var promptRes struct {
		StopReason string `json:"stopReason"`
	}
	if err := h.client.Call(context.Background(), "session/prompt", map[string]any{
		"sessionId": string(sid),
		"prompt":    []any{map[string]any{"type": "text", "text": "hello"}},
	}, &promptRes); err != nil {
		t.Fatalf("session/prompt: %v", err)
	}
	if promptRes.StopReason != "end_turn" {
		t.Fatalf("stopReason = %q", promptRes.StopReason)
	}
	if !gotAns.Allow {
		t.Fatalf("expected Allow=true from allow_once, got %+v", gotAns)
	}
	// Ensure no duplicate assistant message chunk after delta
	ups := h.snapshotUpdates()
	msgChunks := 0
	for _, u := range ups {
		up := u["update"].(map[string]any)
		if up["sessionUpdate"] == "agent_message_chunk" {
			msgChunks++
		}
	}
	if msgChunks != 1 {
		t.Fatalf("agent_message_chunk count = %d, want 1 (delta only)", msgChunks)
	}
}

func TestACPCancelNotification(t *testing.T) {
	dir := t.TempDir()
	h := startACPTest(t, acp.Options{DefaultAgent: domain.AgentNative})
	sid := domain.SessionID("sess-cancel")
	h.sess.sessions[sid] = domain.SessionSnapshot{ID: sid, Agent: domain.AgentNative, Cwd: dir}

	started := make(chan struct{})
	h.sess.sendFn = func(_ context.Context, _ domain.SessionID, _ string) error {
		close(started)
		return nil
	}
	h.sess.interruptFn = func(_ context.Context, id domain.SessionID) error {
		h.hub.Publish(domain.Event{
			Type:      domain.EventTurnEnded,
			SessionID: id,
			Result:    &domain.TurnResult{Stopped: true},
		})
		return nil
	}

	var promptRes struct {
		StopReason string `json:"stopReason"`
	}
	promptErr := make(chan error, 1)
	go func() {
		promptErr <- h.client.Call(context.Background(), "session/prompt", map[string]any{
			"sessionId": string(sid),
			"prompt":    []any{map[string]any{"type": "text", "text": "wait"}},
		}, &promptRes)
	}()

	<-started
	if err := h.client.Notify("session/cancel", map[string]any{"sessionId": string(sid)}); err != nil {
		t.Fatalf("cancel notify: %v", err)
	}
	if err := <-promptErr; err != nil {
		t.Fatalf("prompt err: %v", err)
	}
	if promptRes.StopReason != "cancelled" {
		t.Fatalf("stopReason = %q, want cancelled", promptRes.StopReason)
	}
}

var (
	_ = bufio.NewReader
	_ = os.DevNull
)


func TestACPToolUpdatesFileChangePlanAndQuestionRejection(t *testing.T) {
	dir := t.TempDir()
	h := startACPTest(t, acp.Options{
		DefaultAgent:   domain.AgentNative,
		PermissionMode: "auto",
	})
	sid := domain.SessionID("sess-items")
	h.sess.sessions[sid] = domain.SessionSnapshot{ID: sid, Agent: domain.AgentNative, Cwd: dir}

	answered := make(chan app.RequestAnswer, 1)
	h.sess.respondFn = func(_ context.Context, _ domain.SessionID, _ domain.RequestID, ans app.RequestAnswer) error {
		answered <- ans
		return nil
	}
	h.sess.sendFn = func(_ context.Context, id domain.SessionID, _ string) error {
		go func() {
			h.hub.Publish(domain.Event{Type: domain.EventItemUpdated, SessionID: id, Item: &domain.Item{ID: "r1", Kind: domain.ItemReasoning, Text: "pondering"}})
			h.hub.Publish(domain.Event{Type: domain.EventItemUpdated, SessionID: id, Item: &domain.Item{ID: "c1", Kind: domain.ItemCommand, Name: "bash", Input: json.RawMessage(`{"cmd":"ls"}`), Status: domain.ItemStreaming}})
			h.hub.Publish(domain.Event{Type: domain.EventItemUpdated, SessionID: id, Item: &domain.Item{ID: "c1", Kind: domain.ItemCommand, Name: "bash", Text: "ok", Status: domain.ItemCompleted}})
			h.hub.Publish(domain.Event{Type: domain.EventItemUpdated, SessionID: id, Item: &domain.Item{ID: "t1", Kind: domain.ItemToolCall, Name: "read_file", Status: domain.ItemFailed}})
			h.hub.Publish(domain.Event{Type: domain.EventItemUpdated, SessionID: id, Item: &domain.Item{ID: "t2", Kind: domain.ItemToolCall, Name: "grep", Status: domain.ItemCompleted}})
			h.hub.Publish(domain.Event{Type: domain.EventItemUpdated, SessionID: id, Item: &domain.Item{ID: "t3", Kind: domain.ItemToolCall, Name: "edit_file", Status: domain.ItemCompleted}})
			h.hub.Publish(domain.Event{Type: domain.EventItemUpdated, SessionID: id, Item: &domain.Item{ID: "fc1", Kind: domain.ItemFileChange, Path: "a.go", Diff: "+line", Status: domain.ItemCompleted}})
			h.hub.Publish(domain.Event{Type: domain.EventItemUpdated, SessionID: id, Item: &domain.Item{ID: "p1", Kind: domain.ItemPlan, Text: "- step 1\n* step 2"}})
			h.hub.Publish(domain.Event{Type: domain.EventRequestOpened, SessionID: id, Request: &domain.Request{ID: "q1", Kind: domain.RequestQuestion, Title: "Which?"}})
			ans := <-answered
			if ans.Allow {
				t.Errorf("expected RequestQuestion to be denied")
			}
			h.hub.Publish(domain.Event{Type: domain.EventTurnEnded, SessionID: id, Result: &domain.TurnResult{Text: "done"}})
		}()
		return nil
	}

	var promptRes struct {
		StopReason string `json:"stopReason"`
	}
	if err := h.client.Call(context.Background(), "session/prompt", map[string]any{
		"sessionId": string(sid),
		"prompt":    []any{map[string]any{"type": "text", "text": "go"}},
	}, &promptRes); err != nil {
		t.Fatalf("session/prompt: %v", err)
	}
	if promptRes.StopReason != "end_turn" {
		t.Fatalf("stopReason = %q", promptRes.StopReason)
	}

	// Invalid cwd on session/new -> -32602
	err := h.client.Call(context.Background(), "session/new", map[string]any{"cwd": "relative/path"}, nil)
	var rpcErr *jsonrpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != jsonrpc.CodeInvalidParams {
		t.Fatalf("expected -32602 for relative cwd, got %v", err)
	}
}


func TestACPErrorPathsAndCancelAll(t *testing.T) {
	dir := t.TempDir()
	h := startACPTest(t, acp.Options{DefaultAgent: domain.AgentNative})

	// Unknown method -> -32601
	err := h.client.Call(context.Background(), "no/such/method", map[string]any{}, nil)
	var rpcErr *jsonrpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != jsonrpc.CodeMethodNotFound {
		t.Fatalf("expected -32601, got %v", err)
	}

	// session/load with mcpServers -> -32602
	err = h.client.Call(context.Background(), "session/load", map[string]any{
		"sessionId":  "x",
		"cwd":        dir,
		"mcpServers": []any{map[string]any{"name": "m"}},
	}, nil)
	if !errors.As(err, &rpcErr) || rpcErr.Code != jsonrpc.CodeInvalidParams {
		t.Fatalf("expected -32602 for mcpServers, got %v", err)
	}

	// session/load missing session -> -32602
	err = h.client.Call(context.Background(), "session/load", map[string]any{
		"sessionId": "missing",
		"cwd":       dir,
	}, nil)
	if !errors.As(err, &rpcErr) || rpcErr.Code != jsonrpc.CodeInvalidParams {
		t.Fatalf("expected -32602 for missing session, got %v", err)
	}

	// CancelAll interrupts active session.
	sid := domain.SessionID("sess-ca")
	h.sess.sessions[sid] = domain.SessionSnapshot{ID: sid, Agent: domain.AgentNative, Cwd: dir}
	started := make(chan struct{})
	h.sess.sendFn = func(_ context.Context, _ domain.SessionID, _ string) error {
		close(started)
		return nil
	}
	var interrupted atomic.Bool
	h.sess.interruptFn = func(_ context.Context, _ domain.SessionID) error {
		interrupted.Store(true)
		return nil
	}
	done := make(chan error, 1)
	go func() {
		done <- h.client.Call(context.Background(), "session/prompt", map[string]any{
			"sessionId": string(sid),
			"prompt":    []any{map[string]any{"type": "text", "text": "hi"}},
		}, nil)
	}()
	<-started
	h.srv.CancelAll(context.Background())
	<-done
	if !interrupted.Load() {
		t.Fatalf("expected CancelAll to call Interrupt")
	}
}

func TestACPPromptTerminatesOnSessionInterruptedWithoutTurnEnded(t *testing.T) {
	dir := t.TempDir()
	h := startACPTest(t, acp.Options{DefaultAgent: domain.AgentNative})
	sid := domain.SessionID("sess-int")
	h.sess.sessions[sid] = domain.SessionSnapshot{ID: sid, Agent: domain.AgentNative, Cwd: dir}
	h.sess.sendFn = func(_ context.Context, _ domain.SessionID, _ string) error {
		go func() {
			time.Sleep(10 * time.Millisecond)
			s := domain.SessionSnapshot{ID: sid, Status: domain.StatusInterrupted}
			h.hub.Publish(domain.Event{SessionID: sid, Type: domain.EventSessionState, Session: &s})
		}()
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var res struct {
		StopReason string `json:"stopReason"`
	}
	if err := h.client.Call(ctx, "session/prompt", map[string]any{
		"sessionId": string(sid),
		"prompt":    []any{map[string]any{"type": "text", "text": "crash"}},
	}, &res); err != nil {
		t.Fatalf("session/prompt: %v", err)
	}
	if res.StopReason != "cancelled" {
		t.Fatalf("stopReason = %q, want cancelled", res.StopReason)
	}
}
