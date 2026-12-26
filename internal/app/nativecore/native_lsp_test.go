package nativecore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/igorzygin/dsx/internal/app"

	"github.com/igorzygin/dsx/internal/domain"
)

type memLSPRepo struct {
	data map[string]map[string]LSPServer
}

func newMemLSPRepo() *memLSPRepo {
	return &memLSPRepo{data: map[string]map[string]LSPServer{}}
}

func (r *memLSPRepo) ListNativeLSP(_ context.Context, project string) ([]LSPServer, error) {
	out := make([]LSPServer, 0, len(r.data[project]))
	for _, s := range r.data[project] {
		out = append(out, s)
	}
	return out, nil
}

func (r *memLSPRepo) SaveNativeLSP(_ context.Context, project string, entry LSPServer) error {
	if r.data[project] == nil {
		r.data[project] = map[string]LSPServer{}
	}
	r.data[project][entry.Name] = entry
	return nil
}

func (r *memLSPRepo) DeleteNativeLSP(_ context.Context, project, name string) error {
	delete(r.data[project], name)
	return nil
}

func TestNativeLSPSettingsValidationAndScopes(t *testing.T) {
	ctx := context.Background()
	sessions := newMemRepo()
	s, _ := domain.NewSession("s1", domain.AgentNative, "/proj")
	_ = sessions.Save(ctx, s.Snapshot())
	repo := newMemLSPRepo()
	settings := NewNativeLSPSettings(repo, sessions, func(_ context.Context, dir string) (string, error) { return dir, nil })

	// Save personal server with uppercase extension (normalizes to .go)
	if err := settings.Save(ctx, "", "personal", LSPServer{
		Name: "gopls", Enabled: true, Command: "gopls", Args: []string{"serve"},
		Extensions: map[string]string{"GO": "go"},
		Env:        map[string]string{"GOPATH": "GOPATH"},
	}); err != nil {
		t.Fatalf("save personal: %v", err)
	}

	// Project scope without session fails
	if err := settings.Save(ctx, "", "project", LSPServer{Name: "ts", Enabled: true, Command: "ts", Extensions: map[string]string{".ts": "typescript"}}); !errors.Is(err, ErrNativeLSP) {
		t.Fatalf("project without session err = %v", err)
	}

	// Project scope disables personal server with same name
	if err := settings.Save(ctx, "s1", "project", LSPServer{
		Name: "gopls", Enabled: false, Command: "gopls", Extensions: map[string]string{".go": "go"},
	}); err != nil {
		t.Fatalf("save project override: %v", err)
	}
	eff, err := settings.Effective(ctx, "s1")
	if err != nil || len(eff) != 0 {
		t.Fatalf("expected disabled override -> empty effective, got %+v, err=%v", eff, err)
	}

	// Delete project override -> personal server returns
	if err := settings.Delete(ctx, "s1", "project", "gopls"); err != nil {
		t.Fatal(err)
	}
	eff, err = settings.Effective(ctx, "s1")
	if err != nil || len(eff) != 1 || eff[0].Extensions[".go"] != "go" {
		t.Fatalf("effective = %+v, err=%v", eff, err)
	}

	// Conflicting extensions between two enabled servers fail in Effective
	if err := settings.Save(ctx, "s1", "project", LSPServer{
		Name: "gopls2", Enabled: true, Command: "gopls2", Extensions: map[string]string{".go": "go"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := settings.Effective(ctx, "s1"); !errors.Is(err, ErrNativeLSP) {
		t.Fatalf("expected extension conflict error, got %v", err)
	}

	// Validation rejections
	for _, bad := range []LSPServer{
		{Name: "Bad Name", Command: "x", Extensions: map[string]string{".go": "go"}},
		{Name: "ok", Command: " spaced ", Extensions: map[string]string{".go": "go"}},
		{Name: "ok", Command: "x", Extensions: map[string]string{}},
		{Name: "ok", Command: "x", Extensions: map[string]string{".a/b": "go"}},
		{Name: "ok", Command: "x", Extensions: map[string]string{".go": "go", "GO": "go"}},
		{Name: "ok", Command: "x", Extensions: map[string]string{".go": "go"}, Env: map[string]string{"A": "bad-val"}},
	} {
		if _, err := ValidateLSPServer(bad); !errors.Is(err, ErrNativeLSP) {
			t.Errorf("ValidateLSPServer(%+v) = %v, want ErrNativeLSP", bad, err)
		}
	}

	// Permission rules extract file_path for lsp tool
	rules := NewNativePermissionRules(nil, nil, nil, nil)
	res := rules.resources("/proj", "/proj", domain.ModelToolCall{
		Name:      "lsp",
		Arguments: json.RawMessage(`{"operation":"hover","file_path":"sub/a.go","line":1,"character":1}`),
	})
	foundRel := false
	for _, r := range res {
		if r == "sub/a.go" {
			foundRel = true
		}
	}
	if !foundRel {
		t.Fatalf("lsp permission resources = %v, want sub/a.go", res)
	}

	// LspError formatting
	lerr := &app.LspError{Code: app.LspErrUnavailable, Message: "none"}
	if lerr.Error() != "[LSP_UNAVAILABLE] none" {
		t.Fatalf("LspError.Error() = %q", lerr.Error())
	}

	// Chat workspace has no project scope; worktree uses repo root
	chatSess, err := domain.NewSession("chat1", domain.AgentNative, "/chatdir")
	if err != nil {
		t.Fatalf("new chat session: %v", err)
	}
	if err := chatSess.SetChatWorkspace("chat1"); err != nil {
		t.Fatalf("set chat workspace: %v", err)
	}
	if err := sessions.Save(ctx, chatSess.Snapshot()); err != nil {
		t.Fatalf("save chat session: %v", err)
	}
	if err := settings.Save(ctx, "chat1", "project", LSPServer{Name: "x", Enabled: true, Command: "x", Extensions: map[string]string{".go": "go"}}); !errors.Is(err, ErrNativeLSP) {
		t.Fatalf("chat workspace project scope err = %v", err)
	}
	wtSess, err := domain.NewSession("wt1", domain.AgentNative, "/wt/dir")
	if err != nil {
		t.Fatalf("new wt session: %v", err)
	}
	if err := wtSess.SetWorktree(&domain.Worktree{Repo: "/proj", Path: "/wt/dir", Branch: "b", Base: "abc"}); err != nil {
		t.Fatalf("set worktree: %v", err)
	}
	if err := sessions.Save(ctx, wtSess.Snapshot()); err != nil {
		t.Fatalf("save wt session: %v", err)
	}
	wtList, err := settings.List(ctx, "wt1")
	if err != nil || wtList.Project != "/proj" {
		t.Fatalf("worktree project = %q, err=%v", wtList.Project, err)
	}

	// Max servers per scope (64)
	limitRepo := newMemLSPRepo()
	limitSettings := NewNativeLSPSettings(limitRepo, sessions, nil)
	for i := 0; i < maxLSPServersPerScope; i++ {
		if err := limitSettings.Save(ctx, "", "personal", LSPServer{
			Name: fmt.Sprintf("srv-%d", i), Enabled: true, Command: "cmd", Extensions: map[string]string{".go": "go"},
		}); err != nil {
			t.Fatalf("save %d: %v", i, err)
		}
	}
	if err := limitSettings.Save(ctx, "", "personal", LSPServer{
		Name: "srv-overflow", Enabled: true, Command: "cmd", Extensions: map[string]string{".go": "go"},
	}); !errors.Is(err, ErrNativeLSP) {
		t.Fatalf("expected max servers error, got %v", err)
	}

	// Invalid scope & invalid delete name
	if err := settings.Delete(ctx, "s1", "bad-scope", "gopls"); !errors.Is(err, ErrNativeLSP) {
		t.Fatalf("bad scope err = %v", err)
	}
	if err := settings.Delete(ctx, "s1", "personal", "Bad Name!"); !errors.Is(err, ErrNativeLSP) {
		t.Fatalf("bad name err = %v", err)
	}
}

func TestNativeRuntimeLSPReadOnlyAndDenyRule(t *testing.T) {
	ctx := context.Background()
	lspCall := domain.ModelToolCall{
		ID:        "c1",
		Name:      "lsp",
		Arguments: json.RawMessage(`{"operation":"hover","file_path":"secret.go","line":1,"character":1}`),
	}
	tools := &stubNativeTools{
		defs: []domain.ModelTool{{Name: "lsp"}},
		exec: func(_ context.Context, _ domain.ModelToolCall) (string, error) { return "hover ok", nil },
	}
	// Allowed in read-only mode when no deny rule matches
	rt := NewNativeRuntime(NativeRuntimeConfig{
		SessionID:      "s1",
		Conversation:   domain.Conversation{ID: "c1", Model: "openrouter:m", PermissionMode: "read-only"},
		PermissionMode: "read-only",
		Tools:          tools,
	})
	defer func() { _ = rt.Close() }()
	out, _, err := rt.executeToolWithImage(ctx, "t1", 1, lspCall, toolExecOptions{reviewReadOnly: true})
	if err != nil || out != "hover ok" {
		t.Fatalf("lsp in read-only = (%q, %v)", out, err)
	}

	// Blocked when NativePermissionRule denies lsp on that path
	rtDenied := NewNativeRuntime(NativeRuntimeConfig{
		SessionID:      "s1",
		Conversation:   domain.Conversation{ID: "c2", Model: "openrouter:m", PermissionMode: "full-access"},
		PermissionMode: "full-access",
		Tools:          tools,
		PermissionRule: func(_ context.Context, call domain.ModelToolCall) (domain.NativePermissionEffect, error) {
			if call.Name == "lsp" && strings.Contains(string(call.Arguments), "secret.go") {
				return domain.NativePermissionDeny, nil
			}
			return "", nil
		},
	})
	defer func() { _ = rtDenied.Close() }()
	if _, _, err := rtDenied.executeToolWithImage(ctx, "t1", 1, lspCall, toolExecOptions{}); err == nil {
		t.Fatal("expected lsp to be blocked by deny permission rule")
	}
}
