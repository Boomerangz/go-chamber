package httpapi

import (
	"errors"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type cliEnvAllResponse struct {
	Agents map[domain.AgentKind][]app.CLIEnvVarView `json:"agents"`
}

type cliEnvSaveRequest struct {
	Variables []app.CLIEnvVarInput `json:"variables"`
}

type cliEnvSaveResponse struct {
	Agent     domain.AgentKind    `json:"agent"`
	Variables []app.CLIEnvVarView `json:"variables"`
}

func (s *server) cliEnvRoutes() {
	if s.cfg.CLIEnv == nil {
		return
	}
	s.mux.HandleFunc("GET /api/settings/cli-env", s.getCLIEnvSettings)
	s.mux.HandleFunc("PUT /api/settings/cli-env/{agent}", s.saveCLIEnvSettings)
}

func (s *server) getCLIEnvSettings(w http.ResponseWriter, r *http.Request) {
	all, err := s.cfg.CLIEnv.GetAll(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, cliEnvAllResponse{Agents: all})
}

func (s *server) saveCLIEnvSettings(w http.ResponseWriter, r *http.Request) {
	agent := domain.AgentKind(r.PathValue("agent"))
	var body cliEnvSaveRequest
	if !decodeStrict(w, r, &body) {
		return
	}
	saved, err := s.cfg.CLIEnv.Save(r.Context(), agent, body.Variables)
	if errors.Is(err, app.ErrInvalidCLIEnv) {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, cliEnvSaveResponse{Agent: agent, Variables: saved})
}
