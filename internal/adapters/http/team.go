package httpapi

import (
	"errors"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func (s *server) teamBoardRoutes() {
	s.mux.HandleFunc("GET /api/sessions/{id}/team", s.getTeamBoard)
}

func (s *server) getTeamBoard(w http.ResponseWriter, r *http.Request) {
	if s.cfg.TeamBoards == nil {
		writeJSON(w, http.StatusNotImplemented, errorBody{Error: "team boards not configured"})
		return
	}
	board, err := s.cfg.TeamBoards.Board(r.Context(), sessionID(r))
	if err != nil {
		switch {
		case errors.Is(err, app.ErrSessionNotFound), errors.Is(err, domain.ErrSubagentMissingParent):
			writeJSON(w, http.StatusNotFound, errorBody{Error: err.Error()})
		case errors.Is(err, nativecore.ErrTeamUnauthorized), errors.Is(err, nativecore.ErrTeamInvalid), errors.Is(err, domain.ErrSubagentCycle):
			writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
		default:
			writeJSON(w, http.StatusInternalServerError, errorBody{Error: err.Error()})
		}
		return
	}
	if board.Tasks == nil {
		board.Tasks = []domain.TeamTaskView{}
	}
	writeJSON(w, http.StatusOK, board)
}
