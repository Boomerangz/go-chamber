package native

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativeChildSettingsAndPermissionCeiling(t *testing.T) {
	for _, tc := range []struct {
		parent, requested, want string
	}{
		{parent: "full-access", requested: "read-only", want: "read-only"},
		{parent: "full-access", want: "full-access"},
		{parent: "auto", want: "read-only"},
		{parent: "", want: "read-only"},
		{parent: "safety-net", want: "safety-net"},
		{parent: "full-access", requested: "auto"},
		{parent: "read-only", want: "read-only"},
		{parent: "", requested: "auto"},
		{parent: "read-only", requested: "auto"},
		{parent: "auto", requested: "full-access"},
		{parent: "full-access", requested: "invalid"},
	} {
		t.Run(tc.parent+" to "+tc.requested, func(t *testing.T) {
			ctx := context.Background()
			f, model := testFactory(t)
			f.Providers["other"] = Provider{Client: model, Catalog: model}
			var thread string
			tasks := &taskTools{base: noTools{}, factory: f, parent: domain.Conversation{
				ID: "parent", Model: "codex:fresh", Effort: "high", PermissionMode: tc.parent,
			}, emit: func(e domain.Event) { thread = e.Subagent.ThreadID }}
			args := fmt.Sprintf(`{"task":"review","background":true,"permission_mode":%q,"model":"other:fresh"}`, tc.requested)
			_, err := tasks.Execute(ctx, domain.ModelToolCall{Name: "spawn_agent", Arguments: json.RawMessage(args)})
			if tc.want == "" {
				if err == nil || thread != "" {
					t.Fatalf("invalid permission launched child %q, err %v", thread, err)
				}
				return
			}
			if err != nil || thread == "" {
				t.Fatalf("missing child: %s %v", thread, err)
			}
			child, err := f.Repo.LoadConversation(ctx, thread)
			if err != nil || child.Model != "other:fresh" || child.PermissionMode != tc.want || child.Effort != "" {
				t.Fatalf("child %+v, err %v", child, err)
			}
		})
	}
}

func TestNestedAgentCannotRequestInteractiveMode(t *testing.T) {
	f, _ := testFactory(t)
	tasks := &taskTools{base: noTools{}, factory: f, parent: domain.Conversation{ID: "child", Parent: "root", Depth: 1, Model: "codex:fresh", PermissionMode: "full-access"}, emit: func(domain.Event) { t.Error("launched interactive child") }}
	for _, def := range tasks.Definitions() {
		if def.Name == "spawn_agent" && strings.Contains(string(def.Parameters), `"auto"`) {
			t.Error("spawn_agent advertises auto")
		}
	}
	call := domain.ModelToolCall{Name: "spawn_agent", Arguments: []byte(`{"task":"run tests","permission_mode":"auto","background":true,"worktree":true}`)}
	if tasks.NeedsApproval(call) {
		t.Fatal("invalid spawn should not ask for approval")
	}
	_, err := tasks.Execute(t.Context(), call)
	if err == nil || !strings.Contains(err.Error(), "auto") {
		t.Fatalf("interactive mode: %v", err)
	}
}

func TestNativeChildRejectsUnlistedModel(t *testing.T) {
	f, _ := testFactory(t)
	tasks := &taskTools{base: noTools{}, factory: f, parent: domain.Conversation{ID: "parent", Model: "codex:fresh"}, emit: func(domain.Event) {
		t.Error("unlisted model launched a child")
	}}
	_, err := tasks.Execute(context.Background(), domain.ModelToolCall{Name: "spawn_agent", Arguments: json.RawMessage(`{"task":"review","model":"codex:missing","background":true}`)})
	if err == nil {
		t.Fatal("unlisted model accepted")
	}
}

func TestNativeWorktreeSpawnRequiresApproval(t *testing.T) {
	tasks := &taskTools{base: noTools{}}
	for _, tc := range []struct {
		args string
		want bool
	}{
		{args: `{"task":"implement","worktree":true}`, want: true},
		{args: `{"task":"review","permission_mode":"read-only"}`},
	} {
		call := domain.ModelToolCall{Name: "spawn_agent", Arguments: json.RawMessage(tc.args)}
		if got := tasks.NeedsApproval(call); got != tc.want {
			t.Fatalf("%s: needs approval %v, want %v", tc.args, got, tc.want)
		}
	}
}

func TestNativeTasksSpawnAttachWaitAndOwnership(t *testing.T) {
	f, _ := testFactory(t)
	ctx := context.Background()
	parent, err := f.Start(ctx, app.StartRequest{SessionID: "parent", Agent: domain.AgentNative, Cwd: t.TempDir(), PermissionMode: "read-only"})
	if err != nil {
		t.Fatal(err)
	}
	tasks := &taskTools{base: noTools{}, factory: f, parent: domain.Conversation{ID: parent.NativeID(), Model: "codex:fresh", PermissionMode: "read-only"}, emit: parent.(*nativecore.NativeRuntime).Emit}
	raw, err := tasks.Execute(ctx, domain.ModelToolCall{Name: "spawn_agent", Arguments: json.RawMessage(`{"task":"inspect code","title":"Review","background":true}`)})
	if err != nil {
		t.Fatal(err)
	}
	var spawned struct {
		ID string `json:"id"`
	}
	if err = json.Unmarshal([]byte(raw), &spawned); err != nil || spawned.ID == "" {
		t.Fatalf("%s %v", raw, err)
	}
	select {
	case ev := <-parent.Events():
		if ev.Type != domain.EventSubagentSpawned || ev.Subagent.ThreadID != spawned.ID {
			t.Fatalf("%+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("missing spawn event")
	}
	saved, _ := f.Repo.LoadConversation(ctx, spawned.ID)
	if saved.Parent != parent.NativeID() || saved.PendingPrompt != "inspect code" || saved.PermissionMode != "read-only" {
		t.Fatalf("%+v", saved)
	}
	child, err := f.Start(ctx, app.StartRequest{SessionID: "child", Agent: domain.AgentNative, NativeID: spawned.ID, Passive: true, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	endTurn(t, child)
	args, _ := json.Marshal(map[string]string{"id": spawned.ID})
	result, err := tasks.Execute(ctx, domain.ModelToolCall{Name: "wait_agent", Arguments: args})
	if err != nil || !strings.Contains(result, "hello") {
		t.Fatalf("%s %v", result, err)
	}
	tasks.parent.ID = "unrelated"
	if _, err = tasks.Execute(ctx, domain.ModelToolCall{Name: "stop_agent", Arguments: args}); err == nil {
		t.Fatal("stopped another parent's agent")
	}
}

type blockModel struct{ started chan struct{} }

func (b blockModel) Stream(ctx context.Context, _ domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
	b.started <- struct{}{}
	<-ctx.Done()
	return domain.ModelResult{}, ctx.Err()
}
func TestNativeTaskCancellationLimitsAndGuidance(t *testing.T) {
	f, _ := testFactory(t)
	ctx := context.Background()
	parent, err := f.Start(ctx, app.StartRequest{SessionID: "p", Agent: domain.AgentNative, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	tasks := &taskTools{base: noTools{}, factory: f, parent: domain.Conversation{ID: parent.NativeID(), Model: "codex:fresh"}, emit: parent.(*nativecore.NativeRuntime).Emit}
	for _, name := range []string{"spawn_agent", "wait_agent", "stop_agent", "send_agent"} {
		if tasks.NeedsApproval(domain.ModelToolCall{Name: name}) {
			t.Fatal("child management unexpectedly needs approval")
		}
	}
	if tasks.NeedsApproval(domain.ModelToolCall{Name: "local"}) {
		t.Fatal("changed base policy")
	}
	if _, err = tasks.Execute(ctx, domain.ModelToolCall{Name: "local"}); err != nil {
		t.Fatal(err)
	}
	if _, err = tasks.Execute(ctx, domain.ModelToolCall{Name: "spawn_agent", Arguments: []byte(`{`)}); err == nil {
		t.Fatal("malformed args accepted")
	}
	if _, err = tasks.spawn(ctx, spawnInput{}); err == nil {
		t.Fatal("empty task accepted")
	}
	tasks.parent.Depth = 3
	if _, err = tasks.spawn(ctx, spawnInput{Task: "task"}); err == nil {
		t.Fatal("depth exceeded")
	}
	tasks.parent.Depth = 0
	for i := 0; i < 4; i++ {
		if _, err = tasks.spawn(ctx, spawnInput{Task: "task"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = tasks.spawn(ctx, spawnInput{Task: "task"}); err == nil {
		t.Fatal("concurrency exceeded")
	}
	// Pending tasks are represented in the same ownership map as attached tasks.
	f.tasks = map[string]string{"child": parent.NativeID(), "sibling": "another-parent"}
	started := make(chan struct{}, 2)
	for _, id := range []string{"child", "sibling"} {
		r := nativecore.NewNativeRuntime(nativecore.NativeRuntimeConfig{SessionID: domain.SessionID(id), Conversation: domain.Conversation{ID: id, Parent: f.tasks[id]}, Model: blockModel{started}, Tools: noTools{}, Repo: f.Repo})
		f.runtimes[id] = r
		if err = r.Send(ctx, "turn", "work"); err != nil {
			t.Fatal(err)
		}
	}
	<-started
	<-started
	args := []byte(`{"id":"child","message":"guidance"}`)
	if _, err = tasks.Execute(ctx, domain.ModelToolCall{Name: "send_agent", Arguments: args}); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = tasks.Execute(cancelled, domain.ModelToolCall{Name: "wait_agent", Arguments: args}); err == nil {
		t.Fatal("wait ignored cancellation")
	}
	if err = parent.Interrupt(ctx); err != nil {
		t.Fatal(err)
	}
	child := f.runtimes["child"]
	for ev := range child.Events() {
		if ev.Type == domain.EventTurnEnded {
			break
		}
	}
	if !f.runtimes["sibling"].Running() {
		t.Fatal("interrupted unrelated child")
	}
	result, err := tasks.Execute(ctx, domain.ModelToolCall{Name: "wait_agent", Arguments: args})
	if err != nil || !strings.Contains(result, "canceled") {
		t.Fatalf("%s %v", result, err)
	}
	saved, _ := f.Repo.LoadConversation(ctx, "child")
	if saved.Messages[len(saved.Messages)-1].Text != "guidance" {
		t.Fatal("lost accepted guidance")
	}
	if _, err = tasks.Execute(ctx, domain.ModelToolCall{Name: "stop_agent", Arguments: args}); err != nil {
		t.Fatal(err)
	}
}

func TestNativeInterruptCancelsPendingChildrenBeforeAttachment(t *testing.T) {
	f, _ := testFactory(t)
	ctx := context.Background()
	parent, err := f.Start(ctx, app.StartRequest{Agent: domain.AgentNative, SessionID: "parent"})
	if err != nil {
		t.Fatal(err)
	}
	tasks := &taskTools{base: noTools{}, factory: f, parent: domain.Conversation{ID: parent.NativeID(), Model: "codex:fresh"}, emit: parent.(*nativecore.NativeRuntime).Emit}
	result, err := tasks.spawn(ctx, spawnInput{Task: "pending task"})
	if err != nil {
		t.Fatal(err)
	}
	if err = parent.Interrupt(ctx); err != nil {
		t.Fatal(err)
	}
	child, err := f.Repo.LoadConversation(ctx, result.ID)
	if err != nil || child.Busy || child.PendingPrompt != "" || child.LastError == "" {
		t.Fatalf("pending task survived interruption: %+v %v", child, err)
	}
}

func TestDeletedChildDoesNotBlockFutureSpawns(t *testing.T) {
	f, _ := testFactory(t)
	f.tasks = map[string]string{"deleted": "parent"}
	tools := &taskTools{base: noTools{}, factory: f, parent: domain.Conversation{ID: "parent", Model: "codex:fresh"}, emit: func(domain.Event) {}}
	if _, err := tools.spawn(context.Background(), spawnInput{Task: "new task"}); err != nil {
		t.Fatal("deleted journal blocked next child", err)
	}
}

func TestWaitAfterRestartReportsUnattachedInterruptedChild(t *testing.T) {
	f, _ := testFactory(t)
	if err := f.Repo.SaveConversation(context.Background(), domain.Conversation{ID: "orphan", Parent: "parent", Busy: true}); err != nil {
		t.Fatal(err)
	}
	tools := &taskTools{base: noTools{}, factory: f, parent: domain.Conversation{ID: "parent"}}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	output, err := tools.Execute(ctx, domain.ModelToolCall{Name: "wait_agent", Arguments: []byte(`{"id":"orphan"}`)})
	if err != nil || !strings.Contains(output, "interrupted") {
		t.Fatalf("unattached child reported as running: %s %v", output, err)
	}
}

func TestOnlyRootCanSpawnAgents(t *testing.T) {
	for _, tc := range []struct {
		name         string
		conversation domain.Conversation
		allowed      bool
	}{
		{"root", domain.Conversation{ID: "root", Model: "codex:fresh"}, true},
		{"child depth 1", domain.Conversation{ID: "child", Parent: "root", Depth: 1, Model: "codex:fresh"}, true},
		{"grandchild depth 2 at limit", domain.Conversation{ID: "grand", Parent: "child", Depth: 2, Model: "codex:fresh"}, false},
		{"legacy grandchild", domain.Conversation{ID: "child", Parent: "parent", Depth: 3}, false},
		{"parent marker", domain.Conversation{ID: "child", Parent: "root"}, false},
		{"depth marker", domain.Conversation{ID: "child", Depth: 1}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := testFactory(t)
			emitted := 0
			tools := &taskTools{base: noTools{}, factory: f, parent: tc.conversation, emit: func(domain.Event) { emitted++ }}
			offered := false
			for _, def := range tools.Definitions() {
				if def.Name == "spawn_agent" {
					offered = true
				}
			}
			if offered != tc.allowed {
				t.Errorf("spawn advertised=%v, want %v", offered, tc.allowed)
			}
			_, err := tools.Execute(context.Background(), domain.ModelToolCall{Name: "spawn_agent", Arguments: []byte(`{"task":"inspect code","background":true}`)})
			if tc.allowed {
				if err != nil || emitted != 1 {
					t.Fatalf("root spawn: emitted=%d err=%v", emitted, err)
				}
			} else if err == nil || emitted != 0 || len(f.tasks) != 0 {
				t.Fatalf("nested spawn accepted: emitted=%d tasks=%d err=%v", emitted, len(f.tasks), err)
			}
		})
	}
}

func TestChildReceivesExecutorInstructions(t *testing.T) {
	f, model := testFactory(t)
	ctx := context.Background()
	if err := f.Repo.SaveConversation(ctx, domain.Conversation{ID: "child", Parent: "parent", Depth: 1, Model: "codex:fresh"}); err != nil {
		t.Fatal(err)
	}
	if err := f.Repo.SaveConversation(ctx, domain.Conversation{ID: "grand", Parent: "child", Depth: 2, Model: "codex:fresh"}); err != nil {
		t.Fatal(err)
	}
	// Depth 1 gets nested delegation hint + spawn_agent
	rt1, err := f.Start(ctx, app.StartRequest{SessionID: "child-session", Agent: domain.AgentNative, NativeID: "child", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt1.Send(ctx, "turn1", "inspect files"); err != nil {
		t.Fatal(err)
	}
	endTurn(t, rt1)
	model.mu.Lock()
	req1 := model.requests[len(model.requests)-1]
	model.mu.Unlock()
	if !strings.Contains(req1.Instructions, "depth 1 of 2") {
		t.Fatalf("missing depth 1 hint: %s", req1.Instructions)
	}
	hasSpawn := false
	for _, tool := range req1.Tools {
		if tool.Name == "spawn_agent" {
			hasSpawn = true
		}
	}
	if !hasSpawn {
		t.Fatal("depth 1 child should receive spawn_agent")
	}

	// Depth 2 (at max depth) gets executor-only instructions and no spawn_agent
	rt2, err := f.Start(ctx, app.StartRequest{SessionID: "grand-session", Agent: domain.AgentNative, NativeID: "grand", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt2.Send(ctx, "turn2", "inspect files"); err != nil {
		t.Fatal(err)
	}
	endTurn(t, rt2)
	model.mu.Lock()
	req2 := model.requests[len(model.requests)-1]
	model.mu.Unlock()
	if !strings.Contains(req2.Instructions, "Complete the assigned task yourself") {
		t.Fatalf("missing executor role at depth limit: %s", req2.Instructions)
	}
	for _, tool := range req2.Tools {
		if tool.Name == "spawn_agent" {
			t.Fatal("depth 2 grandchild model received spawn_agent")
		}
	}
}

func TestSpawnReturnsChildResultUnlessBackground(t *testing.T) {
	f, _ := testFactory(t)
	ctx := context.Background()
	parent, err := f.Start(ctx, app.StartRequest{SessionID: "parent", Agent: domain.AgentNative, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	tasks := &taskTools{base: noTools{}, factory: f, parent: domain.Conversation{ID: parent.NativeID(), Model: "codex:fresh"}, emit: parent.(*nativecore.NativeRuntime).Emit}
	type outcome struct {
		output string
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		output, err := tasks.Execute(ctx, domain.ModelToolCall{Name: "spawn_agent", Arguments: []byte(`{"task":"inspect code"}`)})
		done <- outcome{output, err}
	}()
	var spawned string
	select {
	case ev := <-parent.Events():
		spawned = ev.Subagent.ThreadID
	case <-time.After(time.Second):
		t.Fatal("missing spawn event")
	}
	select {
	case got := <-done:
		t.Fatalf("spawn returned before the child finished: %+v", got)
	case <-time.After(100 * time.Millisecond):
	}
	child, err := f.Start(ctx, app.StartRequest{SessionID: "child", Agent: domain.AgentNative, NativeID: spawned, Passive: true, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	endTurn(t, child)
	select {
	case got := <-done:
		if got.err != nil || !strings.Contains(got.output, "hello") || !strings.Contains(got.output, spawned) || !strings.Contains(got.output, `"completed"`) {
			t.Fatalf("%+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("spawn did not return the child result")
	}
}

func TestSpawnFailsWhenChildNeverStarts(t *testing.T) {
	f, _ := testFactory(t)
	old := childStartTimeout
	childStartTimeout = 20 * time.Millisecond
	t.Cleanup(func() { childStartTimeout = old })
	tasks := &taskTools{base: noTools{}, factory: f, parent: domain.Conversation{ID: "parent", Model: "codex:fresh"}, emit: func(domain.Event) {}}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := tasks.Execute(ctx, domain.ModelToolCall{Name: "spawn_agent", Arguments: []byte(`{"task":"inspect code"}`)})
	if err == nil || !strings.Contains(err.Error(), "did not start") {
		t.Fatalf("unstarted child kept the parent waiting: %v", err)
	}
	for id := range f.tasks {
		child, _ := f.Repo.LoadConversation(ctx, id)
		if child.Busy || child.PendingPrompt != "" {
			t.Fatalf("unstarted child still counts as active: %+v", child)
		}
	}
}

func TestRootCanChooseWhenToPlanAndIsToldToDelegateSparingly(t *testing.T) {
	f, model := testFactory(t)
	f.Instructions = func(string) (string, error) { return "Follow the project workflow.", nil }
	ctx := t.Context()
	rt, err := f.Start(ctx, app.StartRequest{SessionID: "root", Agent: domain.AgentNative, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Send(ctx, "turn", "do the work"); err != nil {
		t.Fatal(err)
	}
	endTurn(t, rt)
	model.mu.Lock()
	defer model.mu.Unlock()
	request := model.requests[len(model.requests)-1]
	for _, want := range []string{"Use update_plan when a plan would help.", "Follow the project workflow.", "independent and bounded", "same files"} {
		if !strings.Contains(request.Instructions, want) {
			t.Errorf("root instructions lack %q: %s", want, request.Instructions)
		}
	}
	if !slices.ContainsFunc(request.Tools, func(tool domain.ModelTool) bool { return tool.Name == "update_plan" }) {
		t.Error("update_plan is unavailable to the model")
	}
}

func TestGoalDoesNotOutliveItsRunAcrossRestartOrFork(t *testing.T) {
	f, _ := testFactory(t)
	ctx := context.Background()
	goal, _ := domain.NewGoal("ship it")
	if err := f.Repo.SaveConversation(ctx, domain.Conversation{ID: "root", Model: "codex:fresh", Busy: true, Goal: goal}); err != nil {
		t.Fatal(err)
	}
	fork, err := f.Start(ctx, app.StartRequest{SessionID: "fork", Agent: domain.AgentNative, NativeID: "root", Fork: true, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if forked, _ := f.Repo.LoadConversation(ctx, fork.NativeID()); forked.Goal != nil {
		t.Fatalf("fork inherited the goal: %+v", forked.Goal)
	}
	root, err := f.Start(ctx, app.StartRequest{SessionID: "root", Agent: domain.AgentNative, NativeID: "root", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-root.Events():
		if ev.Type != domain.EventGoal || ev.Goal == nil || ev.Goal.Status != domain.GoalPaused {
			t.Fatalf("attached session not told its goal: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("attached session not told its goal")
	}
	resumed, _ := f.Repo.LoadConversation(ctx, "root")
	if resumed.Goal == nil || resumed.Goal.Status != domain.GoalPaused || resumed.Goal.Note == "" {
		t.Fatalf("goal left active with nothing pursuing it: %+v", resumed.Goal)
	}
	commands, err := f.Commands(ctx, domain.AgentNative, t.TempDir())
	if err != nil || len(commands) < 2 || commands[1].Name != "goal" || commands[1].Insert != "/goal " {
		t.Fatalf("%+v %v", commands, err)
	}
}

func backgroundChild(t *testing.T, f *Factory, parent app.AgentRuntime) (*taskTools, string) {
	t.Helper()
	ctx := context.Background()
	tasks := &taskTools{base: noTools{}, factory: f, parent: domain.Conversation{ID: parent.NativeID(), Model: "codex:fresh"}, emit: parent.(*nativecore.NativeRuntime).Emit}
	raw, err := tasks.Execute(ctx, domain.ModelToolCall{Name: "spawn_agent", Arguments: []byte(`{"task":"inspect code","title":"Review","background":true}`)})
	if err != nil || !strings.Contains(raw, "notified") {
		t.Fatalf("%s %v", raw, err)
	}
	var spawned struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(raw), &spawned)
	if ev := <-parent.Events(); ev.Type != domain.EventSubagentSpawned {
		t.Fatalf("%+v", ev)
	}
	return tasks, spawned.ID
}

func TestBackgroundChildWakesItsIdleParentWithTheResult(t *testing.T) {
	f, model := testFactory(t)
	ctx := context.Background()
	parent, err := f.Start(ctx, app.StartRequest{SessionID: "parent", Agent: domain.AgentNative, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	_, id := backgroundChild(t, f, parent)
	child, err := f.Start(ctx, app.StartRequest{SessionID: "child", Agent: domain.AgentNative, NativeID: id, Passive: true, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	endTurn(t, child)
	var shown string
	var background []int
	started := false
	for ev := range parent.Events() {
		switch ev.Type {
		case domain.EventTurnStarted:
			started = true
		case domain.EventBackgroundWork:
			background = append(background, *ev.BackgroundCount)
			if *ev.BackgroundCount == 0 && !started {
				t.Fatal("background work cleared before the parent follow-up started")
			}
		}
		if ev.Type == domain.EventItemUpdated && ev.Item.Kind == domain.ItemUserMessage {
			shown = ev.Item.Text
		}
		if ev.Type == domain.EventTurnEnded {
			break
		}
	}
	if !slices.Equal(background, []int{1, 0}) {
		t.Fatalf("background transitions %v", background)
	}
	if shown != "" {
		t.Fatalf("unexpected user message: %q", shown)
	}
	model.mu.Lock()
	defer model.mu.Unlock()
	messages := model.requests[len(model.requests)-1].Messages
	woke := messages[len(messages)-1]
	if woke.Role != "user" || woke.Text != `<subagent id="`+id+`" status="completed">`+"\nhello\n</subagent>" {
		t.Fatalf("parent did not receive the child's result: %+v", woke)
	}
}

func TestBackgroundChildReportsIntoARunningParentTurn(t *testing.T) {
	f, _ := testFactory(t)
	ctx := context.Background()
	started := make(chan struct{}, 1)
	f.Providers["slow"] = Provider{Client: blockModel{started}, Catalog: f.Providers["codex"].Catalog}
	parent, err := f.Start(ctx, app.StartRequest{SessionID: "parent", Agent: domain.AgentNative, Model: "slow:fresh", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	_, id := backgroundChild(t, f, parent)
	if err = parent.Send(ctx, "turn", "long work"); err != nil {
		t.Fatal(err)
	}
	<-started
	saved, _ := f.Repo.LoadConversation(ctx, id)
	saved.Model = "codex:fresh"
	_ = f.Repo.SaveConversation(ctx, saved)
	child, err := f.Start(ctx, app.StartRequest{SessionID: "child", Agent: domain.AgentNative, NativeID: id, Passive: true, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	endTurn(t, child)
	_ = child.Close() // Returns once the child has delivered its report.
	_ = parent.Interrupt(ctx)
	shown := false
	for ev := range parent.Events() {
		shown = shown || ev.Type == domain.EventItemUpdated && ev.Item.Kind == domain.ItemUserMessage && ev.Item.TurnID == "turn"
		if ev.Type == domain.EventTurnEnded {
			break
		}
	}
	if shown {
		t.Fatal("child report appeared as a user message")
	}
	got, _ := f.Repo.LoadConversation(ctx, parent.NativeID())
	last := got.Messages[len(got.Messages)-1]
	if last.Role != "user" || !strings.Contains(last.Text, id) || !strings.Contains(last.Text, "hello") {
		t.Fatalf("running parent lost the child's result: %+v", got.Messages)
	}
}

func TestForegroundChildDoesNotWakeItsParent(t *testing.T) {
	f, model := testFactory(t)
	ctx := context.Background()
	parent, err := f.Start(ctx, app.StartRequest{SessionID: "parent", Agent: domain.AgentNative, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	tasks := &taskTools{base: noTools{}, factory: f, parent: domain.Conversation{ID: parent.NativeID(), Model: "codex:fresh"}, emit: parent.(*nativecore.NativeRuntime).Emit}
	spawned, err := tasks.spawn(ctx, spawnInput{Task: "inspect code"})
	if err != nil {
		t.Fatal(err)
	}
	<-parent.Events()
	child, err := f.Start(ctx, app.StartRequest{SessionID: "child", Agent: domain.AgentNative, NativeID: spawned.ID, Passive: true, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	endTurn(t, child)
	select {
	case ev := <-parent.Events():
		t.Fatalf("parent woken for a result it already holds: %+v", ev)
	case <-time.After(200 * time.Millisecond):
	}
	model.mu.Lock()
	defer model.mu.Unlock()
	if len(model.requests) != 1 {
		t.Fatalf("model called %d times", len(model.requests))
	}
}

func TestNativeSpawnAssignsWordBasedNameAndCaseInsensitiveLookup(t *testing.T) {
	f, _ := testFactory(t)
	ctx := context.Background()
	parent, err := f.Start(ctx, app.StartRequest{SessionID: "parent", Agent: domain.AgentNative, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	tasks := &taskTools{base: noTools{}, factory: f, parent: domain.Conversation{ID: parent.NativeID(), Model: "codex:fresh"}, emit: parent.(*nativecore.NativeRuntime).Emit}
	raw, err := tasks.Execute(ctx, domain.ModelToolCall{Name: "spawn_agent", Arguments: []byte(`{"task":"inspect code","background":true}`)})
	if err != nil {
		t.Fatal(err)
	}
	var spawned taskResult
	if err := json.Unmarshal([]byte(raw), &spawned); err != nil {
		t.Fatal(err)
	}
	if !domain.IsWordSubagentName(spawned.ID) {
		t.Fatalf("spawned.ID = %q, want word-based name", spawned.ID)
	}
	<-parent.Events()
	child, err := f.Start(ctx, app.StartRequest{SessionID: domain.SessionID(spawned.ID), Agent: domain.AgentNative, NativeID: spawned.ID, Passive: true, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	endTurn(t, child)

	// Model passes differently capitalized / padded word name to wait_agent and stop_agent.
	upper := "  " + strings.ToUpper(spawned.ID) + "  "
	args, _ := json.Marshal(map[string]string{"id": upper})
	waited, err := tasks.Execute(ctx, domain.ModelToolCall{Name: "wait_agent", Arguments: args})
	if err != nil || !strings.Contains(waited, "hello") || !strings.Contains(waited, spawned.ID) {
		t.Fatalf("wait_agent(%q) = %s, err=%v", upper, waited, err)
	}
	if _, err := tasks.Execute(ctx, domain.ModelToolCall{Name: "stop_agent", Arguments: args}); err != nil {
		t.Fatalf("stop_agent(%q) err=%v", upper, err)
	}
}
