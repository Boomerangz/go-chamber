package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/igorzygin/go-chamber/internal/adapters/hooks"
	"github.com/igorzygin/go-chamber/internal/adapters/mcpclient"
	"github.com/igorzygin/go-chamber/internal/adapters/nativetools"
	"github.com/igorzygin/go-chamber/internal/adapters/sqlite"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativeSettingsEndpointsCompactionHooksMCPTestSkillsAndSessionOverrides(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "chamber.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	projDir := t.TempDir()
	userSkills := t.TempDir()
	if err := os.MkdirAll(filepath.Join(projDir, ".agents", "skills", "deploy"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, ".agents", "skills", "deploy", "SKILL.md"), []byte("---\nname: deploy\ndescription: Deploy helper\n---\nRun deploy.\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	sessSnap := domain.SessionSnapshot{ID: "sess-1", Agent: domain.AgentNative, Cwd: projDir}
	if err := store.Sessions().Save(ctx, sessSnap); err != nil {
		t.Fatal(err)
	}

	sameRoot := func(_ context.Context, d string) (string, error) { return d, nil }
	compSvc := nativecore.NewNativeCompactionSettings(store.NativeCompaction(), store.Sessions(), sameRoot)
	hooksSvc := nativecore.NewNativeHooksSettings(store.NativeHooks(), store.Sessions(), sameRoot)
	mcpSvc := nativecore.NewNativeMCPSettings(store.NativeMCP(), store.Sessions(), sameRoot, nil).
		WithSessionOverrides(store.NativeSessionOverrides())
	skillSvc := &nativetools.SkillService{ExtraRoots: []string{userSkills}, UserRoot: userSkills, Prefs: store.NativeSkillPrefs()}
	sessionSvc := nativecore.NewNativeSessionSettings(nativecore.NativeSessionSettingsConfig{
		Repo:        store.NativeSessionOverrides(),
		Sessions:    store.Sessions(),
		ProjectRoot: sameRoot,
		Compaction:  compSvc,
		Hooks:       hooksSvc,
		MCP:         mcpSvc,
		Skills:      skillSvc,
	})

	h := NewServer(Config{
		Token:            "secret",
		Sessions:         stubSessionLookup{snap: sessSnap},
		NativeCompaction: compSvc,
		NativeHooks:      hooksSvc,
		NativeHookTester: func(c context.Context, hook domain.PresetHook, cwd, tool string) any {
			return hooks.Test(c, hook, cwd, tool)
		},
		NativeMCP: mcpSvc,
		NativeMCPInspector: func(c context.Context, cfg domain.MCPConnection, cwd string) any {
			return mcpclient.Inspect(c, cfg, cwd, nil)
		},
		NativeSkills:          skillSvc,
		NativeSessionSettings: sessionSvc,
		ProjectRoot:           sameRoot,
	})

	reqJSON := func(method, target string, payload any) *httptest.ResponseRecorder {
		var body []byte
		if payload != nil {
			var err error
			body, err = json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, target, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer secret")
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Compaction GET & PUT (personal + project)
	rec := reqJSON(http.MethodPut, "/api/native/compaction/personal?session=sess-1", map[string]any{
		"enabled": true, "thresholdPercent": 75, "clearToolOutputs": false,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT compaction personal = %d: %s", rec.Code, rec.Body.String())
	}
	var compView nativecore.NativeCompactionView
	if err := json.Unmarshal(rec.Body.Bytes(), &compView); err != nil || compView.Effective.ThresholdPercent != 75 || compView.Effective.ClearToolOutputs {
		t.Fatalf("compView = %+v, err=%v", compView, err)
	}

	// 2. Standalone Hook PUT, LIST, TEST, DELETE
	rec = reqJSON(http.MethodPut, "/api/native/hooks/personal/lint?session=sess-1", map[string]any{
		"name":           "Lint check",
		"event":          "tool.before",
		"command":        "/bin/sh",
		"args":           []string{"-c", `printf '{"decision":"allow"}'`},
		"timeoutSeconds": 5,
		"tools":          []string{"bash"},
		"enabled":        true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT hook = %d: %s", rec.Code, rec.Body.String())
	}
	rec = reqJSON(http.MethodPost, "/api/native/hooks/test?session=sess-1", map[string]any{
		"hook": map[string]any{
			"event":   "tool.before",
			"command": "/bin/sh",
			"args":    []string{"-c", `printf '{"decision":"deny","reason":"nope"}'`},
			"tools":   []string{"bash"},
		},
		"toolName": "bash",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST hook test = %d: %s", rec.Code, rec.Body.String())
	}
	var hookRes hooks.TestResult
	if err := json.Unmarshal(rec.Body.Bytes(), &hookRes); err != nil || !hookRes.OK || hookRes.Decision != "deny" {
		t.Fatalf("hookRes = %+v, err=%v", hookRes, err)
	}

	// 3. Project-scoped skill toggle
	rec = reqJSON(http.MethodPatch, "/api/native/skills/deploy/enabled?session=sess-1", map[string]any{
		"scope": "project", "enabled": false,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH skill project = %d: %s", rec.Code, rec.Body.String())
	}

	// 4. MCP save & inspect test
	rec = reqJSON(http.MethodPut, "/api/native/mcp/personal/broken?session=sess-1", map[string]any{
		"command": "/nonexistent/mcp-bin", "enabled": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT mcp = %d: %s", rec.Code, rec.Body.String())
	}
	rec = reqJSON(http.MethodPost, "/api/native/mcp/test?session=sess-1", map[string]any{
		"scope": "personal", "name": "broken",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST mcp test = %d: %s", rec.Code, rec.Body.String())
	}
	var mcpRes mcpclient.InspectResult
	if err := json.Unmarshal(rec.Body.Bytes(), &mcpRes); err != nil || mcpRes.OK || mcpRes.Error == "" {
		t.Fatalf("mcpRes = %+v, err=%v", mcpRes, err)
	}

	// 5. Session native-settings GET, PUT, DELETE
	rec = reqJSON(http.MethodGet, "/api/sessions/sess-1/native-settings", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET session native-settings = %d: %s", rec.Code, rec.Body.String())
	}
	rec = reqJSON(http.MethodPut, "/api/sessions/sess-1/native-settings", map[string]any{
		"compaction": map[string]any{"enabled": false, "thresholdPercent": 85},
		"skills":     map[string]bool{"deploy": true},
		"mcp":        map[string]bool{"broken": false},
		"hooks":      map[string]bool{"hook:lint": false},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT session native-settings = %d: %s", rec.Code, rec.Body.String())
	}
	var sessView nativecore.NativeSessionSettingsView
	if err := json.Unmarshal(rec.Body.Bytes(), &sessView); err != nil {
		t.Fatalf("unmarshal sessView: %v", err)
	}
	if !sessView.HasOverrides || sessView.Compaction.Effective.Enabled || sessView.Compaction.Effective.ThresholdPercent != 85 {
		t.Fatalf("sessView compaction = %+v", sessView.Compaction)
	}
	if len(sessView.Skills) != 1 || !sessView.Skills[0].Enabled || sessView.Skills[0].DefaultEnabled {
		t.Fatalf("sessView skills = %+v", sessView.Skills)
	}
	if len(sessView.MCP) != 1 || sessView.MCP[0].Enabled {
		t.Fatalf("sessView mcp = %+v", sessView.MCP)
	}
	if len(sessView.Hooks) != 1 || sessView.Hooks[0].Enabled {
		t.Fatalf("sessView hooks = %+v", sessView.Hooks)
	}

	rec = reqJSON(http.MethodDelete, "/api/sessions/sess-1/native-settings", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE session native-settings = %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &sessView); err != nil || sessView.HasOverrides {
		t.Fatalf("after reset sessView = %+v, err=%v", sessView, err)
	}
}

type stubSessionLookup struct {
	Sessions
	snap domain.SessionSnapshot
}

func (s stubSessionLookup) GetSession(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	if id == s.snap.ID {
		return s.snap, nil
	}
	return domain.SessionSnapshot{}, domain.ErrInvalidSession
}
