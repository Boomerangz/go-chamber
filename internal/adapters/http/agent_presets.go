package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type presetSessionSetter interface {
	SetPreset(ctx context.Context, id domain.SessionID, preset string) (domain.SessionSnapshot, error)
}

func (s *server) agentPresetRoutes() {
	if ext := s.cfg.Extensions; ext != nil {
		if ext.Tools != nil {
			s.mux.HandleFunc("GET /api/native/tool-sets", s.listNativeToolSets)
		}
		if ext.Presets != nil {
			s.mux.HandleFunc("GET /api/agent-presets", s.listAgentPresets)
			s.mux.HandleFunc("PUT /api/agent-presets/{scope}/{id}", s.changeAgentPreset)
			s.mux.HandleFunc("DELETE /api/agent-presets/{scope}/{id}", s.changeAgentPreset)
		}
	}
	if s.cfg.Sessions != nil {
		if _, ok := s.cfg.Sessions.(presetSessionSetter); ok {
			s.mux.HandleFunc("POST /api/sessions/{id}/preset", s.setSessionPreset)
		}
	}
}

func (s *server) listNativeToolSets(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.cfg.Extensions.Tools.Catalog())
}

func (s *server) listAgentPresets(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	list, err := s.cfg.Extensions.Presets.List(r.Context(), domain.SessionID(query.Get("session")), query.Get("cwd"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) changeAgentPreset(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	query := r.URL.Query()
	session := domain.SessionID(query.Get("session"))
	cwd := query.Get("cwd")
	scope, id := r.PathValue("scope"), r.PathValue("id")
	presets := s.cfg.Extensions.Presets
	var err error
	if r.Method == http.MethodDelete {
		err = presets.Delete(ctx, session, cwd, scope, id)
		if errors.Is(err, app.ErrPresetNotFound) {
			writeJSON(w, http.StatusNotFound, errorBody{Error: err.Error()})
			return
		}
	} else {
		var preset domain.AgentPreset
		if !decodeStrict(w, r, &preset) {
			return
		}
		if preset.ID != "" && string(preset.ID) != id {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: "preset id in body does not match the URL"})
			return
		}
		preset.ID = domain.PresetID(id)
		err = presets.Save(ctx, session, cwd, scope, preset)
	}
	switch {
	case err == nil:
		s.listAgentPresets(w, r)
	case errors.Is(err, extensions.ErrInvalidAgentPreset), errors.Is(err, extensions.ErrInvalidPreset), errors.Is(err, app.ErrPresetUnsupported):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}

func (s *server) setSessionPreset(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Preset string `json:"preset"`
	}
	if !decode(w, r, &body) {
		return
	}
	setter := s.cfg.Sessions.(presetSessionSetter)
	snap, err := setter.SetPreset(r.Context(), sessionID(r), body.Preset)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func decodeStrict(w http.ResponseWriter, r *http.Request, v any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "invalid JSON body"})
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "invalid JSON body"})
		return false
	}
	return true
}
