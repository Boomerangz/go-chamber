package httpapi

import (
	"errors"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/githost"
	"github.com/igorzygin/go-chamber/internal/app/review"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func (s *server) nativeReviewRoutes() {
	if s.cfg.NativeReviews == nil {
		return
	}
	s.mux.HandleFunc("GET /api/sessions/{id}/changes/review", s.nativeReviewLinks)
	s.mux.HandleFunc("POST /api/sessions/{id}/changes/review", s.startNativeReview)
	s.mux.HandleFunc("DELETE /api/sessions/{id}/changes/review/{review}", s.stopNativeAutoReview)
	s.mux.HandleFunc("GET /api/sessions/{id}/changes/pull-request", s.previewNativePullRequest)
	s.pullRequestActivityRoutes()
	if s.cfg.PullRequestPublications != nil {
		s.mux.HandleFunc("POST /api/sessions/{id}/changes/pull-request/publications", s.publishNativePullRequest)
		s.mux.HandleFunc("GET /api/sessions/{id}/changes/pull-request/publications/{key}", s.nativePullRequestPublicationStatus)
	}
}

func (s *server) nativePullRequestPublicationStatus(w http.ResponseWriter, r *http.Request) {
	receipt, err := s.cfg.PullRequestPublications.Status(r.Context(), sessionID(r), r.PathValue("key"))
	if err != nil {
		s.failNativeReview(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, receipt)
}

func (s *server) publishNativePullRequest(w http.ResponseWriter, r *http.Request) {
	var input githost.PullRequestPublicationInput
	if !decode(w, r, &input) {
		return
	}
	receipt, err := s.cfg.PullRequestPublications.Publish(r.Context(), sessionID(r), input)
	s.writePullRequestReceipt(w, receipt, err)
}

func (s *server) writePullRequestReceipt(w http.ResponseWriter, receipt githost.PullRequestPublicationReceipt, err error) {
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, receipt)
	case errors.Is(err, githost.ErrPullRequestPublicationConflict):
		writeJSON(w, http.StatusConflict, errorBody{Error: err.Error(), Code: "publication_conflict"})
	default:
		s.failNativeReview(w, err)
	}
}

func (s *server) previewNativePullRequest(w http.ResponseWriter, r *http.Request) {
	preview, err := s.cfg.NativeReviews.PreviewPullRequest(r.Context(), sessionID(r), r.URL.Query().Get("url"))
	if err != nil {
		s.failNativeReview(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (s *server) stopNativeAutoReview(w http.ResponseWriter, r *http.Request) {
	err := s.cfg.NativeReviews.StopAutoReview(r.Context(), sessionID(r), domain.SessionID(r.PathValue("review")))
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, review.ErrAutoReviewNotFound):
		writeJSON(w, http.StatusNotFound, errorBody{Error: err.Error()})
	default:
		s.failWorktree(w, err)
	}
}

func (s *server) nativeReviewLinks(w http.ResponseWriter, r *http.Request) {
	links, err := s.cfg.NativeReviews.Links(r.Context(), sessionID(r))
	if err != nil {
		s.failWorktree(w, err)
		return
	}
	writeJSON(w, http.StatusOK, links)
}

func (s *server) startNativeReview(w http.ResponseWriter, r *http.Request) {
	var input review.NativeReviewInput
	if !decode(w, r, &input) {
		return
	}
	result, err := s.cfg.NativeReviews.Start(r.Context(), sessionID(r), input)
	if err != nil {
		s.failNativeReview(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

func (s *server) failNativeReview(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, app.ErrInvalidNativeReview), errors.Is(err, app.ErrInvalidPullRequest):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	case errors.Is(err, app.ErrPullRequestChanged):
		writeJSON(w, http.StatusConflict, errorBody{Error: err.Error(), Code: "pull_request_changed"})
	case errors.Is(err, app.ErrPullRequestUnavailable):
		writeJSON(w, http.StatusBadGateway, errorBody{Error: err.Error()})
	default:
		s.failWorktree(w, err)
	}
}
