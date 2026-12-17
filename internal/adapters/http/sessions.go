package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

// Sessions is the subset of the session manager the HTTP API needs.
type Sessions interface {
	CreateSession(ctx context.Context, agent domain.AgentKind, cwd string) (domain.SessionSnapshot, error)
	ListSessions(ctx context.Context) ([]domain.SessionSnapshot, error)
	GetSession(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error)
	SendMessage(ctx context.Context, id domain.SessionID, text string) error
	SendInput(ctx context.Context, id domain.SessionID, text string, images []app.Image) error
	Steer(ctx context.Context, id domain.SessionID, text string) error
	Interrupt(ctx context.Context, id domain.SessionID) error
	Continue(ctx context.Context, id domain.SessionID) error
	SetAutoContinue(ctx context.Context, id domain.SessionID, on bool) (domain.SessionSnapshot, error)
	Fork(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error)
	ForkTo(ctx context.Context, id domain.SessionID, agent domain.AgentKind) (domain.SessionSnapshot, error)
	StopTask(ctx context.Context, id domain.SessionID, taskID string) error
	SetApprovalReviewer(ctx context.Context, id domain.SessionID, r domain.ApprovalReviewer) (domain.SessionSnapshot, error)
	RespondRequest(ctx context.Context, id domain.SessionID, requestID domain.RequestID, answer app.RequestAnswer) error
	PendingRequests(ctx context.Context) []domain.Request
	Account(ctx context.Context, agent domain.AgentKind) (app.AccountInfo, error)
	StartLogin(ctx context.Context, agent domain.AgentKind) (app.LoginChallenge, error)
	Quotas(ctx context.Context) ([]domain.QuotaSnapshot, error)
	RefreshQuota(ctx context.Context, agent domain.AgentKind) (domain.QuotaSnapshot, error)
	SetModel(ctx context.Context, id domain.SessionID, model, effort string) (domain.SessionSnapshot, error)
	SetPermissionMode(ctx context.Context, id domain.SessionID, mode string) (domain.SessionSnapshot, error)
	Models(ctx context.Context, agent domain.AgentKind) ([]app.ModelInfo, error)
}

func (s *server) routes() {
	mux := s.mux
	mux.HandleFunc("GET /api/health", s.health)
	if s.cfg.Sessions != nil {
		mux.HandleFunc("GET /api/sessions", s.listSessions)
		mux.HandleFunc("POST /api/sessions", s.createSession)
		mux.HandleFunc("POST /api/chats", s.createChat)
		if chats, ok := s.cfg.Sessions.(chatSettings); ok {
			mux.HandleFunc("GET /api/settings/chats", s.getChatDefaults(chats))
			mux.HandleFunc("PUT /api/settings/chats", s.setChatDefaults(chats))
		}
		mux.HandleFunc("GET /api/sessions/{id}", s.getSession)
		mux.HandleFunc("POST /api/sessions/{id}/messages", s.sendMessage)
		if goals, ok := s.cfg.Sessions.(nativeGoalSessions); ok {
			mux.HandleFunc("POST /api/sessions/{id}/goal", s.changeNativeGoal(goals))
		}
		if tasks, ok := s.cfg.Sessions.(nativeDelegationSessions); ok {
			mux.HandleFunc("POST /api/sessions/{id}/delegate", s.delegateNative(tasks))
		}
		mux.HandleFunc("POST /api/sessions/{id}/steer", s.steer)
		mux.HandleFunc("POST /api/sessions/{id}/tasks/{taskId}/stop", s.stopTask)
		mux.HandleFunc("POST /api/sessions/{id}/interrupt", s.interrupt)
		mux.HandleFunc("POST /api/sessions/{id}/continue", s.continueSession)
		mux.HandleFunc("POST /api/sessions/{id}/auto-continue", s.setAutoContinue)
		mux.HandleFunc("POST /api/sessions/{id}/fork", s.fork)
		mux.HandleFunc("POST /api/sessions/{id}/approval-reviewer", s.setApprovalReviewer)
		mux.HandleFunc("POST /api/sessions/{id}/model", s.setModel)
		mux.HandleFunc("POST /api/sessions/{id}/permission-mode", s.setPermissionMode)
		mux.HandleFunc("GET /api/agents/{agent}/models", s.listModels)
		mux.HandleFunc("GET /api/sessions/{id}/events", s.sessionEvents)
		if s.cfg.GitContextSources != nil {
			mux.HandleFunc("GET /api/sessions/{id}/context-sources", s.sessionGitContextSources)
		}
		mux.HandleFunc("POST /api/sessions/{id}/requests/{requestId}", s.respondRequest)
		mux.HandleFunc("GET /api/requests", s.listRequests)
		mux.HandleFunc("GET /api/account", s.getAccount)
		mux.HandleFunc("POST /api/agents/{agent}/login", s.startLogin)
		mux.HandleFunc("GET /api/quotas", s.listQuotas)
		mux.HandleFunc("POST /api/quotas/{agent}/refresh", s.refreshQuota)
	}
	if s.cfg.Events != nil {
		mux.HandleFunc("GET /api/ws", s.websocket)
	}
	if s.cfg.Terminals != nil {
		mux.HandleFunc("GET /api/terminals", s.listTerminals)
		mux.HandleFunc("POST /api/terminals", s.openTerminal)
		mux.HandleFunc("DELETE /api/terminals/{id}", s.closeTerminal)
		mux.HandleFunc("GET /api/terminals/{id}/pty", s.terminalPTY)
	}
	if s.cfg.Search != nil {
		mux.HandleFunc("GET /api/search", s.searchMessages)
	}
	if s.cfg.Folders != nil {
		mux.HandleFunc("GET /api/folders", s.listFolders)
	}
	mux.HandleFunc("/api/", http.NotFound)
	mux.Handle("/", spaHandler(s.cfg.Static))
}

func (s *server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *server) listSessions(w http.ResponseWriter, r *http.Request) {
	sessions, err := s.cfg.Sessions.ListSessions(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	if s.cfg.MultiRuns == nil && s.cfg.GitContextSources == nil {
		writeJSON(w, http.StatusOK, sessions)
		return
	}
	var members map[domain.SessionID]app.MultiRunMembership
	if s.cfg.MultiRuns != nil {
		members, err = s.cfg.MultiRuns.Membership(r.Context())
		if err != nil {
			s.fail(w, err)
			return
		}
	}
	var linked map[domain.SessionID]bool
	if s.cfg.GitContextSources != nil {
		linked, err = s.cfg.GitContextSources.GitContextSourceSessions(r.Context())
		if err != nil {
			s.fail(w, err)
			return
		}
	}
	type entry struct {
		domain.SessionSnapshot
		MultiRun             *app.MultiRunMembership `json:"multiRun,omitempty"`
		HasGitContextSources bool                    `json:"hasGitContextSources,omitempty"`
	}
	list := make([]entry, 0, len(sessions))
	for _, session := range sessions {
		item := entry{SessionSnapshot: session, HasGitContextSources: session.Agent == domain.AgentNative && linked[session.ID]}
		if group, ok := members[session.ID]; ok {
			item.MultiRun = &group
		}
		list = append(list, item)
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) createSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Agent  domain.AgentKind `json:"agent"`
		Cwd    string           `json:"cwd"`
		Model  string           `json:"model"`
		Effort string           `json:"effort"`
		Mode   string           `json:"permissionMode"`
		Preset string           `json:"preset"`
	}
	if !decode(w, r, &body) {
		return
	}
	var session domain.SessionSnapshot
	var err error
	if body.Preset != "" {
		creator, ok := s.cfg.Sessions.(interface {
			CreateSessionWithPreset(context.Context, domain.AgentKind, string, string) (domain.SessionSnapshot, error)
		})
		if !ok {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: app.ErrPresetUnsupported.Error()})
			return
		}
		session, err = creator.CreateSessionWithPreset(r.Context(), body.Agent, body.Cwd, body.Preset)
	} else {
		session, err = s.cfg.Sessions.CreateSession(r.Context(), body.Agent, body.Cwd)
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	if body.Model != "" || body.Effort != "" {
		if session, err = s.cfg.Sessions.SetModel(r.Context(), session.ID, body.Model, body.Effort); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.Mode != "" {
		if session, err = s.cfg.Sessions.SetPermissionMode(r.Context(), session.ID, body.Mode); err != nil {
			s.fail(w, err)
			return
		}
	}
	writeJSON(w, http.StatusCreated, session)
}

func (s *server) createChat(w http.ResponseWriter, r *http.Request) {
	chats, ok := s.cfg.Sessions.(interface {
		CreateChat(context.Context, app.ChatInput) (domain.SessionSnapshot, error)
	})
	if !ok {
		s.fail(w, app.ErrChatsUnavailable)
		return
	}
	var body app.ChatInput
	if !decode(w, r, &body) {
		return
	}
	session, err := chats.CreateChat(r.Context(), body)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, session)
}

func (s *server) setModel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model  string `json:"model"`
		Effort string `json:"effort"`
	}
	if !decode(w, r, &body) {
		return
	}
	session, err := s.cfg.Sessions.SetModel(r.Context(), sessionID(r), body.Model, body.Effort)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, session)
}

func (s *server) listModels(w http.ResponseWriter, r *http.Request) {
	agent := domain.AgentKind(r.PathValue("agent"))
	var models []app.ModelInfo
	var err error
	if catalog, ok := s.cfg.Sessions.(app.RefreshableModelCatalog); ok && r.URL.Query().Get("refresh") == "true" {
		models, err = catalog.RefreshModels(r.Context(), agent)
	} else if catalog, ok := s.cfg.Sessions.(app.FolderModelCatalog); ok && r.URL.Query().Has("cwd") {
		models, err = catalog.ModelsInFolder(r.Context(), agent, r.URL.Query().Get("cwd"))
	} else {
		models, err = s.cfg.Sessions.Models(r.Context(), agent)
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	if models == nil {
		models = []app.ModelInfo{}
	}
	writeJSON(w, http.StatusOK, models)
}

func (s *server) getSession(w http.ResponseWriter, r *http.Request) {
	session, err := s.cfg.Sessions.GetSession(r.Context(), sessionID(r))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, session)
}

func (s *server) sendMessage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text   string   `json:"text"`
		Images []string `json:"images"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Text == "" && len(body.Images) == 0 {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "text is required"})
		return
	}
	send := func() error { return s.cfg.Sessions.SendMessage(r.Context(), sessionID(r), body.Text) }
	if len(body.Images) > 0 && s.cfg.ImagesDir != "" {
		images, err := s.resolveImages(r, body.Images)
		if errors.Is(err, errUnknownImage) {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
			return
		}
		if err != nil {
			s.fail(w, err)
			return
		}
		send = func() error { return s.cfg.Sessions.SendInput(r.Context(), sessionID(r), body.Text, images) }
	}
	if err := send(); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *server) steer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Text == "" {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "text is required"})
		return
	}
	if err := s.cfg.Sessions.Steer(r.Context(), sessionID(r), body.Text); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *server) setApprovalReviewer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Reviewer domain.ApprovalReviewer `json:"reviewer"`
	}
	if !decode(w, r, &body) {
		return
	}
	snap, err := s.cfg.Sessions.SetApprovalReviewer(r.Context(), sessionID(r), body.Reviewer)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *server) stopTask(w http.ResponseWriter, r *http.Request) {
	// With no agent running there is nothing left to stop.
	if err := s.cfg.Sessions.StopTask(r.Context(), sessionID(r), r.PathValue("taskId")); err != nil && !errors.Is(err, app.ErrNoRuntime) {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *server) interrupt(w http.ResponseWriter, r *http.Request) {
	if err := s.cfg.Sessions.Interrupt(r.Context(), sessionID(r)); err != nil && !errors.Is(err, app.ErrNoRuntime) {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *server) continueSession(w http.ResponseWriter, r *http.Request) {
	if err := s.cfg.Sessions.Continue(r.Context(), sessionID(r)); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *server) setAutoContinue(w http.ResponseWriter, r *http.Request) {
	var body struct {
		On bool `json:"on"`
	}
	if !decode(w, r, &body) {
		return
	}
	snap, err := s.cfg.Sessions.SetAutoContinue(r.Context(), sessionID(r), body.On)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *server) fork(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Agent domain.AgentKind `json:"agent"`
	}
	if r.ContentLength != 0 && !decode(w, r, &body) {
		return
	}
	snap, err := s.cfg.Sessions.ForkTo(r.Context(), sessionID(r), body.Agent)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, snap)
}

func (s *server) sessionEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Has("limit") {
		limit, err := strconv.Atoi(q.Get("limit"))
		before := int64(0)
		if raw := q.Get("before"); raw != "" {
			before, err = strconv.ParseInt(raw, 10, 64)
		}
		if err != nil || limit < 1 || limit > 1000 || before < 0 || q.Has("since") {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: "invalid history page"})
			return
		}
		page, err := s.cfg.Events.HistoryPage(r.Context(), sessionID(r), domain.Seq(before), limit)
		if err != nil {
			s.fail(w, err)
			return
		}
		page.Events = replay(page.Events)
		writeJSON(w, http.StatusOK, page)
		return
	}
	if q.Has("before") {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "before requires limit"})
		return
	}
	since := domain.Seq(0)
	if raw := r.URL.Query().Get("since"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: "since must be an integer"})
			return
		}
		since = domain.Seq(n)
	}
	events := replay(s.cfg.Events.History(sessionID(r), since))
	if events == nil {
		events = []domain.Event{}
	}
	writeJSON(w, http.StatusOK, events)
}

// replay drops text deltas for items a later item.updated replaces whole,
// as the client fold does: a long session's history is mostly fragments.
func replay(events []domain.Event) []domain.Event {
	last := map[domain.ItemID]domain.Seq{}
	for _, ev := range events {
		if ev.Type == domain.EventItemUpdated && ev.Item != nil {
			last[ev.Item.ID] = ev.Seq
		}
	}
	out := events[:0]
	for _, ev := range events {
		if ev.Type == domain.EventTextDelta && ev.Delta != nil && ev.Seq < last[ev.Delta.ItemID] {
			continue
		}
		out = append(out, ev)
	}
	return out
}

func (s *server) listRequests(w http.ResponseWriter, r *http.Request) {
	requests := s.cfg.Sessions.PendingRequests(r.Context())
	if requests == nil {
		requests = []domain.Request{}
	}
	writeJSON(w, http.StatusOK, requests)
}

func (s *server) respondRequest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Behavior        string              `json:"behavior"`
		Message         string              `json:"message"`
		AllowForSession bool                `json:"allowForSession"`
		Answers         map[string][]string `json:"answers"`
		Content         json.RawMessage     `json:"content"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Behavior != "allow" && body.Behavior != "deny" {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "behavior must be allow or deny"})
		return
	}
	answer := app.RequestAnswer{
		Allow:           body.Behavior == "allow",
		Message:         body.Message,
		AllowForSession: body.AllowForSession,
		Answers:         body.Answers,
		Content:         body.Content,
	}
	requestID := domain.RequestID(r.PathValue("requestId"))
	if err := s.cfg.Sessions.RespondRequest(r.Context(), sessionID(r), requestID, answer); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *server) getAccount(w http.ResponseWriter, r *http.Request) {
	agent := domain.AgentKind(r.URL.Query().Get("agent"))
	if !agent.Valid() {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "agent must be claude or codex"})
		return
	}
	info, err := s.cfg.Sessions.Account(r.Context(), agent)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *server) startLogin(w http.ResponseWriter, r *http.Request) {
	agent := domain.AgentKind(r.PathValue("agent"))
	if !agent.Valid() {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "agent must be claude or codex"})
		return
	}
	challenge, err := s.cfg.Sessions.StartLogin(r.Context(), agent)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, challenge)
}

func (s *server) listQuotas(w http.ResponseWriter, r *http.Request) {
	quotas, err := s.cfg.Sessions.Quotas(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	if quotas == nil {
		quotas = []domain.QuotaSnapshot{}
	}
	writeJSON(w, http.StatusOK, quotas)
}

func (s *server) refreshQuota(w http.ResponseWriter, r *http.Request) {
	agent := domain.AgentKind(r.PathValue("agent"))
	if !agent.Valid() {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "agent must be claude or codex"})
		return
	}
	quota, err := s.cfg.Sessions.RefreshQuota(r.Context(), agent)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, quota)
}

func (s *server) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, app.ErrAutoReviewOwnsSession):
		writeJSON(w, http.StatusConflict, errorBody{Error: err.Error(), Code: "review_active"})
	case errors.Is(err, app.ErrSessionNotFound), errors.Is(err, app.ErrRequestNotFound),
		errors.Is(err, app.ErrTerminalNotFound), errors.Is(err, app.ErrScheduledTaskMissing):
		writeJSON(w, http.StatusNotFound, errorBody{Error: err.Error()})
	case errors.Is(err, domain.ErrInvalidSession), errors.Is(err, domain.ErrInvalidTerminal),
		errors.Is(err, domain.ErrInvalidTaskSchedule), errors.Is(err, app.ErrInvalidScheduledTask),
		errors.Is(err, domain.ErrInvalidReviewer), errors.Is(err, domain.ErrInvalidModel),
		errors.Is(err, domain.ErrInvalidPermissionMode),
		errors.Is(err, app.ErrInvalidAgentPreset), errors.Is(err, app.ErrInvalidPreset),
		errors.Is(err, app.ErrPresetNotFound), errors.Is(err, app.ErrPresetUnsupported),
		errors.Is(err, app.ErrInvalidTerminalSize), errors.Is(err, app.ErrTitleTooLong):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	case errors.Is(err, app.ErrFolderNotFound):
		writeJSON(w, http.StatusNotFound, errorBody{Error: err.Error()})
	case errors.Is(err, domain.ErrFolderGone):
		writeJSON(w, http.StatusUnprocessableEntity, errorBody{Error: err.Error(), Code: "folder_gone"})
	case errors.Is(err, domain.ErrCLIMissing):
		writeJSON(w, http.StatusUnprocessableEntity, errorBody{Error: err.Error(), Code: "cli_missing"})
	case errors.Is(err, app.ErrInvalidFolder):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	case errors.Is(err, app.ErrFolderForbidden):
		writeJSON(w, http.StatusForbidden, errorBody{Error: err.Error()})
	case errors.Is(err, domain.ErrTerminalExited), errors.Is(err, domain.ErrInvalidTransition),
		errors.Is(err, domain.ErrSessionBusy), errors.Is(err, domain.ErrWorktreeRemoved), errors.Is(err, app.ErrScheduledTaskChanged):
		writeJSON(w, http.StatusConflict, errorBody{Error: err.Error()})
	case errors.Is(err, app.ErrAccountsUnsupported), errors.Is(err, app.ErrQuotasUnsupported),
		errors.Is(err, app.ErrModelsUnsupported), errors.Is(err, app.ErrImagesUnsupported),
		errors.Is(err, app.ErrDeleteUnsupported), errors.Is(err, app.ErrChatsUnavailable):
		writeJSON(w, http.StatusNotImplemented, errorBody{Error: err.Error()})
	default:
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: err.Error()})
	}
}

func sessionID(r *http.Request) domain.SessionID {
	return domain.SessionID(r.PathValue("id"))
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "invalid JSON body"})
		return false
	}
	return true
}

type errorBody struct {
	Error string `json:"error"`
	// Code tells apart refusals that share a status, for the UI to act on.
	Code string `json:"code,omitempty"`
}
