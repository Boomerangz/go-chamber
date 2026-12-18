package extensions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// TurnBeforeEvent is delivered before a turn's user message is added to the
// conversation and before the model is called.
type TurnBeforeEvent struct {
	SessionID domain.SessionID
	TurnID    domain.TurnID
	Text      string
	Images    []domain.ModelImage
	Preset    domain.AgentPreset
	Cwd       string
}

type TurnDecision struct {
	Deny         bool
	Reason       string
	Feedback     string
	Instructions string
}

type TurnAfterEvent struct {
	SessionID domain.SessionID
	TurnID    domain.TurnID
	Text      string
	Result    domain.TurnResult
	Preset    domain.AgentPreset
	Cwd       string
}

type StepBeforeEvent struct {
	SessionID     domain.SessionID
	TurnID        domain.TurnID
	Step          int
	Model         string
	Effort        string
	Tools         []string
	ContextTokens int
	Preset        domain.AgentPreset
	Cwd           string
}

type StepDecision struct {
	Deny         bool
	Reason       string
	Instructions string
}

type StepAfterEvent struct {
	SessionID domain.SessionID
	TurnID    domain.TurnID
	Step      int
	Model     string
	Effort    string
	Text      string
	Usage     domain.ModelUsage
	ToolCalls []string
	Preset    domain.AgentPreset
	Cwd       string
}

type ToolBeforeEvent struct {
	SessionID domain.SessionID
	TurnID    domain.TurnID
	Step      int
	Preset    domain.AgentPreset
	Cwd       string
	Call      domain.ModelToolCall
}

type ToolDecision struct {
	Deny      bool
	Reason    string
	Arguments json.RawMessage
}

type ToolAfterEvent struct {
	SessionID domain.SessionID
	TurnID    domain.TurnID
	Step      int
	Preset    domain.AgentPreset
	Cwd       string
	Call      domain.ModelToolCall
	Output    string
	Error     string
	ExitCode  *int
	Feedback  string
}

type ToolResultDecision struct {
	Output   *string
	Feedback string
}

// Hook is a small set of optional callbacks invoked around the Native turn,
// step and tool lifecycle. All callbacks run synchronously on the turn
// goroutine; a Hook instance may be shared by concurrent sessions and must
// therefore keep no unguarded mutable state.
type Hook struct {
	Name       string
	Order      int // smaller first; registration order breaks ties
	TurnBefore func(context.Context, TurnBeforeEvent) (TurnDecision, error)
	TurnAfter  func(context.Context, TurnAfterEvent) error
	StepBefore func(context.Context, StepBeforeEvent) (StepDecision, error)
	StepAfter  func(context.Context, StepAfterEvent) error
	ToolBefore func(context.Context, *ToolBeforeEvent) (ToolDecision, error)
	ToolAfter  func(context.Context, *ToolAfterEvent) (ToolResultDecision, error)
}

type HookFailure struct {
	Hook  string
	Event domain.HookEvent
	Err   error
}

type hookEntry struct {
	hook Hook
	seq  int
}

// HookRunner orders and invokes hooks. In-process hooks are sorted by Order
// then registration order; hooks added with WithTail (preset command hooks)
// run after all in-process hooks in the order given.
type HookRunner struct {
	mu    sync.RWMutex
	hooks []hookEntry
	next  int
	tail  []Hook
}

func NewHookRunner(hooks ...Hook) *HookRunner {
	r := &HookRunner{}
	for _, h := range hooks {
		r.Register(h)
	}
	return r
}

// Register appends an in-process hook. It is safe for concurrent use.
func (r *HookRunner) Register(h Hook) error {
	if r == nil {
		return errors.New("nil hook runner")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hooks = append(r.hooks, hookEntry{hook: h, seq: r.next})
	r.next++
	return nil
}

func (r *HookRunner) Clone() *HookRunner {
	if r == nil {
		return NewHookRunner()
	}
	return r.WithTail()
}

// WithTail returns a copy of the runner with hooks appended after all
// in-process hooks, in the order supplied.
func (r *HookRunner) WithTail(hooks ...Hook) *HookRunner {
	out := &HookRunner{}
	if r != nil {
		r.mu.RLock()
		out.hooks = append([]hookEntry(nil), r.hooks...)
		out.next = r.next
		out.tail = append([]Hook(nil), r.tail...)
		r.mu.RUnlock()
	}
	out.tail = append(out.tail, hooks...)
	return out
}

func (r *HookRunner) snapshot() []Hook {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	entries := append([]hookEntry(nil), r.hooks...)
	tail := append([]Hook(nil), r.tail...)
	r.mu.RUnlock()
	// stable insertion sort by Order keeps registration order for ties
	for i := 1; i < len(entries); i++ {
		for j := i; j > 0 && entries[j].hook.Order < entries[j-1].hook.Order; j-- {
			entries[j], entries[j-1] = entries[j-1], entries[j]
		}
	}
	out := make([]Hook, 0, len(entries)+len(tail))
	for _, entry := range entries {
		out = append(out, entry.hook)
	}
	out = append(out, tail...)
	return out
}

func HookName(name string) string { return hookName(name) }

func hookName(name string) string {
	if strings.TrimSpace(name) == "" {
		return "hook"
	}
	return name
}

func safeCall[T any](fn func() (T, error)) (out T, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("panic: %v", recovered)
		}
	}()
	return fn()
}

func safeCallErr(fn func() error) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("panic: %v", recovered)
		}
	}()
	return fn()
}

func JoinText(a, b string) string { return joinText(a, b) }

func joinText(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + "\n\n" + b
}

func (r *HookRunner) RunTurnBefore(ctx context.Context, ev TurnBeforeEvent) (TurnDecision, []HookFailure) {
	var out TurnDecision
	var failures []HookFailure
	for _, hook := range r.snapshot() {
		if hook.TurnBefore == nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			failures = append(failures, HookFailure{Hook: hook.Name, Event: domain.HookTurnBefore, Err: err})
			out.Deny = true
			out.Reason = fmt.Sprintf("hook %q could not run: %v", hookName(hook.Name), err)
			return out, failures
		}
		decision, err := safeCall(func() (TurnDecision, error) { return hook.TurnBefore(ctx, ev) })
		if err != nil {
			failures = append(failures, HookFailure{Hook: hook.Name, Event: domain.HookTurnBefore, Err: err})
			out.Deny = true
			out.Reason = fmt.Sprintf("hook %q failed: %v", hookName(hook.Name), err)
			return out, failures
		}
		if decision.Deny {
			if decision.Reason == "" {
				decision.Reason = "turn blocked by hook"
			}
			return decision, failures
		}
		out.Feedback = joinText(out.Feedback, decision.Feedback)
		out.Instructions = joinText(out.Instructions, decision.Instructions)
	}
	return out, failures
}

func (r *HookRunner) RunTurnAfter(ctx context.Context, ev TurnAfterEvent) []HookFailure {
	var failures []HookFailure
	for _, hook := range r.snapshot() {
		if hook.TurnAfter == nil {
			continue
		}
		if ctx.Err() != nil {
			break
		}
		if err := safeCallErr(func() error { return hook.TurnAfter(ctx, ev) }); err != nil {
			if ctx.Err() != nil {
				break
			}
			failures = append(failures, HookFailure{Hook: hook.Name, Event: domain.HookTurnAfter, Err: err})
		}
	}
	return failures
}

func (r *HookRunner) RunStepBefore(ctx context.Context, ev StepBeforeEvent) (StepDecision, []HookFailure) {
	var out StepDecision
	var failures []HookFailure
	for _, hook := range r.snapshot() {
		if hook.StepBefore == nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			failures = append(failures, HookFailure{Hook: hook.Name, Event: domain.HookStepBefore, Err: err})
			out.Deny = true
			out.Reason = fmt.Sprintf("hook %q could not run: %v", hookName(hook.Name), err)
			return out, failures
		}
		decision, err := safeCall(func() (StepDecision, error) { return hook.StepBefore(ctx, ev) })
		if err != nil {
			failures = append(failures, HookFailure{Hook: hook.Name, Event: domain.HookStepBefore, Err: err})
			out.Deny = true
			out.Reason = fmt.Sprintf("hook %q failed: %v", hookName(hook.Name), err)
			return out, failures
		}
		if decision.Deny {
			if decision.Reason == "" {
				decision.Reason = "step blocked by hook"
			}
			return decision, failures
		}
		out.Instructions = joinText(out.Instructions, decision.Instructions)
	}
	return out, failures
}

func (r *HookRunner) RunStepAfter(ctx context.Context, ev StepAfterEvent) []HookFailure {
	var failures []HookFailure
	for _, hook := range r.snapshot() {
		if hook.StepAfter == nil {
			continue
		}
		if ctx.Err() != nil {
			break
		}
		if err := safeCallErr(func() error { return hook.StepAfter(ctx, ev) }); err != nil {
			if ctx.Err() != nil {
				break
			}
			failures = append(failures, HookFailure{Hook: hook.Name, Event: domain.HookStepAfter, Err: err})
		}
	}
	return failures
}

func (r *HookRunner) RunToolBefore(ctx context.Context, ev *ToolBeforeEvent) (ToolDecision, []HookFailure) {
	var out ToolDecision
	if ev == nil {
		return out, nil
	}
	changed := false
	var failures []HookFailure
	for _, hook := range r.snapshot() {
		if hook.ToolBefore == nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			failures = append(failures, HookFailure{Hook: hook.Name, Event: domain.HookToolBefore, Err: err})
			out.Deny = true
			out.Reason = fmt.Sprintf("hook %q could not run: %v", hookName(hook.Name), err)
			return out, failures
		}
		input := app.CloneToolCall(ev.Call)
		decision, err := safeCall(func() (ToolDecision, error) { return hook.ToolBefore(ctx, ev) })
		// Only Arguments can change through the decision; direct mutations of
		// the event's tool name/id are discarded.
		ev.Call = input
		if err != nil {
			failures = append(failures, HookFailure{Hook: hook.Name, Event: domain.HookToolBefore, Err: err})
			out.Deny = true
			out.Reason = fmt.Sprintf("hook %q failed: %v", hookName(hook.Name), err)
			return out, failures
		}
		if decision.Deny {
			if decision.Reason == "" {
				decision.Reason = "tool call blocked by hook"
			}
			return decision, failures
		}
		if decision.Arguments != nil {
			if !json.Valid(decision.Arguments) {
				failures = append(failures, HookFailure{Hook: hook.Name, Event: domain.HookToolBefore, Err: errors.New("arguments are not valid JSON")})
				out.Deny = true
				out.Reason = fmt.Sprintf("hook %q returned invalid arguments", hookName(hook.Name))
				return out, failures
			}
			ev.Call.Arguments = append(json.RawMessage(nil), decision.Arguments...)
			changed = true
		}
	}
	if changed {
		out.Arguments = append(json.RawMessage(nil), ev.Call.Arguments...)
	}
	return out, failures
}

func (r *HookRunner) RunToolAfter(ctx context.Context, ev *ToolAfterEvent) (ToolResultDecision, []HookFailure) {
	var failures []HookFailure
	if ev == nil {
		return ToolResultDecision{}, nil
	}
	changed := false
	feedback := ev.Feedback
	for _, hook := range r.snapshot() {
		if hook.ToolAfter == nil {
			continue
		}
		if ctx.Err() != nil {
			break
		}
		ev.Feedback = feedback
		decision, err := safeCall(func() (ToolResultDecision, error) { return hook.ToolAfter(ctx, ev) })
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			failures = append(failures, HookFailure{Hook: hook.Name, Event: domain.HookToolAfter, Err: err})
			continue
		}
		if decision.Output != nil {
			ev.Output = *decision.Output
			changed = true
		}
		if decision.Feedback != "" {
			feedback = joinText(feedback, decision.Feedback)
		}
	}
	out := ToolResultDecision{Feedback: feedback}
	if changed {
		output := ev.Output
		out.Output = &output
	}
	return out, failures
}
