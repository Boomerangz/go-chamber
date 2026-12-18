package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/fsys"
	"github.com/igorzygin/go-chamber/internal/adapters/hub"
	"github.com/igorzygin/go-chamber/internal/adapters/sqlite"
	"github.com/igorzygin/go-chamber/internal/app"
	appknowledge "github.com/igorzygin/go-chamber/internal/app/knowledge"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestProjectKnowledgeHTTPKeepsLinksAndPinsScopedToTheirProject(t *testing.T) {
	store := projectTestStore(t)
	root, elsewhere := t.TempDir(), t.TempDir()
	for id, folder := range map[domain.SessionID]string{"inside": root, "elsewhere": elsewhere} {
		session, err := domain.NewSession(id, domain.AgentNative, folder)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Sessions().Save(t.Context(), session.Snapshot()); err != nil {
			t.Fatal(err)
		}
	}
	knowledge := projectTestKnowledge(store)
	handler := NewServer(Config{Token: testToken, Static: fstest.MapFS{}, ProjectKnowledge: knowledge})
	path := "/api/project-knowledge"
	scope := "?folder=" + url.QueryEscape(root)
	unauthorized := do(handler, httptest.NewRequest(http.MethodGet, path+scope, nil))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated knowledge status = %d", unauthorized.Code)
	}
	var plan, linked domain.ProjectEntry
	requestJSONForTest(t, handler, http.MethodPost, path+scope, `{"kind":"plan","title":"Release","body":"Original"}`, http.StatusOK, &plan)
	link := path + "/" + plan.ID + "/session" + scope
	requestJSONForTest(t, handler, http.MethodPut, link, `{"revision":1}`, http.StatusBadRequest, nil)
	requestJSONForTest(t, handler, http.MethodPut, link, `{"revision":1,"sessionId":"elsewhere"}`, http.StatusBadRequest, nil)
	requestJSONForTest(t, handler, http.MethodPut, link, `{"revision":1,"sessionId":"inside"}`, http.StatusOK, &linked)
	if linked.SessionID != "inside" || linked.Revision != plan.Revision+1 {
		t.Fatalf("plan was not linked: %+v", linked)
	}
	requestJSONForTest(t, handler, http.MethodPut, link, `{"revision":1,"sessionId":""}`, http.StatusConflict, nil)
	requestJSONForTest(t, handler, http.MethodPut, path+"/"+plan.ID+scope,
		`{"revision":2,"kind":"plan","title":"Release","body":"Edited"}`, http.StatusOK, &linked)
	if linked.SessionID != "inside" || linked.Body != "Edited" {
		t.Fatalf("plan edit lost the link: %+v", linked)
	}
	pin := path + "/" + plan.ID + "/pin" + scope + "&session="
	requestJSONForTest(t, handler, http.MethodPut, pin+"elsewhere", "", http.StatusBadRequest, nil)
	requestJSONForTest(t, handler, http.MethodPut, pin+"inside", "", http.StatusNoContent, nil)
	var list struct {
		Pinned []string `json:"pinned"`
		CanPin bool     `json:"canPin"`
	}
	requestJSONForTest(t, handler, http.MethodGet, path+scope+"&session=inside", "", http.StatusOK, &list)
	if !list.CanPin || len(list.Pinned) != 1 || list.Pinned[0] != plan.ID {
		t.Fatalf("pinned response %+v", list)
	}
	requestJSONForTest(t, handler, http.MethodDelete, pin+"inside", "", http.StatusNoContent, nil)
	requestJSONForTest(t, handler, http.MethodDelete, path+"/"+plan.ID+scope, "", http.StatusBadRequest, nil)
	requestJSONForTest(t, handler, http.MethodDelete, path+"/"+plan.ID+scope+"&revision=1", "", http.StatusConflict, nil)
	requestJSONForTest(t, handler, http.MethodDelete, path+"/"+plan.ID+scope+"&revision=3", "", http.StatusNoContent, nil)
}

func TestProjectPlanHTTPKeepsTheCreatedSessionWhenTheProviderCannotStart(t *testing.T) {
	store := projectTestStore(t)
	root := t.TempDir()
	manager := app.NewManager(app.ManagerConfig{Repo: store.Sessions(), Bus: hub.New(), Runtimes: unavailableRuntime{}})
	t.Cleanup(manager.Close)
	knowledge := projectTestKnowledge(store)
	handler := NewServer(Config{
		Token: testToken, Static: fstest.MapFS{}, ProjectKnowledge: knowledge,
		ProjectKnowledgeRuns: appknowledge.NewProjectKnowledgeRuns(knowledge, manager, nil, nil),
	})
	path := "/api/project-knowledge"
	scope := "?folder=" + url.QueryEscape(root)
	var entry domain.ProjectEntry
	requestJSONForTest(t, handler, http.MethodPost, path+scope, `{"kind":"plan","title":"Release","body":"Verify artifacts"}`, http.StatusOK, &entry)
	run := path + "/" + entry.ID + "/run" + scope
	for _, input := range []struct {
		body string
		code int
	}{
		{`{"target":"new","revision":0}`, http.StatusConflict},
		{`{"target":"linked","revision":1}`, http.StatusBadRequest},
		{`{"target":"worktree","revision":1}`, http.StatusBadRequest},
		{`{"target":"new","revision":1,"intent":"improve","tokenBudget":5}`, http.StatusBadRequest},
		{`{"target":"wrong","revision":1}`, http.StatusBadRequest},
	} {
		requestJSONForTest(t, handler, http.MethodPost, run, input.body, input.code, nil)
	}
	if sessions, err := store.Sessions().List(t.Context()); err != nil || len(sessions) != 0 {
		t.Fatalf("a rejected run created sessions: %+v, %v", sessions, err)
	}
	var result appknowledge.ProjectEntryRunResult
	requestJSONForTest(t, handler, http.MethodPost, run, `{"target":"new","revision":1}`, http.StatusOK, &result)
	if result.Session == "" || result.Queued || !strings.Contains(result.Error, "provider offline") {
		t.Fatalf("unexpected recovery result %+v", result)
	}
	session, err := manager.GetSession(t.Context(), result.Session)
	if err != nil || session.Title != entry.Title || session.Agent != domain.AgentNative {
		t.Fatalf("recovery session %+v, error %v", session, err)
	}
	project, err := knowledge.Resolve(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := knowledge.Get(t.Context(), project, entry.ID)
	if err != nil || saved.SessionID != result.Session || saved.Body != entry.Body {
		t.Fatalf("saved plan %+v, error %v", saved, err)
	}
}

func TestProjectMessageNoteHTTPUsesTheMessageFromTheRequestedSession(t *testing.T) {
	store := projectTestStore(t)
	root := t.TempDir()
	for _, id := range []domain.SessionID{"source", "other"} {
		session, err := domain.NewSession(id, domain.AgentNative, root)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Sessions().Save(t.Context(), session.Snapshot()); err != nil {
			t.Fatal(err)
		}
	}
	for i, item := range []domain.Item{
		{ID: "answer", SessionID: "source", Kind: domain.ItemAssistantMessage, Status: domain.ItemCompleted, Text: "# Release decision\nKeep the checks enabled."},
		{ID: "running", SessionID: "source", Kind: domain.ItemAssistantMessage, Status: domain.ItemStreaming, Text: "Still working"},
	} {
		if err := store.Events().Append(t.Context(), domain.Event{Type: domain.EventItemUpdated, SessionID: item.SessionID, Seq: domain.Seq(i + 1), Item: &item}); err != nil {
			t.Fatal(err)
		}
	}
	handler := NewServer(Config{Token: testToken, Static: fstest.MapFS{}, ProjectKnowledge: projectTestKnowledge(store)})
	requestJSONForTest(t, handler, http.MethodPost, "/api/sessions/other/messages/answer/project-note", "", http.StatusBadRequest, nil)
	requestJSONForTest(t, handler, http.MethodPost, "/api/sessions/source/messages/running/project-note", "", http.StatusBadRequest, nil)
	requestJSONForTest(t, handler, http.MethodPost, "/api/sessions/absent/messages/answer/project-note", "", http.StatusNotFound, nil)
	var result struct {
		Note domain.ProjectEntry `json:"note"`
	}
	requestJSONForTest(t, handler, http.MethodPost, "/api/sessions/source/messages/answer/project-note", "", http.StatusCreated, &result)
	if result.Note.Source == nil || result.Note.Source.SessionID != "source" || result.Note.Source.ItemID != "answer" ||
		result.Note.Title != "Release decision" || !strings.Contains(result.Note.Body, "Keep the checks enabled.") {
		t.Fatalf("unexpected saved note: %+v", result.Note)
	}
	var list struct {
		Entries []domain.ProjectEntry `json:"entries"`
	}
	requestJSONForTest(t, handler, http.MethodGet, "/api/project-knowledge?folder="+url.QueryEscape(root), "", http.StatusOK, &list)
	if len(list.Entries) != 1 || list.Entries[0].ID != result.Note.ID {
		t.Fatalf("rejected requests should create no notes: %+v", list)
	}
}

type unavailableRuntime struct{}

func (unavailableRuntime) Start(context.Context, app.StartRequest) (app.AgentRuntime, error) {
	return nil, errors.New("provider offline")
}

func projectTestStore(t *testing.T) *sqlite.Store {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func projectTestKnowledge(store *sqlite.Store) *appknowledge.ProjectKnowledge {
	return appknowledge.NewProjectKnowledge(store.ProjectKnowledge(), func(context.Context, string) (string, error) {
		return "", app.ErrNotRepository
	}, fsys.Reader{}, time.Now).WithSessions(store.Sessions()).WithMessageSources(store.HandoffSources())
}

func requestJSONForTest(t *testing.T, handler http.Handler, method, path, body string, code int, target any) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	res := do(handler, req)
	if res.Code != code {
		t.Fatalf("%s %s: expected %d, got %d: %s", method, path, code, res.Code, res.Body)
	}
	if target != nil {
		if err := json.Unmarshal(res.Body.Bytes(), target); err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
	}
}
