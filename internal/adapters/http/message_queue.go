package httpapi

import (
	"errors"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app"
)

type queuedMessageResponse struct {
	ID     string         `json:"id"`
	Text   string         `json:"text"`
	Images []string       `json:"images,omitempty"`
	State  app.QueueState `json:"state"`
	Error  string         `json:"error,omitempty"`
}

func queuedMessageView(message app.QueuedMessage) queuedMessageResponse {
	view := queuedMessageResponse{ID: message.ID, Text: message.Text, State: message.State, Error: message.Error}
	for _, image := range message.Images {
		view.Images = append(view.Images, image.ID)
	}
	return view
}

func (s *server) messageQueueRoutes() {
	if s.cfg.MessageQueue == nil {
		return
	}
	s.mux.HandleFunc("GET /api/sessions/{id}/queue", s.listQueuedMessages)
	s.mux.HandleFunc("POST /api/sessions/{id}/queue", s.queueMessage)
	s.mux.HandleFunc("DELETE /api/sessions/{id}/queue/{message}", s.takeQueuedMessage)
}

func (s *server) listQueuedMessages(w http.ResponseWriter, r *http.Request) {
	messages, err := s.cfg.MessageQueue.List(r.Context(), sessionID(r))
	if err != nil {
		s.fail(w, err)
		return
	}
	response := make([]queuedMessageResponse, 0, len(messages))
	for _, message := range messages {
		response = append(response, queuedMessageView(message))
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *server) queueMessage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text   string   `json:"text"`
		Images []string `json:"images"`
	}
	if !decode(w, r, &body) {
		return
	}
	var images []app.Image
	if len(body.Images) > 0 {
		if s.cfg.ImagesDir == "" {
			s.fail(w, app.ErrImagesUnsupported)
			return
		}
		var err error
		images, err = s.resolveImages(r, body.Images)
		if errors.Is(err, errUnknownImage) {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
			return
		}
		if err != nil {
			s.fail(w, err)
			return
		}
	}
	message, err := s.cfg.MessageQueue.Add(r.Context(), sessionID(r), body.Text, images)
	switch {
	case err == nil:
		writeJSON(w, http.StatusCreated, queuedMessageView(message))
	case errors.Is(err, app.ErrInvalidQueuedMessage):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}

func (s *server) takeQueuedMessage(w http.ResponseWriter, r *http.Request) {
	message, err := s.cfg.MessageQueue.Take(r.Context(), sessionID(r), r.PathValue("message"))
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, queuedMessageView(*message))
	case errors.Is(err, app.ErrQueuedMessageNotFound):
		writeJSON(w, http.StatusNotFound, errorBody{Error: err.Error()})
	case errors.Is(err, app.ErrQueuedMessageSending):
		writeJSON(w, http.StatusConflict, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}
