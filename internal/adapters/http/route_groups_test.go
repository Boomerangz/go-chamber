package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/app/githost"
	appknowledge "github.com/igorzygin/go-chamber/internal/app/knowledge"
	"github.com/igorzygin/go-chamber/internal/app/multirun"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/app/review"
	"github.com/igorzygin/go-chamber/internal/app/scheduler"
	"github.com/igorzygin/go-chamber/internal/app/sessionio"
	"github.com/igorzygin/go-chamber/internal/app/terminal"
)

func TestRouteGroupsMountIndependentlyWithoutMonolithicConfig(t *testing.T) {
	tg := NewTerminalsGroup(TerminalsConfig{})
	groups := []RouteGroup{
		NewSessionsGroup(SessionsConfig{}),
		NewNativeGroup(NativeConfig{}),
		NewGitBoardGroup(GitBoardConfig{}),
		NewKnowledgeGroup(KnowledgeConfig{}),
		NewMultiRunGroup(MultiRunConfig{}),
		NewSchedulerGroup(SchedulerConfig{}),
		tg,
		NewWorkspaceGroup(WorkspaceConfig{}),
		NewSystemGroup(SystemConfig{RTCStats: tg.RTCDiagnostics}),
	}

	wantNames := []string{
		"sessions", "native", "gitboard", "knowledge",
		"multirun", "scheduler", "terminals", "workspace", "system",
	}
	for i, g := range groups {
		if g.Name() != wantNames[i] {
			t.Fatalf("group[%d].Name() = %q, want %q", i, g.Name(), wantNames[i])
		}
	}

	// Mount only SystemGroup standalone without assembling the full server Config.
	sysOnly := NewServerWithGroups(AuthConfig{Token: "secret"}, NewSystemGroup(SystemConfig{RTCStats: tg.RTCDiagnostics}))

	// Auth is enforced even on a single mounted group.
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec := httptest.NewRecorder()
	sysOnly.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /api/health = %d, want 401", rec.Code)
	}

	// Authorized request hits the mounted group.
	req = httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rec = httptest.NewRecorder()
	sysOnly.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("authorized /api/health = %d, want 200", rec.Code)
	}

	// Unmounted group routes fall through cleanly to /api/ 404.
	req = httptest.NewRequest(http.MethodGet, "/api/sessions", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rec = httptest.NewRecorder()
	sysOnly.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unmounted /api/sessions = %d, want 404", rec.Code)
	}

	// Mounting all 9 groups together succeeds with zero route collisions.
	all := NewServerWithGroups(AuthConfig{Token: "secret"}, groups...)
	req = httptest.NewRequest(http.MethodGet, "/api/diagnostics", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rec = httptest.NewRecorder()
	all.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("all groups /api/diagnostics = %d, want 200", rec.Code)
	}

	// Nil TerminalsGroup RTCDiagnostics is safe.
	var nilTG *TerminalsGroup
	if got := nilTG.RTCDiagnostics(); got != nil {
		t.Fatalf("nil TerminalsGroup RTCDiagnostics = %v, want nil", got)
	}
}

func TestNewServerWithGroupsPanicsOnEmptyToken(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic on empty token")
		}
	}()
	_ = NewServerWithGroups(AuthConfig{})
}

func TestAllRouteGroupsMountNonNilServicesWithoutCollisions(t *testing.T) {
	// Construct every RouteGroup with non-nil service pointers so all conditional
	// route registration branches execute and http.ServeMux validates zero collisions.
	mgr := &app.Manager{}
	tg := NewTerminalsGroup(TerminalsConfig{
		Terminals: &terminal.Terminals{},
	})
	groups := []RouteGroup{
		NewSessionsGroup(SessionsConfig{
			Sessions:     mgr,
			MessageQueue: &app.MessageQueue{},
			Worktrees:    &app.Worktrees{},
			Export:       &sessionio.SessionExport{},
			References:   &sessionio.SessionReferences{},
			Trajectory:   &sessionio.Trajectory{},
			Feedback:     &appknowledge.Feedback{},
		}),
		NewNativeGroup(NativeConfig{
			Sessions:              mgr,
			NativeMCP:             &nativecore.NativeMCPSettings{},
			NativeLSP:             &nativecore.NativeLSPSettings{},
			NativePermissionRules: &nativecore.NativePermissionRules{},
			Extensions:            &extensions.Extensions{},
			NativeUsage:           &nativecore.NativeUsage{},
			NativeRuntimeSettings: &nativecore.NativeRuntimeSettings{},
			NativeModelSettings:   &nativecore.NativeModelSettings{},
			NativeCredentials:     &nativecore.NativeCredentials{},
			NativeWebSettings:     &nativecore.NativeWebSettings{},
			NativeHandoffs:        &nativecore.NativeHandoffs{},
			TeamBoards:            &nativecore.TeamBoards{},
			AgentPages:            &nativecore.AgentPages{},
		}),
		NewGitBoardGroup(GitBoardConfig{
			Sessions:                mgr,
			Extensions:              &extensions.Extensions{},
			Worktrees:               &app.Worktrees{},
			Walkthroughs:            &review.Walkthroughs{},
			NativeReviews:           &review.NativeReviews{},
			PullRequests:            &githost.PullRequests{},
			PullRequestPublications: &githost.PullRequestPublications{},
			PullRequestActivity:     &githost.PullRequestActivity{},
			GitBoard:                &githost.GitBoard{},
		}),
		NewKnowledgeGroup(KnowledgeConfig{
			ProjectKnowledge:     &appknowledge.ProjectKnowledge{},
			ProjectKnowledgeRuns: &appknowledge.ProjectKnowledgeRuns{},
		}),
		NewMultiRunGroup(MultiRunConfig{
			MultiRuns: &multirun.MultiRuns{},
		}),
		NewSchedulerGroup(SchedulerConfig{
			ScheduledTasks: &scheduler.ScheduledTasks{},
		}),
		tg,
		NewWorkspaceGroup(WorkspaceConfig{
			Sessions:   mgr,
			Workspace:  &sessionio.WorkspaceBrowser{},
			Office:     &sessionio.OfficeDocuments{},
			DevPreview: app.NewDevPreviewRegistry(nil),
		}),
		NewSystemGroup(SystemConfig{
			Sessions: mgr,
			RTCStats: func() []RTCDiagnostic { return tg.RTCDiagnostics() },
		}),
	}
	h := NewServerWithGroups(AuthConfig{Token: "secret"}, groups...)
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("populated 9-group /api/health = %d, want 200", rec.Code)
	}
}
