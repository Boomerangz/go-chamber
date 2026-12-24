package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

// TestHelperLSPProcess acts as a deterministic stdio LSP server when
// GO_CHAMBER_TEST_LSP_MODE is set.
func TestHelperLSPProcess(t *testing.T) {
	mode := os.Getenv("GO_CHAMBER_TEST_LSP_MODE")
	if mode == "" {
		return
	}
	r := bufio.NewReader(os.Stdin)
	w := os.Stdout
	var crashOnceMarker string
	if mode == "crash-once" {
		crashOnceMarker = os.Getenv("GO_CHAMBER_TEST_LSP_MARKER")
	}
	var openDocs int
	for {
		raw, err := readMessage(r)
		if err != nil {
			os.Exit(0)
		}
		var env rpcEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			os.Exit(1)
		}
		switch env.Method {
		case "textDocument/didOpen":
			openDocs++
			if openDocs > 1 {
				_, _ = fmt.Fprintln(os.Stderr, "overlapping didOpen detected")
				os.Exit(3)
			}
		case "textDocument/didClose":
			openDocs--
		case "initialize":
			if mode == "grandchild" {
				// Spawn a sleeping child in the same process group inheriting stdout/stderr
				childCmd := exec.Command("sleep", "60")
				childCmd.Stdout = os.Stdout
				childCmd.Stderr = os.Stderr
				_ = childCmd.Start()
			}
			enc := "utf-16"
			if mode == "utf8" {
				enc = "utf-8"
			}
			_ = writeMessage(w, map[string]any{
				"jsonrpc": "2.0",
				"id":      env.ID,
				"result": map[string]any{
					"capabilities": map[string]any{
						"positionEncoding":       enc,
						"textDocumentSync":       1,
						"definitionProvider":     true,
						"referencesProvider":     true,
						"implementationProvider": true,
						"hoverProvider":          true,
					},
				},
			})
			// Exercise server -> client requests
			if mode == "normal" {
				_ = writeMessage(w, map[string]any{
					"jsonrpc": "2.0",
					"id":      "cfg-1",
					"method":  "workspace/configuration",
					"params":  map[string]any{"items": []map[string]any{{"section": "gopls"}}},
				})
				_ = writeMessage(w, map[string]any{
					"jsonrpc": "2.0",
					"id":      "edit-1",
					"method":  "workspace/applyEdit",
					"params":  map[string]any{},
				})
			}
		case "textDocument/definition":
			if mode == "crash-once" && crashOnceMarker != "" {
				if _, err := os.Stat(crashOnceMarker); errors.Is(err, os.ErrNotExist) {
					_ = os.WriteFile(crashOnceMarker, []byte("crashed"), 0o600)
					_, _ = fmt.Fprintln(os.Stderr, "secret leak test:", os.Getenv("CHILD_SECRET"))
					os.Exit(2)
				}
			}
			var p struct {
				TextDocument struct{ URI string } `json:"textDocument"`
				Position     struct {
					Line      int `json:"line"`
					Character int `json:"character"`
				} `json:"position"`
			}
			_ = json.Unmarshal(env.Params, &p)
			_ = writeMessage(w, map[string]any{
				"jsonrpc": "2.0",
				"id":      env.ID,
				"result": map[string]any{
					"uri": p.TextDocument.URI,
					"range": map[string]any{
						"start": map[string]int{"line": p.Position.Line + 1, "character": 0},
						"end":   map[string]int{"line": p.Position.Line + 1, "character": 5},
					},
				},
			})
		case "textDocument/references":
			var p struct {
				TextDocument struct{ URI string } `json:"textDocument"`
				Context      struct {
					IncludeDeclaration bool `json:"includeDeclaration"`
				} `json:"context"`
			}
			_ = json.Unmarshal(env.Params, &p)
			if !p.Context.IncludeDeclaration {
				_ = writeMessage(w, map[string]any{"jsonrpc": "2.0", "id": env.ID, "error": map[string]any{"code": -32602, "message": "includeDeclaration required"}})
				continue
			}
			_ = writeMessage(w, map[string]any{
				"jsonrpc": "2.0",
				"id":      env.ID,
				"result": []map[string]any{{
					"uri":   p.TextDocument.URI,
					"range": map[string]any{"start": map[string]int{"line": 0, "character": 0}, "end": map[string]int{"line": 0, "character": 4}},
				}},
			})
		case "textDocument/implementation":
			var p struct {
				TextDocument struct{ URI string } `json:"textDocument"`
			}
			_ = json.Unmarshal(env.Params, &p)
			_ = writeMessage(w, map[string]any{
				"jsonrpc": "2.0",
				"id":      env.ID,
				"result": []map[string]any{{
					"targetUri":            p.TextDocument.URI,
					"targetSelectionRange": map[string]any{"start": map[string]int{"line": 2, "character": 1}, "end": map[string]int{"line": 2, "character": 6}},
				}},
			})
		case "textDocument/hover":
			if mode == "error" {
				_ = writeMessage(w, map[string]any{"jsonrpc": "2.0", "id": env.ID, "error": map[string]any{"code": -32000, "message": "hover failed"}})
				continue
			}
			if mode == "hang" {
				// Wait for cancel notification and respond with cancelled error
				continue
			}
			_ = writeMessage(w, map[string]any{
				"jsonrpc": "2.0",
				"id":      env.ID,
				"result":  map[string]any{"contents": map[string]any{"kind": "markdown", "value": "func Helper() string"}},
			})
		case "$/cancelRequest":
			if mode == "hang" {
				var p struct {
					ID int64 `json:"id"`
				}
				_ = json.Unmarshal(env.Params, &p)
				_ = writeMessage(w, map[string]any{"jsonrpc": "2.0", "id": p.ID, "error": map[string]any{"code": -32800, "message": "cancelled"}})
			}
		case "shutdown":
			_ = writeMessage(w, map[string]any{"jsonrpc": "2.0", "id": env.ID, "result": nil})
		case "exit":
			os.Exit(0)
		}
	}
}

func helperServerConfig(t *testing.T, mode string, extraEnv map[string]string) nativecore.LSPServer {
	t.Helper()
	t.Setenv("GO_CHAMBER_TEST_LSP_MODE", mode)
	env := map[string]string{"GO_CHAMBER_TEST_LSP_MODE": "GO_CHAMBER_TEST_LSP_MODE"}
	for k, v := range extraEnv {
		env[k] = v
	}
	return nativecore.LSPServer{
		Name:       "fake-go",
		Enabled:    true,
		Command:    os.Args[0],
		Args:       []string{"-test.run=^TestHelperLSPProcess$"},
		Extensions: map[string]string{".go": "go"},
		Env:        env,
	}
}

func TestLSPServiceEndToEndOperationsRetryAndContainment(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "main.go"), []byte("package main\nfunc Helper() string { return \"ok\" }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.go")
	_ = os.WriteFile(outsideFile, []byte("package secret\n"), 0o600)
	_ = os.Symlink(outsideFile, filepath.Join(ws, "escape.go"))

	srv := helperServerConfig(t, "normal", nil)
	svc := NewService(func(context.Context) ([]nativecore.LSPServer, error) { return []nativecore.LSPServer{srv}, nil })
	defer func() { _ = svc.Close() }()

	changed, err := svc.Prepare(ctx)
	if err != nil || len(changed) != 1 || changed[0] != "lsp" {
		t.Fatalf("Prepare = (%v, %v)", changed, err)
	}

	b := &binding{service: svc, cwd: ws}
	if len(b.Tools()) != 1 || b.Tools()[0].NeedsApproval(domain.ModelToolCall{}) {
		t.Fatalf("unexpected tool binding: %+v", b.Tools())
	}

	// All 4 operations via tool.Execute
	defOut, err := b.execute(ctx, domain.ModelToolCall{Name: "lsp", Arguments: json.RawMessage(`{"operation":"goToDefinition","file_path":"main.go","line":1,"character":1}`)})
	if err != nil || !strings.Contains(defOut, "main.go:2:1") {
		t.Fatalf("definition = %q, err=%v", defOut, err)
	}
	refOut, err := b.execute(ctx, domain.ModelToolCall{Name: "lsp", Arguments: json.RawMessage(`{"operation":"findReferences","file_path":"main.go","line":1,"character":1}`)})
	if err != nil || !strings.Contains(refOut, "main.go:1:1") {
		t.Fatalf("references = %q, err=%v", refOut, err)
	}
	implOut, err := b.execute(ctx, domain.ModelToolCall{Name: "lsp", Arguments: json.RawMessage(`{"operation":"goToImplementation","file_path":"main.go","line":1,"character":1}`)})
	if err != nil || !strings.Contains(implOut, "main.go:3:2") {
		t.Fatalf("implementation = %q, err=%v", implOut, err)
	}
	hoverOut, err := b.execute(ctx, domain.ModelToolCall{Name: "lsp", Arguments: json.RawMessage(`{"operation":"hover","file_path":"main.go","line":2,"character":6}`)})
	if err != nil || !strings.Contains(hoverOut, "func Helper() string") {
		t.Fatalf("hover = %q, err=%v", hoverOut, err)
	}

	// Symlink escape rejected before query
	if _, err := b.execute(ctx, domain.ModelToolCall{Name: "lsp", Arguments: json.RawMessage(`{"operation":"hover","file_path":"escape.go","line":1,"character":1}`)}); err == nil {
		t.Fatal("expected symlink escape rejection")
	} else {
		var lerr *app.LspError
		if !errors.As(err, &lerr) || lerr.Code != app.LspErrFileOutsideWorkspace {
			t.Fatalf("want LSP_FILE_OUTSIDE_WORKSPACE, got %v", err)
		}
	}

	// Invalid args rejected
	if _, err := b.execute(ctx, domain.ModelToolCall{Name: "lsp", Arguments: json.RawMessage(`{"operation":"hover","file_path":"main.go","line":0,"character":1}`)}); err == nil {
		t.Fatal("expected line=0 rejection")
	}
}

func TestLSPTransportRetryAndUnsupportedEncoding(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws, "a.go"), []byte("package a\n"), 0o600)

	// Crash once on first definition call -> transparently retries once on fresh process
	marker := filepath.Join(t.TempDir(), "crashed")
	t.Setenv("GO_CHAMBER_TEST_LSP_MARKER", marker)
	t.Setenv("HOST_SECRET", "super-secret-value")
	srv := helperServerConfig(t, "crash-once", map[string]string{
		"GO_CHAMBER_TEST_LSP_MARKER": "GO_CHAMBER_TEST_LSP_MARKER",
		"CHILD_SECRET":               "HOST_SECRET",
	})
	svc := NewService(func(context.Context) ([]nativecore.LSPServer, error) { return []nativecore.LSPServer{srv}, nil })
	defer func() { _ = svc.Close() }()
	_, _ = svc.Prepare(ctx)

	res, err := svc.Query(ctx, app.LspQuery{Operation: app.LspGoToDefinition, FilePath: "a.go", WorkspaceRoot: ws})
	if err != nil || len(res.Locations) != 1 {
		t.Fatalf("expected crash-once retry to succeed, got %+v, err=%v", res, err)
	}

	// UTF-8 server fails initialize with LSP_UNSUPPORTED_ENCODING (no retry)
	utf8Srv := helperServerConfig(t, "utf8", nil)
	svc2 := NewService(func(context.Context) ([]nativecore.LSPServer, error) { return []nativecore.LSPServer{utf8Srv}, nil })
	defer func() { _ = svc2.Close() }()
	_, _ = svc2.Prepare(ctx)
	_, err = svc2.Query(ctx, app.LspQuery{Operation: app.LspHover, FilePath: "a.go", WorkspaceRoot: ws})
	var lerr *app.LspError
	if !errors.As(err, &lerr) || lerr.Code != app.LspErrUnsupportedEncoding {
		t.Fatalf("want LSP_UNSUPPORTED_ENCODING, got %v", err)
	}

	// Redaction check on ringTail
	rt := &ringTail{secrets: []string{"super-secret-value"}}
	_, _ = rt.Write([]byte("failed with super-secret-value in stderr"))
	if strings.Contains(rt.String(), "super-secret-value") || !strings.Contains(rt.String(), "***") {
		t.Fatalf("secret not redacted in ringTail: %q", rt.String())
	}
}

type fakeLSPRepo struct {
	servers []nativecore.LSPServer
}

func (r *fakeLSPRepo) ListNativeLSP(_ context.Context, project string) ([]nativecore.LSPServer, error) {
	if project != "" {
		return nil, nil
	}
	return append([]nativecore.LSPServer(nil), r.servers...), nil
}
func (r *fakeLSPRepo) SaveNativeLSP(_ context.Context, _ string, entry nativecore.LSPServer) error {
	r.servers = append(r.servers, entry)
	return nil
}
func (r *fakeLSPRepo) DeleteNativeLSP(_ context.Context, _, name string) error {
	var out []nativecore.LSPServer
	for _, s := range r.servers {
		if s.Name != name {
			out = append(out, s)
		}
	}
	r.servers = out
	return nil
}

func TestLSPProviderPrepareConflictsAndEdgeCases(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws, "bin.go"), []byte("bad\x00nul"), 0o600)
	_ = os.Mkdir(filepath.Join(ws, "dir.go"), 0o700)
	_ = os.WriteFile(filepath.Join(ws, "ok.go"), []byte("package ok\n"), 0o600)

	repo := &fakeLSPRepo{}
	settings := nativecore.NewNativeLSPSettings(repo, nil, nil)
	p := Provider{Settings: settings}
	if p.Name() != "lsp" {
		t.Fatalf("Name() = %q", p.Name())
	}

	// Empty config -> tool hidden
	b, err := p.Build(ctx, extensions.ToolBuild{
		Request:  app.StartRequest{Cwd: ws},
		Selected: extensions.ResolvedToolSelection{Resolved: true, AllGroups: true},
	})
	if err != nil || len(b.Tools()) != 0 {
		t.Fatalf("empty build tools = %d, err=%v", len(b.Tools()), err)
	}
	defer func() { _ = b.(interface{ Close() error }).Close() }()

	// Add server -> Prepare advertises lsp tool
	srv := helperServerConfig(t, "normal", nil)
	repo.servers = []nativecore.LSPServer{srv}
	changed, err := b.(interface {
		Prepare(context.Context) ([]string, error)
	}).Prepare(ctx)
	if err != nil || len(changed) != 1 || changed[0] != "lsp" || len(b.Tools()) != 1 {
		t.Fatalf("Prepare after add = (%v, %v), tools=%d", changed, err, len(b.Tools()))
	}

	tool := b.Tools()[0]
	// Unknown extension -> LSP_UNAVAILABLE
	if _, err := tool.Execute(ctx, domain.ModelToolCall{Name: "lsp", Arguments: json.RawMessage(`{"operation":"hover","file_path":"ok.py","line":1,"character":1}`)}); err == nil {
		t.Fatal("expected LSP_UNAVAILABLE")
	}
	// NUL byte file & directory -> rejected before spawn
	if _, err := tool.Execute(ctx, domain.ModelToolCall{Name: "lsp", Arguments: json.RawMessage(`{"operation":"hover","file_path":"bin.go","line":1,"character":1}`)}); err == nil {
		t.Fatal("expected NUL file rejection")
	}
	if _, err := tool.Execute(ctx, domain.ModelToolCall{Name: "lsp", Arguments: json.RawMessage(`{"operation":"hover","file_path":"dir.go","line":1,"character":1}`)}); err == nil {
		t.Fatal("expected directory rejection")
	}
	// Missing host env var -> LSP_SPAWN_FAILED
	srvMissingEnv := helperServerConfig(t, "normal", map[string]string{"MISSING_CHILD": "DEFINITELY_UNSET_LSP_HOST_VAR_12345"})
	repo.servers = []nativecore.LSPServer{srvMissingEnv}
	_, _ = b.(interface {
		Prepare(context.Context) ([]string, error)
	}).Prepare(ctx)
	_, err = tool.Execute(ctx, domain.ModelToolCall{Name: "lsp", Arguments: json.RawMessage(`{"operation":"hover","file_path":"ok.go","line":1,"character":1}`)})
	var lerr *app.LspError
	if !errors.As(err, &lerr) || lerr.Code != app.LspErrSpawnFailed {
		t.Fatalf("missing env err = %v, want LSP_SPAWN_FAILED", err)
	}

	// Extension conflict -> Prepare hides tool and returns error
	srvA := helperServerConfig(t, "normal", nil)
	srvB := helperServerConfig(t, "normal", nil)
	srvB.Name = "fake-go-2"
	repo.servers = []nativecore.LSPServer{srvA, srvB}
	changed, err = b.(interface {
		Prepare(context.Context) ([]string, error)
	}).Prepare(ctx)
	if err == nil || len(changed) != 1 || len(b.Tools()) != 0 {
		t.Fatalf("conflict Prepare = (%v, %v), tools=%d", changed, err, len(b.Tools()))
	}

	// Group disallowed -> empty binding
	disallowed, err := p.Build(ctx, extensions.ToolBuild{
		Request:  app.StartRequest{Cwd: ws},
		Selected: extensions.ResolvedToolSelection{Resolved: true, Groups: map[string]bool{"files": true}},
	})
	if err != nil || len(disallowed.Tools()) != 0 {
		t.Fatalf("disallowed tools = %d, err=%v", len(disallowed.Tools()), err)
	}

	// Server error (-32000) surfaces as LSP_SERVER_ERROR without retry
	errSrv := helperServerConfig(t, "error", nil)
	svcErr := NewService(func(context.Context) ([]nativecore.LSPServer, error) { return []nativecore.LSPServer{errSrv}, nil })
	defer func() { _ = svcErr.Close() }()
	_, _ = svcErr.Prepare(ctx)
	_, err = svcErr.Query(ctx, app.LspQuery{Operation: app.LspHover, FilePath: filepath.Join(ws, "ok.go"), WorkspaceRoot: ws})
	if !errors.As(err, &lerr) || lerr.Code != app.LspErrServerError {
		t.Fatalf("server error = %v, want LSP_SERVER_ERROR", err)
	}

	// Context cancellation sends $/cancelRequest cleanly
	hangSrv := helperServerConfig(t, "hang", nil)
	svcHang := NewService(func(context.Context) ([]nativecore.LSPServer, error) { return []nativecore.LSPServer{hangSrv}, nil })
	defer func() { _ = svcHang.Close() }()
	_, _ = svcHang.Prepare(ctx)
	cCtx, cancel := context.WithTimeout(ctx, 150*1e6)
	defer cancel()
	if _, err := svcHang.Query(cCtx, app.LspQuery{Operation: app.LspHover, FilePath: "ok.go", WorkspaceRoot: ws}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancel query err = %v, want DeadlineExceeded", err)
	}

	// Load error in Prepare disables tool and tears down pool
	svcLoadErr := NewService(func(context.Context) ([]nativecore.LSPServer, error) { return nil, errors.New("load boom") })
	defer func() { _ = svcLoadErr.Close() }()
	if _, err := svcLoadErr.Prepare(ctx); err == nil {
		t.Fatal("expected load error from Prepare")
	}
	if _, err := canonicalWorkspace(""); err == nil {
		t.Fatal("expected empty workspace rejection")
	}
}

func TestLSPConcurrencyPrepareReloadAndGrandchildTeardown(t *testing.T) {
	ctx := context.Background()
	ws1 := t.TempDir()
	ws2 := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws1, "a.go"), []byte("package a\n"), 0o600)
	_ = os.WriteFile(filepath.Join(ws2, "b.go"), []byte("package b\n"), 0o600)

	srv := helperServerConfig(t, "normal", nil)
	var mu sync.Mutex
	curServers := []nativecore.LSPServer{srv}
	svc := NewService(func(context.Context) ([]nativecore.LSPServer, error) {
		mu.Lock()
		defer mu.Unlock()
		return append([]nativecore.LSPServer(nil), curServers...), nil
	})
	defer func() { _ = svc.Close() }()
	_, _ = svc.Prepare(ctx)

	// Parallel queries on the same workspace (serialized didOpen/didClose) + parallel across 2 workspaces
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, err := svc.Query(ctx, app.LspQuery{Operation: app.LspHover, FilePath: "a.go", WorkspaceRoot: ws1})
			if err != nil {
				errs <- err
			}
		}()
		go func() {
			defer wg.Done()
			_, err := svc.Query(ctx, app.LspQuery{Operation: app.LspGoToDefinition, FilePath: "b.go", WorkspaceRoot: ws2})
			if err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("parallel query failed: %v", err)
	}

	// Prepare hot-reload tears down running instances when server config changes
	t.Setenv("TEST_LSP_GEN", "2")
	srvChanged := srv
	srvChanged.Env = map[string]string{"TEST_LSP_GEN": "TEST_LSP_GEN"}
	for k, v := range srv.Env {
		srvChanged.Env[k] = v
	}
	mu.Lock()
	curServers = []nativecore.LSPServer{srvChanged}
	mu.Unlock()
	if _, err := svc.Prepare(ctx); err != nil {
		t.Fatalf("Prepare reload: %v", err)
	}
	if _, err := svc.Query(ctx, app.LspQuery{Operation: app.LspHover, FilePath: "a.go", WorkspaceRoot: ws1}); err != nil {
		t.Fatalf("query after reload: %v", err)
	}

	// Grandchild holding stdout/stderr open must NOT hang Close()
	grandSrv := helperServerConfig(t, "grandchild", nil)
	svcGrand := NewService(func(context.Context) ([]nativecore.LSPServer, error) { return []nativecore.LSPServer{grandSrv}, nil })
	_, _ = svcGrand.Prepare(ctx)
	if _, err := svcGrand.Query(ctx, app.LspQuery{Operation: app.LspHover, FilePath: "a.go", WorkspaceRoot: ws1}); err != nil {
		t.Fatalf("grandchild query: %v", err)
	}
	closeDone := make(chan struct{})
	go func() {
		_ = svcGrand.Close()
		close(closeDone)
	}()
	select {
	case <-closeDone:
	case <-time.After(5 * time.Second):
		t.Fatal("Close() hung waiting on grandchild process holding pipes open")
	}

	// Close racing with active hung query completes cleanly
	hangSrv := helperServerConfig(t, "hang", nil)
	svcRace := NewService(func(context.Context) ([]nativecore.LSPServer, error) { return []nativecore.LSPServer{hangSrv}, nil })
	_, _ = svcRace.Prepare(ctx)
	var rwg sync.WaitGroup
	rwg.Add(1)
	go func() {
		defer rwg.Done()
		_, _ = svcRace.Query(ctx, app.LspQuery{Operation: app.LspHover, FilePath: "a.go", WorkspaceRoot: ws1})
	}()
	time.Sleep(100 * time.Millisecond)
	_ = svcRace.Close()
	rwg.Wait()
}

func TestLSPProviderBuildSurvivesInitialServerConflict(t *testing.T) {
	ctx := context.Background()
	first := helperServerConfig(t, "normal", nil)
	second := helperServerConfig(t, "normal", nil)
	second.Name = "another-server"
	repo := &fakeLSPRepo{servers: []nativecore.LSPServer{first, second}}
	provider := Provider{Settings: nativecore.NewNativeLSPSettings(repo, nil, nil)}
	built, err := provider.Build(ctx, extensions.ToolBuild{
		Request:  app.StartRequest{Cwd: t.TempDir()},
		Selected: extensions.ResolvedToolSelection{Resolved: true, AllGroups: true},
	})
	if err != nil {
		t.Fatalf("conflicting LSP servers must not prevent runtime startup: %v", err)
	}
	b := built.(*binding)
	defer b.Close()
	if len(b.Tools()) != 0 {
		t.Fatal("conflicting LSP tool must not be advertised")
	}
	if _, err := b.Prepare(ctx); !errors.Is(err, nativecore.ErrNativeLSP) {
		t.Fatalf("later Prepare must report conflict, got %v", err)
	}
	repo.servers = []nativecore.LSPServer{first}
	if _, err := b.Prepare(ctx); err != nil || len(b.Tools()) != 1 {
		t.Fatalf("LSP did not recover after conflict resolved: tools=%d err=%v", len(b.Tools()), err)
	}
}

type scopedLSPRepo struct {
	servers map[string][]nativecore.LSPServer
}

func (r *scopedLSPRepo) ListNativeLSP(_ context.Context, project string) ([]nativecore.LSPServer, error) {
	return r.servers[project], nil
}
func (r *scopedLSPRepo) SaveNativeLSP(_ context.Context, _ string, _ nativecore.LSPServer) error {
	return nil
}
func (r *scopedLSPRepo) DeleteNativeLSP(_ context.Context, _, _ string) error { return nil }

type missingLSPSessionRepo struct{ app.SessionRepo }

func (missingLSPSessionRepo) Get(context.Context, domain.SessionID) (domain.SessionSnapshot, error) {
	return domain.SessionSnapshot{}, app.ErrSessionNotFound
}

func TestProviderUsesUnpersistedStartupLocation(t *testing.T) {
	ctx := context.Background()
	server := nativecore.LSPServer{Name: "project", Enabled: true, Command: "gopls", Extensions: map[string]string{".go": "go"}}
	repo := &scopedLSPRepo{servers: map[string][]nativecore.LSPServer{"/repo": {server}}}
	settings := nativecore.NewNativeLSPSettings(repo, missingLSPSessionRepo{}, func(_ context.Context, dir string) (string, error) { return dir, nil })
	provider := Provider{Settings: settings}
	for _, tc := range []struct {
		name    string
		request app.StartRequest
		want    int
	}{
		{"worktree", app.StartRequest{SessionID: "unsaved", Cwd: "/worktree", WorktreeRepo: "/repo"}, 1},
		{"chat", app.StartRequest{SessionID: "unsaved", Cwd: "/repo", ChatWorkspace: "chat"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, err := provider.Build(ctx, extensions.ToolBuild{Request: tc.request, Selected: extensions.ResolvedToolSelection{Resolved: true, AllGroups: true}})
			if err != nil {
				t.Fatal(err)
			}
			defer b.(interface{ Close() error }).Close()
			if got := len(b.Tools()); got != tc.want {
				t.Fatalf("startup tools = %d, want %d", got, tc.want)
			}
			if _, err := b.(interface {
				Prepare(context.Context) ([]string, error)
			}).Prepare(ctx); err != nil {
				t.Fatal(err)
			}
			if got := len(b.Tools()); got != tc.want {
				t.Fatalf("refreshed tools = %d, want %d", got, tc.want)
			}
		})
	}
}

type scopedLSPSessions struct {
	snapshot domain.SessionSnapshot
	err      error
}

func (s *scopedLSPSessions) Get(context.Context, domain.SessionID) (domain.SessionSnapshot, error) {
	return s.snapshot, s.err
}
func (s *scopedLSPSessions) Save(context.Context, domain.SessionSnapshot) error     { return nil }
func (s *scopedLSPSessions) List(context.Context) ([]domain.SessionSnapshot, error) { return nil, nil }

type runtimeScopeLSPRepo struct {
	byProject map[string][]nativecore.LSPServer
}

func (r *runtimeScopeLSPRepo) ListNativeLSP(_ context.Context, project string) ([]nativecore.LSPServer, error) {
	return r.byProject[project], nil
}
func (r *runtimeScopeLSPRepo) SaveNativeLSP(context.Context, string, nativecore.LSPServer) error {
	return nil
}
func (r *runtimeScopeLSPRepo) DeleteNativeLSP(context.Context, string, string) error { return nil }

func TestLSPProviderReloadsSessionScopeAndFallsBackOnlyWhenMissing(t *testing.T) {
	ctx := context.Background()
	srv := helperServerConfig(t, "normal", nil)
	repo := &runtimeScopeLSPRepo{byProject: map[string][]nativecore.LSPServer{"/original": {srv}}}
	sessions := &scopedLSPSessions{snapshot: domain.SessionSnapshot{Cwd: "/original"}}
	p := Provider{Settings: nativecore.NewNativeLSPSettings(repo, sessions, nil)}
	built, err := p.Build(ctx, extensions.ToolBuild{Request: app.StartRequest{SessionID: "s", Cwd: "/original"}, Selected: extensions.ResolvedToolSelection{Resolved: true, AllGroups: true}})
	if err != nil {
		t.Fatal(err)
	}
	b := built.(*binding)
	defer b.Close()
	if len(b.Tools()) != 1 {
		t.Fatal("initial project server not advertised")
	}
	sessions.snapshot.Cwd = "/changed"
	if _, err := b.Prepare(ctx); err != nil || len(b.Tools()) != 0 {
		t.Fatalf("changed scope: tools=%d err=%v", len(b.Tools()), err)
	}
	sessions.err = fmt.Errorf("wrapped: %w", app.ErrSessionNotFound)
	if _, err := b.Prepare(ctx); err != nil || len(b.Tools()) != 1 {
		t.Fatalf("missing session fallback: tools=%d err=%v", len(b.Tools()), err)
	}
	failure := errors.New("session storage failed")
	sessions.err = failure
	if _, err := b.Prepare(ctx); !errors.Is(err, failure) || len(b.Tools()) != 0 {
		t.Fatalf("session error: tools=%d err=%v", len(b.Tools()), err)
	}
	startup, err := p.Build(ctx, extensions.ToolBuild{Request: app.StartRequest{SessionID: "s", Cwd: "/original"}, Selected: extensions.ResolvedToolSelection{Resolved: true, AllGroups: true}})
	if err != nil {
		t.Fatalf("build with session error: %v", err)
	}
	startupBinding := startup.(*binding)
	defer startupBinding.Close()
	if _, err := startupBinding.Prepare(ctx); !errors.Is(err, failure) {
		t.Fatalf("subsequent prepare session error: got %v", err)
	}
}
