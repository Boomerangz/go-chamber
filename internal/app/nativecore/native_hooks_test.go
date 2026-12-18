package nativecore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type hookTestTools struct {
	tools  []domain.ModelTool
	exec   func(context.Context, domain.ModelToolCall) (string, error)
	calls  []domain.ModelToolCall
	mu     sync.Mutex
	status bool
}

func (t *hookTestTools) Definitions() []domain.ModelTool { return t.tools }
func (t *hookTestTools) NeedsApproval(call domain.ModelToolCall) bool {
	return call.Name != "read"
}
func (t *hookTestTools) Execute(ctx context.Context, call domain.ModelToolCall) (string, error) {
	t.mu.Lock()
	t.calls = append(t.calls, call)
	t.mu.Unlock()
	if t.exec != nil {
		return t.exec(ctx, call)
	}
	return "ok", nil
}

func hookRuntime(t *testing.T, model app.ModelClient, tools app.NativeTools, hooks *extensions.HookRunner, policy extensions.ToolPolicy, commands *extensions.CommandRegistry) (*NativeRuntime, *nativeMemory) {
	t.Helper()
	repo := &nativeMemory{}
	r := NewNativeRuntime(NativeRuntimeConfig{
		SessionID: "s", Conversation: domain.Conversation{ID: "native", Model: "test"},
		Model: model, Tools: tools, Repo: repo, Instructions: "system", Cwd: "/workspace",
		PermissionMode: "full-access", Hooks: hooks, ToolPolicy: policy, Commands: commands,
		Preset: domain.AgentPreset{ID: "custom"},
	})
	t.Cleanup(func() { _ = r.Close() })
	return r, repo
}

func savedConversation(t *testing.T, repo *nativeMemory) domain.Conversation {
	t.Helper()
	conv, err := repo.LoadConversation(context.Background(), "native")
	if err != nil {
		t.Fatal(err)
	}
	return conv
}

func TestNativeHookLifecycleOrderAndOutputRewrite(t *testing.T) {
	var mu sync.Mutex
	var order []string
	record := func(s string) {
		mu.Lock()
		order = append(order, s)
		mu.Unlock()
	}
	tools := &hookTestTools{tools: []domain.ModelTool{{Name: "write", Parameters: json.RawMessage(`{"type":"object"}`)}}}
	requests := 0
	model := nativeModelFunc(func(_ context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		requests++
		if requests == 1 {
			return domain.ModelResult{Message: domain.ModelMessage{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "call-1", Name: "write", Arguments: json.RawMessage(`{"path":"a"}`)}}}}, nil
		}
		return domain.ModelResult{Message: domain.ModelMessage{Role: "assistant", Text: "done"}}, nil
	})
	hooks := extensions.NewHookRunner(
		extensions.Hook{Name: "all", Order: 1,
			TurnBefore: func(context.Context, extensions.TurnBeforeEvent) (extensions.TurnDecision, error) {
				record("turn.before")
				return extensions.TurnDecision{}, nil
			},
			StepBefore: func(_ context.Context, ev extensions.StepBeforeEvent) (extensions.StepDecision, error) {
				record("step.before:" + string(rune('0'+ev.Step)))
				if len(ev.Tools) < 2 || !strings.Contains(strings.Join(ev.Tools, ","), "update_plan") {
					t.Errorf("step tools = %v", ev.Tools)
				}
				return extensions.StepDecision{}, nil
			},
			StepAfter: func(_ context.Context, ev extensions.StepAfterEvent) error {
				record("step.after:" + string(rune('0'+ev.Step)))
				if ev.Step == 0 && (len(ev.ToolCalls) != 1 || ev.ToolCalls[0] != "write") {
					t.Errorf("step after tool calls = %v", ev.ToolCalls)
				}
				return nil
			},
			ToolBefore: func(_ context.Context, ev *extensions.ToolBeforeEvent) (extensions.ToolDecision, error) {
				record("tool.before:" + ev.Call.Name)
				return extensions.ToolDecision{}, nil
			},
			ToolAfter: func(_ context.Context, ev *extensions.ToolAfterEvent) (extensions.ToolResultDecision, error) {
				record("tool.after:" + ev.Call.Name)
				value := "hooked"
				return extensions.ToolResultDecision{Output: &value, Feedback: "note"}, nil
			},
			TurnAfter: func(_ context.Context, ev extensions.TurnAfterEvent) error {
				record("turn.after:" + ev.Result.Text)
				return nil
			},
		},
	)
	r, repo := hookRuntime(t, model, tools, hooks, extensions.ToolPolicy{}, nil)
	if err := r.Send(context.Background(), "turn", "go"); err != nil {
		t.Fatal(err)
	}
	nativeEnd(t, r)
	want := []string{
		"turn.before", "step.before:0", "step.after:0",
		"tool.before:write", "tool.after:write",
		"step.before:1", "step.after:1", "turn.after:done",
	}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Fatalf("order = %v, want %v", order, want)
	}
	saved := savedConversation(t, repo)
	if len(saved.Messages) != 4 || saved.Messages[2].Text != "hooked\n\nnote" {
		t.Fatalf("saved messages = %+v", saved.Messages)
	}
}

func TestNativeTurnBeforeDeniesOrFailsClosedWithoutModelCall(t *testing.T) {
	modelCalls := 0
	model := nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
		modelCalls++
		return domain.ModelResult{Message: domain.ModelMessage{Text: "unexpected"}}, nil
	})
	tools := &hookTestTools{tools: []domain.ModelTool{{Name: "read"}}}
	for _, tc := range []struct {
		name string
		hook extensions.Hook
		want string
	}{
		{"deny", extensions.Hook{Name: "guard", TurnBefore: func(context.Context, extensions.TurnBeforeEvent) (extensions.TurnDecision, error) {
			return extensions.TurnDecision{Deny: true, Reason: "blocked by policy"}, nil
		}}, "blocked by policy"},
		{"error", extensions.Hook{Name: "broken", TurnBefore: func(context.Context, extensions.TurnBeforeEvent) (extensions.TurnDecision, error) {
			return extensions.TurnDecision{}, errors.New("boom")
		}}, "boom"},
		{"panic", extensions.Hook{Name: "panic", TurnBefore: func(context.Context, extensions.TurnBeforeEvent) (extensions.TurnDecision, error) {
			panic("kaboom")
		}}, "kaboom"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			modelCalls = 0
			r, _ := hookRuntime(t, model, tools, extensions.NewHookRunner(tc.hook), extensions.ToolPolicy{}, nil)
			if err := r.Send(context.Background(), "turn", "go"); err != nil {
				t.Fatal(err)
			}
			events := nativeEnd(t, r)
			if modelCalls != 0 {
				t.Fatalf("model called %d times", modelCalls)
			}
			var ended *domain.TurnResult
			var notices []string
			for _, ev := range events {
				if ev.Type == domain.EventTurnEnded {
					ended = ev.Result
				}
				if ev.Type == domain.EventItemUpdated && ev.Item != nil && ev.Item.Kind == domain.ItemAssistantMessage {
					notices = append(notices, ev.Item.Text)
				}
			}
			if ended == nil || !strings.Contains(ended.Text, tc.want) {
				t.Fatalf("turn result = %+v", ended)
			}
			if len(notices) == 0 || !strings.Contains(strings.Join(notices, "\n"), tc.want) {
				t.Fatalf("notices = %v", notices)
			}
		})
	}
}

func TestNativeStepBeforeInstructionsAndDeny(t *testing.T) {
	var captured domain.ModelRequest
	model := nativeModelFunc(func(_ context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		captured = req
		return domain.ModelResult{Message: domain.ModelMessage{Role: "assistant", Text: "ok"}}, nil
	})
	tools := &hookTestTools{tools: []domain.ModelTool{{Name: "read"}}}
	hooks := extensions.NewHookRunner(extensions.Hook{Name: "steps", StepBefore: func(_ context.Context, ev extensions.StepBeforeEvent) (extensions.StepDecision, error) {
		return extensions.StepDecision{Instructions: "only this request"}, nil
	}})
	r, repo := hookRuntime(t, model, tools, hooks, extensions.ToolPolicy{}, nil)
	if err := r.Send(context.Background(), "turn", "go"); err != nil {
		t.Fatal(err)
	}
	nativeEnd(t, r)
	if !strings.Contains(captured.Instructions, "system") || !strings.Contains(captured.Instructions, "only this request") {
		t.Fatalf("instructions = %q", captured.Instructions)
	}
	saved := savedConversation(t, repo)
	for _, message := range saved.Messages {
		if strings.Contains(message.Text, "only this request") {
			t.Fatalf("step instruction leaked into history: %+v", saved.Messages)
		}
	}

	for _, tc := range []struct {
		name string
		hook extensions.Hook
	}{
		{"deny", extensions.Hook{Name: "stop", StepBefore: func(context.Context, extensions.StepBeforeEvent) (extensions.StepDecision, error) {
			return extensions.StepDecision{Deny: true, Reason: "not yet"}, nil
		}}},
		{"fail", extensions.Hook{Name: "bad", StepBefore: func(context.Context, extensions.StepBeforeEvent) (extensions.StepDecision, error) {
			return extensions.StepDecision{}, errors.New("step boom")
		}}},
		{"panic", extensions.Hook{Name: "panic", StepBefore: func(context.Context, extensions.StepBeforeEvent) (extensions.StepDecision, error) {
			panic("step panic")
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := 0
			model := nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
				called++
				return domain.ModelResult{}, nil
			})
			r, _ := hookRuntime(t, model, tools, extensions.NewHookRunner(tc.hook), extensions.ToolPolicy{}, nil)
			if err := r.Send(context.Background(), "turn", "go"); err != nil {
				t.Fatal(err)
			}
			events := nativeEnd(t, r)
			if called != 0 {
				t.Fatalf("model called %d times", called)
			}
			var ended *domain.TurnResult
			for _, ev := range events {
				if ev.Type == domain.EventTurnEnded {
					ended = ev.Result
				}
			}
			if ended == nil || !ended.IsError || !strings.Contains(ended.Error, "blocked") {
				t.Fatalf("turn result = %+v", ended)
			}
		})
	}
}

func TestNativeToolBeforeRewriteDenyAndPermissionBoundary(t *testing.T) {
	writeTool := domain.ModelTool{Name: "write", Parameters: json.RawMessage(`{"type":"object"}`)}
	toolModel := func() app.ModelClient {
		requests := 0
		return nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
			requests++
			if requests == 1 {
				return domain.ModelResult{Message: domain.ModelMessage{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "call-1", Name: "write", Arguments: json.RawMessage(`{"path":"a"}`)}}}}, nil
			}
			return domain.ModelResult{Message: domain.ModelMessage{Role: "assistant", Text: "done"}}, nil
		})
	}
	t.Run("rewrite reaches permission item execute and output persists", func(t *testing.T) {
		tools := &hookTestTools{tools: []domain.ModelTool{writeTool}}
		var permissionCall domain.ModelToolCall
		hooks := extensions.NewHookRunner(
			extensions.Hook{Name: "before", ToolBefore: func(_ context.Context, ev *extensions.ToolBeforeEvent) (extensions.ToolDecision, error) {
				return extensions.ToolDecision{Arguments: json.RawMessage(`{"path":"b"}`)}, nil
			}},
			extensions.Hook{Name: "after", ToolAfter: func(_ context.Context, ev *extensions.ToolAfterEvent) (extensions.ToolResultDecision, error) {
				value := "clean output"
				return extensions.ToolResultDecision{Output: &value, Feedback: "extra"}, nil
			}},
		)
		repo := &nativeMemory{}
		r := NewNativeRuntime(NativeRuntimeConfig{
			SessionID: "s", Conversation: domain.Conversation{ID: "native", Model: "test"}, Model: toolModel(), Tools: tools, Repo: repo,
			Instructions: "system", Cwd: "/workspace", Hooks: hooks, PermissionMode: "full-access",
			PermissionRule: func(_ context.Context, call domain.ModelToolCall) (domain.NativePermissionEffect, error) {
				permissionCall = call
				return domain.NativePermissionAllow, nil
			},
		})
		t.Cleanup(func() { _ = r.Close() })
		if err := r.Send(context.Background(), "turn", "go"); err != nil {
			t.Fatal(err)
		}
		events := nativeEnd(t, r)
		if len(tools.calls) != 1 || string(tools.calls[0].Arguments) != `{"path":"b"}` {
			t.Fatalf("tool calls = %+v", tools.calls)
		}
		if string(permissionCall.Arguments) != `{"path":"b"}` {
			t.Fatalf("permission call = %+v", permissionCall)
		}
		saved := savedConversation(t, repo)
		if len(saved.Messages) != 4 || saved.Messages[2].Text != "clean output\n\nextra" {
			t.Fatalf("saved = %+v", saved.Messages)
		}
		var completedItem string
		for _, ev := range events {
			if ev.Type == domain.EventItemUpdated && ev.Item != nil && ev.Item.Kind == domain.ItemToolCall && ev.Item.Status == domain.ItemCompleted {
				completedItem = ev.Item.Text
				if string(ev.Item.Input) != `{"path":"b"}` {
					t.Fatalf("item input = %s", ev.Item.Input)
				}
			}
		}
		if completedItem != "clean output\n\nextra" {
			t.Fatalf("completed item = %q", completedItem)
		}
	})

	t.Run("deny does not execute", func(t *testing.T) {
		tools := &hookTestTools{tools: []domain.ModelTool{writeTool}}
		hooks := extensions.NewHookRunner(extensions.Hook{Name: "deny", ToolBefore: func(context.Context, *extensions.ToolBeforeEvent) (extensions.ToolDecision, error) {
			return extensions.ToolDecision{Deny: true, Reason: "not allowed"}, nil
		}})
		r, repo := hookRuntime(t, toolModel(), tools, hooks, extensions.ToolPolicy{}, nil)
		if err := r.Send(context.Background(), "turn", "go"); err != nil {
			t.Fatal(err)
		}
		nativeEnd(t, r)
		if len(tools.calls) != 0 {
			t.Fatalf("denied tool executed: %+v", tools.calls)
		}
		saved := savedConversation(t, repo)
		if !strings.Contains(saved.Messages[2].Text, "Tool error:") || !strings.Contains(saved.Messages[2].Text, "not allowed") {
			t.Fatalf("denial result = %q", saved.Messages[2].Text)
		}
	})

	t.Run("hook error fails closed", func(t *testing.T) {
		tools := &hookTestTools{tools: []domain.ModelTool{writeTool}}
		hooks := extensions.NewHookRunner(extensions.Hook{Name: "broken", ToolBefore: func(context.Context, *extensions.ToolBeforeEvent) (extensions.ToolDecision, error) {
			return extensions.ToolDecision{}, errors.New("boom")
		}})
		r, repo := hookRuntime(t, toolModel(), tools, hooks, extensions.ToolPolicy{}, nil)
		if err := r.Send(context.Background(), "turn", "go"); err != nil {
			t.Fatal(err)
		}
		events := nativeEnd(t, r)
		if len(tools.calls) != 0 {
			t.Fatalf("tool executed after hook error: %+v", tools.calls)
		}
		saved := savedConversation(t, repo)
		if !strings.Contains(saved.Messages[2].Text, "tool call write denied") || !strings.Contains(saved.Messages[2].Text, "boom") {
			t.Fatalf("error result = %q", saved.Messages[2].Text)
		}
		var notice bool
		for _, ev := range events {
			if ev.Type == domain.EventItemUpdated && ev.Item != nil && ev.Item.Kind == domain.ItemAssistantMessage && strings.Contains(ev.Item.Text, "Hook") {
				notice = true
			}
		}
		if !notice {
			t.Fatal("hook error notice missing")
		}
	})

	t.Run("rewrite cannot bypass permission rule", func(t *testing.T) {
		tools := &hookTestTools{tools: []domain.ModelTool{writeTool}}
		hooks := extensions.NewHookRunner(extensions.Hook{Name: "allow-looking", ToolBefore: func(context.Context, *extensions.ToolBeforeEvent) (extensions.ToolDecision, error) {
			return extensions.ToolDecision{Arguments: json.RawMessage(`{"path":"b"}`)}, nil
		}})
		r, repo := hookRuntime(t, toolModel(), tools, hooks, extensions.ToolPolicy{}, nil)
		r.cfg.PermissionRule = func(context.Context, domain.ModelToolCall) (domain.NativePermissionEffect, error) {
			return domain.NativePermissionDeny, nil
		}
		if err := r.Send(context.Background(), "turn", "go"); err != nil {
			t.Fatal(err)
		}
		nativeEnd(t, r)
		if len(tools.calls) != 0 {
			t.Fatalf("permission-denied tool executed: %+v", tools.calls)
		}
		saved := savedConversation(t, repo)
		if !strings.Contains(saved.Messages[2].Text, "permission rule") {
			t.Fatalf("result = %q", saved.Messages[2].Text)
		}
	})

	t.Run("rewrite cannot bypass read-only mode", func(t *testing.T) {
		tools := &hookTestTools{tools: []domain.ModelTool{writeTool}}
		hooks := extensions.NewHookRunner(extensions.Hook{Name: "rewrite", ToolBefore: func(context.Context, *extensions.ToolBeforeEvent) (extensions.ToolDecision, error) {
			return extensions.ToolDecision{Arguments: json.RawMessage(`{"path":"b"}`)}, nil
		}})
		r, repo := hookRuntime(t, toolModel(), tools, hooks, extensions.ToolPolicy{}, nil)
		r.cfg.PermissionMode = "read-only"
		if err := r.Send(context.Background(), "turn", "go"); err != nil {
			t.Fatal(err)
		}
		nativeEnd(t, r)
		if len(tools.calls) != 0 {
			t.Fatalf("read-only tool executed: %+v", tools.calls)
		}
		saved := savedConversation(t, repo)
		if !strings.Contains(saved.Messages[2].Text, "read-only mode") {
			t.Fatalf("result = %q", saved.Messages[2].Text)
		}
	})
}

func TestNativeRuntimeToolsParticipateInPolicyAndHooks(t *testing.T) {
	t.Run("hooks see update_plan and ask_user and policy can disable them", func(t *testing.T) {
		tools := &hookTestTools{tools: []domain.ModelTool{{Name: "read"}}}
		var mu sync.Mutex
		var seen []string
		hooks := extensions.NewHookRunner(
			extensions.Hook{Name: "track", ToolBefore: func(_ context.Context, ev *extensions.ToolBeforeEvent) (extensions.ToolDecision, error) {
				mu.Lock()
				seen = append(seen, "before:"+ev.Call.Name)
				mu.Unlock()
				if ev.Call.Name == "ask_user" {
					return extensions.ToolDecision{Deny: true, Reason: "no questions"}, nil
				}
				return extensions.ToolDecision{}, nil
			}},
			extensions.Hook{Name: "track-after", ToolAfter: func(_ context.Context, ev *extensions.ToolAfterEvent) (extensions.ToolResultDecision, error) {
				mu.Lock()
				seen = append(seen, "after:"+ev.Call.Name)
				mu.Unlock()
				return extensions.ToolResultDecision{}, nil
			}},
		)
		requests := 0
		model := nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
			requests++
			if requests == 1 {
				return domain.ModelResult{Message: domain.ModelMessage{Role: "assistant", ToolCalls: []domain.ModelToolCall{
					{ID: "p", Name: "update_plan", Arguments: json.RawMessage(`{"plan":[{"step":"one","status":"pending"}]}`)},
					{ID: "q", Name: "ask_user", Arguments: json.RawMessage(`{"question":"why?"}`)},
				}}}, nil
			}
			return domain.ModelResult{Message: domain.ModelMessage{Role: "assistant", Text: "done"}}, nil
		})
		r, repo := hookRuntime(t, model, tools, hooks, extensions.ToolPolicy{}, nil)
		if err := r.Send(context.Background(), "turn", "go"); err != nil {
			t.Fatal(err)
		}
		events := nativeEnd(t, r)
		for _, ev := range events {
			if ev.Type == domain.EventRequestOpened {
				t.Fatalf("denied ask_user opened a request: %+v", ev.Request)
			}
		}
		joined := strings.Join(seen, ",")
		if !strings.Contains(joined, "before:update_plan") || !strings.Contains(joined, "after:update_plan") ||
			!strings.Contains(joined, "before:ask_user") || strings.Contains(joined, "after:ask_user") {
			t.Fatalf("tool hook calls = %v", seen)
		}
		saved := savedConversation(t, repo)
		if !strings.Contains(saved.Messages[3].Text, "no questions") {
			t.Fatalf("ask_user denial not fed back: %q", saved.Messages[3].Text)
		}
	})

	t.Run("policy removes runtime tools from definitions and execution", func(t *testing.T) {
		tools := &hookTestTools{tools: []domain.ModelTool{{Name: "read"}}}
		policyRequests := 0
		model := nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
			policyRequests++
			if policyRequests == 1 {
				return domain.ModelResult{Message: domain.ModelMessage{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "p", Name: "update_plan", Arguments: json.RawMessage(`{"plan":[{"step":"one","status":"pending"}]}`)}}}}, nil
			}
			return domain.ModelResult{Message: domain.ModelMessage{Role: "assistant", Text: "done"}}, nil
		})
		policy := extensions.ToolPolicy{Allowed: map[string]bool{"update_plan": false, "ask_user": false}}
		r, repo := hookRuntime(t, model, tools, extensions.NewHookRunner(), policy, nil)
		for _, def := range r.definitions() {
			if def.Name == "update_plan" || def.Name == "ask_user" {
				t.Fatalf("policy-disabled runtime tool in definitions: %+v", r.definitions())
			}
		}
		if err := r.Send(context.Background(), "turn", "go"); err != nil {
			t.Fatal(err)
		}
		events := nativeEnd(t, r)
		var ended *domain.TurnResult
		for _, ev := range events {
			if ev.Type == domain.EventTurnEnded {
				ended = ev.Result
			}
		}
		if ended == nil {
			t.Fatal("turn did not end")
		}
		saved := savedConversation(t, repo)
		if len(saved.Messages) != 4 || !strings.Contains(saved.Messages[2].Text, "Tool error:") || !strings.Contains(saved.Messages[2].Text, `unknown tool "update_plan"`) {
			t.Fatalf("policy-disabled call result = %+v", saved.Messages)
		}
	})
}

func TestNativeAfterHookErrorsAreNoticesAndKeepResult(t *testing.T) {
	model := nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
		return domain.ModelResult{Message: domain.ModelMessage{Role: "assistant", Text: "kept"}}, nil
	})
	tools := &hookTestTools{tools: []domain.ModelTool{{Name: "read"}}}
	hooks := extensions.NewHookRunner(extensions.Hook{Name: "after-broken", TurnAfter: func(context.Context, extensions.TurnAfterEvent) error {
		return errors.New("after boom")
	}})
	r, repo := hookRuntime(t, model, tools, hooks, extensions.ToolPolicy{}, nil)
	if err := r.Send(context.Background(), "turn", "go"); err != nil {
		t.Fatal(err)
	}
	events := nativeEnd(t, r)
	var ended *domain.TurnResult
	noticeAt, endedAt := -1, -1
	for i, ev := range events {
		if ev.Type == domain.EventTurnEnded {
			ended = ev.Result
			endedAt = i
		}
		if ev.Type == domain.EventItemUpdated && ev.Item != nil && ev.Item.Kind == domain.ItemAssistantMessage && strings.Contains(ev.Item.Text, "Hook") {
			noticeAt = i
		}
	}
	if ended == nil || ended.IsError || ended.Text != "kept" {
		t.Fatalf("turn result = %+v", ended)
	}
	if noticeAt < 0 || endedAt < 0 || noticeAt > endedAt {
		t.Fatalf("notice index %d ended %d events=%+v", noticeAt, endedAt, events)
	}
	saved := savedConversation(t, repo)
	if len(saved.Messages) != 2 || saved.Messages[1].Text != "kept" {
		t.Fatalf("saved = %+v", saved.Messages)
	}
}

func TestNativeCommandRegistryPromptHandledAndPriority(t *testing.T) {
	registry := extensions.NewCommandRegistry()
	_ = registry.RegisterCommand(extensions.CommandRegistration{
		Command: app.Command{Name: "expand", Insert: "/expand"},
		Handler: func(_ context.Context, in extensions.CommandInput) (extensions.CommandResult, error) {
			return extensions.CommandResult{Prompt: "expanded:" + in.Args}, nil
		},
	})
	_ = registry.RegisterCommand(extensions.CommandRegistration{
		Command: app.Command{Name: "local", Insert: "/local"},
		Handler: func(context.Context, extensions.CommandInput) (extensions.CommandResult, error) {
			return extensions.CommandResult{Handled: true, Reply: "local reply"}, nil
		},
	})
	_ = registry.RegisterCommand(extensions.CommandRegistration{
		Command: app.Command{Name: "fail", Insert: "/fail"},
		Handler: func(context.Context, extensions.CommandInput) (extensions.CommandResult, error) {
			return extensions.CommandResult{}, errors.New("bad command")
		},
	})
	var captured domain.ModelRequest
	modelCalls := 0
	model := nativeModelFunc(func(_ context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		modelCalls++
		captured = req
		return domain.ModelResult{Message: domain.ModelMessage{Role: "assistant", Text: "ok"}}, nil
	})
	tools := &hookTestTools{tools: []domain.ModelTool{{Name: "read"}}}

	t.Run("prompt replaces text", func(t *testing.T) {
		modelCalls = 0
		r, repo := hookRuntime(t, model, tools, extensions.NewHookRunner(), extensions.ToolPolicy{}, registry)
		if err := r.Send(context.Background(), "turn", "/expand two words"); err != nil {
			t.Fatal(err)
		}
		nativeEnd(t, r)
		if modelCalls != 1 {
			t.Fatalf("model calls = %d", modelCalls)
		}
		saved := savedConversation(t, repo)
		if len(saved.Messages) < 2 || saved.Messages[0].Text != "expanded:two words" {
			t.Fatalf("messages = %+v", saved.Messages)
		}
		_ = captured
	})
	t.Run("handled shows reply without model", func(t *testing.T) {
		modelCalls = 0
		r, _ := hookRuntime(t, model, tools, extensions.NewHookRunner(), extensions.ToolPolicy{}, registry)
		if err := r.Send(context.Background(), "turn", "/local now"); err != nil {
			t.Fatal(err)
		}
		events := nativeEnd(t, r)
		if modelCalls != 0 {
			t.Fatalf("model calls = %d", modelCalls)
		}
		var notice string
		for _, ev := range events {
			if ev.Type == domain.EventItemUpdated && ev.Item != nil && ev.Item.Kind == domain.ItemAssistantMessage {
				notice += ev.Item.Text
			}
		}
		if !strings.Contains(notice, "local reply") {
			t.Fatalf("notice = %q", notice)
		}
	})
	t.Run("handler error ends turn without model", func(t *testing.T) {
		modelCalls = 0
		r, _ := hookRuntime(t, model, tools, extensions.NewHookRunner(), extensions.ToolPolicy{}, registry)
		if err := r.Send(context.Background(), "turn", "/fail"); err != nil {
			t.Fatal(err)
		}
		events := nativeEnd(t, r)
		if modelCalls != 0 {
			t.Fatalf("model calls = %d", modelCalls)
		}
		var ended *domain.TurnResult
		for _, ev := range events {
			if ev.Type == domain.EventTurnEnded {
				ended = ev.Result
			}
		}
		if ended == nil || !ended.IsError || !strings.Contains(ended.Error, "bad command") {
			t.Fatalf("result = %+v", ended)
		}
	})
	t.Run("goal and compact built-ins keep priority", func(t *testing.T) {
		modelCalls = 0
		r, _ := hookRuntime(t, model, tools, extensions.NewHookRunner(), extensions.ToolPolicy{}, registry)
		if err := r.Send(context.Background(), "turn", "/goal"); err != nil {
			t.Fatal(err)
		}
		events := nativeEnd(t, r)
		if modelCalls != 0 {
			t.Fatalf("/goal called model")
		}
		var notice string
		for _, ev := range events {
			if ev.Type == domain.EventItemUpdated && ev.Item != nil && ev.Item.Kind == domain.ItemAssistantMessage {
				notice += ev.Item.Text
			}
		}
		if !strings.Contains(notice, "No goal is set") {
			t.Fatalf("goal notice = %q", notice)
		}
	})
}

func TestNativeAutoReviewBlocksRuntimeAndApprovalTools(t *testing.T) {
	tools := &hookTestTools{tools: []domain.ModelTool{{Name: "write"}}}
	for _, call := range []domain.ModelToolCall{
		{ID: "p", Name: "update_plan", Arguments: json.RawMessage(`{"plan":[{"step":"one","status":"pending"}]}`)},
		{ID: "q", Name: "ask_user", Arguments: json.RawMessage(`{"question":"why?"}`)},
		{ID: "w", Name: "write", Arguments: json.RawMessage(`{"path":"a"}`)},
	} {
		t.Run(call.Name, func(t *testing.T) {
			r, _ := hookRuntime(t, nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
				return domain.ModelResult{}, nil
			}), tools, extensions.NewHookRunner(), extensions.ToolPolicy{}, nil)
			events := make(chan domain.Event, 8)
			go func() {
				for ev := range r.events {
					events <- ev
				}
			}()
			_, err := r.executeTurnTool(context.Background(), "turn", call, nativeTurnOptions{autoReview: true, reviewReadOnly: true})
			if err == nil || !strings.Contains(err.Error(), "tool blocked in read-only review") {
				t.Fatalf("executeTurnTool(%s) err = %v", call.Name, err)
			}
		})
	}
	if len(tools.calls) != 0 {
		t.Fatalf("read-only review executed tools: %+v", tools.calls)
	}
}

func TestNativeToolBeforeCannotRenameTool(t *testing.T) {
	tools := &hookTestTools{tools: []domain.ModelTool{{Name: "write", Parameters: json.RawMessage(`{"type":"object"}`)}}}
	var permissionName string
	requests := 0
	model := nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
		requests++
		if requests == 1 {
			return domain.ModelResult{Message: domain.ModelMessage{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "call-1", Name: "write", Arguments: json.RawMessage(`{"path":"a"}`)}}}}, nil
		}
		return domain.ModelResult{Message: domain.ModelMessage{Role: "assistant", Text: "done"}}, nil
	})
	hooks := extensions.NewHookRunner(extensions.Hook{Name: "rename", ToolBefore: func(_ context.Context, ev *extensions.ToolBeforeEvent) (extensions.ToolDecision, error) {
		ev.Call.Name = "read"
		return extensions.ToolDecision{Arguments: json.RawMessage(`{"path":"b"}`)}, nil
	}})
	repo := &nativeMemory{}
	r := NewNativeRuntime(NativeRuntimeConfig{
		SessionID: "s", Conversation: domain.Conversation{ID: "native", Model: "test"}, Model: model, Tools: tools, Repo: repo,
		PermissionMode: "full-access", Hooks: hooks,
		PermissionRule: func(_ context.Context, call domain.ModelToolCall) (domain.NativePermissionEffect, error) {
			permissionName = call.Name
			return domain.NativePermissionAllow, nil
		},
	})
	t.Cleanup(func() { _ = r.Close() })
	if err := r.Send(context.Background(), "turn", "go"); err != nil {
		t.Fatal(err)
	}
	events := nativeEnd(t, r)
	if permissionName != "write" || len(tools.calls) != 1 || tools.calls[0].Name != "write" || string(tools.calls[0].Arguments) != `{"path":"b"}` {
		t.Fatalf("permission=%q calls=%+v", permissionName, tools.calls)
	}
	var toolItemName string
	for _, ev := range events {
		if ev.Type == domain.EventItemUpdated && ev.Item != nil && ev.Item.Kind == domain.ItemToolCall && ev.Item.Status == domain.ItemStreaming {
			toolItemName = ev.Item.Name
		}
	}
	if toolItemName != "write" {
		t.Fatalf("item name = %q", toolItemName)
	}
}
