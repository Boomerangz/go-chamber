package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/githost"
)

func (s *server) pullRequestActivityRoutes() {
	if s.cfg.PullRequestActivity == nil {
		return
	}
	const activity = " /api/sessions/{id}/changes/pull-request/activity"
	s.mux.HandleFunc("GET"+activity, s.pullRequestActivity)
	s.mux.HandleFunc("PATCH"+activity+"/{comment}", s.changePullRequestComment)
	s.mux.HandleFunc("DELETE"+activity+"/{comment}", s.changePullRequestComment)
	if s.cfg.PullRequestPublications != nil {
		s.mux.HandleFunc("POST"+activity+"/replies", s.replyPullRequestComment)
	}
}

func (s *server) replyPullRequestComment(w http.ResponseWriter, r *http.Request) {
	var reply githost.PullRequestReplyInput
	if !decode(w, r, &reply) {
		return
	}
	receipt, err := s.cfg.PullRequestPublications.Reply(r.Context(), sessionID(r), reply)
	s.writePullRequestReceipt(w, receipt, err)
}

func (s *server) pullRequestActivity(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	page := 1
	if value := query.Get("page"); value != "" {
		var err error
		if page, err = strconv.Atoi(value); err != nil {
			s.failNativeReview(w, app.ErrInvalidPullRequest)
			return
		}
	}
	activity, err := s.cfg.PullRequestActivity.Read(r.Context(), sessionID(r), query.Get("url"), page)
	if err != nil {
		s.failNativeReview(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, activity)
}

func (s *server) changePullRequestComment(w http.ResponseWriter, r *http.Request) {
	var change githost.PullRequestCommentChange
	if !decode(w, r, &change) {
		return
	}
	if (r.Method == http.MethodPatch) != (change.Body != nil) {
		s.failNativeReview(w, app.ErrInvalidPullRequest)
		return
	}
	change.ID = r.PathValue("comment")
	updated, err := s.cfg.PullRequestActivity.Change(r.Context(), sessionID(r), change)
	s.writePullRequestCommentChange(w, updated, err)
}

func (s *server) writePullRequestCommentChange(w http.ResponseWriter, updated *githost.PullRequestActivityItem, err error) {
	switch {
	case errors.Is(err, githost.ErrInvalidGitBoard):
		s.writeGitBoard(w, nil, err)
	case errors.Is(err, githost.ErrPullRequestCommentForbidden):
		writeJSON(w, http.StatusForbidden, errorBody{Error: err.Error()})
	case errors.Is(err, githost.ErrPullRequestCommentChanged):
		writeJSON(w, http.StatusConflict, errorBody{Error: err.Error(), Code: "pull_request_comment_changed"})
	case errors.Is(err, githost.ErrPullRequestCommentBusy):
		writeJSON(w, http.StatusConflict, errorBody{Error: err.Error(), Code: "pull_request_comment_busy"})
	case err != nil:
		s.failNativeReview(w, err)
	case updated != nil:
		writeJSON(w, http.StatusOK, updated)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
