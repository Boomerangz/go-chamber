package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type nativeGoalSessions interface {
	ChangeNativeGoal(context.Context, domain.SessionID, app.GoalCommand, []app.Image) error
}

func (s *server) changeNativeGoal(goals nativeGoalSessions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			app.GoalCommand
			Images []string `json:"images"`
		}
		if !decode(w, r, &input) {
			return
		}
		var images []app.Image
		if len(input.Images) > 0 {
			if s.cfg.ImagesDir == "" {
				writeJSON(w, http.StatusBadRequest, errorBody{Error: "images are unavailable"})
				return
			}
			var err error
			images, err = s.resolveImages(r, input.Images)
			if errors.Is(err, errUnknownImage) {
				writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
				return
			}
			if err != nil {
				s.fail(w, err)
				return
			}
		}
		err := goals.ChangeNativeGoal(r.Context(), sessionID(r), input.GoalCommand, images)
		switch {
		case err == nil:
			w.WriteHeader(http.StatusAccepted)
		case errors.Is(err, app.ErrInvalidNativeGoal):
			writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
		default:
			s.fail(w, err)
		}
	}
}
