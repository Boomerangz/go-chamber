package sdk_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/hub"
	"github.com/igorzygin/go-chamber/internal/adapters/jsonrpc"
	"github.com/igorzygin/go-chamber/internal/adapters/sdk"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakeSDKSessions struct {
	mu       sync.Mutex
	sessions map[domain.SessionID]domain.SessionSnapshot
	pending  []domain.Request
	sendFn   func(ctx context.Context, id domain.SessionID, text string) error
	steerFn  func(ctx context.Context, id domain.SessionID, text string) error
	lastAns  app.RequestAnswer
}

func newFakeSDKSessions() *fakeSDKSessions {
	return &fakeSDKSessions{
		sessions: make(map[domain.SessionID]domain.SessionSnapshot),
	}
}

func (f *fakeSDKSessions) CreateSession(_ context.Context, agent domain.AgentKind, cwd string) (domain.SessionSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := domain.SessionID("sdk-1")
	snap := domain.SessionSnapshot{ID: id, Agent: agent, Cwd: cwd, Status: domain.StatusIdle}
	f.sessions[id] = snap
	return snap, nil
}

func (f *fakeSDKSessions) ListSessions(_ context.Context) ([]domain.SessionSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domain.SessionSnapshot, 0, len(f.sessions))
	for _, s := range f.sessions {
		out = append(out, s)
	}
	return out, nil
}

func (f *fakeSDKSessions) GetSession(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.sessions[id]
	if !ok {
		return domain.SessionSnapshot{}, app.ErrSessionNotFound
	}
	return s, nil
}

func (f *fakeSDKSessions) SetModel(_ context.Context, id domain.SessionID, model, effort string) (domain.SessionSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.sessions[id]
	s.Model = model
	s.Effort = effort
	f.sessions[id] = s
	return s, nil
}

func (f *fakeSDKSessions) SetPermissionMode(_ context.Context, id domain.SessionID, mode string) (domain.SessionSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.sessions[id]
	s.PermissionMode = mode
	f.sessions[id] = s
	return s, nil
}

func (f *fakeSDKSessions) SetApprovalReviewer(_ context.Context, id domain.SessionID, r domain.ApprovalReviewer) (domain.SessionSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.sessions[id]
	s.ApprovalReviewer = r
	f.sessions[id] = s
	return s, nil
}

func (f *fakeSDKSessions) SendMessage(ctx context.Context, id domain.SessionID, text string) error {
	if f.sendFn != nil {
		return f.sendFn(ctx, id, text)
	}
	return nil
}

func (f *fakeSDKSessions) Steer(ctx context.Context, id domain.SessionID, text string) error {
	if f.steerFn != nil {
		return f.steerFn(ctx, id, text)
	}
	return nil
}

func (f *fakeSDKSessions) Interrupt(_ context.Context, _ domain.SessionID) error {
	return app.ErrNoRuntime
}

func (f *fakeSDKSessions) PendingRequests(_ context.Context) []domain.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]domain.Request(nil), f.pending...)
}

func (f *fakeSDKSessions) RespondRequest(_ context.Context, _ domain.SessionID, rid domain.RequestID, ans app.RequestAnswer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.pending {
		if r.ID == rid {
			f.lastAns = ans
			return nil
		}
	}
	return app.ErrRequestNotFound
}

type sdkHarness struct {
	client *jsonrpc.Peer
	srv    *sdk.Server
	hub    *hub.Hub
	sess   *fakeSDKSessions

	mu     sync.Mutex
	events []map[string]any
	cancel context.CancelFunc
	done   chan error
}

func startSDKTest(t *testing.T, opts sdk.Options) *sdkHarness {
	t.Helper()
	h := hub.New()
	sess := newFakeSDKSessions()
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()

	ctx, cancel := context.WithCancel(context.Background())
	srv := sdk.NewServer(sess, h, opts)
	srvPeer := jsonrpc.NewPeer(c2sR, s2cW, srv.Handle)
	srv.AttachPeer(srvPeer)

	harness := &sdkHarness{
		srv:    srv,
		hub:    h,
		sess:   sess,
		cancel: cancel,
		done:   make(chan error, 1),
	}

	clientPeer := jsonrpc.NewPeer(s2cR, c2sW, func(_ context.Context, req jsonrpc.Request) (any, error) {
		if req.Method == "session.event" || req.Method == "session.lagged" {
			var p map[string]any
			if err := json.Unmarshal(req.Params, &p); err == nil {
				harness.mu.Lock()
				harness.events = append(harness.events, p)
				harness.mu.Unlock()
			}
			return nil, nil
		}
		return nil, jsonrpc.NewError(jsonrpc.CodeMethodNotFound, "unknown method", nil)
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
		srv.Close()
		_ = c2sW.Close()
		_ = s2cR.Close()
		<-harness.done
	})

	return harness
}

func TestSDKInitializeVersionAndGuard(t *testing.T) {
	h := startSDKTest(t, sdk.Options{Version: "vtest"})

	// Calling before initialize -> not_initialized
	err := h.client.Call(context.Background(), "session.list", map[string]any{}, nil)
	var rpcErr *jsonrpc.Error
	if !errors.As(err, &rpcErr) {
		t.Fatalf("expected rpcErr, got %v", err)
	}
	if data, _ := rpcErr.Data.(map[string]any); data["code"] != "not_initialized" {
		t.Fatalf("expected not_initialized, got %+v", rpcErr)
	}

	// Unsupported protocolVersion -> -32602 unsupported_protocol_version
	err = h.client.Call(context.Background(), "initialize", map[string]any{"protocolVersion": 2}, nil)
	if !errors.As(err, &rpcErr) || rpcErr.Code != jsonrpc.CodeInvalidParams {
		t.Fatalf("expected -32602, got %v", err)
	}

	var initRes map[string]any
	if err := h.client.Call(context.Background(), "initialize", map[string]any{"protocolVersion": 1}, &initRes); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	if initRes["protocolVersion"] != float64(1) {
		t.Fatalf("protocolVersion = %v", initRes["protocolVersion"])
	}
}

func TestSDKSessionLifecycleWaitSubscribeAndRequests(t *testing.T) {
	dir := t.TempDir()
	h := startSDKTest(t, sdk.Options{Version: "vtest"})

	if err := h.client.Call(context.Background(), "initialize", map[string]any{"protocolVersion": 1}, nil); err != nil {
		t.Fatalf("initialize: %v", err)
	}

	var created struct {
		Session domain.SessionSnapshot `json:"session"`
	}
	if err := h.client.Call(context.Background(), "session.create", map[string]any{
		"agent": "native",
		"cwd":   dir,
		"model": "gpt-5",
	}, &created); err != nil {
		t.Fatalf("session.create: %v", err)
	}
	sid := created.Session.ID

	// Subscribe with sinceSeq=0
	var subRes struct {
		Seq domain.Seq `json:"seq"`
	}
	if err := h.client.Call(context.Background(), "session.subscribe", map[string]any{
		"sessionId": string(sid),
	}, &subRes); err != nil {
		t.Fatalf("session.subscribe: %v", err)
	}

	h.sess.sendFn = func(_ context.Context, id domain.SessionID, text string) error {
		go func() {
			h.hub.Publish(domain.Event{
				Type:      domain.EventItemUpdated,
				SessionID: id,
				Item: &domain.Item{
					ID:     "a1",
					Kind:   domain.ItemAssistantMessage,
					Status: domain.ItemCompleted,
					Text:   "done: " + text,
				},
			})
			h.hub.Publish(domain.Event{
				Type:      domain.EventTurnEnded,
				SessionID: id,
				Result:    &domain.TurnResult{Text: "done: " + text},
			})
		}()
		return nil
	}

	var sendRes struct {
		Seq domain.Seq `json:"seq"`
	}
	if err := h.client.Call(context.Background(), "session.send", map[string]any{
		"sessionId": string(sid),
		"text":      "ping",
	}, &sendRes); err != nil {
		t.Fatalf("session.send: %v", err)
	}

	var waitRes struct {
		Status string `json:"status"`
		Final  string `json:"final"`
	}
	if err := h.client.Call(context.Background(), "turn.wait", map[string]any{
		"sessionId": string(sid),
		"sinceSeq":  subRes.Seq,
		"timeoutMs": 3000,
	}, &waitRes); err != nil {
		t.Fatalf("turn.wait: %v", err)
	}
	if waitRes.Final != "done: ping" {
		t.Fatalf("wait final = %q, want 'done: ping'", waitRes.Final)
	}

	// Verify session.event notifications arrived
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		h.mu.Lock()
		n := len(h.events)
		h.mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.mu.Lock()
	evCount := len(h.events)
	h.mu.Unlock()
	if evCount < 2 {
		t.Fatalf("expected >=2 session.event notifications, got %d", evCount)
	}

	// session.events pagination
	var eventsRes struct {
		Events  []domain.Event `json:"events"`
		NextSeq domain.Seq     `json:"nextSeq"`
		HasMore bool           `json:"hasMore"`
	}
	if err := h.client.Call(context.Background(), "session.events", map[string]any{
		"sessionId": string(sid),
		"maxEvents": 1,
	}, &eventsRes); err != nil {
		t.Fatalf("session.events: %v", err)
	}
	if len(eventsRes.Events) != 1 || !eventsRes.HasMore {
		t.Fatalf("eventsRes = %+v", eventsRes)
	}

	// request.list and request.respond
	h.sess.mu.Lock()
	h.sess.pending = []domain.Request{{ID: "r1", SessionID: sid, Kind: domain.RequestPermission}}
	h.sess.mu.Unlock()

	var reqList struct {
		Requests []domain.Request `json:"requests"`
	}
	if err := h.client.Call(context.Background(), "request.list", map[string]any{"sessionId": string(sid)}, &reqList); err != nil {
		t.Fatalf("request.list: %v", err)
	}
	if len(reqList.Requests) != 1 || reqList.Requests[0].ID != "r1" {
		t.Fatalf("reqList = %+v", reqList)
	}
	if err := h.client.Call(context.Background(), "request.respond", map[string]any{
		"sessionId": string(sid),
		"requestId": "r1",
		"allow":     true,
	}, nil); err != nil {
		t.Fatalf("request.respond: %v", err)
	}
	if !h.sess.lastAns.Allow {
		t.Fatalf("expected Allow=true")
	}

	// Unknown requestId -> request_not_found
	err := h.client.Call(context.Background(), "request.respond", map[string]any{
		"sessionId": string(sid),
		"requestId": "missing",
		"allow":     false,
	}, nil)
	var rpcErr *jsonrpc.Error
	if !errors.As(err, &rpcErr) {
		t.Fatalf("expected rpcErr, got %v", err)
	}
	if data, _ := rpcErr.Data.(map[string]any); data["code"] != "request_not_found" {
		t.Fatalf("expected request_not_found, got %+v", rpcErr)
	}

	// session.interrupt (ErrNoRuntime -> ok)
	if err := h.client.Call(context.Background(), "session.interrupt", map[string]any{"sessionId": string(sid)}, nil); err != nil {
		t.Fatalf("session.interrupt: %v", err)
	}
}


func TestSDKErrorCodesListGetSteerAndShutdown(t *testing.T) {
	dir := t.TempDir()
	var shutCalled bool
	h := startSDKTest(t, sdk.Options{
		Version: "vtest",
		OnShutdown: func() {
			shutCalled = true
		},
	})
	if err := h.client.Call(context.Background(), "initialize", map[string]any{"protocolVersion": 1}, nil); err != nil {
		t.Fatalf("initialize: %v", err)
	}

	assertAppCode := func(err error, wantCode string) {
		t.Helper()
		var rpcErr *jsonrpc.Error
		if !errors.As(err, &rpcErr) || rpcErr.Code != -32000 {
			t.Fatalf("expected -32000 (%s), got %v", wantCode, err)
		}
		data, _ := rpcErr.Data.(map[string]any)
		if data["code"] != wantCode {
			t.Fatalf("data.code = %v, want %s", data["code"], wantCode)
		}
	}

	assertAppCode(h.client.Call(context.Background(), "session.create", map[string]any{"agent": "bogus", "cwd": dir}, nil), "invalid_agent")
	assertAppCode(h.client.Call(context.Background(), "session.create", map[string]any{"agent": "native", "cwd": dir + "/missing"}, nil), "folder_not_found")
	assertAppCode(h.client.Call(context.Background(), "session.create", map[string]any{"agent": "native", "cwd": dir, "model": "bad model!"}, nil), "invalid_model")
	assertAppCode(h.client.Call(context.Background(), "session.create", map[string]any{"agent": "native", "cwd": dir, "permissionMode": "bogus"}, nil), "invalid_permission_mode")
	assertAppCode(h.client.Call(context.Background(), "session.get", map[string]any{"sessionId": "nope"}, nil), "session_not_found")

	var created struct {
		Session domain.SessionSnapshot `json:"session"`
	}
	if err := h.client.Call(context.Background(), "session.create", map[string]any{
		"agent":            "native",
		"cwd":              dir,
		"permissionMode":   "auto",
		"approvalReviewer": "user",
	}, &created); err != nil {
		t.Fatalf("session.create: %v", err)
	}

	var listRes struct {
		Sessions []domain.SessionSnapshot `json:"sessions"`
	}
	if err := h.client.Call(context.Background(), "session.list", map[string]any{"cwd": dir}, &listRes); err != nil || len(listRes.Sessions) != 1 {
		t.Fatalf("session.list = %+v err=%v", listRes, err)
	}

	var gotRes struct {
		Session domain.SessionSnapshot `json:"session"`
	}
	if err := h.client.Call(context.Background(), "session.get", map[string]any{"sessionId": string(created.Session.ID)}, &gotRes); err != nil || gotRes.Session.ID != created.Session.ID {
		t.Fatalf("session.get = %+v err=%v", gotRes, err)
	}

	if err := h.client.Call(context.Background(), "session.steer", map[string]any{"sessionId": string(created.Session.ID), "text": "nudge"}, nil); err != nil {
		t.Fatalf("session.steer: %v", err)
	}

	if err := h.client.Call(context.Background(), "shutdown", map[string]any{}, nil); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	if !shutCalled {
		t.Fatalf("expected OnShutdown callback to be called")
	}
}


func TestSDKStatelessAndValidationPaths(t *testing.T) {
	h := startSDKTest(t, sdk.Options{Version: "vtest", Stateless: true})

	// Stateless allows session.list without initialize, rejects subscribe/shutdown.
	if err := h.client.Call(context.Background(), "session.list", map[string]any{}, nil); err != nil {
		t.Fatalf("stateless session.list: %v", err)
	}
	for _, m := range []string{"session.subscribe", "shutdown"} {
		err := h.client.Call(context.Background(), m, map[string]any{}, nil)
		var rpcErr *jsonrpc.Error
		if !errors.As(err, &rpcErr) || rpcErr.Code != jsonrpc.CodeMethodNotFound {
			t.Fatalf("%s in stateless expected -32601, got %v", m, err)
		}
	}

	// Missing required params -> -32602
	for _, tc := range []struct {
		method string
		params any
	}{
		{"session.get", map[string]any{"sessionId": ""}},
		{"session.send", map[string]any{"sessionId": "s1", "text": "  "}},
		{"session.steer", map[string]any{"sessionId": "", "text": "x"}},
		{"session.interrupt", map[string]any{"sessionId": ""}},
		{"session.events", map[string]any{"sessionId": ""}},
		{"turn.wait", map[string]any{"sessionId": ""}},
		{"request.respond", map[string]any{"sessionId": "", "requestId": ""}},
		{"unknown.method", map[string]any{}},
	} {
		err := h.client.Call(context.Background(), tc.method, tc.params, nil)
		if err == nil {
			t.Fatalf("expected error for %s", tc.method)
		}
	}
}


func TestSDKSubscribeReplayAndReplace(t *testing.T) {
	// session.subscribe with sinceSeq replay and replacement + request.list without sessionId
	h2 := startSDKTest(t, sdk.Options{Version: "vtest"})
	if err := h2.client.Call(context.Background(), "initialize", map[string]any{"protocolVersion": 1}, nil); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	dir := t.TempDir()
	var created struct {
		Session domain.SessionSnapshot `json:"session"`
	}
	if err := h2.client.Call(context.Background(), "session.create", map[string]any{"agent": "native", "cwd": dir}, &created); err != nil {
		t.Fatalf("session.create: %v", err)
	}
	h2.hub.Publish(domain.Event{SessionID: created.Session.ID, Type: domain.EventItemUpdated, Item: &domain.Item{ID: "u1", Kind: domain.ItemUserMessage, Text: "hist"}})
	var sub1 struct {
		Seq domain.Seq `json:"seq"`
	}
	if err := h2.client.Call(context.Background(), "session.subscribe", map[string]any{"sessionId": string(created.Session.ID), "sinceSeq": 0}, &sub1); err != nil || sub1.Seq == 0 {
		t.Fatalf("subscribe replay: %+v err=%v", sub1, err)
	}
	// Replace subscription
	if err := h2.client.Call(context.Background(), "session.subscribe", map[string]any{"sessionId": string(created.Session.ID)}, &sub1); err != nil {
		t.Fatalf("subscribe replace: %v", err)
	}
	var reqAll struct {
		Requests []domain.Request `json:"requests"`
	}
	if err := h2.client.Call(context.Background(), "request.list", map[string]any{}, &reqAll); err != nil {
		t.Fatalf("request.list all: %v", err)
	}
}
