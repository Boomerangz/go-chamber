package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	httpapi "github.com/igorzygin/go-chamber/internal/adapters/http"
	"github.com/igorzygin/go-chamber/internal/app/knowledge"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakeHTTPFeedbackStore struct {
	fakeHTTPExportRepo
	entries []domain.FeedbackEntry
	items   map[domain.ItemID]*domain.Item
}

func (f *fakeHTTPFeedbackStore) List(_ context.Context, _ domain.SessionID) ([]domain.FeedbackEntry, error) {
	return append([]domain.FeedbackEntry(nil), f.entries...), nil
}
func (f *fakeHTTPFeedbackStore) Put(_ context.Context, e domain.FeedbackEntry) (domain.FeedbackEntry, error) {
	f.entries = append(f.entries, e)
	return e, nil
}
func (f *fakeHTTPFeedbackStore) Delete(context.Context, domain.SessionID, domain.FeedbackTarget, domain.ItemID) error {
	f.entries = nil
	return nil
}
func (f *fakeHTTPFeedbackStore) LatestItem(_ context.Context, _ domain.SessionID, id domain.ItemID) (*domain.Item, error) {
	return f.items[id], nil
}

func TestHTTPFeedbackEndpoints(t *testing.T) {
	st := &fakeHTTPFeedbackStore{
		fakeHTTPExportRepo: fakeHTTPExportRepo{
			sessions: map[domain.SessionID]domain.SessionSnapshot{
				"s1": {ID: "s1", Agent: domain.AgentNative, Cwd: "/tmp"},
			},
		},
		items: map[domain.ItemID]*domain.Item{
			"a1": {ID: "a1", Kind: domain.ItemAssistantMessage, Status: domain.ItemCompleted},
		},
	}
	fb := knowledge.NewFeedback(st, st, st, time.Now)
	srv := httpapi.NewServer(httpapi.Config{Token: "tok", Feedback: fb})

	// PUT message feedback
	req := httptest.NewRequest(http.MethodPut, "/api/sessions/s1/feedback/messages/a1", bytes.NewReader([]byte(`{"rating":"up","note":"nice"}`)))
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT msg feedback = %d, body = %s", rec.Code, rec.Body.String())
	}

	// GET feedback
	req = httptest.NewRequest(http.MethodGet, "/api/sessions/s1/feedback", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET feedback = %d", rec.Code)
	}
	var bundle knowledge.FeedbackBundle
	if err := json.Unmarshal(rec.Body.Bytes(), &bundle); err != nil || len(bundle.Messages) != 1 {
		t.Fatalf("bundle = %+v err=%v", bundle, err)
	}

	// DELETE message feedback -> 204
	req = httptest.NewRequest(http.MethodDelete, "/api/sessions/s1/feedback/messages/a1", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE feedback = %d, want 204", rec.Code)
	}
}
