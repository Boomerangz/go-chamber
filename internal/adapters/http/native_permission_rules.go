package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func (s *server) nativePermissionRoutes() {
	if s.cfg.NativePermissionRules == nil {
		return
	}
	s.mux.HandleFunc("GET /api/native/permissions", s.listNativePermissionRules)
	s.mux.HandleFunc("POST /api/native/permissions", s.changeNativePermissionRule)
	s.mux.HandleFunc("PUT /api/native/permissions/{scope}/{rule}", s.changeNativePermissionRule)
	s.mux.HandleFunc("DELETE /api/native/permissions/{scope}/{rule}", s.changeNativePermissionRule)
	s.mux.HandleFunc("GET /api/native/permissions/project-file", s.nativePermissionProjectFile)
	s.mux.HandleFunc("PUT /api/native/permissions/project-file", s.nativePermissionProjectFile)
	s.mux.HandleFunc("DELETE /api/native/permissions/project-file", s.nativePermissionProjectFile)
}

func (s *server) listNativePermissionRules(w http.ResponseWriter, r *http.Request) {
	list, err := s.cfg.NativePermissionRules.List(r.Context(), domain.SessionID(r.URL.Query().Get("session")))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) nativePermissionProjectFile(w http.ResponseWriter, r *http.Request) {
	ctx, session := r.Context(), domain.SessionID(r.URL.Query().Get("session"))
	permissions := s.cfg.NativePermissionRules
	var err error
	switch r.Method {
	case http.MethodGet:
		var file nativecore.NativePermissionFile
		file, err = permissions.PreviewProjectFile(ctx, session)
		if err == nil {
			writeJSON(w, http.StatusOK, file)
			return
		}
	case http.MethodPut:
		var input struct {
			Version string `json:"version"`
		}
		if !decode(w, r, &input) {
			return
		}
		err = permissions.ApplyProjectFile(ctx, session, input.Version)
	case http.MethodDelete:
		err = permissions.ClearProjectFile(ctx, session)
	}
	switch {
	case err == nil:
		s.listNativePermissionRules(w, r)
	case errors.Is(err, nativecore.ErrNativePermissionFileChanged):
		writeJSON(w, http.StatusConflict, errorBody{Error: err.Error()})
	case errors.Is(err, nativecore.ErrNativePermissionRule):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	case errors.Is(err, app.ErrFileNotFound):
		writeJSON(w, http.StatusNotFound, errorBody{Error: "No repository permission file found"})
	default:
		s.fail(w, err)
	}
}

func (s *server) changeNativePermissionRule(w http.ResponseWriter, r *http.Request) {
	ctx, session := r.Context(), domain.SessionID(r.URL.Query().Get("session"))
	var id int64
	var err error
	if r.Method != http.MethodPost {
		id, err = strconv.ParseInt(r.PathValue("rule"), 10, 64)
		if err != nil || id < 1 {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: "invalid Native permission rule ID"})
			return
		}
	}
	scoped := r.PathValue("scope")
	if r.Method == http.MethodDelete {
		err = s.cfg.NativePermissionRules.Delete(ctx, session, scoped, id)
	} else {
		var rule domain.NativePermissionRule
		if !decode(w, r, &rule) {
			return
		}
		rule.ID = id
		if scoped != "" {
			rule.Scope = scoped
		}
		err = s.cfg.NativePermissionRules.Save(ctx, session, rule)
	}
	switch {
	case err == nil:
		s.listNativePermissionRules(w, r)
	case errors.Is(err, nativecore.ErrNativePermissionRule):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	case errors.Is(err, nativecore.ErrNativePermissionRuleMissing):
		writeJSON(w, http.StatusNotFound, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}
