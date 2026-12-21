package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
)

var skillPriorityOrder = []string{
	"project/.agents",
	"project/.claude",
	"project/.codex",
	"user",
}

func (s *server) nativeSkillRoutes() {
	if s.cfg.NativeSkills != nil {
		s.mux.HandleFunc("GET /api/native/skills", s.listNativeSkills)
		s.mux.HandleFunc("GET /api/native/skills/{name}", s.getNativeSkill)
		s.mux.HandleFunc("PUT /api/native/skills/{scope}/{name}", s.saveNativeSkill)
		s.mux.HandleFunc("DELETE /api/native/skills/{scope}/{name}", s.deleteNativeSkill)
		s.mux.HandleFunc("PATCH /api/native/skills/{name}/enabled", s.toggleNativeSkill)
	}
}

func (s *server) resolveSkillCwd(ctx context.Context, r *http.Request) (string, error) {
	query := r.URL.Query()
	cwd := query.Get("cwd")
	if sessionID := domain.SessionID(query.Get("session")); sessionID != "" && s.cfg.Sessions != nil {
		snapshot, err := s.cfg.Sessions.GetSession(ctx, sessionID)
		if err != nil {
			return "", err
		}
		if snapshot.ChatWorkspace != "" {
			return "", nil
		}
		return snapshot.Cwd, nil
	}
	return cwd, nil
}

func (s *server) resolveSkillProject(ctx context.Context, cwd string) string {
	if cwd == "" {
		return ""
	}
	if s.cfg.ProjectRoot != nil {
		if root, err := s.cfg.ProjectRoot(ctx, cwd); err == nil && root != "" {
			return root
		}
	}
	return cwd
}

func (s *server) listNativeSkills(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cwd, err := s.resolveSkillCwd(ctx, r)
	if err != nil {
		s.fail(w, err)
		return
	}
	project := s.resolveSkillProject(ctx, cwd)
	var skills []extensions.Skill
	if pm, ok := s.cfg.NativeSkills.(extensions.ProjectSkillManager); ok {
		skills, err = pm.ListSkillsForProject(ctx, cwd, project)
	} else {
		skills, err = s.cfg.NativeSkills.ListSkills(ctx, cwd)
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	if skills == nil {
		skills = []extensions.Skill{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, struct {
		Project       string             `json:"project"`
		Skills        []extensions.Skill `json:"skills"`
		PriorityOrder []string           `json:"priorityOrder"`
	}{
		Project:       project,
		Skills:        skills,
		PriorityOrder: skillPriorityOrder,
	})
}

func (s *server) getNativeSkill(w http.ResponseWriter, r *http.Request) {
	mgr, ok := s.cfg.NativeSkills.(extensions.SkillManager)
	if !ok {
		writeJSON(w, http.StatusNotImplemented, errorBody{Error: "skill management not configured"})
		return
	}
	ctx := r.Context()
	cwd, err := s.resolveSkillCwd(ctx, r)
	if err != nil {
		s.fail(w, err)
		return
	}
	detail, err := mgr.GetSkill(ctx, cwd, r.PathValue("name"))
	if err != nil {
		s.failSkill(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, detail)
}

func (s *server) saveNativeSkill(w http.ResponseWriter, r *http.Request) {
	mgr, ok := s.cfg.NativeSkills.(extensions.SkillManager)
	if !ok {
		writeJSON(w, http.StatusNotImplemented, errorBody{Error: "skill management not configured"})
		return
	}
	ctx := r.Context()
	cwd, err := s.resolveSkillCwd(ctx, r)
	if err != nil {
		s.fail(w, err)
		return
	}
	var body struct {
		Description string `json:"description"`
		Body        string `json:"body"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
		return
	}
	detail, err := mgr.SaveSkill(ctx, cwd, extensions.SkillWriteInput{
		Scope:       r.PathValue("scope"),
		Name:        r.PathValue("name"),
		Description: body.Description,
		Body:        body.Body,
	})
	if err != nil {
		s.failSkill(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *server) deleteNativeSkill(w http.ResponseWriter, r *http.Request) {
	mgr, ok := s.cfg.NativeSkills.(extensions.SkillManager)
	if !ok {
		writeJSON(w, http.StatusNotImplemented, errorBody{Error: "skill management not configured"})
		return
	}
	ctx := r.Context()
	cwd, err := s.resolveSkillCwd(ctx, r)
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := mgr.DeleteSkill(ctx, cwd, r.PathValue("scope"), r.PathValue("name")); err != nil {
		s.failSkill(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) toggleNativeSkill(w http.ResponseWriter, r *http.Request) {
	mgr, ok := s.cfg.NativeSkills.(extensions.SkillManager)
	if !ok {
		writeJSON(w, http.StatusNotImplemented, errorBody{Error: "skill management not configured"})
		return
	}
	var body struct {
		Enabled *bool  `json:"enabled"`
		Scope   string `json:"scope,omitempty"` // personal (default) | project
	}
	if !decode(w, r, &body) {
		return
	}
	name := r.PathValue("name")
	switch body.Scope {
	case "", "personal":
		if body.Enabled == nil {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: "enabled must be a boolean for personal scope"})
			return
		}
		if err := mgr.SetSkillEnabled(r.Context(), name, *body.Enabled); err != nil {
			s.failSkill(w, err)
			return
		}
	case "project":
		pm, ok := s.cfg.NativeSkills.(extensions.ProjectSkillManager)
		if !ok {
			writeJSON(w, http.StatusNotImplemented, errorBody{Error: "project skill overrides not configured"})
			return
		}
		cwd, err := s.resolveSkillCwd(r.Context(), r)
		if err != nil {
			s.fail(w, err)
			return
		}
		project := s.resolveSkillProject(r.Context(), cwd)
		if err := pm.SetProjectSkillEnabled(r.Context(), project, name, body.Enabled); err != nil {
			s.failSkill(w, err)
			return
		}
	default:
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "scope must be personal or project"})
		return
	}
	s.listNativeSkills(w, r)
}

func (s *server) failSkill(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, extensions.ErrInvalidSkill):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	case errors.Is(err, extensions.ErrSkillNotFound):
		writeJSON(w, http.StatusNotFound, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}

// SkillCatalogFunc adapts a discovery function to extensions.SkillCatalog.
type SkillCatalogFunc func(ctx context.Context, cwd string) ([]extensions.Skill, error)

func (f SkillCatalogFunc) ListSkills(ctx context.Context, cwd string) ([]extensions.Skill, error) {
	return f(ctx, cwd)
}
