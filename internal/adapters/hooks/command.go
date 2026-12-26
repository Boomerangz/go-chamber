// Package hooks adapts preset command hooks (external processes with a JSON
// stdin/stdout protocol) to the extensions.Hook API.
package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/igorzygin/dsx/internal/adapters/procgroup"
	"github.com/igorzygin/dsx/internal/app/extensions"
	"github.com/igorzygin/dsx/internal/domain"
)

const (
	DefaultTimeout = 10 * time.Second
	MaxTimeout     = 60 * time.Second
	MaxOutput      = 64 << 10
)

type commandRunner struct {
	event   domain.HookEvent
	command string
	args    []string
	timeout time.Duration
}

func hookName(preset domain.PresetHook) string {
	if strings.TrimSpace(preset.Name) != "" {
		return preset.Name
	}
	return fmt.Sprintf("command:%s:%s", preset.Event, filepath.Base(preset.Command))
}

func timeoutFor(seconds int) time.Duration {
	if seconds <= 0 {
		return DefaultTimeout
	}
	if time.Duration(seconds)*time.Second > MaxTimeout {
		return MaxTimeout
	}
	return time.Duration(seconds) * time.Second
}

// New builds an extensions.Hook that runs the preset's command for its event.
func New(preset domain.PresetHook) extensions.Hook {
	runner := commandRunner{
		event: preset.Event, command: preset.Command, args: append([]string(nil), preset.Args...),
		timeout: timeoutFor(preset.TimeoutSeconds),
	}
	hook := extensions.Hook{Name: hookName(preset)}
	switch preset.Event {
	case domain.HookTurnBefore:
		hook.TurnBefore = func(ctx context.Context, ev extensions.TurnBeforeEvent) (extensions.TurnDecision, error) {
			payload := runner.base(ev.SessionID, ev.TurnID, 0, ev.Preset, ev.Cwd)
			payload["text"] = ev.Text
			response, err := runner.decide(ctx, payload)
			if err != nil {
				return extensions.TurnDecision{}, err
			}
			if response.Decision == "deny" {
				return extensions.TurnDecision{Deny: true, Reason: response.Reason}, nil
			}
			return extensions.TurnDecision{Feedback: response.Feedback, Instructions: response.Instructions}, nil
		}
	case domain.HookTurnAfter:
		hook.TurnAfter = func(ctx context.Context, ev extensions.TurnAfterEvent) error {
			payload := runner.base(ev.SessionID, ev.TurnID, 0, ev.Preset, ev.Cwd)
			payload["text"] = ev.Text
			payload["result"] = ev.Result
			_, _, err := runner.run(ctx, payload)
			return err
		}
	case domain.HookStepBefore:
		hook.StepBefore = func(ctx context.Context, ev extensions.StepBeforeEvent) (extensions.StepDecision, error) {
			payload := runner.base(ev.SessionID, ev.TurnID, ev.Step, ev.Preset, ev.Cwd)
			payload["tools"] = ev.Tools
			payload["model"] = ev.Model
			payload["effort"] = ev.Effort
			response, err := runner.decide(ctx, payload)
			if err != nil {
				return extensions.StepDecision{}, err
			}
			if response.Decision == "deny" {
				return extensions.StepDecision{Deny: true, Reason: response.Reason}, nil
			}
			return extensions.StepDecision{Instructions: response.Instructions}, nil
		}
	case domain.HookStepAfter:
		hook.StepAfter = func(ctx context.Context, ev extensions.StepAfterEvent) error {
			payload := runner.base(ev.SessionID, ev.TurnID, ev.Step, ev.Preset, ev.Cwd)
			payload["text"] = ev.Text
			payload["usage"] = ev.Usage
			payload["toolCalls"] = ev.ToolCalls
			payload["model"] = ev.Model
			payload["effort"] = ev.Effort
			_, _, err := runner.run(ctx, payload)
			return err
		}
	case domain.HookToolBefore:
		hook.ToolBefore = func(ctx context.Context, ev *extensions.ToolBeforeEvent) (extensions.ToolDecision, error) {
			if !preset.MatchesTool(ev.Call.Name) {
				return extensions.ToolDecision{}, nil
			}
			payload := runner.base(ev.SessionID, ev.TurnID, ev.Step, ev.Preset, ev.Cwd)
			payload["tool"] = toolPayload(ev.Call)
			response, err := runner.decide(ctx, payload)
			if err != nil {
				return extensions.ToolDecision{}, err
			}
			if response.Decision == "deny" {
				return extensions.ToolDecision{Deny: true, Reason: response.Reason}, nil
			}
			if len(response.Arguments) > 0 && string(bytes.TrimSpace(response.Arguments)) != "null" {
				if !json.Valid(response.Arguments) {
					return extensions.ToolDecision{}, errors.New("hook returned invalid arguments JSON")
				}
				return extensions.ToolDecision{Arguments: append(json.RawMessage(nil), response.Arguments...)}, nil
			}
			return extensions.ToolDecision{}, nil
		}
	case domain.HookToolAfter:
		hook.ToolAfter = func(ctx context.Context, ev *extensions.ToolAfterEvent) (extensions.ToolResultDecision, error) {
			if !preset.MatchesTool(ev.Call.Name) {
				return extensions.ToolResultDecision{}, nil
			}
			payload := runner.base(ev.SessionID, ev.TurnID, ev.Step, ev.Preset, ev.Cwd)
			payload["tool"] = toolPayload(ev.Call)
			payload["output"] = ev.Output
			if ev.Error != "" {
				payload["error"] = ev.Error
			}
			if ev.ExitCode != nil {
				payload["exitCode"] = *ev.ExitCode
			}
			response, err := runner.decide(ctx, payload)
			if err != nil {
				return extensions.ToolResultDecision{}, err
			}
			decision := extensions.ToolResultDecision{Feedback: response.Feedback}
			if response.Output != nil {
				value := *response.Output
				decision.Output = &value
			}
			return decision, nil
		}
	}
	return hook
}

func (r commandRunner) base(session domain.SessionID, turn domain.TurnID, step int, preset domain.AgentPreset, cwd string) map[string]any {
	return map[string]any{
		"event":     string(r.event),
		"sessionId": string(session),
		"turnId":    string(turn),
		"step":      step,
		"preset":    string(preset.ID),
		"cwd":       cwd,
	}
}

func toolPayload(call domain.ModelToolCall) map[string]any {
	arguments := any(nil)
	if len(call.Arguments) > 0 && json.Valid(call.Arguments) {
		arguments = json.RawMessage(append([]byte(nil), call.Arguments...))
	} else if len(call.Arguments) > 0 {
		arguments = string(call.Arguments)
	}
	return map[string]any{"id": call.ID, "name": call.Name, "arguments": arguments}
}

type hookResponse struct {
	Decision     string          `json:"decision"`
	Reason       string          `json:"reason"`
	Feedback     string          `json:"feedback"`
	Instructions string          `json:"instructions"`
	Arguments    json.RawMessage `json:"arguments"`
	Output       *string         `json:"output"`
}

func (r commandRunner) decide(ctx context.Context, payload map[string]any) (hookResponse, error) {
	stdout, truncated, err := r.run(ctx, payload)
	if err != nil {
		return hookResponse{}, err
	}
	if truncated {
		return hookResponse{}, errors.New("hook output exceeds 64 KiB")
	}
	trimmed := bytes.TrimSpace(stdout)
	if len(trimmed) == 0 {
		return hookResponse{}, nil
	}
	var response hookResponse
	if err := json.Unmarshal(trimmed, &response); err != nil {
		return hookResponse{}, fmt.Errorf("invalid hook output JSON: %w", err)
	}
	switch response.Decision {
	case "", "allow", "deny":
	default:
		return hookResponse{}, fmt.Errorf("unknown hook decision %q", response.Decision)
	}
	return response, nil
}

// TestResult captures the outcome of running a command hook against a synthetic payload.
type TestResult struct {
	OK           bool             `json:"ok"`
	Event        domain.HookEvent `json:"event"`
	ExitCode     int              `json:"exitCode"`
	DurationMs   int64            `json:"durationMs"`
	Decision     string           `json:"decision,omitempty"`
	Reason       string           `json:"reason,omitempty"`
	Feedback     string           `json:"feedback,omitempty"`
	Instructions string           `json:"instructions,omitempty"`
	Stdout       string           `json:"stdout,omitempty"`
	Stderr       string           `json:"stderr,omitempty"`
	Error        string           `json:"error,omitempty"`
	Skipped      bool             `json:"skipped,omitempty"`
}

// Test executes a command hook once with a synthetic event payload for UI verification.
func Test(ctx context.Context, hook domain.PresetHook, cwd, toolName string) TestResult {
	res := TestResult{Event: hook.Event}
	if err := domain.ValidateHook(hook); err != nil {
		res.Error = err.Error()
		return res
	}
	if toolName == "" {
		toolName = "bash"
	}
	if (hook.Event == domain.HookToolBefore || hook.Event == domain.HookToolAfter) && !hook.MatchesTool(toolName) {
		res.OK = true
		res.Skipped = true
		res.Feedback = fmt.Sprintf("Skipped: tool %q does not match tool filter (%s)", toolName, strings.Join(hook.Tools, ", "))
		return res
	}
	runner := commandRunner{
		event:   hook.Event,
		command: hook.Command,
		args:    append([]string(nil), hook.Args...),
		timeout: timeoutFor(hook.TimeoutSeconds),
	}
	payload := samplePayload(runner, cwd, toolName)
	start := time.Now()
	stdout, stderr, exitCode, truncated, runErr := runner.runDetailed(ctx, payload)
	res.DurationMs = time.Since(start).Milliseconds()
	res.ExitCode = exitCode
	res.Stdout = strings.TrimSpace(string(stdout))
	res.Stderr = strings.TrimSpace(string(stderr))
	if runErr != nil {
		res.Error = runErr.Error()
		return res
	}
	if hook.Event == domain.HookTurnAfter || hook.Event == domain.HookStepAfter {
		res.OK = true
		return res
	}
	if truncated {
		res.Error = "hook output exceeds 64 KiB"
		return res
	}
	trimmed := bytes.TrimSpace(stdout)
	if len(trimmed) == 0 {
		res.OK = true
		return res
	}
	var parsed hookResponse
	if err := json.Unmarshal(trimmed, &parsed); err != nil {
		res.Error = fmt.Sprintf("invalid hook output JSON: %v", err)
		return res
	}
	switch parsed.Decision {
	case "", "allow", "deny":
	default:
		res.Error = fmt.Sprintf("unknown hook decision %q", parsed.Decision)
		return res
	}
	res.OK = true
	res.Decision = parsed.Decision
	res.Reason = parsed.Reason
	res.Feedback = parsed.Feedback
	res.Instructions = parsed.Instructions
	return res
}

func samplePayload(runner commandRunner, cwd, toolName string) map[string]any {
	payload := runner.base("test-session", "test-turn", 1, domain.AgentPreset{ID: "default"}, cwd)
	switch runner.event {
	case domain.HookTurnBefore:
		payload["text"] = "test prompt"
	case domain.HookTurnAfter:
		payload["text"] = "test response"
		payload["result"] = "completed"
	case domain.HookStepBefore:
		payload["tools"] = []string{"read", "edit", "bash"}
		payload["model"] = "test:model"
		payload["effort"] = ""
	case domain.HookStepAfter:
		payload["text"] = "step output"
		payload["toolCalls"] = []string{toolName}
		payload["model"] = "test:model"
		payload["effort"] = ""
	case domain.HookToolBefore:
		payload["tool"] = map[string]any{"id": "call-test", "name": toolName, "arguments": map[string]any{"command": "echo test"}}
	case domain.HookToolAfter:
		payload["tool"] = map[string]any{"id": "call-test", "name": toolName, "arguments": map[string]any{"command": "echo test"}}
		payload["output"] = "test output"
		payload["exitCode"] = 0
	}
	return payload
}

func (r commandRunner) run(ctx context.Context, payload map[string]any) ([]byte, bool, error) {
	stdout, _, _, truncated, err := r.runDetailed(ctx, payload)
	return stdout, truncated, err
}

func (r commandRunner) runDetailed(ctx context.Context, payload map[string]any) ([]byte, []byte, int, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, -1, false, err
	}
	input, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, -1, false, err
	}
	runCtx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	stdout := &limitedBuffer{limit: MaxOutput}
	stderr := &limitedBuffer{limit: MaxOutput}
	cmd := exec.Command(r.command, r.args...)
	if cwd, _ := payload["cwd"].(string); cwd != "" {
		cmd.Dir = cwd
	}
	cmd.Stdin = bytes.NewReader(input)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return nil, nil, -1, false, fmt.Errorf("hook command failed to start: %w", err)
	}
	var (
		waitMu sync.Mutex
		reaped bool
	)
	done := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		waitMu.Lock()
		reaped = true
		waitMu.Unlock()
		done <- err
	}()
	var waitErr error
	select {
	case waitErr = <-done:
	case <-runCtx.Done():
		waitMu.Lock()
		if !reaped {
			killGroup(cmd)
		}
		waitMu.Unlock()
		<-done
		if err := ctx.Err(); err != nil {
			return stdout.Bytes(), stderr.Bytes(), -1, stdout.Truncated(), err
		}
		return stdout.Bytes(), stderr.Bytes(), -1, stdout.Truncated(), fmt.Errorf("hook timed out after %s", r.timeout)
	}
	if waitErr != nil {
		if err := ctx.Err(); err != nil {
			return stdout.Bytes(), stderr.Bytes(), -1, stdout.Truncated(), err
		}
		code := -1
		if cmd.ProcessState != nil {
			code = cmd.ProcessState.ExitCode()
		}
		detail := strings.TrimSpace(stderr.String())
		if detail != "" {
			return stdout.Bytes(), stderr.Bytes(), code, stdout.Truncated(), fmt.Errorf("hook exited with code %d: %s", code, detail)
		}
		return stdout.Bytes(), stderr.Bytes(), code, stdout.Truncated(), fmt.Errorf("hook exited with code %d", code)
	}
	return append([]byte(nil), stdout.Bytes()...), append([]byte(nil), stderr.Bytes()...), 0, stdout.Truncated(), nil
}

func killGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	if err := procgroup.Kill(cmd.Process, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		_ = cmd.Process.Kill()
	}
}

type limitedBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
	cut   bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	remaining := b.limit - b.buf.Len()
	if remaining > 0 {
		if len(p) > remaining {
			_, _ = b.buf.Write(p[:remaining])
			b.cut = true
		} else {
			_, _ = b.buf.Write(p)
		}
	} else if len(p) > 0 {
		b.cut = true
	}
	return len(p), nil
}

func (b *limitedBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf.Bytes()...)
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *limitedBuffer) Truncated() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cut
}
