package httpapi

import (
	"context"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func (s *server) nativeSkillRoutes() {
	if s.cfg.NativeSkills != nil {
		s.mux.HandleFunc("GET /api/native/skills", s.listNativeSkills)
	}
}

func (s *server) listNativeSkills(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	query := r.URL.Query()
	cwd := query.Get("cwd")
	if sessionID := domain.SessionID(query.Get("session")); sessionID != "" && s.cfg.Sessions != nil {
		snapshot, err := s.cfg.Sessions.GetSession(ctx, sessionID)
		if err != nil {
			s.fail(w, err)
			return
		}
		cwd = snapshot.Cwd
	}
	skills, err := s.cfg.NativeSkills.ListSkills(ctx, cwd)
	if err != nil {
		s.fail(w, err)
		return
	}
	if skills == nil {
		skills = []app.Skill{}
	}
	writeJSON(w, http.StatusOK, struct {
		Project string      `json:"project"`
		Skills  []app.Skill `json:"skills"`
	}{
		Project: cwd,
		Skills:  skills,
	})
}

// SkillCatalogFunc adapts a discovery function to app.SkillCatalog.
type SkillCatalogFunc func(ctx context.Context, cwd string) ([]app.Skill, error)

func (f SkillCatalogFunc) ListSkills(ctx context.Context, cwd string) ([]app.Skill, error) {
	return f(ctx, cwd)
}
