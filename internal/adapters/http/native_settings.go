package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

// NativeHookTester runs a command hook once against a synthetic payload for UI testing.
type NativeHookTester func(ctx context.Context, hook domain.PresetHook, cwd, toolName string) any

// NativeMCPInspector probes one MCP server connection and returns its discovered tools.
type NativeMCPInspector func(ctx context.Context, cfg domain.MCPConnection, cwd string) any

func (s *server) nativeSettingsRoutes() {
	if s.cfg.NativeCompaction != nil {
		s.mux.HandleFunc("GET /api/native/compaction", s.getNativeCompaction)
		s.mux.HandleFunc("PUT /api/native/compaction/{scope}", s.saveNativeCompaction)
	}
	if s.cfg.NativeHooks != nil {
		s.mux.HandleFunc("GET /api/native/hooks", s.listNativeHooks)
		s.mux.HandleFunc("PUT /api/native/hooks/{scope}/{id}", s.saveNativeHook)
		s.mux.HandleFunc("DELETE /api/native/hooks/{scope}/{id}", s.deleteNativeHook)
	}
	if s.cfg.NativeHookTester != nil {
		s.mux.HandleFunc("POST /api/native/hooks/test", s.testNativeHook)
	}
	if s.cfg.NativeSessionSettings != nil {
		s.mux.HandleFunc("GET /api/sessions/{id}/native-settings", s.getSessionNativeSettings)
		s.mux.HandleFunc("PUT /api/sessions/{id}/native-settings", s.saveSessionNativeSettings)
		s.mux.HandleFunc("DELETE /api/sessions/{id}/native-settings", s.resetSessionNativeSettings)
	}
}

func (s *server) getNativeCompaction(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	view, err := s.cfg.NativeCompaction.Get(r.Context(), domain.SessionID(q.Get("session")), q.Get("cwd"))
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, view)
}

func (s *server) saveNativeCompaction(w http.ResponseWriter, r *http.Request) {
	var body domain.NativeCompactionOverride
	if !decode(w, r, &body) {
		return
	}
	q := r.URL.Query()
	view, err := s.cfg.NativeCompaction.Save(r.Context(), domain.SessionID(q.Get("session")), q.Get("cwd"), r.PathValue("scope"), body)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, view)
	case errors.Is(err, domain.ErrInvalidNativeCompaction):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}

func (s *server) listNativeHooks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, err := s.cfg.NativeHooks.List(r.Context(), domain.SessionID(q.Get("session")), q.Get("cwd"))
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, list)
}

func (s *server) saveNativeHook(w http.ResponseWriter, r *http.Request) {
	var hook domain.NativeHook
	if !decodeStrict(w, r, &hook) {
		return
	}
	id := r.PathValue("id")
	if hook.ID != "" && hook.ID != id {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "hook id in body does not match the URL"})
		return
	}
	hook.ID = id
	q := r.URL.Query()
	list, err := s.cfg.NativeHooks.Save(r.Context(), domain.SessionID(q.Get("session")), q.Get("cwd"), r.PathValue("scope"), hook)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, list)
	case errors.Is(err, domain.ErrInvalidNativeHook):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}

func (s *server) deleteNativeHook(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, err := s.cfg.NativeHooks.Delete(r.Context(), domain.SessionID(q.Get("session")), q.Get("cwd"), r.PathValue("scope"), r.PathValue("id"))
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, list)
	case errors.Is(err, domain.ErrInvalidNativeHook):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}

func (s *server) testNativeHook(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Hook     domain.PresetHook `json:"hook"`
		ToolName string            `json:"toolName,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := domain.ValidateHook(body.Hook); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
		return
	}
	cwd, err := s.resolveSkillCwd(r.Context(), r)
	if err != nil {
		s.fail(w, err)
		return
	}
	result := s.cfg.NativeHookTester(r.Context(), body.Hook, cwd, body.ToolName)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func (s *server) getSessionNativeSettings(w http.ResponseWriter, r *http.Request) {
	view, err := s.cfg.NativeSessionSettings.Resolve(r.Context(), sessionID(r))
	switch {
	case err == nil:
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, view)
	case errors.Is(err, nativecore.ErrNativeSessionSettingsUnsupported):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}

func (s *server) saveSessionNativeSettings(w http.ResponseWriter, r *http.Request) {
	var body domain.NativeSessionOverrides
	if !decodeStrict(w, r, &body) {
		return
	}
	view, err := s.cfg.NativeSessionSettings.Update(r.Context(), sessionID(r), body)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, view)
	case errors.Is(err, nativecore.ErrNativeSessionSettingsUnsupported),
		errors.Is(err, domain.ErrInvalidNativeSessionOverrides),
		errors.Is(err, domain.ErrInvalidNativeCompaction):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}

func (s *server) resetSessionNativeSettings(w http.ResponseWriter, r *http.Request) {
	view, err := s.cfg.NativeSessionSettings.Reset(r.Context(), sessionID(r))
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, view)
	case errors.Is(err, nativecore.ErrNativeSessionSettingsUnsupported):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}
