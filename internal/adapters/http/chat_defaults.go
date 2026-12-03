package httpapi

import (
	"context"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app"
)

type chatSettings interface {
	GetChatDefaults(context.Context) (app.ChatDefaults, error)
	SetChatDefaults(context.Context, app.ChatDefaults) (app.ChatDefaults, error)
}

func (s *server) getChatDefaults(chats chatSettings) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		value, err := chats.GetChatDefaults(r.Context())
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, value)
	}
}

func (s *server) setChatDefaults(chats chatSettings) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input app.ChatDefaults
		if !decode(w, r, &input) {
			return
		}
		value, err := chats.SetChatDefaults(r.Context(), input)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, value)
	}
}
