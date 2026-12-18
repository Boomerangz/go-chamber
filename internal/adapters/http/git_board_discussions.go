package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/igorzygin/go-chamber/internal/app/githost"
)

func (s *server) gitBoardDiscussionRoutes() {
	const activity = " /api/issues/items/{number}/activity"
	s.mux.HandleFunc("GET"+activity, s.gitBoardActivity)
	s.mux.HandleFunc("POST"+activity+"/publications", s.gitBoardPublishDiscussion)
	s.mux.HandleFunc("GET"+activity+"/publications/{key}", s.gitBoardDiscussionStatus)
	s.mux.HandleFunc("PATCH"+activity+"/{comment}", s.gitBoardChangeComment)
	s.mux.HandleFunc("DELETE"+activity+"/{comment}", s.gitBoardChangeComment)
}

type boardItemRequest struct {
	cwd        string
	repository githost.HostedRepository
	kind       githost.GitBoardKind
	number     int64
}

func boardItemFrom(r *http.Request) boardItemRequest {
	q := r.URL.Query()
	number, err := strconv.ParseInt(r.PathValue("number"), 10, 64)
	if err != nil {
		number = 0
	}
	return boardItemRequest{cwd: q.Get("cwd"), repository: gitBoardRepository(q), kind: githost.GitBoardKind(q.Get("kind")), number: number}
}

func (s *server) gitBoardActivity(w http.ResponseWriter, r *http.Request) {
	item := boardItemFrom(r)
	page := 1
	if value := r.URL.Query().Get("page"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil {
			s.writeGitBoard(w, nil, githost.ErrInvalidGitBoard)
			return
		}
		page = parsed
	}
	result, err := s.cfg.GitBoard.Activity(r.Context(), item.cwd, item.repository, item.kind, item.number, page)
	s.writeGitBoard(w, result, err)
}

func (s *server) gitBoardPublishDiscussion(w http.ResponseWriter, r *http.Request) {
	var input githost.GitBoardDiscussionInput
	if !decode(w, r, &input) {
		return
	}
	item := boardItemFrom(r)
	receipt, err := s.cfg.GitBoard.PublishDiscussion(r.Context(), item.cwd, item.repository, item.kind, item.number, input)
	if errors.Is(err, githost.ErrPullRequestPublicationConflict) {
		s.writePullRequestReceipt(w, receipt, err)
		return
	}
	s.writeGitBoard(w, receipt, err)
}

func (s *server) gitBoardDiscussionStatus(w http.ResponseWriter, r *http.Request) {
	item := boardItemFrom(r)
	receipt, err := s.cfg.GitBoard.DiscussionStatus(r.Context(), item.cwd, item.repository, item.kind, item.number, r.PathValue("key"))
	s.writeGitBoard(w, receipt, err)
}

func (s *server) gitBoardChangeComment(w http.ResponseWriter, r *http.Request) {
	var change githost.PullRequestCommentChange
	if !decode(w, r, &change) {
		return
	}
	if (r.Method == http.MethodPatch) != (change.Body != nil) {
		s.writeGitBoard(w, nil, githost.ErrInvalidGitBoard)
		return
	}
	item := boardItemFrom(r)
	change.ID = r.PathValue("comment")
	updated, err := s.cfg.GitBoard.ChangeComment(r.Context(), item.cwd, item.repository, item.kind, item.number, change)
	if errors.Is(err, githost.ErrPullRequestCommentForbidden) {
		writeJSON(w, http.StatusForbidden, errorBody{Error: "You can only change your own comments on this item."})
		return
	}
	s.writePullRequestCommentChange(w, updated, err)
}
