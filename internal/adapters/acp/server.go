// Package acp implements an Agent Client Protocol (ACP v1) stdio JSON-RPC server.
package acp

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
	"github.com/igorzygin/dsx/internal/app"
	"github.com/igorzygin/dsx/internal/domain"
)

const ProtocolVersion = 1

type Sessions interface {
	CreateSession(ctx context.Context, agent domain.AgentKind, cwd string) (domain.SessionSnapshot, error)
	GetSession(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error)
	SetModel(ctx context.Context, id domain.SessionID, model, effort string) (domain.SessionSnapshot, error)
	SetPermissionMode(ctx context.Context, id domain.SessionID, mode string) (domain.SessionSnapshot, error)
	SendMessage(ctx context.Context, id domain.SessionID, text string) error
	Interrupt(ctx context.Context, id domain.SessionID) error
	RespondRequest(ctx context.Context, sessionID domain.SessionID, requestID domain.RequestID, answer app.RequestAnswer) error
}

type Events interface {
	Subscribe() *hub.Subscriber
	History(id domain.SessionID, since domain.Seq) []domain.Event
	LastSeq(id domain.SessionID) domain.Seq
}

type Options struct {
	Version        string
	DefaultAgent   domain.AgentKind
	Model          string
	Effort         string
	PermissionMode string
}

type Server struct {
	sessions Sessions
	events   Events
	opts     Options

	mu     sync.Mutex
	peer   *jsonrpc.Peer
	active map[domain.SessionID]*activePrompt
}

type activePrompt struct {
	cancel context.CancelFunc
}

func NewServer(sessions Sessions, events Events, opts Options) *Server {
	if opts.DefaultAgent == "" {
		opts.DefaultAgent = domain.AgentNative
	}
	return &Server{
		sessions: sessions,
		events:   events,
		opts:     opts,
		active:   make(map[domain.SessionID]*activePrompt),
	}
}

func (s *Server) AttachPeer(peer *jsonrpc.Peer) {
	s.mu.Lock()
	s.peer = peer
	s.mu.Unlock()
}

func (s *Server) getPeer() *jsonrpc.Peer {
	s.mu.Lock()
	p := s.peer
	s.mu.Unlock()
	return p
}

func (s *Server) Handle(ctx context.Context, req jsonrpc.Request) (any, error) {
	switch req.Method {
	case "initialize":
		return s.handleInitialize(req.Params)
	case "authenticate":
		return s.handleAuthenticate(req.Params)
	case "session/new":
		return s.handleSessionNew(ctx, req.Params)
	case "session/load":
		return s.handleSessionLoad(ctx, req.Params)
	case "session/prompt":
		return s.handleSessionPrompt(ctx, req.Params)
	case "session/cancel":
		s.handleSessionCancel(ctx, req.Params)
		return nil, nil
	default:
		return nil, jsonrpc.NewError(jsonrpc.CodeMethodNotFound, "method not found: "+req.Method, nil)
	}
}

// CancelAll interrupts any active prompts (used on EOF or shutdown).
func (s *Server) CancelAll(ctx context.Context) {
	s.mu.Lock()
	ids := make([]domain.SessionID, 0, len(s.active))
	for id, ap := range s.active {
		ids = append(ids, id)
		ap.cancel()
	}
	s.mu.Unlock()
	for _, id := range ids {
		cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_ = s.sessions.Interrupt(cctx, id)
		cancel()
	}
}

func (s *Server) handleInitialize(params json.RawMessage) (any, error) {
	var req struct {
		ProtocolVersion    any             `json:"protocolVersion"`
		ClientCapabilities json.RawMessage `json:"clientCapabilities"`
		ClientInfo         json.RawMessage `json:"clientInfo"`
	}
	if len(params) > 0 {
		if err := jsonrpc.DecodeStrict(params, &req); err != nil {
			return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
		}
	}
	ver := s.opts.Version
	if ver == "" {
		ver = "dev"
	}
	return map[string]any{
		"protocolVersion": ProtocolVersion,
		"agentInfo": map[string]any{
			"name":    "dsx",
			"title":   "dsx",
			"version": ver,
		},
		"agentCapabilities": map[string]any{
			"loadSession": true,
			"promptCapabilities": map[string]any{
				"image":           false,
				"audio":           false,
				"embeddedContext": false,
			},
			"mcpCapabilities": map[string]any{},
		},
		"authMethods": []any{},
	}, nil
}

func (s *Server) handleAuthenticate(params json.RawMessage) (any, error) {
	var req struct {
		MethodID string `json:"methodId"`
	}
	if len(params) > 0 {
		if err := jsonrpc.DecodeStrict(params, &req); err != nil {
			return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
		}
	}
	return map[string]any{}, nil
}

func (s *Server) handleSessionNew(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		Cwd        string            `json:"cwd"`
		MCPServers []json.RawMessage `json:"mcpServers"`
	}
	if err := jsonrpc.DecodeStrict(params, &req); err != nil {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
	}
	if len(req.MCPServers) > 0 {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, "mcpServers is unsupported; configure MCP servers in dsx settings", map[string]any{"code": "unsupported"})
	}
	cwd, err := validateCwd(req.Cwd)
	if err != nil {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
	}

	snap, err := s.sessions.CreateSession(ctx, s.opts.DefaultAgent, cwd)
	if err != nil {
		return nil, mapAppError(err)
	}
	if s.opts.Model != "" || s.opts.Effort != "" {
		snap, err = s.sessions.SetModel(ctx, snap.ID, s.opts.Model, s.opts.Effort)
		if err != nil {
			return nil, mapAppError(err)
		}
	}
	if s.opts.PermissionMode != "" {
		snap, err = s.sessions.SetPermissionMode(ctx, snap.ID, s.opts.PermissionMode)
		if err != nil {
			return nil, mapAppError(err)
		}
	}
	return map[string]any{"sessionId": string(snap.ID)}, nil
}

func (s *Server) handleSessionLoad(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		SessionID  string            `json:"sessionId"`
		Cwd        string            `json:"cwd"`
		MCPServers []json.RawMessage `json:"mcpServers"`
	}
	if err := jsonrpc.DecodeStrict(params, &req); err != nil {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
	}
	if req.SessionID == "" {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, "sessionId is required", nil)
	}
	if len(req.MCPServers) > 0 {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, "mcpServers is unsupported", map[string]any{"code": "unsupported"})
	}
	cwd, err := validateCwd(req.Cwd)
	if err != nil {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
	}
	snap, err := s.sessions.GetSession(ctx, domain.SessionID(req.SessionID))
	if err != nil {
		return nil, mapAppError(err)
	}
	if !samePath(cwd, snap.Cwd) {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, fmt.Sprintf("cwd %q does not match session cwd %q", cwd, snap.Cwd), nil)
	}

	history := s.events.History(snap.ID, 0)
	streamedDeltas := make(map[domain.ItemID]bool)
	for _, ev := range history {
		s.emitEventUpdate(snap.ID, ev, streamedDeltas, true)
	}
	return map[string]any{}, nil
}

func (s *Server) handleSessionPrompt(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		SessionID string `json:"sessionId"`
		Prompt    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"prompt"`
	}
	if err := jsonrpc.DecodeStrict(params, &req); err != nil {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
	}
	if req.SessionID == "" {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, "sessionId is required", nil)
	}
	if len(req.Prompt) == 0 {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, "prompt is required", nil)
	}
	parts := make([]string, 0, len(req.Prompt))
	for _, block := range req.Prompt {
		if block.Type != "text" {
			return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, fmt.Sprintf("unsupported prompt block type %q", block.Type), map[string]any{"code": "unsupported_content"})
		}
		parts = append(parts, block.Text)
	}
	text := strings.Join(parts, "\n")
	if strings.TrimSpace(text) == "" {
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, "prompt text is empty", nil)
	}

	sid := domain.SessionID(req.SessionID)
	pctx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	if _, busy := s.active[sid]; busy {
		s.mu.Unlock()
		cancel()
		return nil, jsonrpc.NewError(jsonrpc.CodeInvalidParams, "session already has an active prompt", nil)
	}
	s.active[sid] = &activePrompt{cancel: cancel}
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		delete(s.active, sid)
		s.mu.Unlock()
	}()

	sub := s.events.Subscribe()
	defer sub.Close()
	baseline := s.events.LastSeq(sid)

	if err := s.sessions.SendMessage(pctx, sid, text); err != nil {
		return nil, mapAppError(err)
	}

	streamedDeltas := make(map[domain.ItemID]bool)
	handledReqs := make(map[domain.RequestID]bool)
	lastSeq := baseline
	sawRunning := false

	processEvent := func(ev domain.Event) (done bool, stopReason string) {
		if ev.SessionID != sid || ev.Seq <= lastSeq {
			return false, ""
		}
		lastSeq = ev.Seq
		switch ev.Type {
		case domain.EventTurnStarted:
			sawRunning = true
		case domain.EventSessionState:
			if ev.Session != nil {
				switch ev.Session.Status {
				case domain.StatusRunning:
					sawRunning = true
				case domain.StatusInterrupted:
					return true, "cancelled"
				default:
					if sawRunning {
						return true, "end_turn"
					}
				}
			}
		case domain.EventRequestOpened:
			if ev.Request != nil && !handledReqs[ev.Request.ID] {
				handledReqs[ev.Request.ID] = true
				r := *ev.Request
				go s.resolveRequest(pctx, sid, r)
			}
		case domain.EventTurnEnded:
			if ev.Result != nil && (ev.Result.Stopped || ev.Result.InterruptionReason != "") {
				return true, "cancelled"
			}
			return true, "end_turn"
		default:
			s.emitEventUpdate(sid, ev, streamedDeltas, false)
		}
		return false, ""
	}

	// Catch up once in case the turn emitted events or finished before entering select.
	for _, ev := range s.events.History(sid, lastSeq) {
		if done, reason := processEvent(ev); done {
			return map[string]any{"stopReason": reason}, nil
		}
	}

	for {
		select {
		case <-pctx.Done():
			cctx, ccancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = s.sessions.Interrupt(cctx, sid)
			ccancel()
			return map[string]any{"stopReason": "cancelled"}, nil
		case ev, ok := <-sub.Events():
			if !ok {
				return map[string]any{"stopReason": "cancelled"}, nil
			}
			if done, reason := processEvent(ev); done {
				return map[string]any{"stopReason": reason}, nil
			}
		case <-sub.Lagged():
			for _, ev := range s.events.History(sid, lastSeq) {
				if done, reason := processEvent(ev); done {
					return map[string]any{"stopReason": reason}, nil
				}
			}
		}
	}
}

func (s *Server) handleSessionCancel(ctx context.Context, params json.RawMessage) {
	var req struct {
		SessionID string `json:"sessionId"`
	}
	if err := jsonrpc.DecodeStrict(params, &req); err != nil || req.SessionID == "" {
		return
	}
	sid := domain.SessionID(req.SessionID)
	s.mu.Lock()
	ap := s.active[sid]
	s.mu.Unlock()
	if ap != nil {
		ap.cancel()
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_ = s.sessions.Interrupt(cctx, sid)
}

func (s *Server) resolveRequest(ctx context.Context, sid domain.SessionID, req domain.Request) {
	if req.Kind != domain.RequestPermission {
		_ = s.sessions.RespondRequest(ctx, sid, req.ID, app.RequestAnswer{
			Allow:   false,
			Message: "ACP does not support user questions/elicitation",
		})
		return
	}

	peer := s.getPeer()
	if peer == nil {
		_ = s.sessions.RespondRequest(ctx, sid, req.ID, app.RequestAnswer{
			Allow:   false,
			Message: "ACP peer unavailable",
		})
		return
	}

	var rawInput any
	if len(req.Payload) > 0 {
		_ = json.Unmarshal(req.Payload, &rawInput)
	}
	title := req.Title
	if title == "" {
		title = req.Gist()
	}
	if title == "" {
		title = "Permission requested"
	}

	callParams := map[string]any{
		"sessionId": string(sid),
		"toolCall": map[string]any{
			"toolCallId": string(req.ItemID),
			"title":      title,
			"rawInput":   rawInput,
		},
		"options": []map[string]any{
			{"optionId": "allow_once", "name": "Allow once", "kind": "allow_once"},
			{"optionId": "allow_always", "name": "Allow for session", "kind": "allow_always"},
			{"optionId": "reject_once", "name": "Reject", "kind": "reject_once"},
		},
	}

	var resp struct {
		Outcome struct {
			Outcome  string `json:"outcome"`
			OptionID string `json:"optionId"`
		} `json:"outcome"`
	}
	err := peer.Call(ctx, "session/request_permission", callParams, &resp)
	if err != nil {
		cctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.sessions.RespondRequest(cctx, sid, req.ID, app.RequestAnswer{
			Allow:   false,
			Message: "permission request cancelled or failed",
		})
		return
	}

	ans := app.RequestAnswer{Allow: false, Message: "rejected by ACP client"}
	if resp.Outcome.Outcome == "selected" {
		switch resp.Outcome.OptionID {
		case "allow_once":
			ans = app.RequestAnswer{Allow: true}
		case "allow_always":
			ans = app.RequestAnswer{Allow: true, AllowForSession: true}
		case "reject_once":
			ans = app.RequestAnswer{Allow: false, Message: "rejected by ACP client"}
		}
	}
	cctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.sessions.RespondRequest(cctx, sid, req.ID, ans)
}

func (s *Server) emitEventUpdate(sid domain.SessionID, ev domain.Event, streamedDeltas map[domain.ItemID]bool, includeUser bool) {
	peer := s.getPeer()
	if peer == nil {
		return
	}

	switch ev.Type {
	case domain.EventTextDelta:
		if ev.Delta == nil || ev.Delta.Text == "" {
			return
		}
		streamedDeltas[ev.Delta.ItemID] = true
		_ = peer.Notify("session/update", map[string]any{
			"sessionId": string(sid),
			"update": map[string]any{
				"sessionUpdate": "agent_message_chunk",
				"messageId":     string(ev.Delta.ItemID),
				"content": map[string]any{
					"type": "text",
					"text": ev.Delta.Text,
				},
			},
		})
	case domain.EventItemUpdated:
		if ev.Item == nil {
			return
		}
		it := ev.Item
		switch it.Kind {
		case domain.ItemUserMessage:
			if !includeUser || it.Text == "" {
				return
			}
			_ = peer.Notify("session/update", map[string]any{
				"sessionId": string(sid),
				"update": map[string]any{
					"sessionUpdate": "user_message_chunk",
					"messageId":     string(it.ID),
					"content": map[string]any{
						"type": "text",
						"text": it.Text,
					},
				},
			})
		case domain.ItemAssistantMessage:
			if streamedDeltas[it.ID] || it.Text == "" {
				return
			}
			_ = peer.Notify("session/update", map[string]any{
				"sessionId": string(sid),
				"update": map[string]any{
					"sessionUpdate": "agent_message_chunk",
					"messageId":     string(it.ID),
					"content": map[string]any{
						"type": "text",
						"text": it.Text,
					},
				},
			})
		case domain.ItemReasoning:
			if it.Text == "" {
				return
			}
			_ = peer.Notify("session/update", map[string]any{
				"sessionId": string(sid),
				"update": map[string]any{
					"sessionUpdate": "agent_thought_chunk",
					"messageId":     string(it.ID),
					"content": map[string]any{
						"type": "text",
						"text": it.Text,
					},
				},
			})
		case domain.ItemToolCall, domain.ItemCommand:
			s.emitToolUpdate(peer, sid, it)
		case domain.ItemFileChange:
			s.emitFileChangeUpdate(peer, sid, it)
		case domain.ItemPlan:
			if entries := parsePlanEntries(it.Text); len(entries) > 0 {
				_ = peer.Notify("session/update", map[string]any{
					"sessionId": string(sid),
					"update": map[string]any{
						"sessionUpdate": "plan",
						"entries":       entries,
					},
				})
			}
		}
	}
}

func (s *Server) emitToolUpdate(peer *jsonrpc.Peer, sid domain.SessionID, it *domain.Item) {
	status := "in_progress"
	updateKind := "tool_call"
	switch it.Status {
	case domain.ItemCompleted:
		status = "completed"
		updateKind = "tool_call_update"
	case domain.ItemFailed:
		status = "failed"
		updateKind = "tool_call_update"
	}
	title := it.Name
	if title == "" {
		title = string(it.Kind)
	}
	var rawInput any
	if len(it.Input) > 0 {
		_ = json.Unmarshal(it.Input, &rawInput)
	}
	up := map[string]any{
		"sessionUpdate": updateKind,
		"toolCallId":    string(it.ID),
		"title":         title,
		"kind":          acpToolKind(it.Kind, it.Name),
		"status":        status,
	}
	if rawInput != nil {
		up["rawInput"] = rawInput
	}
	if it.Text != "" {
		up["content"] = []map[string]any{{
			"type": "content",
			"content": map[string]any{
				"type": "text",
				"text": it.Text,
			},
		}}
	}
	_ = peer.Notify("session/update", map[string]any{
		"sessionId": string(sid),
		"update":    up,
	})
}

func (s *Server) emitFileChangeUpdate(peer *jsonrpc.Peer, sid domain.SessionID, it *domain.Item) {
	status := "in_progress"
	updateKind := "tool_call"
	if it.Status == domain.ItemCompleted {
		status = "completed"
		updateKind = "tool_call_update"
	} else if it.Status == domain.ItemFailed {
		status = "failed"
		updateKind = "tool_call_update"
	}
	title := it.Path
	if title == "" {
		title = "file change"
	}
	up := map[string]any{
		"sessionUpdate": updateKind,
		"toolCallId":    string(it.ID),
		"title":         title,
		"kind":          "edit",
		"status":        status,
	}
	if it.Diff != "" {
		up["content"] = []map[string]any{{
			"type":    "diff",
			"path":    it.Path,
			"newText": it.Diff,
		}}
	}
	_ = peer.Notify("session/update", map[string]any{
		"sessionId": string(sid),
		"update":    up,
	})
}

func acpToolKind(kind domain.ItemKind, name string) string {
	if kind == domain.ItemCommand {
		return "execute"
	}
	low := strings.ToLower(name)
	switch {
	case strings.Contains(low, "bash"), strings.Contains(low, "exec"), strings.Contains(low, "command"), strings.Contains(low, "shell"):
		return "execute"
	case strings.Contains(low, "read"), strings.Contains(low, "view"):
		return "read"
	case strings.Contains(low, "grep"), strings.Contains(low, "find"), strings.Contains(low, "search"), strings.Contains(low, "glob"), strings.Contains(low, "ls"):
		return "search"
	case strings.Contains(low, "edit"), strings.Contains(low, "write"), strings.Contains(low, "patch"):
		return "edit"
	default:
		return "other"
	}
}

func parsePlanEntries(text string) []map[string]any {
	var out []map[string]any
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "- ")
		line = strings.TrimPrefix(line, "* ")
		if line == "" {
			continue
		}
		out = append(out, map[string]any{
			"content":  line,
			"priority": "medium",
			"status":   "pending",
		})
	}
	return out
}

func validateCwd(cwd string) (string, error) {
	if strings.TrimSpace(cwd) == "" {
		return "", errors.New("cwd is required")
	}
	if !filepath.IsAbs(cwd) {
		return "", errors.New("cwd must be an absolute path")
	}
	info, err := os.Stat(cwd)
	if err != nil {
		return "", fmt.Errorf("cwd: %w", err)
	}
	if !info.IsDir() {
		return "", errors.New("cwd must be a directory")
	}
	return filepath.Clean(cwd), nil
}

func samePath(a, b string) bool {
	ca := filepath.Clean(a)
	cb := filepath.Clean(b)
	if ca == cb {
		return true
	}
	ra, errA := filepath.EvalSymlinks(ca)
	rb, errB := filepath.EvalSymlinks(cb)
	return errA == nil && errB == nil && ra == rb
}

func mapAppError(err error) error {
	switch {
	case errors.Is(err, app.ErrSessionNotFound):
		return jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), map[string]any{"code": "session_not_found"})
	case errors.Is(err, domain.ErrInvalidSession),
		errors.Is(err, domain.ErrInvalidModel),
		errors.Is(err, domain.ErrInvalidPermissionMode),
		errors.Is(err, domain.ErrInvalidReviewer),
		errors.Is(err, domain.ErrFolderGone):
		return jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), nil)
	case errors.Is(err, domain.ErrSessionBusy):
		return jsonrpc.NewError(jsonrpc.CodeInvalidParams, err.Error(), map[string]any{"code": "session_busy"})
	default:
		log.Printf("acp internal error: %v", err)
		return jsonrpc.NewError(jsonrpc.CodeInternalError, "internal error", nil)
	}
}
