package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/igorzygin/go-chamber/internal/app"
	appext "github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type httpPresetRepo struct {
	mu    sync.Mutex
	items map[string]map[string]domain.AgentPreset
}

func newHTTPPresetRepo() *httpPresetRepo {
	return &httpPresetRepo{items: map[string]map[string]domain.AgentPreset{}}
}

func (r *httpPresetRepo) ListAgentPresets(_ context.Context, project string) ([]domain.AgentPreset, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []domain.AgentPreset
	for _, preset := range r.items[project] {
		out = append(out, preset)
	}
	return out, nil
}

func (r *httpPresetRepo) SaveAgentPreset(_ context.Context, project string, preset domain.AgentPreset) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.items[project] == nil {
		r.items[project] = map[string]domain.AgentPreset{}
	}
	r.items[project][string(preset.ID)] = preset
	return nil
}

func (r *httpPresetRepo) DeleteAgentPreset(_ context.Context, project, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.items[project][id]; !ok {
		return app.ErrPresetNotFound
	}
	delete(r.items[project], id)
	return nil
}

type httpSessionRepo struct {
	mu    sync.Mutex
	items map[domain.SessionID]domain.SessionSnapshot
}

func (r *httpSessionRepo) Save(_ context.Context, s domain.SessionSnapshot) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items[s.ID] = s
	return nil
}

func (r *httpSessionRepo) Get(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.items[id]
	if !ok {
		return domain.SessionSnapshot{}, app.ErrSessionNotFound
	}
	return s, nil
}

func (r *httpSessionRepo) List(context.Context) ([]domain.SessionSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.SessionSnapshot, 0, len(r.items))
	for _, s := range r.items {
		out = append(out, s)
	}
	return out, nil
}

type presetFakeSessions struct {
	*fakeSessions
	createdPreset string
	setPreset     string
	setPresetID   domain.SessionID
	presetErr     error
}

func (f *presetFakeSessions) CreateSessionWithPreset(_ context.Context, agent domain.AgentKind, cwd, preset string) (domain.SessionSnapshot, error) {
	if f.err != nil {
		return domain.SessionSnapshot{}, f.err
	}
	if f.presetErr != nil {
		return domain.SessionSnapshot{}, f.presetErr
	}
	if preset != "" && agent != domain.AgentNative {
		return domain.SessionSnapshot{}, app.ErrPresetUnsupported
	}
	if preset == "missing" {
		return domain.SessionSnapshot{}, app.ErrPresetNotFound
	}
	f.createdPreset = preset
	s := domain.SessionSnapshot{ID: "new", Agent: agent, Cwd: cwd, Status: domain.StatusDetached, Preset: preset}
	f.sessions = append(f.sessions, s)
	return s, nil
}

func (f *presetFakeSessions) SetPreset(_ context.Context, id domain.SessionID, preset string) (domain.SessionSnapshot, error) {
	if f.presetErr != nil {
		return domain.SessionSnapshot{}, f.presetErr
	}
	f.setPresetID, f.setPreset = id, preset
	return domain.SessionSnapshot{ID: id, Agent: domain.AgentNative, Cwd: "/repo", Status: domain.StatusIdle, Preset: preset}, nil
}

func newPresetServer(t *testing.T, sessions Sessions) (http.Handler, *httpPresetRepo, *presetFakeSessions) {
	t.Helper()
	registry := appext.NewToolRegistry()
	presetRepo := newHTTPPresetRepo()
	sessionStore := &httpSessionRepo{items: map[domain.SessionID]domain.SessionSnapshot{
		"s1": {ID: "s1", Agent: domain.AgentNative, Cwd: "/repo"},
	}}
	presets := appext.NewAgentPresets(presetRepo, sessionStore, func(context.Context, string) (string, error) {
		return "/repo", nil
	}, registry)
	extensions := &appext.Extensions{Tools: registry, Hooks: appext.NewHookRunner(), Commands: appext.NewCommandRegistry(), Presets: presets}
	handler := NewServer(Config{
		Token: testToken, Static: fstest.MapFS{}, Sessions: sessions, Extensions: extensions,
	})
	fake, _ := sessions.(*presetFakeSessions)
	return handler, presetRepo, fake
}

func TestNativeToolSetsEndpoint(t *testing.T) {
	handler, _, _ := newPresetServer(t, &presetFakeSessions{fakeSessions: &fakeSessions{}})
	rec := do(handler, authed("GET", "/api/native/tool-sets", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body=%s", rec.Code, rec.Body)
	}
	var catalog appext.ToolSetCatalog
	if err := json.Unmarshal(rec.Body.Bytes(), &catalog); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, set := range catalog.Sets {
		names[set.Name] = true
	}
	for _, want := range []string{"default", "read-only", "coding", "orchestration", "knowledge", "mcp"} {
		if !names[want] {
			t.Errorf("tool set %q missing: %+v", want, catalog.Sets)
		}
	}
	if len(catalog.Groups) == 0 || len(catalog.Tools) == 0 {
		t.Fatalf("catalog metadata = %+v", catalog)
	}
	if rec := do(handler, httptest.NewRequest("GET", "/api/native/tool-sets", nil)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status %d", rec.Code)
	}
}

func TestAgentPresetsCRUDAndValidation(t *testing.T) {
	handler, _, _ := newPresetServer(t, &presetFakeSessions{fakeSessions: &fakeSessions{}})
	rec := do(handler, authed("GET", "/api/agent-presets?session=s1", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("list status %d body=%s", rec.Code, rec.Body)
	}
	var list appext.AgentPresetList
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.Project != "/repo" || len(list.Presets) != 2 || !list.Presets[0].BuiltIn || list.Presets[0].ID != "default" {
		t.Fatalf("list = %+v", list)
	}
	if rec := do(handler, authed("GET", "/api/agent-presets?session=missing", "")); rec.Code != http.StatusNotFound {
		t.Fatalf("missing session status %d body=%s", rec.Code, rec.Body)
	}
	if rec := do(handler, httptest.NewRequest("GET", "/api/agent-presets", nil)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("list needs auth: %d", rec.Code)
	}

	body := `{"id":"custom","name":"Custom","agent":"native","instructions":"Review carefully","toolSets":["read-only"],"excludeTools":["bash"],"commands":[{"name":"explain","prompt":"Explain $ARGUMENTS"}],"hooks":[{"event":"tool.before","command":"/bin/echo"}]}`
	rec = do(handler, authed("PUT", "/api/agent-presets/personal/custom?session=s1", body))
	if rec.Code != http.StatusOK {
		t.Fatalf("save status %d body=%s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"id":"custom"`) || !strings.Contains(rec.Body.String(), `"scope":"personal"`) {
		t.Fatalf("list after save = %s", rec.Body)
	}
	// Unknown fields are rejected.
	if rec := do(handler, authed("PUT", "/api/agent-presets/personal/other?session=s1", `{"id":"other","name":"Other","agent":"native","unknown":1}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field status %d body=%s", rec.Code, rec.Body)
	}
	// Unknown tool set is rejected.
	if rec := do(handler, authed("PUT", "/api/agent-presets/personal/other?session=s1", `{"id":"other","name":"Other","agent":"native","toolSets":["nope"]}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad tool set status %d body=%s", rec.Code, rec.Body)
	}
	// Builtin ids are reserved.
	if rec := do(handler, authed("PUT", "/api/agent-presets/personal/reviewer?session=s1", `{"id":"reviewer","name":"Mine","agent":"native"}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("builtin overwrite status %d body=%s", rec.Code, rec.Body)
	}
	// Body id must match path.
	if rec := do(handler, authed("PUT", "/api/agent-presets/personal/custom?session=s1", `{"id":"other","name":"Other","agent":"native"}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("mismatched id status %d body=%s", rec.Code, rec.Body)
	}
	// Project scope uses the session's project.
	rec = do(handler, authed("PUT", "/api/agent-presets/project/projpreset?session=s1", `{"id":"projpreset","name":"Project","agent":"native","toolSets":["coding"]}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("project save status %d body=%s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"scope":"project"`) {
		t.Fatalf("project list = %s", rec.Body)
	}
	if rec := do(handler, authed("PUT", "/api/agent-presets/unknown/x?session=s1", `{"id":"x","name":"X","agent":"native"}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad scope status %d body=%s", rec.Code, rec.Body)
	}
	if rec := do(handler, authed("PUT", "/api/agent-presets/project/x", `{"id":"x","name":"X","agent":"native"}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("project without location status %d body=%s", rec.Code, rec.Body)
	}
	if rec := do(handler, authed("PUT", "/api/agent-presets/personal/custom?session=s1", `{`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad JSON status %d", rec.Code)
	}

	rec = do(handler, authed("DELETE", "/api/agent-presets/personal/custom?session=s1", ""))
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"id":"custom"`) {
		t.Fatalf("delete status %d body=%s", rec.Code, rec.Body)
	}
	if rec := do(handler, authed("DELETE", "/api/agent-presets/personal/custom?session=s1", "")); rec.Code != http.StatusNotFound {
		t.Fatalf("second delete status %d body=%s", rec.Code, rec.Body)
	}
	if rec := do(handler, authed("DELETE", "/api/agent-presets/personal/reviewer?session=s1", "")); rec.Code != http.StatusBadRequest {
		t.Fatalf("delete builtin status %d body=%s", rec.Code, rec.Body)
	}
}

func TestSessionsCreateAndSwitchPresetHTTP(t *testing.T) {
	sessions := &presetFakeSessions{fakeSessions: &fakeSessions{}}
	handler, _, _ := newPresetServer(t, sessions)
	rec := do(handler, authed("POST", "/api/sessions", `{"agent":"native","cwd":"/repo","preset":"reviewer"}`))
	if rec.Code != http.StatusCreated || sessions.createdPreset != "reviewer" {
		t.Fatalf("create status %d body=%s preset=%q", rec.Code, rec.Body, sessions.createdPreset)
	}
	var snap domain.SessionSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil || snap.Preset != "reviewer" {
		t.Fatalf("created snapshot = %+v, %v", snap, err)
	}
	if rec := do(handler, authed("POST", "/api/sessions", `{"agent":"native","cwd":"/repo","preset":"missing"}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown preset status %d body=%s", rec.Code, rec.Body)
	}
	if rec := do(handler, authed("POST", "/api/sessions", `{"agent":"claude","cwd":"/repo","preset":"reviewer"}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("non-native preset status %d body=%s", rec.Code, rec.Body)
	}

	rec = do(handler, authed("POST", "/api/sessions/s1/preset", `{"preset":"reviewer"}`))
	if rec.Code != http.StatusOK || sessions.setPreset != "reviewer" || sessions.setPresetID != "s1" {
		t.Fatalf("switch status %d body=%s set=%q", rec.Code, rec.Body, sessions.setPreset)
	}
	var switched domain.SessionSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &switched); err != nil || switched.Preset != "reviewer" {
		t.Fatalf("switch snapshot = %+v, %v", switched, err)
	}
	sessions.presetErr = app.ErrPresetUnsupported
	if rec := do(handler, authed("POST", "/api/sessions/s1/preset", `{"preset":"reviewer"}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("unsupported switch status %d body=%s", rec.Code, rec.Body)
	}
	sessions.presetErr = errors.New("boom")
	if rec := do(handler, authed("POST", "/api/sessions/s1/preset", `{"preset":"reviewer"}`)); rec.Code != http.StatusInternalServerError {
		t.Fatalf("failed switch status %d body=%s", rec.Code, rec.Body)
	}
}

type presetCommandCatalog struct{}

func (presetCommandCatalog) Commands(context.Context, domain.AgentKind, string) ([]app.Command, error) {
	return []app.Command{{Name: "compact", Insert: "/compact"}, {Name: "skill", Insert: "/skill"}}, nil
}

func TestSessionCommandsIncludePresetCommandsHTTP(t *testing.T) {
	registry := appext.NewToolRegistry()
	presetRepo := newHTTPPresetRepo()
	sessionStore := &httpSessionRepo{items: map[domain.SessionID]domain.SessionSnapshot{
		"s1": {ID: "s1", Agent: domain.AgentNative, Cwd: "/repo", Preset: "custom"},
	}}
	if err := presetRepo.SaveAgentPreset(context.Background(), "", domain.AgentPreset{
		ID: "custom", Name: "Custom", Agent: domain.AgentNative,
		Commands: []domain.PresetCommand{{Name: "explain", Description: "Explain code", ArgumentHint: "<file>", Prompt: "Explain $ARGUMENTS"}},
	}); err != nil {
		t.Fatal(err)
	}
	presets := appext.NewAgentPresets(presetRepo, sessionStore, func(context.Context, string) (string, error) { return "/repo", nil }, registry)
	commands := appext.NewCommandRegistry()
	_ = commands.RegisterCommand(appext.CommandRegistration{Command: app.Command{Name: "host"}, Handler: func(context.Context, appext.CommandInput) (appext.CommandResult, error) {
		return appext.CommandResult{}, nil
	}})
	extensions := &appext.Extensions{Tools: registry, Hooks: appext.NewHookRunner(), Commands: commands, Presets: presets}
	completer := app.NewCompleter(app.CompleterConfig{Sessions: sessionStore, Commands: presetCommandCatalog{}, Extensions: extensions})
	handler := NewServer(Config{Token: testToken, Static: fstest.MapFS{}, Complete: completer})
	rec := do(handler, authed("GET", "/api/sessions/s1/commands", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body=%s", rec.Code, rec.Body)
	}
	var got []app.Command
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	byName := map[string]app.Command{}
	for _, command := range got {
		byName[command.Name] = command
	}
	if byName["explain"].ArgumentHint != "<file>" || byName["explain"].Insert != "/explain" {
		t.Fatalf("preset command missing: %+v", got)
	}
	if _, ok := byName["host"]; !ok {
		t.Fatalf("registered command missing: %+v", got)
	}
	if _, ok := byName["compact"]; !ok {
		t.Fatalf("builtin command missing: %+v", got)
	}
}
