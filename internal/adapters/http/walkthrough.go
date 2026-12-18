package httpapi

import (
	"errors"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/review"
)

func (s *server) walkthroughRoutes() {
	if s.cfg.Walkthroughs == nil {
		return
	}
	const path = " /api/sessions/{id}/changes/walkthrough"
	s.mux.HandleFunc("GET"+path, s.walkthrough)
	s.mux.HandleFunc("POST"+path, s.walkthrough)
	s.mux.HandleFunc("DELETE"+path, s.walkthrough)
}

func (s *server) walkthrough(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), sessionID(r)
	query := r.URL.Query()
	target := review.WalkthroughTarget{Scope: app.ChangeScope(query.Get("scope"))}
	if target.Scope == app.ChangePullRequest {
		target.PullRequest = &app.PullRequestSelection{URL: query.Get("pullRequest"), Snapshot: query.Get("snapshot")}
	}
	choice := review.WalkthroughChoice{Model: query.Get("model"), Language: query.Get("language")}
	var state review.WalkthroughState
	var err error
	switch r.Method {
	case http.MethodPost:
		state, err = s.cfg.Walkthroughs.Start(ctx, id, target, choice)
	case http.MethodDelete:
		state, err = s.cfg.Walkthroughs.Cancel(ctx, id, target)
	default:
		view := review.WalkthroughView{
			Choice: choice, Previous: review.WalkthroughChoice{Model: query.Get("previousModel"), Language: query.Get("previousLanguage")},
		}
		state, err = s.cfg.Walkthroughs.Status(ctx, id, target, view, query.Get("verify") == "1")
	}
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, state)
	case errors.Is(err, review.ErrWalkthroughAgent), errors.Is(err, review.ErrWalkthroughEmpty), errors.Is(err, review.ErrWalkthroughSize),
		errors.Is(err, review.ErrWalkthroughLang), errors.Is(err, review.ErrWalkthroughModel):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	default:
		s.failNativeReview(w, err)
	}
}
