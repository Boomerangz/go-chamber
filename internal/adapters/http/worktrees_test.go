package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type stubWorktrees struct {
	agent     domain.AgentKind
	dir, name string
	force     bool
	path      string
	err       error
	deleted   domain.SessionID
	folder    bool
	unmerged  *app.Unmerged
	continued bool
}

func (s *stubWorktrees) Delete(_ context.Context, id domain.SessionID, removeFolder bool) error {
	s.deleted, s.folder = id, removeFolder
	return s.err
}

func (s *stubWorktrees) Create(_ context.Context, agent domain.AgentKind, dir, name string) (domain.SessionSnapshot, error) {
	s.agent, s.dir, s.name = agent, dir, name
	return domain.SessionSnapshot{ID: "wt1", Cwd: "/wt/app/" + name}, s.err
}

func (s *stubWorktrees) Remove(_ context.Context, id domain.SessionID, force bool) (domain.SessionSnapshot, error) {
	s.force = force
	return domain.SessionSnapshot{ID: id}, s.err
}

func (s *stubWorktrees) ChangesInScope(_ context.Context, _ domain.SessionID, _ app.ChangeScope) (app.Changes, error) {
	return app.Changes{Repository: true, Base: "HEAD", Files: []app.FileChange{{Path: "a.go", Status: "M", Added: 3, Removed: 1}}}, s.err
}

func (s *stubWorktrees) FileDiffInScope(_ context.Context, _ domain.SessionID, path string, _ app.ChangeScope) (string, error) {
	s.path = path
	return "+x", s.err
}

func (s *stubWorktrees) Unmerged(_ context.Context, id domain.SessionID) (*app.Unmerged, error) {
	s.path = string(id)
	return s.unmerged, s.err
}

func TestUnmergedEndpoint(t *testing.T) {
	stub := &stubWorktrees{}
	h := newWorktreeServer(stub, nil)
	rec := do(h, authed("GET", "/api/sessions/f1/unmerged", ""))
	if rec.Code != http.StatusOK || rec.Body.String() != "{\"unmerged\":null}\n" || stub.path != "f1" {
		t.Fatalf("none: %d %q", rec.Code, rec.Body.String())
	}
	stub.unmerged = &app.Unmerged{Branch: "chamber/x", Into: "main", Ahead: 2, Merge: "git -C /r merge chamber/x"}
	rec = do(h, authed("GET", "/api/sessions/f1/unmerged", ""))
	want := `{"unmerged":{"branch":"chamber/x","into":"main","ahead":2,"merge":"git -C /r merge chamber/x"}}` + "\n"
	if rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Fatalf("branch: %d %q", rec.Code, rec.Body.String())
	}
	stub.err = app.ErrSessionNotFound
	if rec := do(h, authed("GET", "/api/sessions/f1/unmerged", "")); rec.Code != http.StatusNotFound {
		t.Fatalf("missing: %d", rec.Code)
	}
}

func newWorktreeServer(w Worktrees, sessions Sessions) http.Handler {
	return NewServer(Config{Token: testToken, Static: fstest.MapFS{}, Worktrees: w, Sessions: sessions})
}

func TestCreateWorktreeEndpoint(t *testing.T) {
	stub, sessions := &stubWorktrees{}, &fakeSessions{}
	h := newWorktreeServer(stub, sessions)
	rec := do(h, authed("POST", "/api/worktrees", `{"agent":"claude","cwd":"/src/app","branch":"fix","model":"haiku"}`))
	if rec.Code != http.StatusCreated || stub.agent != domain.AgentClaude || stub.dir != "/src/app" || stub.name != "fix" {
		t.Fatalf("code %d body %s stub %+v", rec.Code, rec.Body.String(), stub)
	}
	if sessions.model != [2]string{"haiku", ""} {
		t.Fatalf("model not applied to the new session: %+v", sessions)
	}
	if rec := do(h, authed("POST", "/api/worktrees", `{`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad body: %d", rec.Code)
	}
	sessions.err = domain.ErrInvalidModel
	if rec := do(h, authed("POST", "/api/worktrees", `{"agent":"claude","cwd":"/x","branch":"b","effort":"x"}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad model: %d", rec.Code)
	}
}

func TestWorktreeEndpoints(t *testing.T) {
	stub := &stubWorktrees{}
	h := newWorktreeServer(stub, nil)
	rec := do(h, authed("GET", "/api/sessions/s1/changes", ""))
	var changes app.Changes
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &changes) != nil || changes.Files[0].Path != "a.go" ||
		!strings.Contains(rec.Body.String(), `"added":3,"removed":1`) {
		t.Fatalf("changes: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(h, authed("GET", "/api/sessions/s1/changes/diff?path=src/a.go", ""))
	if rec.Code != http.StatusOK || stub.path != "src/a.go" || rec.Body.String() != "{\"diff\":\"+x\"}\n" {
		t.Fatalf("diff: %d %q", rec.Code, rec.Body.String())
	}
	rec = do(h, authed("DELETE", "/api/sessions/s1/worktree?force=1", ""))
	if rec.Code != http.StatusOK || !stub.force {
		t.Fatalf("remove: %d force=%v", rec.Code, stub.force)
	}
}

func TestWorktreeEndpointsRejectUnknownScope(t *testing.T) {
	server := newWorktreeServer(&stubWorktrees{}, nil)
	for _, endpoint := range []string{"/changes", "/changes/diff"} {
		rec := do(server, authed("GET", "/api/sessions/s1"+endpoint+"?scope=unknown", ""))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unknown change scope") {
			t.Fatalf("%s returned %d %s", endpoint, rec.Code, rec.Body.String())
		}
	}
}

func TestWorktreeErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code int
	}{
		{app.ErrNotRepository, http.StatusBadRequest},
		{app.ErrInvalidPath, http.StatusBadRequest},
		{app.ErrWorktreeDirty, http.StatusConflict},
		{app.ErrNoWorktree, http.StatusConflict},
		{app.ErrInvalidBranch, http.StatusBadRequest},
		{app.ErrBranchExists, http.StatusConflict},
		{app.ErrWorktreeExists, http.StatusConflict},
		{domain.ErrWorktreeRemoved, http.StatusConflict},
		{domain.ErrSessionBusy, http.StatusConflict},
		{app.ErrSessionNotFound, http.StatusNotFound},
		{errors.New("boom"), http.StatusInternalServerError},
	} {
		h := newWorktreeServer(&stubWorktrees{err: tc.err}, archivingSessions{fakeSessions: &fakeSessions{}, deleted: map[domain.SessionID]bool{}})
		for _, r := range []*http.Request{
			authed("POST", "/api/worktrees", `{"agent":"claude","cwd":"/x","branch":"b"}`),
			authed("DELETE", "/api/sessions/s1/worktree", ""),
			authed("GET", "/api/sessions/s1/changes", ""),
			authed("GET", "/api/sessions/s1/changes/diff?path=a", ""),
			authed("DELETE", "/api/sessions/s1?worktree=remove", ""),
		} {
			if rec := do(h, r); rec.Code != tc.code {
				t.Errorf("%v %s %s: code %d, want %d", tc.err, r.Method, r.URL.Path, rec.Code, tc.code)
			}
		}
	}
}

func TestWorktreeRoutesNeedAWorktreeService(t *testing.T) {
	h := NewServer(Config{Token: testToken, Static: fstest.MapFS{}})
	if rec := do(h, authed("GET", "/api/sessions/s1/changes", "")); rec.Code == http.StatusOK {
		t.Fatalf("route served without a service: %d", rec.Code)
	}
}

func TestDeleteSessionWithItsWorktree(t *testing.T) {
	stub := &stubWorktrees{}
	sessions := archivingSessions{fakeSessions: &fakeSessions{}, archived: map[domain.SessionID]bool{}, deleted: map[domain.SessionID]bool{}}
	h := newWorktreeServer(stub, sessions)
	if rec := do(h, authed("DELETE", "/api/sessions/s1?worktree=remove", "")); rec.Code != http.StatusNoContent || stub.deleted != "s1" || !stub.folder {
		t.Fatalf("delete with worktree: %d %+v", rec.Code, stub)
	}
	if sessions.deleted["s1"] {
		t.Fatal("deleted past the worktree service")
	}
	stub.deleted = ""
	if rec := do(h, authed("DELETE", "/api/sessions/s1", "")); rec.Code != http.StatusNoContent || stub.deleted != "" || !sessions.deleted["s1"] {
		t.Fatalf("plain delete: %d %+v", rec.Code, stub)
	}
	plain := newSessionsServer(sessions, nil)
	if rec := do(plain, authed("DELETE", "/api/sessions/s1?worktree=remove", "")); rec.Code != http.StatusNotImplemented {
		t.Fatalf("without worktrees: %d", rec.Code)
	}
}
