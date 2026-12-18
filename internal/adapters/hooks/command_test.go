package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func writeScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hook.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func readCaptured(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("captured payload %s: %v", raw, err)
	}
	return payload
}

func TestCommandHookDecisionsAndJSONProtocol(t *testing.T) {
	ctx := context.Background()
	preset := domain.AgentPreset{ID: "custom"}
	cwd := t.TempDir()

	t.Run("turn.before deny and input", func(t *testing.T) {
		capture := filepath.Join(t.TempDir(), "input.json")
		script := writeScript(t, "cat > "+shellQuote(capture)+"\nprintf '%s' '{\"decision\":\"deny\",\"reason\":\"stop\"}'")
		hook := New(domain.PresetHook{Name: "guard", Event: domain.HookTurnBefore, Command: script})
		decision, err := hook.TurnBefore(ctx, extensions.TurnBeforeEvent{SessionID: "s", TurnID: "t", Text: "hello", Preset: preset, Cwd: cwd})
		if err != nil || !decision.Deny || decision.Reason != "stop" {
			t.Fatalf("decision = %+v, %v", decision, err)
		}
		payload := readCaptured(t, capture)
		if payload["event"] != "turn.before" || payload["sessionId"] != "s" || payload["turnId"] != "t" ||
			payload["preset"] != "custom" || payload["cwd"] != cwd || payload["text"] != "hello" {
			t.Fatalf("payload = %+v", payload)
		}
	})

	t.Run("step.before instructions and input", func(t *testing.T) {
		capture := filepath.Join(t.TempDir(), "input.json")
		script := writeScript(t, "cat > "+shellQuote(capture)+"\nprintf '%s' '{\"instructions\":\"be brief\"}'")
		hook := New(domain.PresetHook{Event: domain.HookStepBefore, Command: script})
		decision, err := hook.StepBefore(ctx, extensions.StepBeforeEvent{
			SessionID: "s", TurnID: "t", Step: 2, Model: "codex:model", Effort: "high",
			Tools: []string{"read", "write"}, Preset: preset, Cwd: cwd,
		})
		if err != nil || decision.Deny || decision.Instructions != "be brief" {
			t.Fatalf("decision = %+v, %v", decision, err)
		}
		payload := readCaptured(t, capture)
		if payload["step"].(float64) != 2 || payload["model"] != "codex:model" || payload["effort"] != "high" {
			t.Fatalf("payload = %+v", payload)
		}
		if tools, ok := payload["tools"].([]any); !ok || len(tools) != 2 || tools[0] != "read" {
			t.Fatalf("tools = %+v", payload["tools"])
		}
	})

	t.Run("tool.before arguments and deny", func(t *testing.T) {
		capture := filepath.Join(t.TempDir(), "input.json")
		script := writeScript(t, "cat > "+shellQuote(capture)+"\nprintf '%s' '{\"arguments\":{\"path\":\"b\"}}'")
		hook := New(domain.PresetHook{Event: domain.HookToolBefore, Command: script})
		event := &extensions.ToolBeforeEvent{
			SessionID: "s", TurnID: "t", Step: 1, Preset: preset, Cwd: cwd,
			Call: domain.ModelToolCall{ID: "call-1", Name: "write", Arguments: json.RawMessage(`{"path":"a"}`)},
		}
		decision, err := hook.ToolBefore(ctx, event)
		if err != nil || decision.Deny || string(decision.Arguments) != `{"path":"b"}` {
			t.Fatalf("decision = %+v, %v", decision, err)
		}
		payload := readCaptured(t, capture)
		tool, _ := payload["tool"].(map[string]any)
		if tool["id"] != "call-1" || tool["name"] != "write" {
			t.Fatalf("tool = %+v", tool)
		}
		if args, _ := tool["arguments"].(map[string]any); args["path"] != "a" {
			t.Fatalf("arguments = %+v", tool["arguments"])
		}

		denyScript := writeScript(t, "cat >/dev/null\nprintf '%s' '{\"decision\":\"deny\",\"reason\":\"no writes\"}'")
		denyHook := New(domain.PresetHook{Event: domain.HookToolBefore, Command: denyScript})
		decision, err = denyHook.ToolBefore(ctx, &extensions.ToolBeforeEvent{Call: domain.ModelToolCall{Name: "write"}})
		if err != nil || !decision.Deny || decision.Reason != "no writes" {
			t.Fatalf("deny = %+v, %v", decision, err)
		}
	})

	t.Run("tool.after output and feedback", func(t *testing.T) {
		capture := filepath.Join(t.TempDir(), "input.json")
		script := writeScript(t, "cat > "+shellQuote(capture)+"\nprintf '%s' '{\"output\":\"clean\",\"feedback\":\"note\"}'")
		hook := New(domain.PresetHook{Event: domain.HookToolAfter, Command: script})
		code := 2
		decision, err := hook.ToolAfter(ctx, &extensions.ToolAfterEvent{
			SessionID: "s", TurnID: "t", Preset: preset, Cwd: cwd, Output: "raw", Error: "failed", ExitCode: &code,
			Call: domain.ModelToolCall{ID: "c", Name: "bash", Arguments: json.RawMessage(`{"command":"x"}`)},
		})
		if err != nil || decision.Output == nil || *decision.Output != "clean" || decision.Feedback != "note" {
			t.Fatalf("decision = %+v, %v", decision, err)
		}
		payload := readCaptured(t, capture)
		if payload["output"] != "raw" || payload["error"] != "failed" || payload["exitCode"].(float64) != 2 {
			t.Fatalf("payload = %+v", payload)
		}
	})

	t.Run("turn.after and step.after ignore stdout", func(t *testing.T) {
		script := writeScript(t, "cat >/dev/null\nprintf 'not json'")
		hook := New(domain.PresetHook{Event: domain.HookTurnAfter, Command: script})
		if err := hook.TurnAfter(ctx, extensions.TurnAfterEvent{SessionID: "s", TurnID: "t", Preset: preset, Cwd: cwd, Result: domain.TurnResult{Text: "done"}}); err != nil {
			t.Fatalf("turn.after error = %v", err)
		}
		stepHook := New(domain.PresetHook{Event: domain.HookStepAfter, Command: script})
		if err := stepHook.StepAfter(ctx, extensions.StepAfterEvent{SessionID: "s", TurnID: "t", Preset: preset, Cwd: cwd, Text: "done"}); err != nil {
			t.Fatalf("step.after error = %v", err)
		}
	})

	t.Run("empty stdout allows and invalid output errors", func(t *testing.T) {
		empty := New(domain.PresetHook{Event: domain.HookToolBefore, Command: writeScript(t, "cat >/dev/null")})
		decision, err := empty.ToolBefore(ctx, &extensions.ToolBeforeEvent{Call: domain.ModelToolCall{Name: "read"}})
		if err != nil || decision.Deny || decision.Arguments != nil {
			t.Fatalf("empty decision = %+v, %v", decision, err)
		}
		bad := New(domain.PresetHook{Event: domain.HookToolBefore, Command: writeScript(t, "cat >/dev/null\nprintf '{bad'")})
		if _, err := bad.ToolBefore(ctx, &extensions.ToolBeforeEvent{Call: domain.ModelToolCall{Name: "read"}}); err == nil {
			t.Fatal("invalid JSON accepted")
		}
		fail := New(domain.PresetHook{Event: domain.HookToolBefore, Command: writeScript(t, "cat >/dev/null\necho boom >&2\nexit 3")})
		if _, err := fail.ToolBefore(ctx, &extensions.ToolBeforeEvent{Call: domain.ModelToolCall{Name: "read"}}); err == nil || !strings.Contains(err.Error(), "code 3") || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("nonzero exit err = %v", err)
		}
	})
}

func TestCommandHookTimeoutKillsProcessGroup(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	script := writeScript(t, "sleep 30 &\necho $! > "+shellQuote(pidFile)+"\nwait")
	hook := New(domain.PresetHook{
		Name: "slow", Event: domain.HookTurnBefore, Command: script, TimeoutSeconds: 1,
	})
	start := time.Now()
	_, err := hook.TurnBefore(context.Background(), extensions.TurnBeforeEvent{Cwd: dir})
	elapsed := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("timeout err = %v", err)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("timeout took %s", elapsed)
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("child process %d survived timeout", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestCommandHookContextCancelOutputLimitCwdAndArgs(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	t.Run("context canceled", func(t *testing.T) {
		hook := New(domain.PresetHook{Event: domain.HookToolBefore, Command: writeScript(t, "sleep 30")})
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		start := time.Now()
		_, err := hook.ToolBefore(canceled, &extensions.ToolBeforeEvent{Cwd: dir})
		if !errors.Is(err, context.Canceled) || time.Since(start) > time.Second {
			t.Fatalf("canceled err = %v after %s", err, time.Since(start))
		}
	})

	t.Run("output limit", func(t *testing.T) {
		script := writeScript(t, "head -c 70000 /dev/zero | tr '\\0' 'a'")
		hook := New(domain.PresetHook{Event: domain.HookToolBefore, Command: script})
		if _, err := hook.ToolBefore(ctx, &extensions.ToolBeforeEvent{Cwd: dir}); err == nil || !strings.Contains(err.Error(), "64 KiB") {
			t.Fatalf("limit err = %v", err)
		}
	})

	t.Run("cwd and literal args without shell", func(t *testing.T) {
		capture := filepath.Join(dir, "state")
		script := writeScript(t, "pwd > "+shellQuote(capture)+"\nprintf '%s' \"$1\" >> "+shellQuote(capture)+"\ncat >/dev/null")
		marker := filepath.Join(dir, "injected")
		arg := "; touch " + marker
		hook := New(domain.PresetHook{Event: domain.HookToolBefore, Command: script, Args: []string{arg}})
		if _, err := hook.ToolBefore(ctx, &extensions.ToolBeforeEvent{Cwd: dir}); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(capture)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), dir+"\n"+arg) {
			t.Fatalf("capture = %q", raw)
		}
		if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("shell injected argument: %v", err)
		}
	})
}

func TestCommandHookFailClosedAndFailOpenThroughRunner(t *testing.T) {
	ctx := context.Background()
	failing := writeScript(t, "cat >/dev/null\necho fail >&2\nexit 1")
	before := New(domain.PresetHook{Event: domain.HookToolBefore, Command: failing})
	runner := extensions.NewHookRunner(before)
	ev := &extensions.ToolBeforeEvent{Call: domain.ModelToolCall{Name: "write"}}
	decision, failures := runner.RunToolBefore(ctx, ev)
	if !decision.Deny || len(failures) != 1 {
		t.Fatalf("before = %+v failures=%v", decision, failures)
	}
	after := New(domain.PresetHook{Event: domain.HookToolAfter, Command: failing})
	afterRunner := extensions.NewHookRunner(after)
	decisionAfter, failures := afterRunner.RunToolAfter(ctx, &extensions.ToolAfterEvent{Output: "kept"})
	if len(failures) != 1 {
		t.Fatalf("after failures = %v", failures)
	}
	if decisionAfter.Output != nil {
		t.Fatalf("failed after hook changed output: %+v", decisionAfter)
	}
}
