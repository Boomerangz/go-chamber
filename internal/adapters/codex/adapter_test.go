package codex

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

var fakeBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "fakecodex")
	if err != nil {
		panic(err)
	}
	fakeBin = filepath.Join(dir, "codex")
	out, err := exec.Command("go", "build", "-o", fakeBin, "../../../testutil/fakecodex").CombinedOutput()
	if err != nil {
		_, _ = os.Stderr.WriteString("build fakecodex: " + err.Error() + "\n" + string(out))
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func startCodex(t *testing.T, req app.StartRequest, env ...string) *Runtime {
	t.Helper()
	f := &Factory{Binary: fakeBin, Env: env, Stderr: os.Stderr, InitTimeout: 10 * time.Second}
	if req.SessionID == "" {
		req.SessionID = "s1"
	}
	if req.Cwd == "" {
		req.Cwd = t.TempDir()
	}
	rt, err := f.Start(context.Background(), req)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	concrete := rt.(*Runtime)
	t.Cleanup(func() {
		_ = concrete.Close()
		f.Close()
	})
	return concrete
}

func drainCodex(t *testing.T, rt *Runtime, done func(domain.Event) bool) []domain.Event {
	t.Helper()
	var out []domain.Event
	timeout := time.After(10 * time.Second)
	for {
		select {
		case ev, ok := <-rt.Events():
			if !ok {
				return out
			}
			out = append(out, ev)
			if done(ev) {
				return out
			}
		case <-timeout:
			t.Fatalf("timed out; got %+v", out)
		}
	}
}

func TestCodexEchoTurn(t *testing.T) {
	rt := startCodex(t, app.StartRequest{})
	if !strings.HasPrefix(rt.NativeID(), "thread-") {
		t.Fatalf("native = %q", rt.NativeID())
	}
	if err := rt.Send(context.Background(), "t1", "hi"); err != nil {
		t.Fatal(err)
	}
	events := drainCodex(t, rt, func(ev domain.Event) bool { return ev.Type == domain.EventTurnEnded })
	var assistant *domain.Item
	var text string
	for _, ev := range events {
		if ev.Type == domain.EventTextDelta {
			text += ev.Delta.Text
		}
		if ev.Item != nil && ev.Item.Kind == domain.ItemAssistantMessage {
			assistant = ev.Item
		}
	}
	if !strings.Contains(text, "echo: hi") {
		t.Fatalf("streamed = %q", text)
	}
	if assistant == nil || assistant.Status != domain.ItemCompleted {
		t.Fatalf("assistant = %+v", assistant)
	}
	if events[len(events)-1].Result.Text != "echo: hi" {
		t.Fatalf("result = %+v", events[len(events)-1].Result)
	}
}

func TestCodexResumeKeepsThreadID(t *testing.T) {
	rt := startCodex(t, app.StartRequest{NativeID: "thread-42"})
	if rt.NativeID() != "thread-42" {
		t.Fatalf("native = %q", rt.NativeID())
	}
}

func TestCodexForkStartsANewThread(t *testing.T) {
	rt := startCodex(t, app.StartRequest{NativeID: "thread-42", Fork: true})
	if rt.NativeID() == "thread-42" || !strings.HasPrefix(rt.NativeID(), "thread-") {
		t.Fatalf("native = %q", rt.NativeID())
	}
	if err := rt.Send(context.Background(), "t1", "hi"); err != nil {
		t.Fatal(err)
	}
	drainCodex(t, rt, func(ev domain.Event) bool { return ev.Type == domain.EventTurnEnded })
}

func TestCodexSharedServerAcrossThreads(t *testing.T) {
	f := &Factory{Binary: fakeBin, Stderr: os.Stderr, InitTimeout: 10 * time.Second}
	t.Cleanup(f.Close)
	a, err := f.Start(context.Background(), app.StartRequest{SessionID: "a", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.Start(context.Background(), app.StartRequest{SessionID: "b", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ra, rb := a.(*Runtime), b.(*Runtime)
	if ra.NativeID() == rb.NativeID() {
		t.Fatal("threads must differ")
	}
	if err := ra.Send(context.Background(), "t", "one"); err != nil {
		t.Fatal(err)
	}
	if err := rb.Send(context.Background(), "t", "two"); err != nil {
		t.Fatal(err)
	}
	drainCodex(t, ra, func(ev domain.Event) bool { return ev.Type == domain.EventTurnEnded })
	drainCodex(t, rb, func(ev domain.Event) bool { return ev.Type == domain.EventTurnEnded })
}

func TestCodexPermissionApproval(t *testing.T) {
	rt := startCodex(t, app.StartRequest{}, "FAKECODEX_MODE=permission")
	if err := rt.Send(context.Background(), "t1", "rm -rf x"); err != nil {
		t.Fatal(err)
	}
	events := drainCodex(t, rt, func(ev domain.Event) bool { return ev.Type == domain.EventRequestOpened })
	var req *domain.Request
	for _, ev := range events {
		if ev.Request != nil {
			req = ev.Request
		}
	}
	if req == nil || req.Kind != domain.RequestPermission {
		t.Fatalf("request = %+v", req)
	}
	if err := rt.Respond(context.Background(), req.ID, app.RequestAnswer{Allow: true}); err != nil {
		t.Fatal(err)
	}
	res := drainCodex(t, rt, func(ev domain.Event) bool { return ev.Type == domain.EventTurnEnded })
	if last := res[len(res)-1].Result; last == nil || !strings.Contains(last.Text, "approved") {
		t.Fatalf("result = %+v", last)
	}
}

func TestCodexPermissionDecline(t *testing.T) {
	rt := startCodex(t, app.StartRequest{}, "FAKECODEX_MODE=permission")
	if err := rt.Send(context.Background(), "t1", "rm -rf x"); err != nil {
		t.Fatal(err)
	}
	req := waitCodexRequest(t, rt)
	if err := rt.Respond(context.Background(), req.ID, app.RequestAnswer{Allow: false}); err != nil {
		t.Fatal(err)
	}
	res := drainCodex(t, rt, func(ev domain.Event) bool { return ev.Type == domain.EventTurnEnded })
	if last := res[len(res)-1].Result; last == nil || last.Text != "denied" {
		t.Fatalf("result = %+v", last)
	}
}

func TestCodexQuestion(t *testing.T) {
	rt := startCodex(t, app.StartRequest{}, "FAKECODEX_MODE=question")
	if err := rt.Send(context.Background(), "t1", "ask me"); err != nil {
		t.Fatal(err)
	}
	req := waitCodexRequest(t, rt)
	if req.Kind != domain.RequestQuestion {
		t.Fatalf("request = %+v", req)
	}
	answer := app.RequestAnswer{Allow: true, Answers: map[string][]string{"Which option should we use?": {"Alpha"}}}
	if err := rt.Respond(context.Background(), req.ID, answer); err != nil {
		t.Fatal(err)
	}
	res := drainCodex(t, rt, func(ev domain.Event) bool { return ev.Type == domain.EventTurnEnded })
	if last := res[len(res)-1].Result; last == nil || !strings.Contains(last.Text, "Alpha") {
		t.Fatalf("result = %+v", last)
	}
}

func TestCodexInterruptAndUnknownRespond(t *testing.T) {
	rt := startCodex(t, app.StartRequest{})
	if err := rt.Send(context.Background(), "t1", "hi"); err != nil {
		t.Fatal(err)
	}
	if err := rt.Interrupt(context.Background()); err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	if err := rt.Respond(context.Background(), "missing", app.RequestAnswer{}); err == nil {
		t.Fatal("want error for unknown request")
	}
}

func TestCodexFactoryMissingBinary(t *testing.T) {
	f := &Factory{Binary: filepath.Join(t.TempDir(), "nope"), InitTimeout: time.Second}
	if _, err := f.Start(context.Background(), app.StartRequest{SessionID: "s", Cwd: t.TempDir()}); err == nil {
		t.Fatal("want error for missing binary")
	}
}

func waitCodexRequest(t *testing.T, rt *Runtime) *domain.Request {
	t.Helper()
	events := drainCodex(t, rt, func(ev domain.Event) bool { return ev.Type == domain.EventRequestOpened })
	for _, ev := range events {
		if ev.Request != nil {
			return ev.Request
		}
	}
	t.Fatalf("no request in %+v", events)
	return nil
}

func TestCodexFactoryDefaults(t *testing.T) {
	f := &Factory{}
	if f.binary() != "codex" {
		t.Fatalf("binary = %q", f.binary())
	}
	if f.stderr() != os.Stderr {
		t.Fatal("default stderr must be os.Stderr")
	}
}

func TestCodexDecisionBranches(t *testing.T) {
	cmd := pendingServerRequest{method: "item/commandExecution/requestApproval"}
	if res, _ := codexDecision(cmd, app.RequestAnswer{Allow: true, AllowForSession: true}); res.(map[string]any)["decision"] != "acceptForSession" {
		t.Fatalf("acceptForSession = %+v", res)
	}
	if res, _ := codexDecision(cmd, app.RequestAnswer{Allow: true}); res.(map[string]any)["decision"] != "accept" {
		t.Fatalf("accept = %+v", res)
	}
	if res, _ := codexDecision(cmd, app.RequestAnswer{Allow: false, Message: "cancel"}); res.(map[string]any)["decision"] != "cancel" {
		t.Fatalf("cancel = %+v", res)
	}
	if res, _ := codexDecision(cmd, app.RequestAnswer{Allow: false}); res.(map[string]any)["decision"] != "decline" {
		t.Fatalf("decline = %+v", res)
	}

	file := pendingServerRequest{method: "item/fileChange/requestApproval"}
	if res, _ := codexDecision(file, app.RequestAnswer{Allow: true}); res.(map[string]any)["decision"] != "accept" {
		t.Fatalf("file = %+v", res)
	}

	perms := pendingServerRequest{method: "item/permissions/requestApproval", params: json.RawMessage(`{"permissions":{"network":true}}`)}
	if res, _ := codexDecision(perms, app.RequestAnswer{Allow: true}); res.(map[string]any)["permissions"] == nil {
		t.Fatalf("permissions = %+v", res)
	}
	if res, _ := codexDecision(perms, app.RequestAnswer{Allow: false}); string(res.(map[string]any)["permissions"].(json.RawMessage)) != `{}` {
		t.Fatalf("denied permissions = %+v", res)
	}

	input := pendingServerRequest{method: "item/tool/requestUserInput", params: json.RawMessage(`{"questions":[{"id":"q1","question":"Pick?"}]}`)}
	res, err := codexDecision(input, app.RequestAnswer{Allow: true, Answers: map[string][]string{"Pick?": {"A", "B"}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.(map[string]any)["answers"].(map[string]any)["q1"] == nil {
		t.Fatalf("answers = %+v", res)
	}

	elicit := pendingServerRequest{method: "mcpServer/elicitation/request"}
	if res, _ := codexDecision(elicit, app.RequestAnswer{Allow: true}); res.(map[string]any)["action"] != "accept" {
		t.Fatalf("elicit accept = %+v", res)
	}
	if res, _ := codexDecision(elicit, app.RequestAnswer{}); res.(map[string]any)["action"] != "decline" {
		t.Fatalf("elicit decline = %+v", res)
	}
	if _, err := codexDecision(pendingServerRequest{method: "weird"}, app.RequestAnswer{}); err == nil {
		t.Fatal("want error for unsupported method")
	}
}

func TestCodexInterruptWithoutTurnIsNoop(t *testing.T) {
	rt := startCodex(t, app.StartRequest{})
	if err := rt.Interrupt(context.Background()); err != nil {
		t.Fatalf("interrupt: %v", err)
	}
}

func TestCodexUnknownThreadMessages(t *testing.T) {
	rt := startCodex(t, app.StartRequest{})
	rt.server.handleNotification("item/started", json.RawMessage(`{"threadId":"nope","item":{"type":"agentMessage","id":"x"}}`))
	rt.server.handleNotification("item/started", json.RawMessage(`not json`))
	rt.server.handleServerRequest(json.RawMessage(`1`), "x", json.RawMessage(`{"threadId":"nope"}`))
	rt.server.handleServerRequest(json.RawMessage(`2`), "weird/method", json.RawMessage(`{"threadId":"`+rt.threadID+`"}`))
	if !rt.server.alive() {
		t.Fatal("server should still be alive")
	}
}

func TestCodexCloseIsIdempotent(t *testing.T) {
	rt := startCodex(t, app.StartRequest{})
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestCodexAccountAndLogin(t *testing.T) {
	f := &Factory{Binary: fakeBin, Stderr: os.Stderr, InitTimeout: 10 * time.Second}
	t.Cleanup(f.Close)
	ctx := context.Background()
	info, err := f.Account(ctx, domain.AgentCodex)
	if err != nil || info.LoggedIn {
		t.Fatalf("account = %+v, %v", info, err)
	}
	ch, err := f.StartLogin(ctx, domain.AgentCodex)
	if err != nil || ch.UserCode != "ABCD-EFGH" || ch.URL == "" {
		t.Fatalf("challenge = %+v, %v", ch, err)
	}
	if _, err := f.Account(ctx, domain.AgentClaude); err == nil {
		t.Fatal("codex factory must reject claude")
	}
	if _, err := f.StartLogin(ctx, domain.AgentClaude); err == nil {
		t.Fatal("codex factory must reject claude")
	}
}

func TestCodexAccountLoggedIn(t *testing.T) {
	f := &Factory{Binary: fakeBin, Env: []string{"FAKECODEX_LOGGED_IN=1"}, Stderr: os.Stderr, InitTimeout: 10 * time.Second}
	t.Cleanup(f.Close)
	info, err := f.Account(context.Background(), domain.AgentCodex)
	if err != nil || !info.LoggedIn || info.Email != "dev@example.com" || info.Plan != "plus" || info.AuthMode != "chatgpt" {
		t.Fatalf("account = %+v, %v", info, err)
	}
}

func TestCodexSteer(t *testing.T) {
	rt := startCodex(t, app.StartRequest{}, "FAKECODEX_MODE=permission")
	if err := rt.Steer(context.Background(), "before"); !errors.Is(err, app.ErrNoActiveTurn) {
		t.Fatalf("steer without an active turn = %v, want ErrNoActiveTurn", err)
	}
	if err := rt.Send(context.Background(), "t1", "hi"); err != nil {
		t.Fatal(err)
	}
	waitCodexRequest(t, rt) // the turn is paused, still active
	if err := rt.Steer(context.Background(), "more"); err != nil {
		t.Fatalf("steer: %v", err)
	}
}

func TestCodexStopTaskStopsOnlyTheChild(t *testing.T) {
	rt := startCodex(t, app.StartRequest{})
	if err := rt.Send(context.Background(), "t1", "busy child"); err != nil {
		t.Fatal(err)
	}
	spawn := drainCodex(t, rt, func(ev domain.Event) bool { return ev.Type == domain.EventSubagentSpawned })
	child := spawn[len(spawn)-1].Subagent.ThreadID
	childRT, err := rt.server.attachThread(child, "child-session")
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); rt.server.runningTurn(child) == ""; {
		if time.Now().After(deadline) {
			t.Fatal("the child's turn never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := rt.StopTask(context.Background(), "thread-unrelated"); err == nil {
		t.Fatal("stopped a thread that is not a child")
	}
	if err := rt.StopTask(context.Background(), child); err != nil {
		t.Fatalf("stop task: %v", err)
	}
	ended := drainCodex(t, childRT, func(ev domain.Event) bool { return ev.Type == domain.EventTurnEnded })
	if r := ended[len(ended)-1].Result; r == nil {
		t.Fatalf("child turn did not end: %+v", ended)
	}
	if rt.activeTurn() == "" {
		t.Fatal("stopping the child interrupted the parent's turn")
	}
}

func TestCodexAttachThreadReplaysOrphans(t *testing.T) {
	rt := startCodex(t, app.StartRequest{})
	srv := rt.server
	srv.handleNotification("item/started", json.RawMessage(`{"threadId":"child","turnId":"t","item":{"type":"agentMessage","id":"i1","text":""}}`))
	child, err := srv.attachThread("child", "child-session")
	if err != nil {
		t.Fatal(err)
	}
	events := drainCodex(t, child, func(ev domain.Event) bool { return ev.Item != nil })
	if len(events) == 0 || events[0].SessionID != "child-session" {
		t.Fatalf("events = %+v", events)
	}
	// Second attach returns the same runtime.
	again, err := srv.attachThread("child", "child-session")
	if err != nil || again != child {
		t.Fatalf("reattach = %v, %v", again, err)
	}
}

func TestCodexRateLimits(t *testing.T) {
	f := &Factory{Binary: fakeBin, Stderr: os.Stderr, InitTimeout: 10 * time.Second}
	t.Cleanup(f.Close)
	q, err := f.RateLimits(context.Background(), domain.AgentCodex)
	if err != nil {
		t.Fatal(err)
	}
	if q.Plan != "plus" || len(q.Windows) != 2 || q.Windows[0].UsedPct != 25 {
		t.Fatalf("quota = %+v", q)
	}
	if _, err := f.RateLimits(context.Background(), domain.AgentClaude); err == nil {
		t.Fatal("codex factory must reject claude")
	}
}

func TestCodexStartEmitsQuota(t *testing.T) {
	rt := startCodex(t, app.StartRequest{})
	events := drainCodex(t, rt, func(ev domain.Event) bool { return ev.Type == domain.EventQuota })
	last := events[len(events)-1]
	if last.Quota == nil || last.Quota.Agent != domain.AgentCodex {
		t.Fatalf("quota event = %+v", last)
	}
}

func permissionResult(t *testing.T, rt *Runtime) (req *domain.Request, result string) {
	t.Helper()
	if err := rt.Send(context.Background(), "t", "rm -rf x"); err != nil {
		t.Fatal(err)
	}
	events := drainCodex(t, rt, func(ev domain.Event) bool {
		return ev.Type == domain.EventRequestOpened || ev.Type == domain.EventTurnEnded
	})
	last := events[len(events)-1]
	if last.Request != nil {
		return last.Request, ""
	}
	return nil, last.Result.Text
}

func TestCodexApprovalReviewerOnStartAndLive(t *testing.T) {
	rt := startCodex(t, app.StartRequest{ApprovalReviewer: domain.ReviewerAuto}, "FAKECODEX_MODE=permission")
	if req, res := permissionResult(t, rt); req != nil || !strings.Contains(res, "auto-approved") {
		t.Fatalf("auto reviewer: request %+v, result %q", req, res)
	}
	var _ app.ApprovalReviewerSetter = rt
	if err := rt.SetApprovalReviewer(context.Background(), domain.ReviewerUser); err != nil {
		t.Fatal(err)
	}
	if req, _ := permissionResult(t, rt); req == nil {
		t.Fatal("user reviewer: want an approval request")
	}
}

func TestCodexApprovalReviewerOnResume(t *testing.T) {
	first := startCodex(t, app.StartRequest{}, "FAKECODEX_MODE=permission")
	rt := startCodex(t, app.StartRequest{NativeID: first.NativeID(), ApprovalReviewer: domain.ReviewerAuto}, "FAKECODEX_MODE=permission")
	if req, res := permissionResult(t, rt); req != nil || !strings.Contains(res, "auto-approved") {
		t.Fatalf("request %+v, result %q", req, res)
	}
}

func TestCodexDefaultReviewerIsNotSent(t *testing.T) {
	rt := startCodex(t, app.StartRequest{}, "FAKECODEX_MODE=permission")
	if req, _ := permissionResult(t, rt); req == nil {
		t.Fatal("want an approval request with the agent's default reviewer")
	}
}

func askModel(t *testing.T, rt *Runtime) string {
	t.Helper()
	if err := rt.Send(context.Background(), "t", "which model?"); err != nil {
		t.Fatal(err)
	}
	events := drainCodex(t, rt, func(ev domain.Event) bool { return ev.Type == domain.EventTurnEnded })
	return events[len(events)-1].Result.Text
}

func TestCodexModelOnStartAndLive(t *testing.T) {
	rt := startCodex(t, app.StartRequest{Model: "fake-small", Effort: "low"})
	if got := askModel(t, rt); got != "model: fake-small effort: low" {
		t.Fatalf("start model = %q", got)
	}
	var _ app.ModelSetter = rt
	if err := rt.SetModel(context.Background(), "fake-large", "high"); err != nil {
		t.Fatal(err)
	}
	if got := askModel(t, rt); got != "model: fake-large effort: high" {
		t.Fatalf("live model = %q", got)
	}
}

func TestCodexModelOnResumeAndDefaults(t *testing.T) {
	first := startCodex(t, app.StartRequest{})
	if got := askModel(t, first); got != "model:  effort: " {
		t.Fatalf("default model sent: %q", got)
	}
	rt := startCodex(t, app.StartRequest{NativeID: first.NativeID(), Model: "fake-small"})
	if got := askModel(t, rt); got != "model: fake-small effort: " {
		t.Fatalf("resume model = %q", got)
	}
}

func TestCodexModelCatalog(t *testing.T) {
	f := &Factory{Binary: fakeBin, Stderr: os.Stderr, InitTimeout: 10 * time.Second}
	t.Cleanup(f.Close)
	models, err := f.Models(context.Background(), domain.AgentCodex)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 {
		t.Fatalf("models = %+v", models)
	}
	large := models[0]
	if large.ID != "fake-large" || large.Name != "Fake-large" || !large.Default || large.DefaultEffort != "medium" ||
		strings.Join(large.Efforts, ",") != "low,medium,high" || large.Description == "" {
		t.Fatalf("large = %+v", large)
	}
	if models[1].Default {
		t.Fatalf("small marked default: %+v", models[1])
	}
	if _, err := f.Models(context.Background(), domain.AgentClaude); err == nil {
		t.Fatal("codex factory must reject claude")
	}
}

func TestCodexCatalogRefreshUsesNewProcessWhileThreadStaysAttached(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	file := filepath.Join(dir, "extra-model")
	f := &Factory{Binary: fakeBin, Env: []string{"FAKECODEX_MODEL_FILE=" + file}}
	t.Cleanup(f.Close)
	runtime, err := f.Start(ctx, app.StartRequest{Agent: domain.AgentCodex, SessionID: "s1", Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	server := f.server
	models, err := f.Models(ctx, domain.AgentCodex)
	if err != nil || len(models) != 2 {
		t.Fatalf("initial catalog: %+v %v", models, err)
	}
	if err := os.WriteFile(file, []byte("new-model"), 0o600); err != nil {
		t.Fatal(err)
	}
	models, err = f.RefreshModels(ctx, domain.AgentCodex)
	if err != nil || !slices.ContainsFunc(models, func(m app.ModelInfo) bool { return m.ID == "new-model" }) {
		t.Fatalf("refreshed catalog: %+v %v", models, err)
	}
	if f.server != server || !server.alive() {
		t.Fatal("refresh replaced the server with an attached thread")
	}
	if err := runtime.Send(ctx, "t1", "still attached"); err != nil {
		t.Fatal(err)
	}
	drainCodex(t, runtime.(*Runtime), func(e domain.Event) bool { return e.Type == domain.EventTurnEnded })
}

func TestCodexShowsAStopHookThatBlocks(t *testing.T) {
	rt := startCodex(t, app.StartRequest{})
	if err := rt.Send(context.Background(), "t", "hook me"); err != nil {
		t.Fatal(err)
	}
	events := drainCodex(t, rt, func(ev domain.Event) bool { return ev.Type == domain.EventTurnEnded })
	var hook *domain.Item
	answers := map[domain.ItemID]bool{}
	for _, ev := range events {
		if ev.Item == nil {
			continue
		}
		switch ev.Item.Kind {
		case domain.ItemHook:
			hook = ev.Item
		case domain.ItemAssistantMessage:
			answers[ev.Item.ID] = true
		}
	}
	if hook == nil || hook.Name != "Stop" || hook.Outcome != domain.HookBlocked || hook.Text != "Check your work first." {
		t.Fatalf("hook = %+v", hook)
	}
	if len(answers) != 2 {
		t.Fatalf("answers = %v", answers)
	}
}

func TestCodexForkReplaysUserMessages(t *testing.T) {
	f := &Factory{Binary: fakeBin, InitTimeout: 10 * time.Second}
	t.Cleanup(f.Close)
	parent, err := f.Start(context.Background(), app.StartRequest{SessionID: "parent", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = parent.Close() })
	if err := parent.Send(context.Background(), "t", "fork this prompt"); err != nil {
		t.Fatal(err)
	}
	drainCodex(t, parent.(*Runtime), func(ev domain.Event) bool { return ev.Type == domain.EventTurnEnded })
	child, err := f.Start(context.Background(), app.StartRequest{SessionID: "child", Cwd: t.TempDir(), NativeID: parent.NativeID(), Fork: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Close() })
	events := drainCodex(t, child.(*Runtime), func(ev domain.Event) bool { return ev.Item != nil && ev.Item.Kind == domain.ItemUserMessage })
	if events[len(events)-1].Item.Text != "fork this prompt" {
		t.Fatal(events)
	}
	if child.(*Runtime).mapper.IncludeUserMessages {
		t.Fatal("live user echo must stay suppressed")
	}
}

func TestCodexConcurrentResumeLoserCloseKeepsTheWinner(t *testing.T) {
	f := &Factory{Binary: fakeBin, Stderr: os.Stderr, InitTimeout: 10 * time.Second}
	t.Cleanup(f.Close)
	req := app.StartRequest{SessionID: "a", Cwd: t.TempDir(), NativeID: "thread-42"}
	for _, keepFirst := range []bool{true, false} {
		first, err := f.Start(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		second, err := f.Start(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		winner, loser := first, second
		if !keepFirst {
			winner, loser = second, first
		}
		if err := loser.Close(); err != nil {
			t.Fatal(err)
		}
		if err := winner.Send(context.Background(), "t", "hi"); err != nil {
			t.Fatal(err)
		}
		drainCodex(t, winner.(*Runtime), func(ev domain.Event) bool { return ev.Type == domain.EventTurnEnded })
		_ = winner.Close()
	}
}

func TestCodexConcurrentAttachLoserCloseKeepsTheWinner(t *testing.T) {
	rt := startCodex(t, app.StartRequest{})
	srv := rt.server
	winner, _ := srv.attachThread("child", "child-session")
	loser, _ := srv.attachThread("child", "child-session")
	_ = loser.Close()
	srv.handleNotification("item/started", json.RawMessage(`{"threadId":"child","turnId":"t","item":{"type":"agentMessage","id":"i1","text":""}}`))
	events := drainCodex(t, winner, func(ev domain.Event) bool { return ev.Item != nil })
	if len(events) == 0 || events[len(events)-1].Item == nil {
		t.Fatalf("winner lost its stream: %+v", events)
	}
}

func TestCodexCloseEndsTheTurnAndItsRequests(t *testing.T) {
	rt := startCodex(t, app.StartRequest{}, "FAKECODEX_MODE=permission")
	if err := rt.Send(context.Background(), "t1", "rm -rf x"); err != nil {
		t.Fatal(err)
	}
	req := waitCodexRequest(t, rt)
	srv, thread := rt.server, rt.threadID
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		srv.pmu.Lock()
		_, open := srv.pending[req.ID]
		srv.pmu.Unlock()
		if !open && srv.runningTurn(thread) == "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("after Close: request open=%v, turn %q still running", open, srv.runningTurn(thread))
		}
	}
}

// alive probes a test's own grandchild with signal 0, which sends nothing.
func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func TestCodexFactoryCloseEndsTheProcessGroup(t *testing.T) {
	pidfile := filepath.Join(t.TempDir(), "child.pid")
	f := &Factory{Binary: fakeBin, Env: []string{"FAKECODEX_CHILD_PIDFILE=" + pidfile}, Stderr: os.Stderr, InitTimeout: 10 * time.Second}
	if _, err := f.Start(context.Background(), app.StartRequest{SessionID: "s", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(pidfile)
	pid, _ := strconv.Atoi(string(b))
	if pid <= 1 || !alive(pid) {
		t.Fatalf("child pid %d is not running", pid)
	}
	f.Close()
	for deadline := time.Now().Add(3 * time.Second); alive(pid); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("app-server's child outlived Factory.Close")
		}
	}
}

func TestCodexOrphansOfAThreadNobodyAttachesExpire(t *testing.T) {
	old := orphanTTL
	orphanTTL = 50 * time.Millisecond
	t.Cleanup(func() { orphanTTL = old })
	rt := startCodex(t, app.StartRequest{})
	srv := rt.server
	srv.handleNotification("item/started", json.RawMessage(`{"threadId":"gone","turnId":"t","item":{"type":"agentMessage","id":"i1","text":""}}`))
	srv.handleServerRequest(json.RawMessage(`"req-gone"`), "item/commandExecution/requestApproval", json.RawMessage(`{"threadId":"gone","turnId":"t","itemId":"i1"}`))
	time.Sleep(100 * time.Millisecond)
	srv.handleNotification("item/started", json.RawMessage(`{"threadId":"other","turnId":"t","item":{"type":"agentMessage","id":"i2","text":""}}`))
	srv.mu.Lock()
	_, kept := srv.orphans["gone"]
	srv.mu.Unlock()
	if kept {
		t.Fatal("messages of a thread nobody attached are kept forever")
	}
	child, err := srv.attachThread("other", "child-session")
	if err != nil {
		t.Fatal(err)
	}
	if events := drainCodex(t, child, func(ev domain.Event) bool { return ev.Item != nil }); len(events) == 0 || events[len(events)-1].Item == nil {
		t.Fatalf("a fresh orphan was dropped: %+v", events)
	}
}

func TestCodexResumeDoesNotRepublishHistory(t *testing.T) {
	f := &Factory{Binary: fakeBin, InitTimeout: 10 * time.Second}
	t.Cleanup(f.Close)
	req := app.StartRequest{SessionID: "session", Cwd: t.TempDir()}
	first, err := f.Start(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Send(context.Background(), "old-turn", "old prompt"); err != nil {
		t.Fatal(err)
	}
	drainCodex(t, first.(*Runtime), func(ev domain.Event) bool { return ev.Type == domain.EventTurnEnded })
	req.NativeID = first.NativeID()
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	resumed, err := f.Start(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resumed.Close() })
	if err := resumed.Send(context.Background(), "new-turn", "new prompt"); err != nil {
		t.Fatal(err)
	}
	events := drainCodex(t, resumed.(*Runtime), func(ev domain.Event) bool { return ev.Type == domain.EventTurnEnded })
	for _, ev := range events {
		if ev.Item != nil && strings.Contains(ev.Item.Text, "old prompt") {
			t.Fatalf("resume republished historical item: %+v", ev.Item)
		}
	}
	if got := events[len(events)-1].Result.Text; got != "echo: new prompt" {
		t.Fatalf("new reply = %q", got)
	}
}
