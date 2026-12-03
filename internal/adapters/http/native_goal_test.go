package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type nativeGoalTestSessions struct {
	*fakeSessions
	command app.GoalCommand
	err     error
}

func (s *nativeGoalTestSessions) ChangeNativeGoal(_ context.Context, _ domain.SessionID, command app.GoalCommand, _ []app.Image) error {
	s.command = command
	return s.err
}

func TestNativeGoalEndpointAcceptsStructuredCommands(t *testing.T) {
	for _, tc := range []struct {
		body string
		err  error
		code int
	}{
		{body: `{"action":"set","objective":"clear","tokenBudget":9}`, code: http.StatusAccepted},
		{body: `{"action":"unknown"}`, err: fmt.Errorf("%w: unknown action", app.ErrInvalidNativeGoal), code: http.StatusBadRequest},
		{body: `{"action":"edit"}`, err: domain.ErrSessionBusy, code: http.StatusConflict},
		{body: `{"action":"set","objective":"images","images":["unknown"]}`, code: http.StatusBadRequest},
		{body: `{`, code: http.StatusBadRequest},
	} {
		sessions := &nativeGoalTestSessions{fakeSessions: &fakeSessions{}, err: tc.err}
		handler := NewServer(Config{Token: testToken, Static: fstest.MapFS{}, Sessions: sessions})
		req := httptest.NewRequest(http.MethodPost, "/api/sessions/s/goal", strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer "+testToken)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != tc.code {
			t.Fatalf("%s status %d, response %s", tc.body, res.Code, res.Body)
		}
		if res.Code == http.StatusAccepted && sessions.command != (app.GoalCommand{Kind: "set", Objective: "clear", Budget: 9}) {
			t.Fatalf("got %+v", sessions.command)
		}
	}
}
