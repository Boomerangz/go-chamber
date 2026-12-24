package antigravity

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestMain(m *testing.M) {
	if os.Getenv("GO_WANT_FAKE_AGY") == "1" {
		runHelperFakeAgy()
		return
	}
	os.Exit(m.Run())
}

func testFactory(t *testing.T, scenario string) *Factory {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return &Factory{
		Binary: exe,
		Env: []string{
			"GO_WANT_FAKE_AGY=1",
			"FAKE_AGY_SCENARIO=" + scenario,
		},
	}
}

func startTestRuntime(t *testing.T, f *Factory, sessionID, cwd string) app.AgentRuntime {
	t.Helper()
	rt, err := f.Start(context.Background(), app.StartRequest{
		SessionID: domain.SessionID(sessionID),
		Agent:     domain.AgentAntigravity,
		Cwd:       cwd,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	return rt
}

func TestRuntimeStreamingPermissionAllowSessionAndDeny(t *testing.T) {
	f := testFactory(t, "permission")
	rt := startTestRuntime(t, f, "s-perm", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := rt.Send(ctx, "t1", "ask-perm"); err != nil {
		t.Fatal(err)
	}

	var reqID domain.RequestID
	for reqID == "" {
		select {
		case ev := <-rt.Events():
			if ev.Type == domain.EventRequestOpened {
				reqID = ev.Request.ID
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for permission request")
		}
	}

	// Approve for the session: an identical command auto-approves, while a DIFFERENT command must still ask!
	if err := rt.Respond(ctx, reqID, app.RequestAnswer{Allow: true, AllowForSession: true}); err != nil {
		t.Fatal(err)
	}
	waitTurnEnd(t, ctx, rt)

	if err := rt.Send(ctx, "t2", "ask-perm"); err != nil {
		t.Fatal(err)
	}
	for {
		ev := nextEvent(t, ctx, rt)
		if ev.Type == domain.EventRequestOpened {
			t.Fatalf("expected session grant to auto-approve identical command, got %+v", ev.Request)
		}
		if ev.Type == domain.EventTurnEnded {
			if ev.Result == nil || !strings.Contains(ev.Result.Text, "allowed") {
				t.Fatalf("unexpected turn 2 result: %+v", ev.Result)
			}
			break
		}
	}

	// A different command ("rm -rf /tmp/x") must NOT be auto-approved by the "uname -s" grant!
	if err := rt.Send(ctx, "t3", "ask-other-perm"); err != nil {
		t.Fatal(err)
	}
	var secondReqID domain.RequestID
	for secondReqID == "" {
		ev := nextEvent(t, ctx, rt)
		if ev.Type == domain.EventRequestOpened {
			secondReqID = ev.Request.ID
		}
	}
	if err := rt.Respond(ctx, secondReqID, app.RequestAnswer{Allow: false}); err != nil {
		t.Fatal(err)
	}
	waitTurnEnd(t, ctx, rt)
}

func TestFullAccessProcessAndModeChanges(t *testing.T) {
	for _, mode := range []string{"", "auto", "full-access"} {
		t.Run(mode, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "mode")
			f := testFactory(t, "")
			f.Env = append(f.Env, "FAKE_AGY_MODE_LOG="+log)
			raw, err := f.Start(context.Background(), app.StartRequest{SessionID: "s", Agent: domain.AgentAntigravity, Cwd: t.TempDir(), PermissionMode: mode})
			if err != nil {
				t.Fatal(err)
			}
			rt := raw.(*Runtime)
			defer rt.Close()
			gotFlag := false
			for _, arg := range rt.cmd.Args {
				if arg == "--dangerously-skip-permissions" {
					gotFlag = true
				}
			}
			if gotFlag != (mode == "full-access") {
				t.Fatalf("args = %v", rt.cmd.Args)
			}
			if mode == "full-access" {
				got, err := os.ReadFile(log)
				if err != nil || string(got) != "default" {
					t.Fatalf("ACP mode = %q, %v", got, err)
				}
			}
			target := "full-access"
			if mode == "full-access" {
				target = ""
			}
			if err := rt.SetPermissionMode(context.Background(), target); !errors.Is(err, app.ErrRestartRequired) {
				t.Fatalf("switch to %s: %v", target, err)
			}
		})
	}
}

func TestFullAccessResumeResetsACPMode(t *testing.T) {
	log := filepath.Join(t.TempDir(), "mode")
	f := testFactory(t, "")
	f.Env = append(f.Env, "FAKE_AGY_MODE_LOG="+log)
	raw, err := f.Start(context.Background(), app.StartRequest{SessionID: "s", Agent: domain.AgentAntigravity, Cwd: t.TempDir(), NativeID: "existing", PermissionMode: "full-access"})
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if got := raw.NativeID(); got != "existing" {
		t.Fatalf("native ID = %q", got)
	}
	got, err := os.ReadFile(log)
	if err != nil || string(got) != "default" {
		t.Fatalf("ACP mode = %q, %v", got, err)
	}
}

func TestRuntimeResumeForkModelModeImagesAndInterrupt(t *testing.T) {
	cwd := t.TempDir()
	f := testFactory(t, "")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rt, err := f.Start(ctx, app.StartRequest{
		SessionID:      "s1",
		Agent:          domain.AgentAntigravity,
		Cwd:            cwd,
		Model:          "gemini-4-carbon",
		Effort:         "medium",
		PermissionMode: "plan",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Close() }()

	if _, ok := rt.(app.RuntimeSettings); ok {
		t.Fatal("CLI adapter Runtime must not implement RuntimeSettings (would overwrite Default model/mode in SQLite)")
	}

	setter, ok := rt.(app.ModelSetter)
	if !ok {
		t.Fatal("Runtime must implement ModelSetter")
	}
	if err := setter.SetModel(ctx, "gemini-4-hydrogen", "low"); err != nil {
		t.Fatalf("SetModel: %v", err)
	}
	if err := setter.SetModel(ctx, "", ""); !errors.Is(err, app.ErrRestartRequired) {
		t.Fatalf("resetting to default model must request restart, got %v", err)
	}
	if modeSetter, ok := rt.(app.PermissionModeSetter); !ok {
		t.Fatal("Runtime must implement PermissionModeSetter")
	} else if err := modeSetter.SetPermissionMode(ctx, "auto"); err != nil {
		t.Fatalf("SetPermissionMode: %v", err)
	}

	// SendImages support
	imgPath := filepath.Join(cwd, "dot.png")
	if err := os.WriteFile(imgPath, []byte{0x89, 0x50, 0x4e, 0x47}, 0o600); err != nil {
		t.Fatal(err)
	}
	sender, ok := rt.(app.ImageSender)
	if !ok {
		t.Fatal("Runtime must implement ImageSender")
	}
	if err := sender.SendImages(ctx, "t-img", "describe", []app.Image{{Path: imgPath, MimeType: "image/png"}}); err != nil {
		t.Fatalf("SendImages: %v", err)
	}
	res := waitTurnEnd(t, ctx, rt)
	if !strings.Contains(res.Text, "images=1") {
		t.Fatalf("SendImages reply = %q", res.Text)
	}

	// Resume existing NativeID
	origNativeID := rt.NativeID()
	_ = rt.Close()
	resumed, err := f.Start(ctx, app.StartRequest{
		SessionID: "s1",
		Agent:     domain.AgentAntigravity,
		Cwd:       cwd,
		NativeID:  origNativeID,
	})
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	defer func() { _ = resumed.Close() }()
	if resumed.NativeID() != origNativeID {
		t.Fatalf("resumed NativeID = %q, want %q", resumed.NativeID(), origNativeID)
	}

	// Fork into new NativeID
	forked, err := f.Start(ctx, app.StartRequest{
		SessionID: "s-fork",
		Agent:     domain.AgentAntigravity,
		Cwd:       cwd,
		NativeID:  origNativeID,
		Fork:      true,
	})
	if err != nil {
		t.Fatalf("Fork: %v", err)
	}
	defer func() { _ = forked.Close() }()
	if forked.NativeID() == "" || forked.NativeID() == origNativeID {
		t.Fatalf("forked NativeID = %q, orig = %q", forked.NativeID(), origNativeID)
	}

	// Interrupt active turn
	if err := forked.Send(ctx, "t-slow", "slow"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(40 * time.Millisecond)
	if err := forked.Interrupt(ctx); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}
	endRes := waitTurnEnd(t, ctx, forked)
	if !endRes.Stopped {
		t.Fatalf("expected Stopped=true after Interrupt, got %+v", endRes)
	}
}

func TestFactoryModelsQuotasAccountsAndCommands(t *testing.T) {
	f := testFactory(t, "")
	ctx := context.Background()

	models, err := f.Models(ctx, domain.AgentAntigravity)
	if err != nil || len(models) == 0 {
		t.Fatalf("Models = %+v, %v", models, err)
	}
	refreshed, err := f.RefreshModels(ctx, domain.AgentAntigravity)
	if err != nil || len(refreshed) != len(models) {
		t.Fatalf("RefreshModels = %+v, %v", refreshed, err)
	}

	quota, err := f.RateLimits(ctx, domain.AgentAntigravity)
	if err != nil || quota.Agent != domain.AgentAntigravity || len(quota.Windows) == 0 {
		t.Fatalf("RateLimits = %+v, %v", quota, err)
	}

	acc, err := f.Account(ctx, domain.AgentAntigravity)
	if err != nil || !acc.LoggedIn || acc.AuthMode != "cli" {
		t.Fatalf("Account = %+v, %v", acc, err)
	}
	if _, err := f.StartLogin(ctx, domain.AgentAntigravity); !errors.Is(err, app.ErrAccountsUnsupported) {
		t.Fatalf("StartLogin = %v", err)
	}

	cmds, err := f.Commands(ctx, domain.AgentAntigravity, t.TempDir())
	if err != nil || len(cmds) == 0 {
		t.Fatalf("Commands = %+v, %v", cmds, err)
	}

	loggedOut := testFactory(t, "logged-out")
	outAcc, err := loggedOut.Account(ctx, domain.AgentAntigravity)
	if err != nil || outAcc.LoggedIn {
		t.Fatalf("logged-out Account = %+v, %v", outAcc, err)
	}
}

func TestQuotaErrorProducesExitQuotaInterruption(t *testing.T) {
	f := testFactory(t, "quota-exhausted")
	rt := startTestRuntime(t, f, "s-quota", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := rt.Send(ctx, "t-q", "hello"); err != nil {
		t.Fatal(err)
	}
	sawQuotaEvent := false
	var res *domain.TurnResult
	for res == nil {
		ev := nextEvent(t, ctx, rt)
		if ev.Type == domain.EventQuota && ev.Quota != nil && ev.Quota.Reached && !ev.Quota.ResetsAt().IsZero() {
			sawQuotaEvent = true
		}
		if ev.Type == domain.EventTurnEnded {
			res = ev.Result
		}
	}
	if !sawQuotaEvent {
		t.Fatal("expected EventQuota with Reached=true and ResetsAt before EventTurnEnded")
	}
	if res.InterruptionReason != domain.ExitQuota {
		t.Fatalf("expected ExitQuota, got %+v", res)
	}
}

func TestConcurrentModelFetchFailureCrashLifecycleCloseBackpressureAndLCSDiff(t *testing.T) {
	ctx := context.Background()

	// P0 #1: Concurrent Models() calls when first fails on empty cache must not panic with unlock of unlocked mutex.
	failing := testFactory(t, "slow-models-fail")
	errs := make(chan error, 4)
	for range 4 {
		go func() {
			_, err := failing.Models(ctx, domain.AgentAntigravity)
			errs <- err
		}()
	}
	for range 4 {
		if err := <-errs; err == nil {
			t.Fatal("expected model error, got nil")
		}
	}

	// P0 #2: Unexpected process crash mid-turn must emit ExitCrashed and close Events() without Close() being called.
	crashF := testFactory(t, "crash-mid-turn")
	crashRT, err := crashF.Start(ctx, app.StartRequest{SessionID: "s-crash", Agent: domain.AgentAntigravity, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := crashRT.Send(ctx, "t-crash", "boom"); err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var crashRes *domain.TurnResult
	closed := false
	for !closed {
		select {
		case ev, ok := <-crashRT.Events():
			if !ok {
				closed = true
				break
			}
			if ev.Type == domain.EventTurnEnded {
				crashRes = ev.Result
			}
		case <-waitCtx.Done():
			t.Fatal("timed out waiting for crash turn end and Events() close")
		}
	}
	if crashRes == nil || crashRes.InterruptionReason != domain.ExitCrashed {
		t.Fatalf("expected ExitCrashed on unexpected process exit, got %+v", crashRes)
	}

	// P0 #3: Flooding > 200 chunks without draining Events() and calling Close() must not deadlock.
	floodRT, err := testFactory(t, "flood").Start(ctx, app.StartRequest{SessionID: "s-flood", Agent: domain.AgentAntigravity, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := floodRT.Send(ctx, "t-flood", "flood"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)
	closeDone := make(chan struct{})
	go func() {
		_ = floodRT.Close()
		close(closeDone)
	}()
	select {
	case <-closeDone:
	case <-time.After(3 * time.Second):
		t.Fatal("Close() deadlocked while Events() buffer was full")
	}

	// P1 #9: buildUnifiedDiff preserves shared context lines via LCS instead of marking all lines deleted/added.
	oldSrc := "line1\nline2\nline3\nline4\nline5\n"
	newSrc := "line1\nline2\nchanged3\nline4\nline5\n"
	diff := buildUnifiedDiff(oldSrc, newSrc)
	if !strings.Contains(diff, " line2\n-line3\n+changed3\n line4") {
		t.Fatalf("expected LCS context diff, got:\n%s", diff)
	}
	if buildUnifiedDiff("same\n", "same\n") != "" {
		t.Fatal("identical text should produce empty diff")
	}

	// P3 #20 & #21: boundedStderr ring keeps tail without wiping prior error; 429 in port is not a quota error.
	var ring boundedStderr
	prefix := "STACK_HEAD:" + strings.Repeat("a", 16<<10-20)
	_, _ = ring.Write([]byte(prefix))
	_, _ = ring.Write([]byte("\n"))
	if len(ring.String()) < 1000 {
		t.Fatalf("boundedStderr wiped buffer on single newline: len=%d", len(ring.String()))
	}
	if isQuotaError(errors.New("dial tcp 127.0.0.1:7429: connection refused")) {
		t.Fatal("port 7429 must not be misclassified as quota error")
	}
	if !isQuotaError(errors.New("HTTP 429: rate limited")) {
		t.Fatal("HTTP 429 must be classified as quota error")
	}
}

func TestCLIMissingStaleModelsPlanAndEdgePaths(t *testing.T) {
	ctx := context.Background()

	// Missing binary paths
	missing := &Factory{Binary: "/nonexistent/path/to/agy-missing"}
	if _, err := missing.Start(ctx, app.StartRequest{SessionID: "s", Agent: domain.AgentAntigravity}); !errors.Is(err, domain.ErrCLIMissing) {
		t.Fatalf("Start missing err = %v", err)
	}
	if _, err := missing.Models(ctx, domain.AgentAntigravity); !errors.Is(err, domain.ErrCLIMissing) {
		t.Fatalf("Models missing err = %v", err)
	}
	if _, err := missing.RateLimits(ctx, domain.AgentAntigravity); !errors.Is(err, domain.ErrCLIMissing) {
		t.Fatalf("RateLimits missing err = %v", err)
	}
	if acc, err := missing.Account(ctx, domain.AgentAntigravity); err != nil || !acc.CLIMissing {
		t.Fatalf("Account missing = %+v, %v", acc, err)
	}

	// Stale fallback when cached models exist and refresh fails
	f := testFactory(t, "")
	initial, err := f.Models(ctx, domain.AgentAntigravity)
	if err != nil || len(initial) == 0 {
		t.Fatalf("initial Models = %+v, %v", initial, err)
	}
	f.Env = []string{"GO_WANT_FAKE_AGY=1", "FAKE_AGY_SCENARIO=logged-out"}
	stale, err := f.RefreshModels(ctx, domain.AgentAntigravity)
	if err != nil || len(stale) == 0 || !stale[0].Stale {
		t.Fatalf("expected Stale=true fallback, got %+v, %v", stale, err)
	}

	// Mapper plan, edit_file, Steer, StopTask, Respond unknown ID
	rt := startTestRuntime(t, testFactory(t, "permission"), "s-edge", t.TempDir())
	if err := rt.Steer(ctx, "hi"); !errors.Is(err, app.ErrNoActiveTurn) {
		t.Fatalf("idle Steer err = %v", err)
	}
	if err := rt.StopTask(ctx, "task-1"); err != nil {
		t.Fatalf("StopTask err = %v", err)
	}
	if err := rt.Respond(ctx, "unknown", app.RequestAnswer{}); !errors.Is(err, app.ErrRequestNotFound) {
		t.Fatalf("Respond unknown err = %v", err)
	}
	if err := rt.Send(ctx, "t-deny", "ask-perm"); err != nil {
		t.Fatal(err)
	}
	if err := rt.Steer(ctx, "mid-turn"); err == nil || errors.Is(err, app.ErrNoActiveTurn) {
		t.Fatalf("running Steer err = %v", err)
	}
	var reqID domain.RequestID
	for reqID == "" {
		ev := nextEvent(t, ctx, rt)
		if ev.Type == domain.EventRequestOpened {
			reqID = ev.Request.ID
		}
	}
	if err := rt.Respond(ctx, reqID, app.RequestAnswer{Allow: false, Message: "rejected"}); err != nil {
		t.Fatal(err)
	}
	endRes := waitTurnEnd(t, ctx, rt)
	if endRes.PermissionDenials != 1 || !strings.Contains(endRes.Text, "denied") {
		t.Fatalf("denied result = %+v", endRes)
	}

	// Plan and edit_file diff mapping
	m := newMapper("s-plan")
	_ = m.beginTurn("t-plan")
	planEvs := m.handleUpdate(sessionUpdate{
		SessionUpdate: "plan",
		Entries: []struct {
			Content string `json:"content"`
			Status  string `json:"status"`
		}{
			{Content: "Step one", Status: "completed"},
			{Content: "Step two", Status: "in_progress"},
		},
	}, false)
	if len(planEvs) == 0 || planEvs[len(planEvs)-1].Item.Kind != domain.ItemPlan {
		t.Fatalf("plan events = %+v", planEvs)
	}
	editEvs := m.handleUpdate(sessionUpdate{
		SessionUpdate: "tool_call",
		ToolCallID:    "tc-edit",
		Name:          "edit_file",
		Kind:          "edit",
		Status:        "completed",
		RawInput:      json.RawMessage(`{"Path":"/w/a.go","Target":"old","Replacement":"new"}`),
		Content:       rawOrSlice(`[{"type":"diff","path":"/w/a.go","oldText":"old","newText":"new"}]`),
	}, false)
	if len(editEvs) == 0 || editEvs[len(editEvs)-1].Item.Kind != domain.ItemFileChange {
		t.Fatalf("edit events = %+v", editEvs)
	}

	// Protocol error branches & stderr ring buffer
	if _, err := parseUsageJSON([]byte("not-json"), time.Now()); err == nil {
		t.Fatal("expected parse error")
	}
	if _, err := parseUsageJSON([]byte(`{"status":"FAILED"}`), time.Now()); err == nil {
		t.Fatal("expected status error")
	}
	if _, err := parseUsageJSON([]byte(`{"status":"SUCCESS","command":{"data":{"groups":[]}}}`), time.Now()); err == nil {
		t.Fatal("expected empty buckets error")
	}
	var fallbackSess sessionResult
	fallbackSess.Models.CurrentModelID = "gemini-4-neon-high"
	fallbackSess.Models.AvailableModels = []struct {
		ModelID string `json:"modelId"`
		Name    string `json:"name"`
	}{
		{ModelID: "gemini-4-neon-high", Name: "Gemini Neon (High)"},
		{ModelID: "claude-sonnet-5-5-medium", Name: "Claude Sonnet 5.5 (Medium)"},
	}
	fbModels := parseModelsFromSession(fallbackSess, time.Now())
	if len(fbModels) != 2 || !fbModels[0].Default || fbModels[1].Provider != "anthropic" || fbModels[1].ContextWindow != 200_000 {
		t.Fatalf("fallback models = %+v", fbModels)
	}
	var sb boundedStderr
	_, _ = sb.Write([]byte(strings.Repeat("x", 17<<10)))
	_, _ = sb.Write([]byte("tail"))
	if !strings.HasSuffix(sb.String(), "tail") {
		t.Fatalf("boundedStderr = %q", sb.String())
	}
}

func nextEvent(t *testing.T, ctx context.Context, rt app.AgentRuntime) domain.Event {
	t.Helper()
	select {
	case ev, ok := <-rt.Events():
		if !ok {
			t.Fatal("events closed unexpectedly")
		}
		if err := ev.Valid(); err != nil {
			t.Fatalf("invalid event %+v: %v", ev, err)
		}
		return ev
	case <-ctx.Done():
		t.Fatal("timed out waiting for event")
		return domain.Event{}
	}
}

func waitTurnEnd(t *testing.T, ctx context.Context, rt app.AgentRuntime) *domain.TurnResult {
	t.Helper()
	for {
		ev := nextEvent(t, ctx, rt)
		if ev.Type == domain.EventTurnEnded {
			return ev.Result
		}
	}
}

// runHelperFakeAgy is a minimal in-process ACP/CLI fake invoked via TestMain.
func runHelperFakeAgy() {
	scenario := os.Getenv("FAKE_AGY_SCENARIO")
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "usage" {
		if scenario == "logged-out" {
			_, _ = fmt.Fprintln(os.Stderr, "not logged in: run agy login")
			os.Exit(1)
		}
		_, _ = fmt.Println(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"id":"g5","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":0.8,"reset_time":"2026-12-22T18:00:00Z"}]}]}}}`)
		os.Exit(0)
	}
	if len(args) > 0 && args[0] == "models" {
		if scenario == "logged-out" {
			os.Exit(1)
		}
		if scenario == "slow-models-fail" {
			time.Sleep(40 * time.Millisecond)
			os.Exit(1)
		}
		_, _ = fmt.Print("\r⠋ Fetching...\rgemini-4-neon-high  Gemini Neon (High)\ngemini-4-neon-low   Gemini Neon (Low)\ngemini-4-carbon-medium  Gemini Carbon (Medium)\ngemini-4-hydrogen-low  Gemini Hydrogen (Low)\n")
		os.Exit(0)
	}
	if len(args) == 0 || args[0] != "acp" {
		os.Exit(2)
	}

	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64<<10), 2<<20)
	cancelled := make(chan struct{}, 1)
	permReplies := make(chan string, 1)

	type rpcMsg struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id,omitempty"`
		Method  string          `json:"method,omitempty"`
		Params  json.RawMessage `json:"params,omitempty"`
		Result  json.RawMessage `json:"result,omitempty"`
	}

	write := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = os.Stdout.Write(append(b, '\n'))
	}

	configOpts := func(model, effort, mode string) []map[string]any {
		return []map[string]any{
			{"id": "model", "name": "Model", "category": "model", "type": "select", "currentValue": model, "options": []map[string]any{
				{"value": "gemini-4-neon", "name": "Gemini Neon"},
				{"value": "gemini-4-carbon", "name": "Gemini Carbon"},
				{"value": "gemini-4-hydrogen", "name": "Gemini Hydrogen"},
			}},
			{"id": "thought_level", "name": "Thinking Level", "category": "thought_level", "type": "select", "currentValue": effort, "options": []map[string]any{
				{"value": "low", "name": "Low"},
				{"value": "medium", "name": "Medium"},
				{"value": "high", "name": "High"},
			}},
			{"id": "mode", "name": "Mode", "category": "mode", "type": "select", "currentValue": mode, "options": []map[string]any{
				{"value": "default", "name": "Default"},
				{"value": "accept-edits", "name": "Accept edits"},
				{"value": "auto", "name": "Auto"},
				{"value": "plan", "name": "Plan"},
			}},
		}
	}

	curModel, curEffort, curMode := "gemini-4-neon", "high", "default"
	seq := 0

	msgs := make(chan rpcMsg, 16)
	go func() {
		for sc.Scan() {
			var m rpcMsg
			if json.Unmarshal(sc.Bytes(), &m) == nil {
				if m.Method == "session/cancel" {
					select {
					case cancelled <- struct{}{}:
					default:
					}
					continue
				}
				if m.Method == "" && len(m.Result) > 0 {
					var pr struct {
						Outcome struct {
							OptionID string `json:"optionId"`
						} `json:"outcome"`
					}
					_ = json.Unmarshal(m.Result, &pr)
					permReplies <- pr.Outcome.OptionID
					continue
				}
				msgs <- m
			}
		}
		close(msgs)
	}()

	for m := range msgs {
		switch m.Method {
		case "initialize":
			write(map[string]any{
				"jsonrpc": "2.0", "id": m.ID,
				"result": map[string]any{
					"protocolVersion": 1,
					"agentInfo":       map[string]any{"name": "Antigravity ACP Server", "version": "1.6.2"},
					"agentCapabilities": map[string]any{
						"loadSession":         true,
						"promptCapabilities":  map[string]any{"image": true},
						"sessionCapabilities": map[string]any{"fork": map[string]any{}, "load": map[string]any{}},
					},
				},
			})
		case "session/new":
			seq++
			sid := fmt.Sprintf("fake-agy-%d", seq)
			write(map[string]any{
				"jsonrpc": "2.0", "id": m.ID,
				"result": map[string]any{
					"sessionId":     sid,
					"configOptions": configOpts(curModel, curEffort, curMode),
					"_meta":         map[string]any{"antigravity": map[string]any{"tier": map[string]any{"name": "Google AI Pro"}}},
				},
			})
		case "session/load":
			var p struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(m.Params, &p)
			write(map[string]any{
				"jsonrpc": "2.0", "method": "session/update",
				"params": map[string]any{"sessionId": p.SessionID, "update": map[string]any{
					"sessionUpdate": "agent_message_chunk",
					"content":       map[string]any{"type": "text", "text": "old replayed message"},
					"messageId":     "old-1",
				}},
			})
			write(map[string]any{
				"jsonrpc": "2.0", "id": m.ID,
				"result": map[string]any{
					"sessionId":     p.SessionID,
					"configOptions": configOpts(curModel, curEffort, curMode),
				},
			})
		case "session/fork":
			seq++
			sid := fmt.Sprintf("fake-agy-fork-%d", seq)
			write(map[string]any{
				"jsonrpc": "2.0", "id": m.ID,
				"result": map[string]any{
					"sessionId":     sid,
					"configOptions": configOpts(curModel, curEffort, curMode),
				},
			})
		case "session/set_config_option":
			var p struct {
				ConfigID string `json:"configId"`
				Value    string `json:"value"`
			}
			_ = json.Unmarshal(m.Params, &p)
			switch p.ConfigID {
			case "model":
				curModel = p.Value
			case "thought_level":
				curEffort = p.Value
			case "mode":
				curMode = p.Value
				if log := os.Getenv("FAKE_AGY_MODE_LOG"); log != "" {
					_ = os.WriteFile(log, []byte(p.Value), 0600)
				}
			}
			write(map[string]any{
				"jsonrpc": "2.0", "id": m.ID,
				"result": map[string]any{"configOptions": configOpts(curModel, curEffort, curMode)},
			})
		case "session/prompt":
			var p struct {
				SessionID string `json:"sessionId"`
				Prompt    []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"prompt"`
			}
			_ = json.Unmarshal(m.Params, &p)
			var text string
			images := 0
			for _, b := range p.Prompt {
				if b.Type == "image" {
					images++
				} else {
					text += b.Text
				}
			}
			if scenario == "quota-exhausted" {
				write(map[string]any{
					"jsonrpc": "2.0", "id": m.ID,
					"error": map[string]any{"code": -32000, "message": "Resource exhausted: weekly quota limit reached"},
				})
				continue
			}
			if scenario == "crash-mid-turn" {
				write(map[string]any{
					"jsonrpc": "2.0", "method": "session/update",
					"params": map[string]any{"sessionId": p.SessionID, "update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]any{"type": "text", "text": "partial before crash"},
						"messageId":     "msg-crash",
					}},
				})
				_, _ = fmt.Fprintln(os.Stderr, "panic: simulated agy crash")
				os.Exit(2)
			}
			if scenario == "flood" {
				for i := range 260 {
					write(map[string]any{
						"jsonrpc": "2.0", "method": "session/update",
						"params": map[string]any{"sessionId": p.SessionID, "update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"type": "text", "text": fmt.Sprintf("chunk-%d ", i)},
							"messageId":     fmt.Sprintf("m-%d", i),
						}},
					})
				}
				<-cancelled
				continue
			}
			if text == "slow" {
				<-cancelled
				write(map[string]any{
					"jsonrpc": "2.0", "id": m.ID,
					"result": map[string]any{"stopReason": "cancelled"},
				})
				continue
			}
			reply := fmt.Sprintf("echo:%s images=%d", text, images)
			if scenario == "permission" && (text == "ask-perm" || text == "ask-other-perm") {
				cmdLine := "uname -s"
				if text == "ask-other-perm" {
					cmdLine = "rm -rf /tmp/danger"
				}
				write(map[string]any{
					"jsonrpc": "2.0", "id": "perm-1", "method": "session/request_permission",
					"params": map[string]any{
						"sessionId": p.SessionID,
						"toolCall": map[string]any{
							"toolCallId": "tc-1", "name": "run_command", "kind": "execute", "status": "pending",
							"rawInput": map[string]any{"CommandLine": cmdLine, "toolSummary": "Run command"},
						},
						"options": []map[string]any{
							{"optionId": "allow", "name": "Allow", "kind": "allow_once"},
							{"optionId": "deny", "name": "Deny", "kind": "reject_once"},
						},
					},
				})
				choice := <-permReplies
				if choice == "allow" {
					reply = "allowed"
				} else {
					reply = "denied"
				}
			}
			write(map[string]any{
				"jsonrpc": "2.0", "method": "session/update",
				"params": map[string]any{"sessionId": p.SessionID, "update": map[string]any{
					"sessionUpdate": "agent_message_chunk",
					"content":       map[string]any{"type": "text", "text": reply},
					"messageId":     "msg-1",
				}},
			})
			write(map[string]any{
				"jsonrpc": "2.0", "id": m.ID,
				"result": map[string]any{
					"stopReason": "end_turn",
					"usage":      map[string]any{"inputTokens": 10, "outputTokens": 5, "totalTokens": 15},
				},
			})
		}
	}
}
