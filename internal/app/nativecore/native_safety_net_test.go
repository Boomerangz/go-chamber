package nativecore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type multiNativeTools struct {
	names []string
}

func (m *multiNativeTools) Definitions() []domain.ModelTool {
	out := make([]domain.ModelTool, 0, len(m.names))
	for _, n := range m.names {
		out = append(out, domain.ModelTool{Name: n, Parameters: json.RawMessage(`{"type":"object"}`)})
	}
	return out
}
func (m *multiNativeTools) NeedsApproval(domain.ModelToolCall) bool { return true }
func (m *multiNativeTools) Execute(_ context.Context, c domain.ModelToolCall) (string, error) {
	return "ok:" + c.Name, nil
}

func TestSafetyNetAutoAllowsSafeOpsAndPromptsRiskyWithReason(t *testing.T) {
	cwd := t.TempDir()
	tools := &multiNativeTools{names: []string{"bash", "write", "edit", "apply_patch", "web_fetch"}}
	r := NewNativeRuntime(NativeRuntimeConfig{
		SessionID:      "sn1",
		Cwd:            cwd,
		Tools:          tools,
		PermissionMode: "safety-net",
	})
	t.Cleanup(func() { _ = r.Close() })

	// 1. Safe bash command runs without prompt
	out, err := r.execute(t.Context(), "t1", domain.ModelToolCall{Name: "bash", Arguments: json.RawMessage(`{"command":"git status && go test ./..."}`)}, false)
	if err != nil || out != "ok:bash" {
		t.Fatalf("safe bash = (%q, %v)", out, err)
	}

	// 2. Write & edit & apply_patch inside workspace run without prompt
	for _, call := range []domain.ModelToolCall{
		{Name: "write", Arguments: json.RawMessage(`{"path":"sub/a.go","content":"package sub"}`)},
		{Name: "edit", Arguments: json.RawMessage(`{"path":"sub/a.go"}`)},
		{Name: "apply_patch", Arguments: json.RawMessage(`{"input":"*** Update File: sub/a.go\n@@\n"}`)},
	} {
		if _, err := r.execute(t.Context(), "t1", call, false); err != nil {
			t.Fatalf("inside-workspace %s failed: %v", call.Name, err)
		}
	}

	// 3. Risky bash command opens request with explicit Safety Net reason badge
	expectPromptReason := func(call domain.ModelToolCall, wantSubstr string, allow bool) error {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, execErr := r.execute(ctx, "t2", call, false)
			done <- execErr
		}()
		for {
			select {
			case ev := <-r.Events():
				if ev.Type != domain.EventRequestOpened || ev.Request == nil {
					continue
				}
				var payload struct {
					Reason          string `json:"reason"`
					SafetyNetReason string `json:"safetyNetReason"`
				}
				_ = json.Unmarshal(ev.Request.Payload, &payload)
				if !strings.Contains(payload.SafetyNetReason, wantSubstr) || payload.Reason != payload.SafetyNetReason {
					t.Fatalf("payload reason = %q / %q, want substring %q", payload.Reason, payload.SafetyNetReason, wantSubstr)
				}
				if err := r.Respond(ctx, ev.Request.ID, app.RequestAnswer{Allow: allow, Message: "no"}); err != nil {
					t.Fatal(err)
				}
				return <-done
			case execErr := <-done:
				t.Fatalf("expected approval prompt for %s, got immediate err=%v", call.Name, execErr)
			case <-ctx.Done():
				t.Fatalf("timed out waiting for prompt on %s", call.Name)
			}
		}
	}

	if err := expectPromptReason(domain.ModelToolCall{Name: "bash", Arguments: json.RawMessage(`{"command":"git reset --hard HEAD"}`)}, "Safety Net: destructive git reset", false); err == nil {
		t.Fatal("expected denied error for git reset --hard")
	}
	if err := expectPromptReason(domain.ModelToolCall{Name: "write", Arguments: json.RawMessage(`{"path":"../escape.txt"}`)}, "outside workspace", false); err == nil {
		t.Fatal("expected denied error for write outside workspace")
	}
	if err := expectPromptReason(domain.ModelToolCall{Name: "apply_patch", Arguments: json.RawMessage(`{"input":"*** Update File: /etc/hosts\n"}`)}, "outside workspace", false); err == nil {
		t.Fatal("expected denied error for patch outside workspace")
	}
	if err := expectPromptReason(domain.ModelToolCall{Name: "web_fetch", Arguments: json.RawMessage(`{"url":"https://docs.example.test/page"}`)}, "new host docs.example.test", true); err != nil {
		t.Fatalf("approved web_fetch failed: %v", err)
	}
	// Repeat web_fetch to same approved host runs without prompting
	if _, err := r.execute(t.Context(), "t3", domain.ModelToolCall{Name: "web_fetch", Arguments: json.RawMessage(`{"url":"https://docs.example.test/other"}`)}, false); err != nil {
		t.Fatalf("second web_fetch to approved host failed: %v", err)
	}

	// Direct evaluateSafetyNet edge coverage
	if v := r.evaluateSafetyNet(domain.ModelToolCall{Name: "bash", Arguments: json.RawMessage(`{bad`)}, true); !v.needsApproval {
		t.Fatal("malformed bash should require approval")
	}
	if v := r.evaluateSafetyNet(domain.ModelToolCall{Name: "write", Arguments: json.RawMessage(`{"path":""}`)}, true); !v.needsApproval {
		t.Fatal("empty write path should require approval")
	}
	if v := r.evaluateSafetyNet(domain.ModelToolCall{Name: "apply_patch", Arguments: json.RawMessage(`{"input":"no headers"}`)}, true); !v.needsApproval {
		t.Fatal("empty patch targets should require approval")
	}
	if v := r.evaluateSafetyNet(domain.ModelToolCall{Name: "apply_patch", Arguments: json.RawMessage(`{bad`)}, true); !v.needsApproval {
		t.Fatal("malformed patch should require approval")
	}
	if v := r.evaluateSafetyNet(domain.ModelToolCall{Name: "web_fetch", Arguments: json.RawMessage(`{bad`)}, true); !v.needsApproval {
		t.Fatal("malformed web_fetch should require approval")
	}
	if v := r.evaluateSafetyNet(domain.ModelToolCall{Name: "web_fetch", Arguments: json.RawMessage(`{"url":"not-a-host"}`)}, true); !v.needsApproval {
		t.Fatal("hostless web_fetch should require approval")
	}
	if v := r.evaluateSafetyNet(domain.ModelToolCall{Name: "spawn_agent", Arguments: json.RawMessage(`{"worktree":true}`)}, false); !v.needsApproval {
		t.Fatal("spawn_agent worktree should require approval")
	}
	if v := r.evaluateSafetyNet(domain.ModelToolCall{Name: "spawn_agent", Arguments: json.RawMessage(`{"worktree":false}`)}, true); !v.needsApproval {
		t.Fatal("spawn_agent default needsApproval should require approval")
	}
	if v := r.evaluateSafetyNet(domain.ModelToolCall{Name: "spawn_agent", Arguments: json.RawMessage(`{"worktree":false}`)}, false); v.needsApproval {
		t.Fatal("spawn_agent non-worktree should pass")
	}
	if v := r.evaluateSafetyNet(domain.ModelToolCall{Name: "workflow", Arguments: json.RawMessage(`{"steps":[{"worktree":true}]}`)}, false); !v.needsApproval {
		t.Fatal("workflow worktree should require approval")
	}
	if v := r.evaluateSafetyNet(domain.ModelToolCall{Name: "workflow", Arguments: json.RawMessage(`{"steps":[{}]}`)}, true); !v.needsApproval {
		t.Fatal("workflow default needsApproval should require approval")
	}
	if v := r.evaluateSafetyNet(domain.ModelToolCall{Name: "workflow", Arguments: json.RawMessage(`{"steps":[{}]}`)}, false); v.needsApproval {
		t.Fatal("workflow non-worktree should pass")
	}
	if v := r.evaluateSafetyNet(domain.ModelToolCall{Name: "mcp_custom", Arguments: json.RawMessage(`{}`)}, true); !v.needsApproval {
		t.Fatal("default tool with needsApproval should prompt")
	}
	if v := r.evaluateSafetyNet(domain.ModelToolCall{Name: "read", Arguments: json.RawMessage(`{"path":"a.go"}`)}, false); v.needsApproval {
		t.Fatal("read tool should not prompt")
	}
	rNoCwd := NewNativeRuntime(NativeRuntimeConfig{SessionID: "nocwd"})
	t.Cleanup(func() { _ = rNoCwd.Close() })
	if !rNoCwd.pathInsideWorkspace("sub/a.go") || rNoCwd.pathInsideWorkspace("/etc/passwd") || rNoCwd.pathInsideWorkspace("../x") || rNoCwd.pathInsideWorkspace("") {
		t.Fatal("pathInsideWorkspace without cwd behaved unexpectedly")
	}
}

type memPermRuleRepo struct {
	rules   []domain.NativePermissionRule
	applied map[string]*NativePermissionFile
}

func (m *memPermRuleRepo) ListNativePermissionRules(_ context.Context, _ string) ([]domain.NativePermissionRule, error) {
	return append([]domain.NativePermissionRule(nil), m.rules...), nil
}
func (m *memPermRuleRepo) SaveNativePermissionRule(_ context.Context, _ string, r domain.NativePermissionRule) error {
	r.ID = int64(len(m.rules) + 1)
	m.rules = append(m.rules, r)
	return nil
}
func (m *memPermRuleRepo) DeleteNativePermissionRule(_ context.Context, _ string, _ int64) error {
	return nil
}
func (m *memPermRuleRepo) AppliedNativePermissionFile(_ context.Context, project string) (*NativePermissionFile, error) {
	return m.applied[project], nil
}
func (m *memPermRuleRepo) SaveNativePermissionFile(_ context.Context, project string, f *NativePermissionFile) error {
	if m.applied == nil {
		m.applied = map[string]*NativePermissionFile{}
	}
	m.applied[project] = f
	return nil
}

func TestBashAllowPatternValidationAndProjectFileChangeDetection(t *testing.T) {
	ctx := t.Context()
	sessions := newMemRepo()
	s, _ := domain.NewSession("s1", domain.AgentNative, "/proj")
	_ = sessions.Save(ctx, s.Snapshot())
	repo := &memPermRuleRepo{}
	svc := NewNativePermissionRules(repo, sessions, func(_ context.Context, d string) (string, error) { return d, nil }, nil)

	curFile := NativePermissionFile{
		Source:  ".agents/native-permissions.json",
		Version: "v1",
		Rules:   []domain.NativePermissionRule{{Tool: "bash", Resource: "go test *", Effect: domain.NativePermissionAllow}},
	}
	svc.WithProjectFile(func(context.Context, string) (NativePermissionFile, error) { return curFile, nil }, nil)

	// Valid bash allow pattern is accepted
	if err := svc.Save(ctx, "s1", domain.NativePermissionRule{
		Scope: "project", Tool: "bash", Resource: "go test *", Literal: false, Effect: domain.NativePermissionAllow,
	}); err != nil {
		t.Fatalf("valid bash allow pattern failed: %v", err)
	}
	// Wildcard-only bash allow pattern is rejected
	if err := svc.Save(ctx, "s1", domain.NativePermissionRule{
		Scope: "project", Tool: "bash", Resource: "*", Literal: false, Effect: domain.NativePermissionAllow,
	}); !errors.Is(err, ErrNativePermissionRule) {
		t.Fatalf("wildcard bash allow err = %v", err)
	}

	// List detects unapplied project file
	list, err := svc.List(ctx, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if list.ProjectFileChanged == nil || list.ProjectFileChanged.Version != "v1" || list.ProjectFileChanged.Source != ".agents/native-permissions.json" {
		t.Fatalf("ProjectFileChanged = %+v", list.ProjectFileChanged)
	}

	// Applying clears change detection
	if err := svc.ApplyProjectFile(ctx, "s1", "v1"); err != nil {
		t.Fatal(err)
	}
	list2, err := svc.List(ctx, "s1")
	if err != nil || list2.ProjectFileChanged != nil {
		t.Fatalf("after apply ProjectFileChanged = %+v, err=%v", list2.ProjectFileChanged, err)
	}

	// Updating file triggers change detection again
	curFile.Version = "v2"
	list3, err := svc.List(ctx, "s1")
	if err != nil || list3.ProjectFileChanged == nil || list3.ProjectFileChanged.Version != "v2" || list3.ProjectFileChanged.AppliedVersion != "v1" {
		t.Fatalf("after edit ProjectFileChanged = %+v, err=%v", list3.ProjectFileChanged, err)
	}
}
