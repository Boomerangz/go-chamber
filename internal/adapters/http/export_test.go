package httpapi_test

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	httpapi "github.com/igorzygin/go-chamber/internal/adapters/http"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/sessionio"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakeHTTPExportRepo struct {
	sessions map[domain.SessionID]domain.SessionSnapshot
	events   map[domain.SessionID][]domain.Event
}

func (f *fakeHTTPExportRepo) Get(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	s, ok := f.sessions[id]
	if !ok {
		return domain.SessionSnapshot{}, app.ErrSessionNotFound
	}
	return s, nil
}
func (f *fakeHTTPExportRepo) List(context.Context) ([]domain.SessionSnapshot, error) {
	var out []domain.SessionSnapshot
	for _, s := range f.sessions {
		out = append(out, s)
	}
	return out, nil
}
func (f *fakeHTTPExportRepo) LastSeq(id domain.SessionID) domain.Seq {
	evs := f.events[id]
	if len(evs) == 0 {
		return 0
	}
	return evs[len(evs)-1].Seq
}
func (f *fakeHTTPExportRepo) ReadEvents(_ context.Context, id domain.SessionID, after domain.Seq, limit int) ([]domain.Event, error) {
	var out []domain.Event
	for _, ev := range f.events[id] {
		if ev.Seq > after {
			out = append(out, ev)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}
func (f *fakeHTTPExportRepo) ReadAttachment(context.Context, domain.SessionID, string, string) (io.ReadCloser, int64, error) {
	return nil, 0, os.ErrNotExist
}

func TestHTTPExportSession(t *testing.T) {
	repo := &fakeHTTPExportRepo{
		sessions: map[domain.SessionID]domain.SessionSnapshot{
			"s1": {ID: "s1", Agent: domain.AgentNative, Cwd: "/tmp", Title: "Demo", CreatedAt: time.Unix(1700000000, 0).UTC()},
		},
		events: map[domain.SessionID][]domain.Event{
			"s1": {
				{Seq: 1, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "u1", Kind: domain.ItemUserMessage, Text: "hi"}},
				{Seq: 2, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "a1", Kind: domain.ItemAssistantMessage, Text: "hello"}},
			},
		},
	}
	exp := sessionio.NewSessionExport(repo, repo, repo, repo, time.Now)
	srv := httpapi.NewServer(httpapi.Config{Token: "tok", Export: exp})

	// 404 before streaming
	req := httptest.NewRequest(http.MethodGet, "/api/sessions/missing/export", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing session status = %d, want 404", rec.Code)
	}

	// Markdown export
	req = httptest.NewRequest(http.MethodGet, "/api/sessions/s1/export?format=md", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "text/markdown") || !strings.Contains(rec.Body.String(), "# Demo") {
		t.Fatalf("md export failed: code=%d hdr=%v body=%s", rec.Code, rec.Header(), rec.Body.String())
	}

	// ZIP export
	req = httptest.NewRequest(http.MethodGet, "/api/sessions/s1/export?format=zip&subagents=0", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("zip export failed: code=%d hdr=%v", rec.Code, rec.Header())
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil || len(zr.File) < 2 {
		t.Fatalf("zip invalid: err=%v files=%d", err, len(zr.File))
	}
}
