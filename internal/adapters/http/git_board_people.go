package httpapi

import (
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app/githost"
)

func (s *server) gitBoardPeople(w http.ResponseWriter, r *http.Request) {
	item := boardItemFrom(r)
	role := githost.GitBoardPeopleRole(r.URL.Query().Get("role"))
	result, err := s.cfg.GitBoard.People(r.Context(), item.cwd, item.repository, item.kind, item.number, role)
	s.writeGitBoard(w, result, err)
}

func (s *server) gitBoardChangePeople(w http.ResponseWriter, r *http.Request) {
	item := boardItemFrom(r)
	role := githost.GitBoardPeopleRole(r.URL.Query().Get("role"))
	var change githost.GitBoardSelectionChange
	if !decode(w, r, &change) {
		return
	}
	result, err := s.cfg.GitBoard.ChangePeople(r.Context(), item.cwd, item.repository, item.kind, item.number, role, change)
	s.writeGitBoard(w, result, err)
}
