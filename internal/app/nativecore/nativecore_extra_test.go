package nativecore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativeJobToolsAndJobsLifecycle(t *testing.T) {
	ctx := context.Background()
	rtNoJobs := NewNativeRuntime(NativeRuntimeConfig{
		SessionID:    "s-nojobs",
		Conversation: domain.Conversation{ID: "s-nojobs"},
		Model: nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
			return domain.ModelResult{}, nil
		}),
		Tools: &nativeTestTools{},
		Repo:  &nativeMemory{},
	})
	if _, err := rtNoJobs.executeJobTool(ctx, domain.ModelToolCall{Name: jobListTool.Name, Arguments: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("expected unavailable jobs error")
	}

	jobs := NewNativeJobs()
	defer jobs.CloseAll()
	var mu sync.Mutex
	var published [][]domain.Job
	var notices []string
	jobs.RegisterOwner("s1", JobsOwnerHooks{
		Publish: func(list []domain.Job) {
			mu.Lock()
			published = append(published, list)
			mu.Unlock()
		},
		Deliver: func(text string, done func()) {
			mu.Lock()
			notices = append(notices, text)
			mu.Unlock()
			if done != nil {
				done()
			}
		},
	})

	rt := NewNativeRuntime(NativeRuntimeConfig{
		SessionID:    "s1",
		Conversation: domain.Conversation{ID: "s1"},
		Model: nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
			return domain.ModelResult{}, nil
		}),
		Tools: &nativeTestTools{},
		Repo:  &nativeMemory{},
		Jobs:  jobs,
	})

	if out, err := rt.executeJobTool(ctx, domain.ModelToolCall{Name: jobListTool.Name, Arguments: json.RawMessage(`{}`)}); err != nil || out != "(no background jobs)" {
		t.Fatalf("empty job_list = %q, %v", out, err)
	}
	if _, err := rt.executeJobTool(ctx, domain.ModelToolCall{Name: jobListTool.Name, Arguments: json.RawMessage(`{"extra":1}`)}); err == nil {
		t.Fatal("expected bad job_list args error")
	}
	if _, err := rt.executeJobTool(ctx, domain.ModelToolCall{Name: jobOutputTool.Name, Arguments: json.RawMessage(`{"id":" "}`)}); err == nil {
		t.Fatal("expected empty id error on job_output")
	}
	if _, err := rt.executeJobTool(ctx, domain.ModelToolCall{Name: jobOutputTool.Name, Arguments: json.RawMessage(`{"bad":1}`)}); err == nil {
		t.Fatal("expected bad args error on job_output")
	}
	if _, err := rt.executeJobTool(ctx, domain.ModelToolCall{Name: jobKillTool.Name, Arguments: json.RawMessage(`{"id":" "}`)}); err == nil {
		t.Fatal("expected empty id error on job_kill")
	}
	if _, err := rt.executeJobTool(ctx, domain.ModelToolCall{Name: jobKillTool.Name, Arguments: json.RawMessage(`{"bad":1}`)}); err == nil {
		t.Fatal("expected bad args error on job_kill")
	}
	if _, err := rt.executeJobTool(ctx, domain.ModelToolCall{Name: "job_unknown", Arguments: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("expected unknown job tool error")
	}

	block := make(chan struct{})
	j, err := jobs.StartJob(ctx, JobSpec{
		Owner: "s1",
		Kind:  "bash",
		Label: "sleep",
		Run: func(jctx context.Context, sink *JobSink) JobOutcome {
			sink.SetOutputPath("/tmp/out.log")
			sink.Append("line 1\n")
			select {
			case <-block:
				return JobOutcome{Status: domain.JobCompleted}
			case <-jctx.Done():
				code := 130
				return JobOutcome{Status: domain.JobKilled, ExitCode: &code, Detail: "killed"}
			}
		},
	})
	if err != nil {
		t.Fatalf("jobs.StartJob = %v", err)
	}
	if out, err := rt.executeJobTool(ctx, domain.ModelToolCall{Name: jobListTool.Name, Arguments: json.RawMessage(`{}`)}); err != nil || !strings.Contains(out, j.ID) {
		t.Fatalf("job_list = %q, %v", out, err)
	}
	if out, err := rt.executeJobTool(ctx, domain.ModelToolCall{Name: jobOutputTool.Name, Arguments: json.RawMessage(fmt.Sprintf(`{"id":%q,"wait":false,"timeout_ms":50}`, j.ID))}); err != nil || out == "" {
		t.Fatalf("job_output = %q, %v", out, err)
	}
	if out, err := rt.executeJobTool(ctx, domain.ModelToolCall{Name: jobKillTool.Name, Arguments: json.RawMessage(fmt.Sprintf(`{"id":%q,"reason":"done"}`, j.ID))}); err != nil || !strings.Contains(out, "cancellation requested") {
		t.Fatalf("job_kill running = %q, %v", out, err)
	}
	_, _, _ = jobs.Output(ctx, "s1", j.ID, true, time.Second, nil)
	if out, err := rt.executeJobTool(ctx, domain.ModelToolCall{Name: jobKillTool.Name, Arguments: json.RawMessage(fmt.Sprintf(`{"id":%q}`, j.ID))}); err != nil || !strings.Contains(out, "already") {
		t.Fatalf("job_kill terminal = %q, %v", out, err)
	}
	if _, err := jobs.Kill("s1", "missing", "", false); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("Kill missing = %v", err)
	}
	for i := range maxJobsKeptPerOwner + 3 {
		jj, err := jobs.StartJob(ctx, JobSpec{
			Owner: "s1",
			Kind:  "bash",
			Label: fmt.Sprintf("fast-%d", i),
			Run: func(_ context.Context, sink *JobSink) JobOutcome {
				sink.Append("ok\n")
				return JobOutcome{Status: domain.JobCompleted}
			},
		})
		if err != nil {
			t.Fatalf("fast job %d: %v", i, err)
		}
		_, _, _ = jobs.Output(ctx, "s1", jj.ID, true, time.Second, nil)
	}
	if got := len(jobs.List("s1")); got > maxJobsKeptPerOwner {
		t.Fatalf("expected eviction <= %d, got %d", maxJobsKeptPerOwner, got)
	}
	if err := rt.StopTask(ctx, "t1"); err == nil {
		t.Fatal("expected unknown subagent error from StopTask")
	}
	if err := rt.SetModel(ctx, "codex:gpt-5", "high"); !errors.Is(err, app.ErrRestartRequired) {
		t.Fatalf("SetModel restart = %v", err)
	}
	mu.Lock()
	pubCount := len(published)
	_ = notices
	mu.Unlock()
	if pubCount == 0 {
		t.Fatal("expected job publish notifications")
	}
	jobs.CloseOwner("s1")
	close(block)
}

type memModelSettingsRepo struct {
	profiles map[string]NativeModelProfile
	defaults map[string]NativeModelDefault
}

func (r *memModelSettingsRepo) ListProfiles(context.Context) ([]NativeModelProfile, error) {
	out := make([]NativeModelProfile, 0, len(r.profiles))
	for _, p := range r.profiles {
		out = append(out, p)
	}
	return out, nil
}
func (r *memModelSettingsRepo) SaveProfile(_ context.Context, p NativeModelProfile) error {
	r.profiles[p.ID] = p
	return nil
}
func (r *memModelSettingsRepo) DeleteProfile(_ context.Context, id string) error {
	if _, ok := r.profiles[id]; !ok {
		return ErrModelProfileNotFound
	}
	delete(r.profiles, id)
	return nil
}
func (r *memModelSettingsRepo) GetDefault(_ context.Context, project string) (NativeModelDefault, error) {
	return r.defaults[project], nil
}
func (r *memModelSettingsRepo) SetDefault(_ context.Context, d NativeModelDefault) error {
	r.defaults[d.Project] = d
	return nil
}
func (r *memModelSettingsRepo) DeleteDefault(_ context.Context, project string) error {
	delete(r.defaults, project)
	return nil
}

func TestNativeModelSettingsCRUDAndDefaults(t *testing.T) {
	ctx := context.Background()
	repo := &memModelSettingsRepo{
		profiles: map[string]NativeModelProfile{},
		defaults: map[string]NativeModelDefault{},
	}
	s := NewNativeModelSettings(repo, nil, func(_ context.Context, cwd string) string {
		if strings.HasPrefix(cwd, "/repo") {
			return "/repo"
		}
		return ""
	})
	if got := s.NormalizeProject(ctx, ""); got != "" {
		t.Fatalf("NormalizeProject empty = %q", got)
	}
	if got := s.NormalizeProject(ctx, "/repo/sub"); got != "/repo" {
		t.Fatalf("NormalizeProject sub = %q", got)
	}
	if got := s.NormalizeProject(ctx, "/other/dir/"); got != "/other/dir" {
		t.Fatalf("NormalizeProject fallback = %q", got)
	}

	// SaveProfile validation errors & success + sorting.
	if _, err := s.SaveProfile(ctx, NativeModelProfile{ID: "BAD ID", Name: "x", Model: "codex:gpt-5"}); !errors.Is(err, ErrInvalidModelProfile) {
		t.Fatalf("SaveProfile bad id = %v", err)
	}
	if _, err := s.SaveProfile(ctx, NativeModelProfile{ID: "p1", Name: "", Model: "codex:gpt-5"}); !errors.Is(err, ErrInvalidModelProfile) {
		t.Fatalf("SaveProfile empty name = %v", err)
	}
	if _, err := s.SaveProfile(ctx, NativeModelProfile{ID: "p1", Name: "Fast", Model: ""}); !errors.Is(err, ErrInvalidModelProfile) {
		t.Fatalf("SaveProfile empty model = %v", err)
	}
	if _, err := s.SaveProfile(ctx, NativeModelProfile{ID: "p1", Name: "Beta", Model: "codex:gpt-5", Effort: "high", StepLimit: 50}); err != nil {
		t.Fatalf("SaveProfile p1 = %v", err)
	}
	if _, err := s.SaveProfile(ctx, NativeModelProfile{ID: "p2", Name: "Alpha", Model: "codex:gpt-5", Preferred: true}); err != nil {
		t.Fatalf("SaveProfile p2 = %v", err)
	}
	list, err := s.ListProfiles(ctx)
	if err != nil || len(list) != 2 || list[0].ID != "p2" {
		t.Fatalf("ListProfiles = %+v, %v", list, err)
	}
	if p, err := s.ProfileByID(ctx, "p1"); err != nil || p.Name != "Beta" {
		t.Fatalf("ProfileByID = %+v, %v", p, err)
	}
	if _, err := s.ProfileByID(ctx, "missing"); !errors.Is(err, ErrModelProfileNotFound) {
		t.Fatalf("ProfileByID missing = %v", err)
	}
	if err := s.DeleteProfile(ctx, "BAD!"); !errors.Is(err, ErrInvalidModelProfile) {
		t.Fatalf("DeleteProfile invalid = %v", err)
	}
	if err := s.DeleteProfile(ctx, "p1"); err != nil {
		t.Fatalf("DeleteProfile ok = %v", err)
	}

	// SetDefault personal/project/clear/invalid + GetDefault.
	if _, err := s.SetDefault(ctx, "bogus", "", NativeModelDefault{Model: "codex:gpt-5"}); !errors.Is(err, ErrInvalidModelProfile) {
		t.Fatalf("SetDefault bogus scope = %v", err)
	}
	if _, err := s.SetDefault(ctx, "project", "", NativeModelDefault{Model: "codex:gpt-5"}); !errors.Is(err, ErrInvalidModelProfile) {
		t.Fatalf("SetDefault project empty cwd = %v", err)
	}
	if d, err := s.SetDefault(ctx, "personal", "", NativeModelDefault{Model: "codex:gpt-5", Effort: "medium"}); err != nil || d.Model != "codex:gpt-5" {
		t.Fatalf("SetDefault personal = %+v, %v", d, err)
	}
	if d, err := s.SetDefault(ctx, "project", "/repo/sub", NativeModelDefault{Model: "codex:gpt-5", StepLimit: 20}); err != nil || d.Project != "/repo" {
		t.Fatalf("SetDefault project = %+v, %v", d, err)
	}
	if got, err := s.GetDefault(ctx, "/repo"); err != nil || got.StepLimit != 20 {
		t.Fatalf("GetDefault = %+v, %v", got, err)
	}
	if _, err := s.SetDefault(ctx, "project", "/repo", NativeModelDefault{}); err != nil {
		t.Fatalf("SetDefault clear = %v", err)
	}
}

type fakeORStore struct {
	status OpenRouterCredentialStatus
	err    error
}

func (f *fakeORStore) Status(context.Context) OpenRouterCredentialStatus { return f.status }
func (f *fakeORStore) Save(_ context.Context, key string) error {
	if f.err != nil {
		return f.err
	}
	f.status = OpenRouterCredentialStatus{Configured: key != "", Source: "managed", Managed: true}
	return nil
}
func (f *fakeORStore) Clear(context.Context) error {
	if f.err != nil {
		return f.err
	}
	f.status = OpenRouterCredentialStatus{Source: "none"}
	return nil
}
func (f *fakeORStore) Import(context.Context) error {
	if f.err != nil {
		return f.err
	}
	f.status = OpenRouterCredentialStatus{Configured: true, Source: "managed", Managed: true}
	return nil
}

type fakeCodexStore struct {
	ok  bool
	src string
	err error
}

func (f *fakeCodexStore) Status(context.Context) (bool, string) { return f.ok, f.src }
func (f *fakeCodexStore) Logout(context.Context) error {
	if f.err != nil {
		return f.err
	}
	f.ok, f.src = false, "none"
	return nil
}

func TestNativeCredentialsAndRuntimeSettings(t *testing.T) {
	ctx := context.Background()
	// Nil stores.
	nilCreds := NewNativeCredentials(nil, nil, nil)
	if st := nilCreds.Status(ctx); st.OpenRouter.Source != "none" || st.Codex.Source != "none" {
		t.Fatalf("nil Status = %+v", st)
	}
	if _, err := nilCreds.SaveOpenRouter(ctx, "sk-1"); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("nil SaveOpenRouter = %v", err)
	}
	if _, err := nilCreds.ImportOpenRouter(ctx); !errors.Is(err, ErrNoLegacyCredential) {
		t.Fatalf("nil ImportOpenRouter = %v", err)
	}

	changes, logouts := 0, 0
	orStore := &fakeORStore{status: OpenRouterCredentialStatus{Source: "none"}}
	cxStore := &fakeCodexStore{ok: true, src: "managed"}
	creds := NewNativeCredentials(orStore, cxStore, func() { changes++ }).WithOnCodexLogout(func() { logouts++ })
	if st, err := creds.SaveOpenRouter(ctx, "sk-key"); err != nil || !st.OpenRouter.Configured {
		t.Fatalf("SaveOpenRouter = %+v, %v", st, err)
	}
	if st, err := creds.ClearOpenRouter(ctx); err != nil || st.OpenRouter.Configured {
		t.Fatalf("ClearOpenRouter = %+v, %v", st, err)
	}
	if st, err := creds.ImportOpenRouter(ctx); err != nil || !st.OpenRouter.Configured {
		t.Fatalf("ImportOpenRouter = %+v, %v", st, err)
	}
	if st, err := creds.DisconnectCodex(ctx); err != nil || st.Codex.Configured || logouts != 1 || changes != 4 {
		t.Fatalf("DisconnectCodex = %+v, %v (logouts=%d changes=%d)", st, err, logouts, changes)
	}

	// NativeRuntimeSettings.
	rtRepo := &memRuntimeSettingsRepo{}
	rs := NewNativeRuntimeSettings(rtRepo)
	if n, err := rs.TurnStepLimit(ctx); err != nil || n != nativeDefaultTurnStepLimit {
		t.Fatalf("default TurnStepLimit = %d, %v", n, err)
	}
	if err := rs.SetTurnStepLimit(ctx, 0); !errors.Is(err, ErrNativeTurnStepLimit) {
		t.Fatalf("SetTurnStepLimit 0 = %v", err)
	}
	if err := rs.SetTurnStepLimit(ctx, 250); err != nil {
		t.Fatalf("SetTurnStepLimit 250 = %v", err)
	}
	if n, err := rs.TurnStepLimit(ctx); err != nil || n != 250 {
		t.Fatalf("TurnStepLimit 250 = %d, %v", n, err)
	}
	if err := rs.SetPersistentShell(ctx, true); err != nil {
		t.Fatalf("SetPersistentShell = %v", err)
	}
	if on, err := rs.PersistentShell(ctx); err != nil || !on {
		t.Fatalf("PersistentShell = %v, %v", on, err)
	}
	if n, err := rs.RetryMaxAttempts(ctx); err != nil || n != nativeDefaultRetryMaxAttempts {
		t.Fatalf("default RetryMaxAttempts = %d, %v", n, err)
	}
	if err := rs.SetRetryMaxAttempts(ctx, 99); !errors.Is(err, ErrNativeRetryMaxAttempts) {
		t.Fatalf("SetRetryMaxAttempts 99 = %v", err)
	}
	if err := rs.SetRetryMaxAttempts(ctx, 4); err != nil {
		t.Fatalf("SetRetryMaxAttempts 4 = %v", err)
	}
	if n, err := rs.RetryMaxAttempts(ctx); err != nil || n != 4 {
		t.Fatalf("RetryMaxAttempts 4 = %d, %v", n, err)
	}
}

type memRuntimeSettingsRepo struct {
	stepLimit int
	shell     bool
	retries   int
	goalTurns int
}

func (r *memRuntimeSettingsRepo) LoadTurnStepLimit(context.Context) (int, error) {
	return r.stepLimit, nil
}
func (r *memRuntimeSettingsRepo) SaveTurnStepLimit(_ context.Context, n int) error {
	r.stepLimit = n
	return nil
}
func (r *memRuntimeSettingsRepo) LoadPersistentShell(context.Context) (bool, error) {
	return r.shell, nil
}
func (r *memRuntimeSettingsRepo) SavePersistentShell(_ context.Context, on bool) error {
	r.shell = on
	return nil
}
func (r *memRuntimeSettingsRepo) LoadRetryMaxAttempts(context.Context) (int, error) {
	return r.retries, nil
}
func (r *memRuntimeSettingsRepo) SaveRetryMaxAttempts(_ context.Context, n int) error {
	r.retries = n
	return nil
}
func (r *memRuntimeSettingsRepo) LoadGoalMaxAutoTurns(context.Context) (int, error) {
	return r.goalTurns, nil
}
func (r *memRuntimeSettingsRepo) SaveGoalMaxAutoTurns(_ context.Context, n int) error {
	r.goalTurns = n
	return nil
}

func TestNativeMCPValidationAndPermissionResources(t *testing.T) {
	// validateMCPConnection branches.
	for _, cfg := range []domain.MCPConnection{
		{Name: "BAD NAME", Command: "mcp"},
		{Name: "srv"},
		{Name: "srv", Command: "mcp", URL: "https://example.com"},
		{Name: "srv", Command: " mcp "},
		{Name: "srv", Command: "mcp", HeaderEnv: map[string]string{"Authorization": "TOK"}},
		{Name: "srv", URL: "ftp://example.com"},
		{Name: "srv", URL: "https://user:pass@example.com"},
		{Name: "srv", URL: "https://example.com", Args: []string{"a"}},
		{Name: "srv", Command: "mcp", Env: map[string]string{"bad-key": "VAL"}},
		{Name: "srv", URL: "https://example.com", HeaderEnv: map[string]string{"X-Tok": "TOK", "x-tok": "TOK2"}},
	} {
		if err := validateMCPConnection(cfg); !errors.Is(err, ErrNativeMCP) {
			t.Errorf("validateMCPConnection(%+v) = %v, want ErrNativeMCP", cfg, err)
		}
	}
	if err := validateMCPConnection(domain.MCPConnection{
		Name: "valid_srv", URL: "https://example.com/mcp", HeaderEnv: map[string]string{"Authorization": "API_TOKEN"},
	}); err != nil {
		t.Fatalf("valid remote MCP = %v", err)
	}

	// NativePermissionRules resources & patchResources & validateNativePermissionRule.
	pr := &NativePermissionRules{}
	if got := pr.resources("/repo", "/repo", domain.ModelToolCall{Name: "bash", Arguments: json.RawMessage(`{"command":"go test"}`)}); len(got) != 1 || got[0] != "go test" {
		t.Fatalf("bash resources = %v", got)
	}
	if got := pr.resources("/repo", "/repo", domain.ModelToolCall{Name: "grep", Arguments: json.RawMessage(`{"pattern":"TODO"}`)}); len(got) != 1 || got[0] != "TODO" {
		t.Fatalf("grep resources = %v", got)
	}
	if got := pr.resources("/repo", "/repo", domain.ModelToolCall{Name: "lsp", Arguments: json.RawMessage(`{"file_path":"main.go"}`)}); len(got) == 0 {
		t.Fatalf("lsp resources = %v", got)
	}
	patch := "*** Update File: a.go\n*** Add File: sub/b.go\n*** Move to: sub/c.go\n*** Delete File: d.go\n"
	patchArgs, _ := json.Marshal(map[string]string{"input": patch})
	if got := pr.resources("/repo", "/repo", domain.ModelToolCall{Name: "apply_patch", Arguments: patchArgs}); len(got) < 4 {
		t.Fatalf("apply_patch resources = %v", got)
	}
	if got := pr.patchResources("/repo", "/repo", "no markers"); len(got) != 1 || got[0] != "no markers" {
		t.Fatalf("empty patch resources = %v", got)
	}
	if got := pr.resources("/repo", "/repo", domain.ModelToolCall{Name: "read", Arguments: json.RawMessage(`not-json`)}); len(got) != 1 {
		t.Fatalf("bad json resources = %v", got)
	}
	if got := pr.resources("/repo", "/repo", domain.ModelToolCall{Name: "custom_tool", Arguments: json.RawMessage(`{"a":1}`)}); len(got) != 1 {
		t.Fatalf("default resources = %v", got)
	}

	for _, rule := range []domain.NativePermissionRule{
		{Tool: "", Resource: "x", Effect: domain.NativePermissionAllow},
		{Tool: "bad tool", Resource: "x", Effect: domain.NativePermissionAllow},
		{Tool: "read", Resource: " ", Effect: domain.NativePermissionAllow},
		{Tool: "read", Resource: "a.go", Effect: "bogus"},
		{Tool: "bash", Resource: "*", Effect: domain.NativePermissionAllow},
	} {
		if err := validateNativePermissionRule(rule); !errors.Is(err, ErrNativePermissionRule) {
			t.Errorf("validateNativePermissionRule(%+v) = %v, want ErrNativePermissionRule", rule, err)
		}
	}
}

type fakeScheduleSvc struct {
	tasks map[string]app.ScheduledTask
}

func (s *fakeScheduleSvc) List(context.Context) ([]app.ScheduledTask, error) {
	out := make([]app.ScheduledTask, 0, len(s.tasks))
	for _, t := range s.tasks {
		out = append(out, t)
	}
	return out, nil
}
func (s *fakeScheduleSvc) Get(_ context.Context, id string) (app.ScheduledTask, error) {
	t, ok := s.tasks[id]
	if !ok {
		return app.ScheduledTask{}, app.ErrScheduledTaskMissing
	}
	return t, nil
}
func (s *fakeScheduleSvc) SaveExpected(_ context.Context, id string, expected *int64, in app.ScheduledTaskInput) (app.ScheduledTask, error) {
	if id == "" {
		id = "task-new"
	}
	cur, ok := s.tasks[id]
	if expected != nil && ok && cur.Revision != *expected {
		return app.ScheduledTask{}, app.ErrScheduledTaskChanged
	}
	t := app.ScheduledTask{ID: id, Revision: cur.Revision + 1, ScheduledTaskInput: in}
	s.tasks[id] = t
	return t, nil
}
func (s *fakeScheduleSvc) DeleteExpected(_ context.Context, id string, expected *int64) error {
	cur, ok := s.tasks[id]
	if !ok {
		return app.ErrScheduledTaskMissing
	}
	if expected != nil && cur.Revision != *expected {
		return app.ErrScheduledTaskChanged
	}
	delete(s.tasks, id)
	return nil
}

func TestWorkflowHelpersTeamBoardsAndScheduleTools(t *testing.T) {
	ctx := context.Background()

	// formatWorkflowScalar, resolveWorkflowPath, resolveWorkflowString, resolveWorkflowValue, truncateUTF8.
	for _, tc := range []struct {
		v    any
		want string
	}{
		{nil, ""},
		{"abc", "abc"},
		{float64(3.5), "3.5"},
		{42, "42"},
		{true, "true"},
		{map[string]any{"a": 1}, `{"a":1}`},
	} {
		if got := formatWorkflowScalar(tc.v); got != tc.want {
			t.Errorf("formatWorkflowScalar(%v) = %q, want %q", tc.v, got, tc.want)
		}
	}
	scope := map[string]any{
		"items": []any{map[string]any{"name": "alpha"}, "beta"},
		"count": 2,
	}
	if v, err := resolveWorkflowValue("${items[0].name}", scope); err != nil || v != "alpha" {
		t.Fatalf("resolveWorkflowValue exact = %v, %v", v, err)
	}
	if v, err := resolveWorkflowValue("n=${count} first=${items[0].name}", scope); err != nil || v != "n=2 first=alpha" {
		t.Fatalf("resolveWorkflowValue string = %v, %v", v, err)
	}
	if v, err := resolveWorkflowValue(map[string]any{"k": []any{"${items[1]}", 7}}, scope); err != nil || v == nil {
		t.Fatalf("resolveWorkflowValue nested = %v, %v", v, err)
	}
	if _, err := resolveWorkflowPath("items[99]", scope); err == nil {
		t.Fatal("expected out of range error")
	}
	if _, err := resolveWorkflowPath("items[abc]", scope); err == nil {
		t.Fatal("expected invalid index error")
	}
	if _, err := resolveWorkflowPath("count.sub", scope); err == nil {
		t.Fatal("expected cannot access error")
	}
	if _, err := resolveWorkflowPath("missing", scope); err == nil {
		t.Fatal("expected missing key error")
	}
	if _, err := resolveWorkflowString("bad ${missing}", scope); err == nil {
		t.Fatal("expected resolveWorkflowString error")
	}
	if got := truncateUTF8("hello 🌍", 8); got != "hello " {
		t.Fatalf("truncateUTF8 = %q", got)
	}
	// Workflow guard on subagent & unconfigured workflow agents.
	subRT := NewNativeRuntime(NativeRuntimeConfig{
		SessionID:    "child",
		Conversation: domain.Conversation{ID: "child", Parent: "root", Depth: 1},
		Model: nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
			return domain.ModelResult{}, nil
		}),
		Tools: &nativeTestTools{},
		Repo:  &nativeMemory{},
	})
	if _, err := subRT.executeWorkflowTool(ctx, "t1", 1, domain.ModelToolCall{Name: "workflow"}, false); err == nil {
		t.Fatal("expected subagent workflow rejection")
	}
	rootNoWF := NewNativeRuntime(NativeRuntimeConfig{
		SessionID:    "root",
		Conversation: domain.Conversation{ID: "root"},
		Model: nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
			return domain.ModelResult{}, nil
		}),
		Tools: &nativeTestTools{},
		Repo:  &nativeMemory{},
	})
	if _, err := rootNoWF.executeWorkflowTool(ctx, "t1", 1, domain.ModelToolCall{Name: "workflow"}, false); err == nil {
		t.Fatal("expected unconfigured workflow rejection")
	}

	// Schedule tools: subagent rejection, nil service rejection, list/view/create/update/delete.
	if _, err := subRT.executeScheduleTool(ctx, domain.ModelToolCall{Name: scheduleListTool.Name, Arguments: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("expected subagent schedule rejection")
	}
	if _, err := rootNoWF.executeScheduleTool(ctx, domain.ModelToolCall{Name: scheduleListTool.Name, Arguments: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("expected nil schedule service rejection")
	}
	schedSvc := &fakeScheduleSvc{tasks: map[string]app.ScheduledTask{
		"t1": {
			ID: "t1", Revision: 1, NextAt: time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC),
			Loop:               &app.ScheduledLoop{Path: "/repo/.agents/loops/a.md"},
			ScheduledTaskInput: app.ScheduledTaskInput{Name: "One", Prompt: "p1", Enabled: true, Schedule: domain.TaskSchedule{Kind: "cron", Cron: "0 9 * * *"}},
		},
		"t2": {
			ID: "t2", Revision: 1,
			ScheduledTaskInput: app.ScheduledTaskInput{Name: "Two", Prompt: "p2", Enabled: false, Schedule: domain.TaskSchedule{Kind: "cron", Cron: "0 10 * * *"}},
		},
	}}
	schedRT := NewNativeRuntime(NativeRuntimeConfig{
		SessionID:    "root",
		Conversation: domain.Conversation{ID: "root"},
		Model: nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
			return domain.ModelResult{}, nil
		}),
		Tools:     &nativeTestTools{},
		Repo:      &nativeMemory{},
		Schedules: schedSvc,
	})
	if out, err := schedRT.executeScheduleTool(ctx, domain.ModelToolCall{Name: scheduleListTool.Name, Arguments: json.RawMessage(`{"active":true,"limit":200,"offset":0}`)}); err != nil || !strings.Contains(out, `"t1"`) {
		t.Fatalf("schedule_list = %q, %v", out, err)
	}
	if out, err := schedRT.executeScheduleTool(ctx, domain.ModelToolCall{Name: scheduleViewTool.Name, Arguments: json.RawMessage(`{"id":"t1"}`)}); err != nil || !strings.Contains(out, `"One"`) {
		t.Fatalf("schedule_view = %q, %v", out, err)
	}
	if _, err := schedRT.executeScheduleTool(ctx, domain.ModelToolCall{Name: scheduleViewTool.Name, Arguments: json.RawMessage(`{"id":"missing"}`)}); err == nil {
		t.Fatal("expected missing task error")
	}
	if _, err := schedRT.executeScheduleTool(ctx, domain.ModelToolCall{
		Name:      scheduleCreateTool.Name,
		Arguments: json.RawMessage(`{"name":"NonHuman","prompt":"run","schedule":{"kind":"cron","cron":"0 8 * * *","timezone":"UTC"}}`),
	}); err == nil {
		t.Fatal("expected non-human turn rejection")
	}
	schedRT.turnDirectHuman = true
	if out, err := schedRT.executeScheduleTool(ctx, domain.ModelToolCall{
		Name:      scheduleCreateTool.Name,
		Arguments: json.RawMessage(`{"name":"Three","prompt":"run","schedule":{"kind":"cron","cron":"0 8 * * *","timezone":"UTC"}}`),
	}); err != nil || !strings.Contains(out, "task-new") {
		t.Fatalf("schedule_create = %q, %v", out, err)
	}
	if out, err := schedRT.executeScheduleTool(ctx, domain.ModelToolCall{
		Name:      scheduleEditTool.Name,
		Arguments: json.RawMessage(`{"id":"task-new","action":"update","expectedRevision":1,"name":"Three Updated"}`),
	}); err != nil || !strings.Contains(out, "Three Updated") {
		t.Fatalf("schedule_edit update = %q, %v", out, err)
	}
	if out, err := schedRT.executeScheduleTool(ctx, domain.ModelToolCall{
		Name:      scheduleEditTool.Name,
		Arguments: json.RawMessage(`{"id":"task-new","action":"pause","expectedRevision":2}`),
	}); err != nil || !strings.Contains(out, "task-new") {
		t.Fatalf("schedule_edit pause = %q, %v", out, err)
	}
	if out, err := schedRT.executeScheduleTool(ctx, domain.ModelToolCall{
		Name:      scheduleEditTool.Name,
		Arguments: json.RawMessage(`{"id":"task-new","action":"delete","expectedRevision":3}`),
	}); err != nil || !strings.Contains(out, "deleted") {
		t.Fatalf("schedule_edit delete = %q, %v", out, err)
	}
	if _, err := schedRT.executeScheduleTool(ctx, domain.ModelToolCall{Name: "schedule_unknown", Arguments: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("expected unknown schedule tool error")
	}

	// TeamBoards extra filters & error branches (List, Get, Board, Update assign).
	repo := newMemRepo()
	_ = repo.Save(ctx, domain.SessionSnapshot{ID: "root", Agent: domain.AgentNative, Cwd: "/repo"})
	_ = repo.Save(ctx, domain.SessionSnapshot{ID: "child", ParentID: "root", Agent: domain.AgentNative, Cwd: "/repo"})
	boards := NewTeamBoards(newMemTeamRepo(), repo, newFakeBus(), func() time.Time { return time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC) })

	task1, err := boards.Create(ctx, "root", TeamCreateInput{Subject: "Task 1", Description: "desc"})
	if err != nil {
		t.Fatalf("Team Create = %v", err)
	}
	if _, err := boards.List(ctx, "root", TeamListFilter{Owner: "me", Unowned: true}); !errors.Is(err, ErrTeamInvalid) {
		t.Fatalf("List owner+unowned = %v", err)
	}
	if _, err := boards.List(ctx, "root", TeamListFilter{Status: domain.TeamTaskDeleted}); !errors.Is(err, ErrTeamInvalid) {
		t.Fatalf("List deleted status = %v", err)
	}
	if list, err := boards.List(ctx, "root", TeamListFilter{Unowned: true, Status: domain.TeamTaskPending}); err != nil || len(list) != 1 {
		t.Fatalf("List unowned = %+v, %v", list, err)
	}
	if _, err := boards.Get(ctx, "root", "bad-id"); !errors.Is(err, ErrTeamInvalid) {
		t.Fatalf("Get bad id = %v", err)
	}
	if _, err := boards.Get(ctx, "root", "task-999"); !errors.Is(err, ErrTeamTaskNotFound) {
		t.Fatalf("Get missing = %v", err)
	}
	if got, err := boards.Get(ctx, "root", task1.ID); err != nil || got.ID != task1.ID {
		t.Fatalf("Get ok = %+v, %v", got, err)
	}
	if b, err := boards.Board(ctx, "child"); err != nil || b.RootID != "root" || len(b.Tasks) != 1 {
		t.Fatalf("Board from child = %+v, %v", b, err)
	}
	childOwner := "child"
	if _, err := boards.Update(ctx, "child", TeamUpdateInput{ID: task1.ID, ExpectedRevision: 1, Action: "assign", Owner: &childOwner}); !errors.Is(err, ErrTeamUnauthorized) {
		t.Fatalf("child assign = %v", err)
	}
	if _, err := boards.Update(ctx, "root", TeamUpdateInput{ID: task1.ID, ExpectedRevision: 1, Action: "assign", Owner: &childOwner}); err != nil {
		t.Fatalf("root assign = %v", err)
	}
	if list, err := boards.List(ctx, "child", TeamListFilter{Owner: "me"}); err != nil || len(list) != 1 {
		t.Fatalf("List owner=me = %+v, %v", list, err)
	}
	if list, err := boards.List(ctx, "child", TeamListFilter{Owner: "lead"}); err != nil || len(list) != 0 {
		t.Fatalf("List owner=lead = %+v, %v", list, err)
	}
}

func TestNativeCoreJobsDeliverTeamActionsAndMCPCRUD(t *testing.T) {
	ctx := context.Background()

	// 1. NativeJobs uncollected completion triggers Deliver with inline preview and overflow notice + TrackBackground.
	jobs := NewNativeJobs()
	defer jobs.CloseAll()
	delivered := make(chan string, 4)
	bgReleased := make(chan struct{}, 4)
	jobs.RegisterOwner("s-deliv", JobsOwnerHooks{
		TrackBackground: func() func() { return func() { bgReleased <- struct{}{} } },
		Deliver: func(text string, done func()) {
			delivered <- text
			if done != nil {
				done()
			}
		},
	})
	// Small output notice.
	if _, err := jobs.StartJob(ctx, JobSpec{
		Owner: "s-deliv", Kind: "bash", Label: "small",
		Run: func(_ context.Context, sink *JobSink) JobOutcome {
			sink.Append("hello")
			code := 0
			return JobOutcome{Status: domain.JobCompleted, ExitCode: &code}
		},
	}); err != nil {
		t.Fatal(err)
	}
	// Large output notice (> maxJobInlineNotice) with outputPath + without outputPath + buffer drop.
	if _, err := jobs.StartJob(ctx, JobSpec{
		Owner: "s-deliv", Kind: "bash", Label: "large-path",
		Run: func(_ context.Context, sink *JobSink) JobOutcome {
			sink.SetOutputPath("/tmp/big.log")
			sink.Append(strings.Repeat("x", maxJobRingBytes+50))
			return JobOutcome{Status: domain.JobCompleted}
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := jobs.StartJob(ctx, JobSpec{
		Owner: "s-deliv", Kind: "bash", Label: "large-nopath",
		Run: func(_ context.Context, sink *JobSink) JobOutcome {
			sink.Append(strings.Repeat("y", maxJobInlineNotice+20))
			return JobOutcome{Status: domain.JobCompleted}
		},
	}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		select {
		case msg := <-delivered:
			if msg == "" {
				t.Fatal("empty delivery")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for job delivery")
		}
		<-bgReleased
	}

	// 2. TeamBoards full action matrix: claim, release, edit, assign/unassign, complete, reopen, delete, errors.
	sRepo := newMemRepo()
	_ = sRepo.Save(ctx, domain.SessionSnapshot{ID: "root", Agent: domain.AgentNative, Cwd: "/repo"})
	_ = sRepo.Save(ctx, domain.SessionSnapshot{ID: "child", ParentID: "root", Agent: domain.AgentNative, Cwd: "/repo"})
	_ = sRepo.Save(ctx, domain.SessionSnapshot{ID: "child2", ParentID: "root", Agent: domain.AgentNative, Cwd: "/repo"})
	boards := NewTeamBoards(newMemTeamRepo(), sRepo, newFakeBus(), func() time.Time { return time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC) })
	t1, err := boards.Create(ctx, "root", TeamCreateInput{Subject: "First", Description: "d1"})
	if err != nil {
		t.Fatal(err)
	}
	t2, err := boards.Create(ctx, "root", TeamCreateInput{Subject: "Second", BlockedBy: []domain.TeamTaskID{t1.ID}})
	if err != nil {
		t.Fatal(err)
	}
	// Claim blocked task fails.
	if _, err := boards.Update(ctx, "child", TeamUpdateInput{ID: t2.ID, ExpectedRevision: 1, Action: "claim"}); !errors.Is(err, ErrTeamTaskBlocked) {
		t.Fatalf("claim blocked = %v", err)
	}
	// Claim t1 by child -> unauthorized edit by child2 -> release -> reassign -> edit all fields -> complete -> assign completed rejected -> reopen -> delete -> update deleted rejected.
	t1, err = boards.Update(ctx, "child", TeamUpdateInput{ID: t1.ID, ExpectedRevision: t1.Revision, Action: "claim"})
	if err != nil {
		t.Fatalf("claim t1 = %v", err)
	}
	if _, err := boards.Update(ctx, "child2", TeamUpdateInput{ID: t1.ID, ExpectedRevision: t1.Revision, Action: "release"}); !errors.Is(err, ErrTeamUnauthorized) {
		t.Fatalf("child2 release = %v", err)
	}
	t1, err = boards.Update(ctx, "child", TeamUpdateInput{ID: t1.ID, ExpectedRevision: t1.Revision, Action: "release"})
	if err != nil {
		t.Fatalf("release t1 = %v", err)
	}
	// Edit requires at least one field.
	if _, err := boards.Update(ctx, "root", TeamUpdateInput{ID: t1.ID, ExpectedRevision: t1.Revision, Action: "edit"}); !errors.Is(err, ErrTeamInvalid) {
		t.Fatalf("empty edit = %v", err)
	}
	newSubj, newDesc := "First Edited", "new desc"
	emptyDeps := []domain.TeamTaskID{}
	scopes := []string{"internal/app"}
	t1, err = boards.Update(ctx, "root", TeamUpdateInput{
		ID: t1.ID, ExpectedRevision: t1.Revision, Action: "edit",
		Subject: &newSubj, Description: &newDesc, BlockedBy: &emptyDeps, WriteScopes: &scopes,
	})
	if err != nil || t1.Subject != "First Edited" {
		t.Fatalf("edit t1 = %+v, %v", t1, err)
	}
	// Assign to lead -> unassign -> assign to child -> complete -> reopen -> delete.
	lead := "lead"
	t1, err = boards.Update(ctx, "root", TeamUpdateInput{ID: t1.ID, ExpectedRevision: t1.Revision, Action: "assign", Owner: &lead})
	if err != nil {
		t.Fatalf("assign lead = %v", err)
	}
	unassign := ""
	t1, err = boards.Update(ctx, "root", TeamUpdateInput{ID: t1.ID, ExpectedRevision: t1.Revision, Action: "assign", Owner: &unassign})
	if err != nil || t1.Status != domain.TeamTaskPending {
		t.Fatalf("unassign = %+v, %v", t1, err)
	}
	t1, err = boards.Update(ctx, "child", TeamUpdateInput{ID: t1.ID, ExpectedRevision: t1.Revision, Action: "claim"})
	if err != nil {
		t.Fatal(err)
	}
	t1, err = boards.Update(ctx, "child", TeamUpdateInput{ID: t1.ID, ExpectedRevision: t1.Revision, Action: "complete"})
	if err != nil {
		t.Fatalf("complete = %v", err)
	}
	if _, err := boards.Update(ctx, "root", TeamUpdateInput{ID: t1.ID, ExpectedRevision: t1.Revision, Action: "assign", Owner: &unassign}); !errors.Is(err, ErrTeamInvalid) {
		t.Fatalf("unassign completed = %v", err)
	}
	if _, err := boards.Update(ctx, "root", TeamUpdateInput{ID: t1.ID, ExpectedRevision: t1.Revision, Action: "assign", Owner: &lead}); !errors.Is(err, ErrTeamInvalid) {
		t.Fatalf("assign completed = %v", err)
	}
	t1, err = boards.Update(ctx, "root", TeamUpdateInput{ID: t1.ID, ExpectedRevision: t1.Revision, Action: "reopen"})
	if err != nil {
		t.Fatalf("reopen = %v", err)
	}
	t1, err = boards.Update(ctx, "root", TeamUpdateInput{ID: t1.ID, ExpectedRevision: t1.Revision, Action: "delete"})
	if err != nil {
		t.Fatalf("delete = %v", err)
	}
	if _, err := boards.Update(ctx, "root", TeamUpdateInput{ID: t1.ID, ExpectedRevision: t1.Revision, Action: "claim"}); !errors.Is(err, ErrTeamInvalid) {
		t.Fatalf("claim deleted = %v", err)
	}
	if _, err := boards.Update(ctx, "root", TeamUpdateInput{ID: t2.ID, ExpectedRevision: 1, Action: "bogus"}); !errors.Is(err, ErrTeamInvalid) {
		t.Fatalf("bogus action = %v", err)
	}

	// 3. NativeMCPSettings Save / List / Delete.
	mcpRepo := &memMCPRepo{}
	mcpSvc := NewNativeMCPSettings(mcpRepo, sRepo, func(context.Context, string) (string, error) { return "/repo", nil }, nil)
	if err := mcpSvc.Save(ctx, "root", "personal", NativeMCPEntry{MCPConnection: domain.MCPConnection{Name: "srv1", Command: "mcp-bin"}, Enabled: true}); err != nil {
		t.Fatalf("MCP Save personal = %v", err)
	}
	if err := mcpSvc.Save(ctx, "root", "project", NativeMCPEntry{MCPConnection: domain.MCPConnection{Name: "srv2", URL: "https://example.com/mcp"}, Enabled: true}); err != nil {
		t.Fatalf("MCP Save project = %v", err)
	}
	if err := mcpSvc.Delete(ctx, "root", "personal", "BAD!"); !errors.Is(err, ErrNativeMCP) {
		t.Fatalf("MCP Delete bad name = %v", err)
	}
	if err := mcpSvc.Delete(ctx, "root", "personal", "srv1"); err != nil {
		t.Fatalf("MCP Delete ok = %v", err)
	}
	if err := mcpSvc.Delete(ctx, "", "project", "srv2"); !errors.Is(err, ErrNativeMCP) {
		t.Fatalf("MCP Delete project no session = %v", err)
	}
}

type memMCPRepo struct {
	entries map[string]map[string]NativeMCPEntry
}

func (r *memMCPRepo) ListNativeMCP(_ context.Context, project string) ([]NativeMCPEntry, error) {
	var out []NativeMCPEntry
	for _, e := range r.entries[project] {
		out = append(out, e)
	}
	return out, nil
}
func (r *memMCPRepo) SaveNativeMCP(_ context.Context, project string, e NativeMCPEntry) error {
	if r.entries == nil {
		r.entries = map[string]map[string]NativeMCPEntry{}
	}
	if r.entries[project] == nil {
		r.entries[project] = map[string]NativeMCPEntry{}
	}
	r.entries[project][e.Name] = e
	return nil
}
func (r *memMCPRepo) DeleteNativeMCP(_ context.Context, project, name string) error {
	delete(r.entries[project], name)
	return nil
}

type memHistoryForHandoff struct {
	events map[domain.SessionID][]domain.Event
}

func (h memHistoryForHandoff) History(id domain.SessionID, _ domain.Seq) []domain.Event {
	return h.events[id]
}
func (h memHistoryForHandoff) LastSeq(domain.SessionID) domain.Seq { return 1 }
func (h memHistoryForHandoff) Requests(domain.SessionID) []domain.Event {
	return nil
}

func TestNativeCoreGoalRepeatHandoffOfficeAndWorkflowErrors(t *testing.T) {
	ctx := context.Background()

	// 1. executeGoalTool full matrix: subagent rejection, get_goal, create_goal, update_goal (edit/pause/resume/clear/errors).
	subRT := NewNativeRuntime(NativeRuntimeConfig{
		SessionID:    "child",
		Conversation: domain.Conversation{ID: "child", Parent: "root", Depth: 1},
		Model: nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
			return domain.ModelResult{}, nil
		}),
		Tools: &nativeTestTools{},
		Repo:  &nativeMemory{},
	})
	if _, err := subRT.executeGoalTool(ctx, domain.ModelToolCall{Name: getGoalTool.Name, Arguments: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("expected subagent goal rejection")
	}

	rt := NewNativeRuntime(NativeRuntimeConfig{
		SessionID:    "root",
		Conversation: domain.Conversation{ID: "root"},
		Model: nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
			return domain.ModelResult{}, nil
		}),
		Tools: &nativeTestTools{},
		Repo:  &nativeMemory{},
	})
	if _, err := rt.executeGoalTool(ctx, domain.ModelToolCall{Name: getGoalTool.Name, Arguments: json.RawMessage(`{"bad":1}`)}); err == nil {
		t.Fatal("expected bad args on get_goal")
	}
	if _, err := rt.executeGoalTool(ctx, domain.ModelToolCall{Name: createGoalTool.Name, Arguments: json.RawMessage(`{"objective":"ship"}`)}); err == nil {
		t.Fatal("expected direct human turn rejection on create_goal")
	}
	if _, err := rt.executeGoalTool(ctx, domain.ModelToolCall{Name: updateGoalTool.Name, Arguments: json.RawMessage(`{"action":"pause"}`)}); err == nil {
		t.Fatal("expected direct human turn rejection on update_goal")
	}
	rt.turnDirectHuman = true
	if _, err := rt.executeGoalTool(ctx, domain.ModelToolCall{Name: updateGoalTool.Name, Arguments: json.RawMessage(`{"action":"pause"}`)}); err == nil {
		t.Fatal("expected no active goal error")
	}
	if _, err := rt.executeGoalTool(ctx, domain.ModelToolCall{Name: createGoalTool.Name, Arguments: json.RawMessage(`{"objective":"ship","tokenBudget":-1}`)}); err == nil {
		t.Fatal("expected negative budget error")
	}
	if _, err := rt.executeGoalTool(ctx, domain.ModelToolCall{Name: createGoalTool.Name, Arguments: json.RawMessage(`{"objective":"ship","tokenBudget":1000}`)}); err != nil {
		t.Fatalf("create_goal ok = %v", err)
	}
	if _, err := rt.executeGoalTool(ctx, domain.ModelToolCall{Name: createGoalTool.Name, Arguments: json.RawMessage(`{"objective":"dup"}`)}); err == nil {
		t.Fatal("expected duplicate goal error")
	}
	if _, err := rt.executeGoalTool(ctx, domain.ModelToolCall{Name: updateGoalTool.Name, Arguments: json.RawMessage(`{"action":"edit"}`)}); err == nil {
		t.Fatal("expected edit requires field error")
	}
	if _, err := rt.executeGoalTool(ctx, domain.ModelToolCall{Name: updateGoalTool.Name, Arguments: json.RawMessage(`{"action":"edit","tokenBudget":-5}`)}); err == nil {
		t.Fatal("expected edit negative budget error")
	}
	if _, err := rt.executeGoalTool(ctx, domain.ModelToolCall{Name: updateGoalTool.Name, Arguments: json.RawMessage(`{"action":"edit","objective":"ship v2","tokenBudget":2000}`)}); err != nil {
		t.Fatalf("update_goal edit = %v", err)
	}
	if _, err := rt.executeGoalTool(ctx, domain.ModelToolCall{Name: updateGoalTool.Name, Arguments: json.RawMessage(`{"action":"pause"}`)}); err != nil {
		t.Fatalf("update_goal pause = %v", err)
	}
	if _, err := rt.executeGoalTool(ctx, domain.ModelToolCall{Name: updateGoalTool.Name, Arguments: json.RawMessage(`{"action":"pause"}`)}); err == nil {
		t.Fatal("expected already paused error")
	}
	if _, err := rt.executeGoalTool(ctx, domain.ModelToolCall{Name: updateGoalTool.Name, Arguments: json.RawMessage(`{"action":"resume"}`)}); err != nil {
		t.Fatalf("update_goal resume = %v", err)
	}
	if _, err := rt.executeGoalTool(ctx, domain.ModelToolCall{Name: updateGoalTool.Name, Arguments: json.RawMessage(`{"action":"bogus"}`)}); err == nil {
		t.Fatal("expected bogus action error")
	}
	if _, err := rt.executeGoalTool(ctx, domain.ModelToolCall{Name: updateGoalTool.Name, Arguments: json.RawMessage(`{"action":"clear"}`)}); err != nil {
		t.Fatalf("update_goal clear = %v", err)
	}
	if _, err := rt.executeGoalTool(ctx, domain.ModelToolCall{Name: "unknown_goal", Arguments: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("expected unknown goal tool error")
	}

	// 2. repeatGuard Observe long preview + writeCanonicalJSON all value types.
	var rg repeatGuard
	longArg := fmt.Sprintf(`{"arr":[true,false,null,42,"%s"]}`, strings.Repeat("z", maxRepeatArgsPreview+50))
	for i := range 5 {
		msg := rg.Observe(domain.ModelToolCall{Name: "read", Arguments: json.RawMessage(longArg)}, nil)
		if i == 4 && !strings.Contains(msg, "more chars") {
			t.Fatalf("expected truncated repeat reminder at streak 5, got %q", msg)
		}
	}
	if got := canonicalToolArgs([]byte("not-json")); got != "not-json" {
		t.Fatalf("canonicalToolArgs bad json = %q", got)
	}

	// 3. NativeJobs error guards.
	jobs := NewNativeJobs()
	jobs.RegisterOwner("", JobsOwnerHooks{})
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := jobs.StartJob(cctx, JobSpec{Owner: "s1", Kind: "bash", Label: "x", Run: func(context.Context, *JobSink) JobOutcome { return JobOutcome{} }}); err == nil {
		t.Fatal("expected canceled ctx error")
	}
	if _, err := jobs.StartJob(ctx, JobSpec{}); err == nil {
		t.Fatal("expected invalid spec error")
	}
	if _, err := jobs.StartJob(ctx, JobSpec{Owner: "unregistered", Kind: "bash", Label: "x", Run: func(context.Context, *JobSink) JobOutcome { return JobOutcome{} }}); err == nil {
		t.Fatal("expected unregistered owner error")
	}
	if _, _, err := jobs.Output(ctx, "s1", "missing", false, time.Millisecond, nil); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("Output missing = %v", err)
	}

	// 4. NativeHandoffs.transferOffice with real @office(...) marker + copyOffice error path.
	officeMarker := "@office(0123456789abcdef0123456789abcdef.docx,cmVwb3J0LmRvY3g=)"
	mgr := app.NewManager(app.ManagerConfig{
		Repo: newMemRepo(),
		Bus:  newFakeBus(),
		History: memHistoryForHandoff{events: map[domain.SessionID][]domain.Event{
			"from-s": {
				{Seq: 1, SessionID: "from-s", Type: domain.EventItemUpdated, Item: &domain.Item{
					ID: "u1", TurnID: "turn-1", Kind: domain.ItemUserMessage,
					Text: "See " + officeMarker,
				}},
				{Seq: 2, SessionID: "from-s", Type: domain.EventItemUpdated, Item: &domain.Item{
					ID: "a1", TurnID: "turn-1", Kind: domain.ItemAssistantMessage, Text: "done",
				}},
			},
		}},
	})
	t.Cleanup(mgr.Close)
	nh := NewNativeHandoffs(mgr, nil, nil, nil).WithOfficeAttachments("/tmp/office", func(_ context.Context, _, _ domain.SessionID, ids []string) ([]string, error) {
		return ids, nil
	})
	if updated, suffix, err := nh.transferOffice(ctx, "from-s", "to-s", &domain.Item{ID: "a1", TurnID: "turn-1"}, "Check "+officeMarker); err != nil || !strings.Contains(updated, "report.docx") || !strings.Contains(suffix, officeMarker) {
		t.Fatalf("transferOffice = %q %q %v", updated, suffix, err)
	}
	nhEmpty := NewNativeHandoffs(mgr, nil, nil, nil).WithOfficeAttachments("/tmp/office", func(context.Context, domain.SessionID, domain.SessionID, []string) ([]string, error) {
		return nil, nil
	})
	if _, suffix, err := nhEmpty.transferOffice(ctx, "from-s", "to-s", &domain.Item{ID: "a1", TurnID: "turn-1"}, "Check "+officeMarker); err != nil || suffix != "" {
		t.Fatalf("transferOffice empty copy = %q %v", suffix, err)
	}
	nhErr := NewNativeHandoffs(mgr, nil, nil, nil).WithOfficeAttachments("/tmp/office", func(context.Context, domain.SessionID, domain.SessionID, []string) ([]string, error) {
		return nil, errors.New("copy failed")
	})
	if _, _, err := nhErr.transferOffice(ctx, "from-s", "to-s", &domain.Item{ID: "a1", TurnID: "turn-1"}, "Check "+officeMarker); err == nil {
		t.Fatal("expected copyOffice error")
	}

	// 4b. NativeModelSettings ResolveForNewSession with fresh catalog + profile/default fallbacks.
	msRepo := &memModelSettingsRepo{
		profiles: map[string]NativeModelProfile{
			"fast": {ID: "fast", Name: "Fast", Model: "codex:gpt-5", Effort: "high", StepLimit: 30},
		},
		defaults: map[string]NativeModelDefault{
			"":      {Model: "codex:gpt-5", Effort: "medium", StepLimit: 50},
			"/repo": {Project: "/repo", Model: "codex:gpt-5", Effort: "high", StepLimit: 60},
		},
	}
	ms := NewNativeModelSettings(msRepo, stubNativeCatalog{{ID: "codex:gpt-5", Efforts: []string{"medium", "high"}}}, nil)
	if ch, err := ms.ResolveForNewSession(ctx, "/repo", false, app.ResolvedNativeChoice{}, "fast"); err != nil || ch.Model != "codex:gpt-5" || ch.StepLimit != 30 {
		t.Fatalf("ResolveForNewSession profile = %+v, %v", ch, err)
	}
	if ch, err := ms.ResolveForNewSession(ctx, "/repo", false, app.ResolvedNativeChoice{}, ""); err != nil || ch.StepLimit != 60 {
		t.Fatalf("ResolveForNewSession project default = %+v, %v", ch, err)
	}
	if ch, err := ms.ResolveForNewSession(ctx, "", true, app.ResolvedNativeChoice{}, ""); err != nil || ch.StepLimit != 50 {
		t.Fatalf("ResolveForNewSession personal default = %+v, %v", ch, err)
	}
	if ch, err := ms.ResolveForNewSession(ctx, "/repo", false, app.ResolvedNativeChoice{}, "missing"); err != nil || ch.StepLimit != 60 {
		t.Fatalf("ResolveForNewSession missing profile fallback = %+v, %v", ch, err)
	}

	// 5. parseWorkflowSpec validation branches.
	avail := map[string]bool{"read": true}
	for _, raw := range []string{
		`not-json`,
		`{"name":"","steps":[]}`,
		`{"name":"w","steps":[]}`,
		`{"name":"w","steps":[{"id":"","kind":"tool","tool":"read"}]}`,
		`{"name":"w","steps":[{"id":"s1","kind":"tool","tool":"read"},{"id":"s1","kind":"tool","tool":"read"}]}`,
		`{"name":"w","steps":[{"id":"s1","kind":"bogus"}]}`,
		`{"name":"w","steps":[{"id":"s1","kind":"tool","tool":"missing_tool"}]}`,
		`{"name":"w","steps":[{"id":"s1","kind":"agent","prompt":""}]}`,
		`{"name":"w","steps":[{"id":"s1","kind":"tool","tool":"read","depends_on":["missing"]}]}`,
		`{"name":"w","steps":[{"id":"s1","kind":"tool","tool":"read","depends_on":["s2"]},{"id":"s2","kind":"tool","tool":"read","depends_on":["s1"]}]}`,
	} {
		if _, err := parseWorkflowSpec(json.RawMessage(raw), avail); err == nil {
			t.Errorf("parseWorkflowSpec(%s) succeeded, want error", raw)
		}
	}
}

type stubNativeCatalog []app.ModelInfo

func (c stubNativeCatalog) Models(context.Context, domain.AgentKind) ([]app.ModelInfo, error) {
	return c, nil
}

type extraLSPRepo struct {
	servers map[string]map[string]LSPServer
}

func (r *extraLSPRepo) ListNativeLSP(_ context.Context, project string) ([]LSPServer, error) {
	var out []LSPServer
	for _, s := range r.servers[project] {
		out = append(out, s)
	}
	return out, nil
}
func (r *extraLSPRepo) SaveNativeLSP(_ context.Context, project string, s LSPServer) error {
	if r.servers == nil {
		r.servers = map[string]map[string]LSPServer{}
	}
	if r.servers[project] == nil {
		r.servers[project] = map[string]LSPServer{}
	}
	r.servers[project][s.Name] = s
	return nil
}
func (r *extraLSPRepo) DeleteNativeLSP(_ context.Context, project, name string) error {
	delete(r.servers[project], name)
	return nil
}

func TestNativeLSPSettingsCRUDAndEffective(t *testing.T) {
	ctx := context.Background()
	sRepo := newMemRepo()
	_ = sRepo.Save(ctx, domain.SessionSnapshot{ID: "root", Agent: domain.AgentNative, Cwd: "/repo"})
	lsp := NewNativeLSPSettings(&extraLSPRepo{}, sRepo, func(context.Context, string) (string, error) { return "/repo", nil })

	if err := lsp.Save(ctx, "root", "personal", LSPServer{
		Name: "gopls", Command: "gopls", Extensions: map[string]string{".go": "go"}, Enabled: true,
	}); err != nil {
		t.Fatalf("LSP Save personal = %v", err)
	}
	if err := lsp.Save(ctx, "root", "project", LSPServer{
		Name: "ts", Command: "ts-ls", Extensions: map[string]string{".ts": "typescript"}, Enabled: true,
	}); err != nil {
		t.Fatalf("LSP Save project = %v", err)
	}
	// Duplicate extension across two enabled servers fails Effective.
	if err := lsp.Save(ctx, "root", "project", LSPServer{
		Name: "gopls2", Command: "gopls", Extensions: map[string]string{".go": "go"}, Enabled: true,
	}); err != nil {
		t.Fatalf("LSP Save dup ext = %v", err)
	}
	if _, err := lsp.Effective(ctx, "root"); !errors.Is(err, ErrNativeLSP) {
		t.Fatalf("Effective conflict = %v", err)
	}
	// Delete conflicting server -> Effective succeeds.
	if err := lsp.Delete(ctx, "root", "project", "gopls2"); err != nil {
		t.Fatalf("LSP Delete = %v", err)
	}
	if eff, err := lsp.Effective(ctx, "root"); err != nil || len(eff) != 2 {
		t.Fatalf("Effective ok = %+v, %v", eff, err)
	}
	if err := lsp.Save(ctx, "", "project", LSPServer{Name: "x"}); !errors.Is(err, ErrNativeLSP) {
		t.Fatalf("LSP Save project no session = %v", err)
	}
	if err := lsp.Delete(ctx, "root", "personal", "BAD!"); !errors.Is(err, ErrNativeLSP) {
		t.Fatalf("LSP Delete bad name = %v", err)
	}
	// Exceed maxLSPServersPerScope on Save.
	for i := range maxLSPServersPerScope + 2 {
		err := lsp.Save(ctx, "root", "personal", LSPServer{
			Name: fmt.Sprintf("srv%d", i), Command: "bin", Extensions: map[string]string{fmt.Sprintf(".e%d", i): "lang"}, Enabled: false,
		})
		if i == maxLSPServersPerScope+1 && !errors.Is(err, ErrNativeLSP) {
			t.Fatalf("expected maxLSPServersPerScope error, got %v", err)
		}
	}
	// Effective with missing session returns error.
	if _, err := lsp.Effective(ctx, "missing"); err == nil {
		t.Fatal("expected Effective missing session error")
	}
	// ValidateLSPServer error cases.
	for _, bad := range []LSPServer{
		{Name: "BAD NAME", Command: "gopls", Extensions: map[string]string{".go": "go"}},
		{Name: "s1", Command: "", Extensions: map[string]string{".go": "go"}},
		{Name: "s1", Command: "gopls", Extensions: nil},
		{Name: "s1", Command: "gopls", Extensions: map[string]string{".": "go"}},
		{Name: "s1", Command: "gopls", Extensions: map[string]string{".go": ""}},
		{Name: "s1", Command: "gopls", Extensions: map[string]string{".go": "go"}, Env: map[string]string{"bad-key": "1"}},
	} {
		if _, err := ValidateLSPServer(bad); !errors.Is(err, ErrNativeLSP) {
			t.Errorf("ValidateLSPServer(%+v) = %v, want ErrNativeLSP", bad, err)
		}
	}
}

type fakeWFChildAgents struct {
	outcome WorkflowOutcome
	err     error
}

func (f fakeWFChildAgents) StartWorkflowChild(context.Context, WorkflowAgentSpec) (domain.SessionID, error) {
	if f.err != nil {
		return "", f.err
	}
	return "wf-child-1", nil
}
func (f fakeWFChildAgents) WaitWorkflowChild(context.Context, domain.SessionID, time.Duration) (WorkflowOutcome, error) {
	return f.outcome, f.err
}
func (f fakeWFChildAgents) InterruptWorkflowChild(context.Context, domain.SessionID) error {
	return nil
}

func TestWorkflowSingleAgentAndForeachNonArray(t *testing.T) {
	ctx := context.Background()
	tools := &nativeTestTools{
		name: "read",
		exec: func(context.Context, domain.ModelToolCall) (string, error) {
			return "", errors.New("tool failed")
		},
	}
	rt := NewNativeRuntime(NativeRuntimeConfig{
		SessionID:    "root",
		Conversation: domain.Conversation{ID: "root"},
		Model: nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
			return domain.ModelResult{}, nil
		}),
		Tools:          tools,
		Repo:           &nativeMemory{},
		WorkflowAgents: fakeWFChildAgents{outcome: WorkflowOutcome{SessionID: "wf-child-1", Status: "completed", Result: "done"}},
	})
	out, err := rt.executeWorkflowTool(ctx, "t1", 1, domain.ModelToolCall{
		Name:      "workflow",
		Arguments: json.RawMessage(`{"name":"single","steps":[{"id":"s1","kind":"agent","prompt":"do it"}]}`),
	}, false)
	if err != nil || !strings.Contains(out, "wf-child-1") {
		t.Fatalf("single agent workflow = %q, %v", out, err)
	}
	if _, err := rt.executeWorkflowTool(ctx, "t1", 1, domain.ModelToolCall{
		Name:      "workflow",
		Arguments: json.RawMessage(`{"name":"bad-foreach","args":{"x":"not-array"},"steps":[{"id":"s1","kind":"agent","prompt":"p ${item}","foreach":"${args.x}"}]}`),
	}, false); err == nil {
		t.Fatal("expected non-array foreach error")
	}
	if _, err := rt.executeWorkflowTool(ctx, "t1", 1, domain.ModelToolCall{
		Name:      "workflow",
		Arguments: json.RawMessage(`{"name":"fail-tool","steps":[{"id":"s1","kind":"tool","tool":"read","arguments":{"path":"x"}}]}`),
	}, false); err == nil {
		t.Fatal("expected failing tool step error")
	}
	// Failing StartWorkflowChild fails single-agent and foreach workflows cleanly.
	rtFailWF := NewNativeRuntime(NativeRuntimeConfig{
		SessionID:    "root",
		Conversation: domain.Conversation{ID: "root"},
		Model: nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
			return domain.ModelResult{}, nil
		}),
		Tools:          tools,
		Repo:           &nativeMemory{},
		WorkflowAgents: fakeWFChildAgents{err: errors.New("spawn failed")},
	})
	if out, err := rtFailWF.executeWorkflowTool(ctx, "t1", 1, domain.ModelToolCall{
		Name:      "workflow",
		Arguments: json.RawMessage(`{"name":"fail-agent","steps":[{"id":"s1","kind":"agent","prompt":"do it"}]}`),
	}, false); err != nil || !strings.Contains(out, "spawn failed") {
		t.Fatalf("failing agent step = %q, %v", out, err)
	}
	if out, err := rtFailWF.executeWorkflowTool(ctx, "t1", 1, domain.ModelToolCall{
		Name:      "workflow",
		Arguments: json.RawMessage(`{"name":"fail-foreach","args":{"items":["a","b"]},"steps":[{"id":"s1","kind":"agent","prompt":"do ${item}","foreach":"${args.items}"}]}`),
	}, false); err != nil || !strings.Contains(out, "spawn failed") {
		t.Fatalf("failing foreach agent step = %q, %v", out, err)
	}
	// NativeWebSettings Save invalid provider + AgentPages missing session errors.
	if _, err := NewNativeWebSettings(nil).Save(ctx, NativeWebSettingsValue{Provider: "bogus"}); err == nil {
		t.Fatal("expected invalid search provider error")
	}
	if _, err := NewAgentPages(nil, newMemRepo(), nil).List(ctx, "missing"); err == nil {
		t.Fatal("expected missing session error")
	}
}
