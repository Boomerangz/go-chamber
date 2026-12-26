// Package sdk implements the versioned JSON-RPC 2.0 SDK API for dsx.
package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/igorzygin/dsx/internal/adapters/hub"
	"github.com/igorzygin/dsx/internal/adapters/jsonrpc"
	"github.com/igorzygin/dsx/internal/adapters/sessionwait"
	"github.com/igorzygin/dsx/internal/app"
	"github.com/igorzygin/dsx/internal/domain"
)

const (
	ProtocolVersion = 1
	codeAppError    = -32000
)

type Sessions interface {
	CreateSession(ctx context.Context, agent domain.AgentKind, cwd string) (domain.SessionSnapshot, error)
	ListSessions(ctx context.Context) ([]domain.SessionSnapshot, error)
	GetSession(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error)
	SetModel(ctx context.Context, id domain.SessionID, model, effort string) (domain.SessionSnapshot, error)
	SetPermissionMode(ctx context.Context, id domain.SessionID, mode string) (domain.SessionSnapshot, error)
	SetApprovalReviewer(ctx context.Context, id domain.SessionID, r domain.ApprovalReviewer) (domain.SessionSnapshot, error)
	SendMessage(ctx context.Context, id domain.SessionID, text string) error
	Steer(ctx context.Context, id domain.SessionID, text string) error
	Interrupt(ctx context.Context, id domain.SessionID) error
	PendingRequests(ctx context.Context) []domain.Request
	RespondRequest(ctx context.Context, sessionID domain.SessionID, requestID domain.RequestID, answer app.RequestAnswer) error
}

type Events interface {
	Subscribe() *hub.Subscriber
	History(id domain.SessionID, since domain.Seq) []domain.Event
	LastSeq(id domain.SessionID) domain.Seq
}

type Options struct {
	Version    string
	Stateless  bool // true for HTTP /api/rpc (no initialize gate, no subscribe/shutdown)
	OnShutdown func()
}

type Server struct {
	sessions Sessions
	events   Events
	opts     Options

	mu          sync.Mutex
	initialized bool
	peer        *jsonrpc.Peer
	subs        map[domain.SessionID]context.CancelFunc
	closed      bool
}

func NewServer(sessions Sessions, events Events, opts Options) *Server {
	return &Server{
		sessions: sessions,
		events:   events,
		opts:     opts,
		subs:     make(map[domain.SessionID]context.CancelFunc),
	}
}

func (s *Server) AttachPeer(peer *jsonrpc.Peer) {
	s.mu.Lock()
	s.peer = peer
	s.mu.Unlock()
}

func (s *Server) Close() {
	s.mu.Lock()
	s.closed = true
	cancels := make([]context.CancelFunc, 0, len(s.subs))
	for id, cancel := range s.subs {
		cancels = append(cancels, cancel)
		delete(s.subs, id)
	}
	s.mu.Unlock()
	for _, c := range cancels {
		c()
	}
}

func (s *Server) Handle(ctx context.Context, req jsonrpc.Request) (any, error) {
	if req.Method == "initialize" {
		return s.handleInitialize(req.Params)
	}
	if !s.opts.Stateless {
		s.mu.Lock()
		init := s.initialized
		s.mu.Unlock()
		if !init {
			return nil, jsonrpc.NewError(codeAppError, "initialize must be called first", map[string]any{"code": "not_initialized"})
		}
	}

	switch req.Method {
	case "session.create":
		return s.handleSessionCreate(ctx, req.Params)
	case "session.list":
		return s.handleSessionList(ctx, req.Params)
	case "session.get":
		return s.handleSessionGet(ctx, req.Params)
	case "session.send":
		return s.handleSessionSend(ctx, req.Params)
	case "session.steer":
		return s.handleSessionSteer(ctx, req.Params)
	case "session.interrupt":
		return s.handleSessionInterrupt(ctx, req.Params)
	case "session.events":
		return s.handleSessionEvents(ctx, req.Params)
	case "session.subscribe":
		if s.opts.Stateless {
			return nil, jsonrpc.NewError(jsonrpc.CodeMethodNotFound, "session.subscribe is unsupported over HTTP; use /api/ws", map[string]any{"code": "unsupported"})
		}
		return s.handleSessionSubscribe(ctx, req.Params)
	case "turn.wait":
		return s.handleTurnWait(ctx, req.Params)
	case "request.list":
		return s.handleRequestList(ctx, req.Params)
	case "request.respond":
		return s.handleRequestRespond(ctx, req.Params)
	case "shutdown":
		if s.opts.Stateless {
			return nil, jsonrpc.NewError(jsonrpc.CodeMethodNotFound, "shutdown is unsupported over HTTP", map[string]any{"code": "unsupported"})
		}
		return s.handleShutdown(req.Params)
	default:
		return nil, jsonrpc.NewError(jsonrpc.CodeMethodNotFound, "method not found: "+req.Method, nil)
	}
}

func (s *Server) handleInitialize(params json.RawMessage) (any, error) {
	var req struct {
		ProtocolVersion int             `json:"protocolVersion"`
		ClientInfo      json.RawMessage `json:"clientInfo"`
	}
	if err := jsonrpc.DecodeStrict(params, &req); err != nil {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
	}
	if req.ProtocolVersion != ProtocolVersion {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, fmt.Sprintf("unsupported protocolVersion %d", req.ProtocolVersion), map[string]any{
			"code":      "unsupported_protocol_version",
			"supported": []int{ProtocolVersion},
		})
	}
	s.mu.Lock()
	s.initialized = true
	s.mu.Unlock()

	ver := s.opts.Version
	if ver == "" {
		ver = "dev"
	}
	return map[string]any{
		"protocolVersion": ProtocolVersion,
		"serverInfo": map[string]any{
			"name":    "dsx",
			"version": ver,
		},
		"capabilities": map[string]any{
			"sessions":  true,
			"streaming": !s.opts.Stateless,
			"wait":      true,
			"images":    false,
		},
	}, nil
}

func (s *Server) handleSessionCreate(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		Agent            string `json:"agent"`
		Cwd              string `json:"cwd"`
		Model            string `json:"model"`
		Effort           string `json:"effort"`
		Preset           string `json:"preset"`
		StepLimit        int    `json:"stepLimit"`
		PermissionMode   string `json:"permissionMode"`
		ApprovalReviewer string `json:"approvalReviewer"`
	}
	if err := jsonrpc.DecodeStrict(params, &req); err != nil {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
	}
	agent := domain.AgentKind(req.Agent)
	if !agent.Valid() {
		return nil, jsonrpc.NewError(codeAppError, fmt.Sprintf("invalid agent %q", req.Agent), map[string]any{"code": "invalid_agent"})
	}
	cwd, code, err := validateCwd(req.Cwd)
	if err != nil {
		if code != "" {
			return nil, jsonrpc.NewError(codeAppError, err.Error(), map[string]any{"code": code})
		}
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
	}
	if req.Model != "" || req.Effort != "" {
		if err := domain.ValidateModelChoice(agent, req.Model, req.Effort); err != nil {
			return nil, jsonrpc.NewError(codeAppError, err.Error(), map[string]any{"code": "invalid_model"})
		}
	}
	if req.PermissionMode != "" && !domain.AcceptsPermissionMode(agent, req.PermissionMode) {
		return nil, jsonrpc.NewError(codeAppError, fmt.Sprintf("invalid permissionMode %q", req.PermissionMode), map[string]any{"code": "invalid_permission_mode"})
	}
	var reviewer domain.ApprovalReviewer
	if req.ApprovalReviewer != "" {
		reviewer = domain.ApprovalReviewer(req.ApprovalReviewer)
		if !reviewer.Valid() {
			return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, fmt.Sprintf("invalid approvalReviewer %q", req.ApprovalReviewer), nil)
		}
	}

	if req.StepLimit != 0 {
		if err := domain.ValidateStepLimit(req.StepLimit); err != nil {
			return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
		}
	}

	var snap domain.SessionSnapshot
	if req.Preset != "" {
		if withPreset, ok := s.sessions.(interface {
			CreateSessionWithPreset(context.Context, domain.AgentKind, string, string) (domain.SessionSnapshot, error)
		}); ok {
			snap, err = withPreset.CreateSessionWithPreset(ctx, agent, cwd, req.Preset)
		} else {
			snap, err = s.sessions.CreateSession(ctx, agent, cwd)
		}
	} else {
		snap, err = s.sessions.CreateSession(ctx, agent, cwd)
	}
	if err != nil {
		return nil, mapError(err)
	}
	if req.Model != "" || req.Effort != "" {
		snap, err = s.sessions.SetModel(ctx, snap.ID, req.Model, req.Effort)
		if err != nil {
			return nil, mapError(err)
		}
	}
	if req.StepLimit > 0 {
		if setter, ok := s.sessions.(interface {
			SetStepLimit(context.Context, domain.SessionID, int) (domain.SessionSnapshot, error)
		}); ok {
			snap, err = setter.SetStepLimit(ctx, snap.ID, req.StepLimit)
			if err != nil {
				return nil, mapError(err)
			}
		}
	}
	if req.PermissionMode != "" {
		snap, err = s.sessions.SetPermissionMode(ctx, snap.ID, req.PermissionMode)
		if err != nil {
			return nil, mapError(err)
		}
	}
	if reviewer != "" {
		snap, err = s.sessions.SetApprovalReviewer(ctx, snap.ID, reviewer)
		if err != nil {
			return nil, mapError(err)
		}
	}
	return map[string]any{"session": snap}, nil
}

func (s *Server) handleSessionList(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		IncludeArchived bool   `json:"includeArchived"`
		Cwd             string `json:"cwd"`
	}
	if len(params) > 0 {
		if err := jsonrpc.DecodeStrict(params, &req); err != nil {
			return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
		}
	}
	all, err := s.sessions.ListSessions(ctx)
	if err != nil {
		return nil, mapError(err)
	}
	out := make([]domain.SessionSnapshot, 0, len(all))
	for _, snap := range all {
		if !req.IncludeArchived && !snap.ArchivedAt.IsZero() {
			continue
		}
		if req.Cwd != "" && filepath.Clean(snap.Cwd) != filepath.Clean(req.Cwd) {
			continue
		}
		out = append(out, snap)
	}
	return map[string]any{"sessions": out}, nil
}

func (s *Server) handleSessionGet(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		SessionID string `json:"sessionId"`
	}
	if err := jsonrpc.DecodeStrict(params, &req); err != nil {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
	}
	if req.SessionID == "" {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, "sessionId is required", nil)
	}
	snap, err := s.sessions.GetSession(ctx, domain.SessionID(req.SessionID))
	if err != nil {
		return nil, mapError(err)
	}
	return map[string]any{"session": snap}, nil
}

func (s *Server) handleSessionSend(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		SessionID string `json:"sessionId"`
		Text      string `json:"text"`
	}
	if err := jsonrpc.DecodeStrict(params, &req); err != nil {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
	}
	if req.SessionID == "" {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, "sessionId is required", nil)
	}
	if strings.TrimSpace(req.Text) == "" {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, "text is required", nil)
	}
	sid := domain.SessionID(req.SessionID)
	if err := s.sessions.SendMessage(ctx, sid, req.Text); err != nil {
		return nil, mapError(err)
	}
	return map[string]any{"seq": s.events.LastSeq(sid)}, nil
}

func (s *Server) handleSessionSteer(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		SessionID string `json:"sessionId"`
		Text      string `json:"text"`
	}
	if err := jsonrpc.DecodeStrict(params, &req); err != nil {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
	}
	if req.SessionID == "" {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, "sessionId is required", nil)
	}
	if strings.TrimSpace(req.Text) == "" {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, "text is required", nil)
	}
	sid := domain.SessionID(req.SessionID)
	if err := s.sessions.Steer(ctx, sid, req.Text); err != nil {
		return nil, mapError(err)
	}
	return map[string]any{"seq": s.events.LastSeq(sid)}, nil
}

func (s *Server) handleSessionInterrupt(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		SessionID string `json:"sessionId"`
	}
	if err := jsonrpc.DecodeStrict(params, &req); err != nil {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
	}
	if req.SessionID == "" {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, "sessionId is required", nil)
	}
	err := s.sessions.Interrupt(ctx, domain.SessionID(req.SessionID))
	if err != nil && !errors.Is(err, app.ErrNoRuntime) {
		return nil, mapError(err)
	}
	return map[string]any{}, nil
}

func (s *Server) handleSessionEvents(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		SessionID string     `json:"sessionId"`
		SinceSeq  domain.Seq `json:"sinceSeq"`
		MaxEvents int        `json:"maxEvents"`
	}
	if err := jsonrpc.DecodeStrict(params, &req); err != nil {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
	}
	if req.SessionID == "" {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, "sessionId is required", nil)
	}
	sid := domain.SessionID(req.SessionID)
	if _, err := s.sessions.GetSession(ctx, sid); err != nil {
		return nil, mapError(err)
	}
	limit := req.MaxEvents
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}
	all := s.events.History(sid, req.SinceSeq)
	hasMore := false
	if len(all) > limit {
		all = all[:limit]
		hasMore = true
	}
	nextSeq := req.SinceSeq
	if len(all) > 0 {
		nextSeq = all[len(all)-1].Seq
	}
	return map[string]any{
		"events":  all,
		"nextSeq": nextSeq,
		"hasMore": hasMore,
	}, nil
}

func (s *Server) handleSessionSubscribe(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		SessionID string      `json:"sessionId"`
		SinceSeq  *domain.Seq `json:"sinceSeq"`
	}
	if err := jsonrpc.DecodeStrict(params, &req); err != nil {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
	}
	if req.SessionID == "" {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, "sessionId is required", nil)
	}
	sid := domain.SessionID(req.SessionID)
	if _, err := s.sessions.GetSession(ctx, sid); err != nil {
		return nil, mapError(err)
	}

	s.mu.Lock()
	peer := s.peer
	if s.closed {
		s.mu.Unlock()
		return nil, jsonrpc.NewError(jsonrpc.CodeInternalError, "server is shutting down", nil)
	}
	if prev := s.subs[sid]; prev != nil {
		prev()
	}
	subCtx, cancel := context.WithCancel(context.Background())
	s.subs[sid] = cancel
	s.mu.Unlock()

	sub := s.events.Subscribe()
	lastSeq := s.events.LastSeq(sid)
	if req.SinceSeq != nil {
		hist := s.events.History(sid, *req.SinceSeq)
		lastSeq = *req.SinceSeq
		for _, ev := range hist {
			if peer != nil {
				_ = peer.Notify("session.event", map[string]any{
					"sessionId": string(sid),
					"event":     ev,
				})
			}
			lastSeq = ev.Seq
		}
	}

	go func() {
		defer sub.Close()
		cur := lastSeq
		for {
			select {
			case <-subCtx.Done():
				return
			case ev, ok := <-sub.Events():
				if !ok {
					return
				}
				if ev.SessionID != sid || ev.Seq <= cur {
					continue
				}
				cur = ev.Seq
				if peer != nil {
					_ = peer.Notify("session.event", map[string]any{
						"sessionId": string(sid),
						"event":     ev,
					})
				}
			case <-sub.Lagged():
				if peer != nil {
					_ = peer.Notify("session.lagged", map[string]any{
						"sessionId": string(sid),
						"lastSeq":   cur,
					})
				}
			}
		}
	}()

	return map[string]any{"seq": lastSeq}, nil
}

func (s *Server) handleTurnWait(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		SessionID string     `json:"sessionId"`
		SinceSeq  domain.Seq `json:"sinceSeq"`
		TimeoutMs int64      `json:"timeoutMs"`
	}
	if err := jsonrpc.DecodeStrict(params, &req); err != nil {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
	}
	if req.SessionID == "" {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, "sessionId is required", nil)
	}
	var timeout time.Duration
	if req.TimeoutMs > 0 {
		timeout = time.Duration(req.TimeoutMs) * time.Millisecond
	}
	w := sessionwait.Waiter{Sessions: s.sessions, Events: s.events}
	res, err := w.Wait(ctx, domain.SessionID(req.SessionID), sessionwait.Options{
		SinceSeq: req.SinceSeq,
		Timeout:  timeout,
	})
	if err != nil {
		return nil, mapError(err)
	}
	return res, nil
}

func (s *Server) handleRequestList(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		SessionID string `json:"sessionId"`
	}
	if len(params) > 0 {
		if err := jsonrpc.DecodeStrict(params, &req); err != nil {
			return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
		}
	}
	all := s.sessions.PendingRequests(ctx)
	out := make([]domain.Request, 0, len(all))
	for _, r := range all {
		if req.SessionID != "" && string(r.SessionID) != req.SessionID {
			continue
		}
		out = append(out, r)
	}
	return map[string]any{"requests": out}, nil
}

func (s *Server) handleRequestRespond(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		SessionID       string              `json:"sessionId"`
		RequestID       string              `json:"requestId"`
		Allow           bool                `json:"allow"`
		Message         string              `json:"message"`
		AllowForSession bool                `json:"allowForSession"`
		Answers         map[string][]string `json:"answers"`
		Content         json.RawMessage     `json:"content"`
	}
	if err := jsonrpc.DecodeStrict(params, &req); err != nil {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
	}
	if req.SessionID == "" || req.RequestID == "" {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, "sessionId and requestId are required", nil)
	}
	err := s.sessions.RespondRequest(ctx, domain.SessionID(req.SessionID), domain.RequestID(req.RequestID), app.RequestAnswer{
		Allow:           req.Allow,
		Message:         req.Message,
		AllowForSession: req.AllowForSession,
		Answers:         req.Answers,
		Content:         req.Content,
	})
	if err != nil {
		return nil, mapError(err)
	}
	return map[string]any{}, nil
}

func (s *Server) handleShutdown(params json.RawMessage) (any, error) {
	var req struct{}
	if len(params) > 0 {
		if err := jsonrpc.DecodeStrict(params, &req); err != nil {
			return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
		}
	}
	s.Close()
	if s.opts.OnShutdown != nil {
		s.opts.OnShutdown()
	}
	return map[string]any{}, nil
}

func validateCwd(cwd string) (string, string, error) {
	if strings.TrimSpace(cwd) == "" {
		return "", "", errors.New("cwd is required")
	}
	if !filepath.IsAbs(cwd) {
		return "", "", errors.New("cwd must be an absolute path")
	}
	info, err := os.Stat(cwd)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", "folder_not_found", fmt.Errorf("cwd: %w", err)
		}
		return "", "", fmt.Errorf("cwd: %w", err)
	}
	if !info.IsDir() {
		return "", "", errors.New("cwd must be a directory")
	}
	return filepath.Clean(cwd), "", nil
}

func mapError(err error) error {
	switch {
	case errors.Is(err, app.ErrSessionNotFound):
		return jsonrpc.NewError(codeAppError, err.Error(), map[string]any{"code": "session_not_found"})
	case errors.Is(err, app.ErrRequestNotFound):
		return jsonrpc.NewError(codeAppError, err.Error(), map[string]any{"code": "request_not_found"})
	case errors.Is(err, domain.ErrSessionBusy):
		return jsonrpc.NewError(codeAppError, err.Error(), map[string]any{"code": "session_busy"})
	case errors.Is(err, domain.ErrInvalidModel):
		return jsonrpc.NewError(codeAppError, err.Error(), map[string]any{"code": "invalid_model"})
	case errors.Is(err, domain.ErrInvalidPermissionMode):
		return jsonrpc.NewError(codeAppError, err.Error(), map[string]any{"code": "invalid_permission_mode"})
	case errors.Is(err, domain.ErrFolderGone):
		return jsonrpc.NewError(codeAppError, err.Error(), map[string]any{"code": "folder_gone"})
	case errors.Is(err, domain.ErrCLIMissing):
		return jsonrpc.NewError(codeAppError, err.Error(), map[string]any{"code": "cli_missing"})
	case errors.Is(err, domain.ErrInvalidSession):
		return jsonrpc.NewError(codeAppError, err.Error(), map[string]any{"code": "invalid_agent"})
	case errors.Is(err, domain.ErrInvalidReviewer),
		errors.Is(err, domain.ErrInvalidTransition):
		return jsonrpc.NewError(codeAppError, err.Error(), map[string]any{"code": "internal"})
	default:
		log.Printf("sdk internal error: %v", err)
		return jsonrpc.NewError(jsonrpc.CodeInternalError, "internal error", map[string]any{"code": "internal"})
	}
}
