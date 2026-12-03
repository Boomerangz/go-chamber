package httpapi

import (
	"errors"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app"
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
	target := app.WalkthroughTarget{Scope: app.ChangeScope(query.Get("scope"))}
	if target.Scope == app.ChangePullRequest {
		target.PullRequest = &app.PullRequestSelection{URL: query.Get("pullRequest"), Snapshot: query.Get("snapshot")}
	}
	choice := app.WalkthroughChoice{Model: query.Get("model"), Language: query.Get("language")}
	var state app.WalkthroughState
	var err error
	switch r.Method {
	case http.MethodPost:
		state, err = s.cfg.Walkthroughs.Start(ctx, id, target, choice)
	case http.MethodDelete:
		state, err = s.cfg.Walkthroughs.Cancel(ctx, id, target)
	default:
		view := app.WalkthroughView{
			Choice: choice, Previous: app.WalkthroughChoice{Model: query.Get("previousModel"), Language: query.Get("previousLanguage")},
		}
		state, err = s.cfg.Walkthroughs.Status(ctx, id, target, view, query.Get("verify") == "1")
	}
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, state)
	case errors.Is(err, app.ErrWalkthroughAgent), errors.Is(err, app.ErrWalkthroughEmpty), errors.Is(err, app.ErrWalkthroughSize),
		errors.Is(err, app.ErrWalkthroughLang), errors.Is(err, app.ErrWalkthroughModel):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	default:
		s.failNativeReview(w, err)
	}
}
