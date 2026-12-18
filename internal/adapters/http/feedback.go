package httpapi

import (
	"errors"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/knowledge"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func (s *server) feedbackRoutes() {
	s.mux.HandleFunc("GET /api/sessions/{id}/feedback", s.getFeedback)
	s.mux.HandleFunc("PUT /api/sessions/{id}/feedback/messages/{itemId}", s.putMessageFeedback)
	s.mux.HandleFunc("DELETE /api/sessions/{id}/feedback/messages/{itemId}", s.deleteMessageFeedback)
	s.mux.HandleFunc("PUT /api/sessions/{id}/feedback", s.putSessionFeedback)
	s.mux.HandleFunc("DELETE /api/sessions/{id}/feedback", s.deleteSessionFeedback)
}

func (s *server) getFeedback(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Feedback == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "feedback not configured"})
		return
	}
	bundle, err := s.cfg.Feedback.List(r.Context(), domain.SessionID(r.PathValue("id")))
	if err != nil {
		s.failFeedback(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	writeJSON(w, http.StatusOK, bundle)
}

func (s *server) putMessageFeedback(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Feedback == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "feedback not configured"})
		return
	}
	var body struct {
		Rating string `json:"rating"`
		Note   string `json:"note"`
	}
	if !decode(w, r, &body) {
		return
	}
	entry, err := s.cfg.Feedback.PutMessage(
		r.Context(),
		domain.SessionID(r.PathValue("id")),
		domain.ItemID(r.PathValue("itemId")),
		domain.FeedbackRating(body.Rating),
		body.Note,
	)
	if err != nil {
		s.failFeedback(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, entry)
}

func (s *server) deleteMessageFeedback(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Feedback == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "feedback not configured"})
		return
	}
	if err := s.cfg.Feedback.DeleteMessage(r.Context(), domain.SessionID(r.PathValue("id")), domain.ItemID(r.PathValue("itemId"))); err != nil {
		s.failFeedback(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) putSessionFeedback(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Feedback == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "feedback not configured"})
		return
	}
	var body struct {
		Rating string `json:"rating"`
		Note   string `json:"note"`
	}
	if !decode(w, r, &body) {
		return
	}
	entry, err := s.cfg.Feedback.PutSession(
		r.Context(),
		domain.SessionID(r.PathValue("id")),
		domain.FeedbackRating(body.Rating),
		body.Note,
	)
	if err != nil {
		s.failFeedback(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, entry)
}

func (s *server) deleteSessionFeedback(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Feedback == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "feedback not configured"})
		return
	}
	if err := s.cfg.Feedback.DeleteSession(r.Context(), domain.SessionID(r.PathValue("id"))); err != nil {
		s.failFeedback(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) failFeedback(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, knowledge.ErrFeedbackInvalid):
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_rating", "error": err.Error()})
	case errors.Is(err, knowledge.ErrFeedbackNoteTooLarge):
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "note_too_large", "error": err.Error()})
	case errors.Is(err, knowledge.ErrFeedbackNotFound), errors.Is(err, app.ErrSessionNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, knowledge.ErrFeedbackTarget):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
	default:
		s.fail(w, err)
	}
}
