package httpapi

import (
	"net/http"
	"strconv"

	"github.com/igorzygin/go-chamber/internal/app/githost"
)

func (s *server) gitBoardLabels(w http.ResponseWriter, r *http.Request) {
	values := r.URL.Query()
	result, err := s.cfg.GitBoard.Labels(r.Context(), values.Get("cwd"), gitBoardRepository(values))
	s.writeGitBoard(w, result, err)
}

func (s *server) gitBoardChangeLabels(w http.ResponseWriter, r *http.Request) {
	number, err := strconv.ParseInt(r.PathValue("number"), 10, 64)
	if err != nil {
		s.writeGitBoard(w, nil, githost.ErrInvalidGitBoard)
		return
	}
	var change githost.GitBoardSelectionChange
	if !decode(w, r, &change) {
		return
	}
	values := r.URL.Query()
	result, err := s.cfg.GitBoard.ChangeLabels(r.Context(), values.Get("cwd"), gitBoardRepository(values), githost.GitBoardKind(values.Get("kind")), number, change)
	s.writeGitBoard(w, result, err)
}
