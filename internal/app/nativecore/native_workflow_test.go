package nativecore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/igorzygin/dsx/internal/app/extensions"

	"github.com/igorzygin/dsx/internal/domain"
)

type fakeWorkflowAgents struct {
	mu          sync.Mutex
	maxSlots    int
	active      int
	peakActive  int
	nextID      int
	interrupted []domain.SessionID
	run         func(ctx context.Context, spec WorkflowAgentSpec) (WorkflowOutcome, error)
	outcomes    map[domain.SessionID]chan WorkflowOutcome
}

func (f *fakeWorkflowAgents) StartWorkflowChild(ctx context.Context, spec WorkflowAgentSpec) (domain.SessionID, error) {
	f.mu.Lock()
	if f.maxSlots > 0 && f.active >= f.maxSlots {
		f.mu.Unlock()
		return "", ErrSubagentSlotBusy
	}
	f.active++
	if f.active > f.peakActive {
		f.peakActive = f.active
	}
	f.nextID++
	id := domain.SessionID(fmt.Sprintf("wf-child-%d", f.nextID))
	ch := make(chan WorkflowOutcome, 1)
	if f.outcomes == nil {
		f.outcomes = map[domain.SessionID]chan WorkflowOutcome{}
	}
	f.outcomes[id] = ch
	runFn := f.run
	f.mu.Unlock()

	go func() {
		var out WorkflowOutcome
		if runFn != nil {
			o, err := runFn(ctx, spec)
			if err != nil {
				out = WorkflowOutcome{SessionID: id, Status: "failed", Error: err.Error()}
			} else {
				out = o
				out.SessionID = id
			}
		} else {
			out = WorkflowOutcome{SessionID: id, Status: "completed", Result: "ok:" + spec.Prompt}
		}
		f.mu.Lock()
		f.active--
		f.mu.Unlock()
		ch <- out
	}()
	return id, nil
}

func (f *fakeWorkflowAgents) WaitWorkflowChild(ctx context.Context, id domain.SessionID, _ time.Duration) (WorkflowOutcome, error) {
	f.mu.Lock()
	ch := f.outcomes[id]
	f.mu.Unlock()
	select {
	case <-ctx.Done():
		return WorkflowOutcome{}, ctx.Err()
	case out := <-ch:
		return out, nil
	}
}

func (f *fakeWorkflowAgents) InterruptWorkflowChild(_ context.Context, id domain.SessionID) error {
	f.mu.Lock()
	f.interrupted = append(f.interrupted, id)
	f.mu.Unlock()
	return nil
}

func TestParseWorkflowSpecValidation(t *testing.T) {
	if strings.Contains(string(workflowTool.Parameters), `"auto"`) {
		t.Error("workflow advertises auto")
	}
	avail := map[string]bool{"read": true, "bash": true, "workflow": true, "spawn_agent": true, "context_status": true, "context_compact": true}

	valid := `{"name":"audit-files","steps":[{"id":"s1","kind":"agent","prompt":"Inspect ${args.target}"},{"id":"s2","kind":"tool","tool":"read","arguments":{"path":"README.md"}}]}`
	spec, err := parseWorkflowSpec(json.RawMessage(valid), avail)
	if err != nil || spec.TimeoutSeconds != 600 || spec.MaxAgents != 8 || spec.Steps[0].Concurrency != 2 {
		t.Fatalf("valid spec = %+v, err=%v", spec, err)
	}

	badCases := []struct {
		name string
		raw  string
	}{
		{"unknown field", `{"name":"a","unknown":1,"steps":[{"id":"s1","kind":"agent","prompt":"x"}]}`},
		{"bad name", `{"name":"Bad Name","steps":[{"id":"s1","kind":"agent","prompt":"x"}]}`},
		{"no steps", `{"name":"a","steps":[]}`},
		{"dup step id", `{"name":"a","steps":[{"id":"s1","kind":"agent","prompt":"x"},{"id":"s1","kind":"agent","prompt":"y"}]}`},
		{"disallowed orchestration tool", `{"name":"a","steps":[{"id":"s1","kind":"tool","tool":"spawn_agent"}]}`},
		{"disallowed recursive workflow", `{"name":"a","steps":[{"id":"s1","kind":"tool","tool":"workflow"}]}`},
		{"context mutations", `{"name":"a","steps":[{"id":"s1","kind":"tool","tool":"context_compact"}]}`},
		{"context snapshot", `{"name":"a","steps":[{"id":"s1","kind":"tool","tool":"context_status"}]}`},
		{"unknown tool", `{"name":"a","steps":[{"id":"s1","kind":"tool","tool":"nonexistent"}]}`},
		{"agent missing prompt", `{"name":"a","steps":[{"id":"s1","kind":"agent"}]}`},
		{"interactive mode", `{"name":"a","steps":[{"id":"s1","kind":"agent","prompt":"x","permission_mode":"auto"}]}`},
		{"bad concurrency", `{"name":"a","steps":[{"id":"s1","kind":"agent","prompt":"x","concurrency":5}]}`},
		{"bad maxAgents", `{"name":"a","maxAgents":99,"steps":[{"id":"s1","kind":"agent","prompt":"x"}]}`},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseWorkflowSpec(json.RawMessage(tc.raw), avail); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestWorkflowForeachToolStepsAndSlotWait(t *testing.T) {
	agents := &fakeWorkflowAgents{
		maxSlots: 2,
		run: func(_ context.Context, spec WorkflowAgentSpec) (WorkflowOutcome, error) {
			time.Sleep(15 * time.Millisecond)
			if strings.Contains(spec.Prompt, "bad.go") {
				return WorkflowOutcome{Status: "failed", Error: "lint error"}, nil
			}
			return WorkflowOutcome{Status: "completed", Result: "reviewed " + spec.Prompt}, nil
		},
	}
	tools := &stubNativeTools{
		defs: []domain.ModelTool{{Name: "read"}},
		exec: func(_ context.Context, call domain.ModelToolCall) (string, error) {
			return "file:" + string(call.Arguments), nil
		},
	}
	rt := NewNativeRuntime(NativeRuntimeConfig{
		SessionID:      "root",
		Conversation:   domain.Conversation{ID: "c-root", Model: "openrouter:m"},
		Tools:          tools,
		WorkflowAgents: agents,
		PermissionMode: "auto",
	})
	defer func() { _ = rt.Close() }()

	args := `{
		"name":"review-batch",
		"args":{"files":["a.go","bad.go","c.go"],"focus":"security"},
		"steps":[
			{"id":"rev","kind":"agent","prompt":"Check ${item} (${index}) for ${args.focus}","foreach":"${args.files}","concurrency":3},
			{"id":"summary","kind":"tool","tool":"read","arguments":{"first":"${steps.rev.items[0].result}"}}
		]
	}`
	out, err := rt.executeWorkflowTool(context.Background(), "t1", 1, domain.ModelToolCall{ID: "c1", Name: "workflow", Arguments: json.RawMessage(args)}, false)
	if err != nil {
		t.Fatalf("workflow failed: %v", err)
	}
	if agents.peakActive > 2 {
		t.Fatalf("peakActive=%d exceeded slot cap 2", agents.peakActive)
	}
	var parsed struct {
		Name          string `json:"name"`
		AgentsStarted int    `json:"agentsStarted"`
		Result        struct {
			Steps map[string]any `json:"steps"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("unmarshal output: %v (%s)", err, out)
	}
	if parsed.AgentsStarted != 3 {
		t.Fatalf("agentsStarted=%d, want 3", parsed.AgentsStarted)
	}
	revItems := parsed.Result.Steps["rev"].(map[string]any)["items"].([]any)
	if len(revItems) != 3 {
		t.Fatalf("len(revItems) = %d", len(revItems))
	}
	if revItems[1].(map[string]any)["status"] != "failed" || revItems[2].(map[string]any)["status"] != "completed" {
		t.Fatalf("unexpected item statuses: %+v", revItems)
	}
	summaryRes := parsed.Result.Steps["summary"].(map[string]any)["result"].(string)
	if !strings.Contains(summaryRes, "reviewed Check a.go (0) for security") {
		t.Fatalf("summaryRes = %q", summaryRes)
	}
}

func TestWorkflowAgentCapAndCancelInterruptsActive(t *testing.T) {
	var started atomic.Int32
	agents := &fakeWorkflowAgents{
		run: func(ctx context.Context, _ WorkflowAgentSpec) (WorkflowOutcome, error) {
			started.Add(1)
			<-ctx.Done()
			return WorkflowOutcome{}, ctx.Err()
		},
	}
	rt := NewNativeRuntime(NativeRuntimeConfig{
		SessionID:      "root",
		Conversation:   domain.Conversation{ID: "c-root", Model: "openrouter:m"},
		Tools:          &stubNativeTools{},
		WorkflowAgents: agents,
	})
	defer func() { _ = rt.Close() }()

	// Cap test
	capArgs := `{"name":"cap-test","maxAgents":1,"args":{"items":["a","b"]},"steps":[{"id":"s1","kind":"agent","prompt":"${item}","foreach":"${args.items}","concurrency":1}]}`
	capCtx, cancelCap := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancelCap()
	if _, err := rt.executeWorkflowTool(capCtx, "t1", 1, domain.ModelToolCall{ID: "c1", Name: "workflow", Arguments: json.RawMessage(capArgs)}, false); err == nil {
		t.Fatal("expected timeout/cap error")
	}
	if len(agents.interrupted) == 0 {
		t.Fatal("expected active child to be interrupted on cancellation")
	}

	// Non-root cannot run workflow
	childRT := NewNativeRuntime(NativeRuntimeConfig{
		SessionID:      "child",
		Conversation:   domain.Conversation{ID: "c-child", Parent: "c-root", Depth: 1, Model: "openrouter:m"},
		Tools:          &stubNativeTools{},
		WorkflowAgents: agents,
	})
	defer func() { _ = childRT.Close() }()
	if _, err := childRT.executeWorkflowTool(context.Background(), "t1", 1, domain.ModelToolCall{ID: "c1", Name: "workflow", Arguments: json.RawMessage(capArgs)}, false); err == nil {
		t.Fatal("expected non-root rejection")
	}
}

type stubNativeTools struct {
	defs []domain.ModelTool
	exec func(context.Context, domain.ModelToolCall) (string, error)
}

func (s *stubNativeTools) Definitions() []domain.ModelTool         { return s.defs }
func (s *stubNativeTools) NeedsApproval(domain.ModelToolCall) bool { return false }
func (s *stubNativeTools) Execute(ctx context.Context, c domain.ModelToolCall) (string, error) {
	if s.exec != nil {
		return s.exec(ctx, c)
	}
	return "", errors.New("not implemented")
}

func TestWorkflowForeachCancelAfterFirstItemFails(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agents := &fakeWorkflowAgents{
		run: func(_ context.Context, spec WorkflowAgentSpec) (WorkflowOutcome, error) {
			if strings.Contains(spec.Prompt, "first") {
				cancel()
				return WorkflowOutcome{Status: "completed", Result: "first ok"}, nil
			}
			return WorkflowOutcome{Status: "completed", Result: "second ok"}, nil
		},
	}
	rt := NewNativeRuntime(NativeRuntimeConfig{
		SessionID:      "root",
		Conversation:   domain.Conversation{ID: "c-root", Model: "openrouter:m"},
		Tools:          &stubNativeTools{},
		WorkflowAgents: agents,
	})
	defer func() { _ = rt.Close() }()

	args := `{"name":"cancel-mid","args":{"items":["first","second"]},"steps":[{"id":"s1","kind":"agent","prompt":"item ${item}","foreach":"${args.items}","concurrency":1}]}`
	if _, err := rt.executeWorkflowTool(ctx, "t1", 1, domain.ModelToolCall{ID: "c1", Name: "workflow", Arguments: json.RawMessage(args)}, false); err == nil {
		t.Fatal("expected cancellation error instead of partial success")
	}
}

func TestWorkflowTemplatesAndUTF8Truncation(t *testing.T) {
	scope := map[string]any{"args": map[string]any{"prefix": "hello", "num": 42}}
	// Literal braces after placeholder must interpolate as string, not fail as single path
	val, err := resolveWorkflowValue("${args.prefix} {json}", scope)
	if err != nil || val != "hello {json}" {
		t.Fatalf("resolveWorkflowValue literal brace = (%v, %v)", val, err)
	}
	// Exact single placeholder preserves scalar type
	numVal, err := resolveWorkflowValue("${args.num}", scope)
	if err != nil || numVal != 42 {
		t.Fatalf("resolveWorkflowValue single placeholder = (%v, %v)", numVal, err)
	}
	// UTF-8 safe truncation on multi-byte Cyrillic/emoji string
	cyrillic := strings.Repeat("Ж", 50) // 100 bytes
	cut := truncateUTF8(cyrillic, 15)
	if !utf8.ValidString(cut) || len(cut) > 15 || len(cut) != 14 {
		t.Fatalf("truncateUTF8 invalid: len=%d valid=%v", len(cut), utf8.ValidString(cut))
	}
}

func TestWorkflowAutoReviewAndToolPolicyRestrictions(t *testing.T) {
	agents := &fakeWorkflowAgents{}
	tools := &stubNativeTools{
		defs: []domain.ModelTool{
			{Name: "list_agents"},
			{Name: "team_task_create"},
			{Name: "team_task_update"},
		},
	}
	rt := NewNativeRuntime(NativeRuntimeConfig{
		SessionID:      "root",
		Conversation:   domain.Conversation{ID: "c-root", Model: "openrouter:m"},
		Tools:          tools,
		WorkflowAgents: agents,
	})
	defer func() { _ = rt.Close() }()

	for _, name := range []string{"workflow", "list_agents", "team_task_create", "team_task_update"} {
		_, _, err := rt.executeToolWithImage(context.Background(), "t1", 1, domain.ModelToolCall{ID: "c-" + name, Name: name, Arguments: json.RawMessage(`{}`)}, toolExecOptions{autoReview: true})
		if err == nil || !strings.Contains(err.Error(), "auto-review") {
			t.Fatalf("autoReview did not block %s: err=%v", name, err)
		}
	}

	// ToolPolicy excluding workflow hides it from definitions
	reg := extensions.NewToolRegistry()
	res, err := reg.ResolveSelection(extensions.ToolSelection{ToolSets: []string{"coding"}})
	if err != nil {
		t.Fatal(err)
	}
	restrictedRT := NewNativeRuntime(NativeRuntimeConfig{
		SessionID:      "root",
		Conversation:   domain.Conversation{ID: "c-root", Model: "openrouter:m"},
		Tools:          &stubNativeTools{},
		WorkflowAgents: agents,
		ToolPolicy:     extensions.PolicyForSelection(res),
	})
	defer func() { _ = restrictedRT.Close() }()
	for _, d := range restrictedRT.definitions() {
		if d.Name == "workflow" {
			t.Fatal("workflow should be hidden when excluded by ToolPolicy")
		}
	}
}
