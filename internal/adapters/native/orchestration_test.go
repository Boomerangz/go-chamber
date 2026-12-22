package native

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakeChildAgents struct {
	mu          sync.Mutex
	waitLimits  []time.Duration
	started     []app.NativeChildRequest
	interrupted []domain.SessionID
	sent        map[domain.SessionID][]string
	doneCh      map[domain.SessionID]chan struct{}
	outcomes    map[domain.SessionID]app.ChildOutcome
	finished    map[domain.SessionID]bool
	models      map[domain.AgentKind][]app.ModelInfo
	listed      []app.ChildInfo
}

func newFakeChildAgents() *fakeChildAgents {
	return &fakeChildAgents{
		sent:     map[domain.SessionID][]string{},
		doneCh:   map[domain.SessionID]chan struct{}{},
		outcomes: map[domain.SessionID]app.ChildOutcome{},
		finished: map[domain.SessionID]bool{},
		models: map[domain.AgentKind][]app.ModelInfo{
			domain.AgentClaude: {{ID: "claude-sonnet-4", Name: "Sonnet"}},
			domain.AgentCodex:  {{ID: "gpt-5.4", Name: "GPT 5.4"}},
		},
	}
}

func (f *fakeChildAgents) Start(_ context.Context, parent domain.SessionID, req app.NativeChildRequest) (domain.SessionSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = append(f.started, req)
	id := domain.SessionID("ext-" + string(req.Agent) + "-" + req.Title)
	if req.Title == "" {
		id = domain.SessionID("ext-" + string(req.Agent) + "-1")
	}
	f.doneCh[id] = make(chan struct{})
	delete(f.finished, id)
	snap := domain.SessionSnapshot{
		ID:       id,
		ParentID: parent,
		Agent:    req.Agent,
		Title:    req.Title,
		Status:   domain.StatusRunning,
	}
	f.listed = append(f.listed, app.ChildInfo{Handle: string(id), SessionID: id, Parent: string(parent), Agent: req.Agent, Title: req.Title, Depth: 1, Status: "running"})
	return snap, nil
}

func (f *fakeChildAgents) finish(id domain.SessionID, out app.ChildOutcome) {
	f.mu.Lock()
	ch := f.doneCh[id]
	already := f.finished[id]
	if ch != nil && !already {
		f.outcomes[id] = out
		f.finished[id] = true
		close(ch)
	}
	f.mu.Unlock()
}

func (f *fakeChildAgents) Wait(ctx context.Context, _, child domain.SessionID, limit time.Duration) (app.ChildOutcome, error) {
	f.mu.Lock()
	f.waitLimits = append(f.waitLimits, limit)
	ch := f.doneCh[child]
	f.mu.Unlock()
	if ch == nil {
		return app.ChildOutcome{}, errors.New("unknown child")
	}
	var deadline <-chan time.Time
	if limit > 0 {
		t := time.NewTimer(limit)
		defer t.Stop()
		deadline = t.C
	}
	select {
	case <-ch:
		f.mu.Lock()
		out := f.outcomes[child]
		f.mu.Unlock()
		return out, nil
	case <-deadline:
		return app.ChildOutcome{SessionID: child, Status: "running"}, nil
	case <-ctx.Done():
		return app.ChildOutcome{}, ctx.Err()
	}
}

func (f *fakeChildAgents) Send(_ context.Context, _, child domain.SessionID, message string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.doneCh[child] == nil {
		return "", app.ErrSessionNotFound
	}
	f.sent[child] = append(f.sent[child], message)
	return "Guidance queued", nil
}

func (f *fakeChildAgents) Interrupt(_ context.Context, _, child domain.SessionID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.interrupted = append(f.interrupted, child)
	return nil
}

func (f *fakeChildAgents) Models(_ context.Context, _ domain.SessionID, agent domain.AgentKind) ([]app.ModelInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.models[agent], nil
}

func (f *fakeChildAgents) List(_ context.Context, _ domain.SessionID) ([]app.ChildInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]app.ChildInfo(nil), f.listed...), nil
}

func TestPerTreeSubagentLimitIsIndependentAcrossRoots(t *testing.T) {
	f, _ := testFactory(t)
	ctx := context.Background()
	r1 := domain.Conversation{ID: "root-1", Model: "codex:fresh"}
	r2 := domain.Conversation{ID: "root-2", Model: "codex:fresh"}
	_ = f.Repo.SaveConversation(ctx, r1)
	_ = f.Repo.SaveConversation(ctx, r2)

	t1 := &taskTools{base: noTools{}, factory: f, parent: r1, emit: func(domain.Event) {}}
	t2 := &taskTools{base: noTools{}, factory: f, parent: r2, emit: func(domain.Event) {}}

	for i := 0; i < domain.NativeSubagentMaxActive; i++ {
		if _, err := t1.spawn(ctx, spawnInput{Task: "work", Background: true}); err != nil {
			t.Fatalf("root-1 child %d failed: %v", i, err)
		}
	}
	if _, err := t1.spawn(ctx, spawnInput{Task: "overflow", Background: true}); !errors.Is(err, nativecore.ErrSubagentSlotBusy) {
		t.Fatalf("root-1 5th child err = %v, want ErrSubagentSlotBusy", err)
	}
	// Root-2 has its own independent 4 slots!
	if _, err := t2.spawn(ctx, spawnInput{Task: "independent", Background: true}); err != nil {
		t.Fatalf("root-2 child should succeed: %v", err)
	}
}

func TestRecursiveInterruptCancelsUnattachedGrandchildrenAndExternal(t *testing.T) {
	f, _ := testFactory(t)
	ext := newFakeChildAgents()
	f.ChildAgents = ext
	ctx := context.Background()

	root := domain.Conversation{ID: "root", Model: "codex:fresh", PermissionMode: "auto"}
	_ = f.Repo.SaveConversation(ctx, root)
	rootTools := &taskTools{base: noTools{}, factory: f, parent: root, session: "s-root", emit: func(domain.Event) {}}

	childRes, err := rootTools.spawn(ctx, spawnInput{Task: "child work", Background: true})
	if err != nil {
		t.Fatal(err)
	}
	childConv, _ := f.Repo.LoadConversation(ctx, childRes.ID)
	childTools := &taskTools{base: noTools{}, factory: f, parent: childConv, session: "s-child", emit: func(domain.Event) {}}

	grandRes, err := childTools.spawn(ctx, spawnInput{Task: "grand work", Background: true})
	if err != nil {
		t.Fatal(err)
	}
	extRes, err := childTools.spawn(ctx, spawnInput{Agent: "claude", Task: "claude review", Title: "rev", Background: true})
	if err != nil {
		t.Fatal(err)
	}

	// List agents from root standalone (clear ChildAgents briefly to test fallback too)
	rawList, err := rootTools.Execute(ctx, domain.ModelToolCall{Name: "list_agents", Arguments: []byte(`{}`)})
	if err != nil || !strings.Contains(rawList, string(extRes.SessionID)) {
		t.Fatalf("list_agents = %s, err=%v", rawList, err)
	}

	// Interrupt root -> cancels child, unattached grandchild, and external claude child!
	f.interruptChildren("root")

	grandAfter, _ := f.Repo.LoadConversation(ctx, grandRes.ID)
	if grandAfter.Busy || grandAfter.PendingPrompt != "" || grandAfter.LastError == "" {
		t.Fatalf("unattached grandchild not cancelled: %+v", grandAfter)
	}
	ext.mu.Lock()
	interrupted := append([]domain.SessionID(nil), ext.interrupted...)
	ext.mu.Unlock()
	if len(interrupted) != 1 || interrupted[0] != extRes.SessionID {
		t.Fatalf("external interrupted = %v, want [%s]", interrupted, extRes.SessionID)
	}
}

func TestExternalChildDelegationApprovalAndBackgroundDelivery(t *testing.T) {
	f, _ := testFactory(t)
	ext := newFakeChildAgents()
	f.ChildAgents = ext
	ctx := context.Background()

	parentRT, err := f.Start(ctx, app.StartRequest{SessionID: "s-root", Agent: domain.AgentNative, Cwd: t.TempDir(), PermissionMode: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	parentConv, _ := f.Repo.LoadConversation(ctx, parentRT.NativeID())
	tools := &taskTools{base: noTools{}, factory: f, parent: parentConv, session: "s-root", emit: parentRT.(*nativecore.NativeRuntime).Emit}

	// Codex auto under auto parent requires approval
	if !tools.NeedsApproval(domain.ModelToolCall{Name: "spawn_agent", Arguments: []byte(`{"agent":"codex","task":"fix"}`)}) {
		t.Fatal("codex auto under auto parent must require approval")
	}
	// Claude and Antigravity auto under auto parent map to default (ask themselves), no extra spawn approval
	if tools.NeedsApproval(domain.ModelToolCall{Name: "spawn_agent", Arguments: []byte(`{"agent":"claude","task":"fix"}`)}) {
		t.Fatal("claude auto under auto parent should not require spawn approval")
	}
	if tools.NeedsApproval(domain.ModelToolCall{Name: "spawn_agent", Arguments: []byte(`{"agent":"antigravity","task":"fix"}`)}) {
		t.Fatal("antigravity auto under auto parent should not require spawn approval")
	}
	defs := tools.Definitions()
	if len(defs) == 0 || !strings.Contains(string(defs[0].Parameters), `"antigravity"`) {
		t.Fatalf("spawn_agent schema missing antigravity: %s", defs[0].Parameters)
	}
	// OpenCode under auto parent rejected
	if _, err := tools.Execute(ctx, domain.ModelToolCall{Name: "spawn_agent", Arguments: []byte(`{"agent":"opencode","task":"fix"}`)}); err == nil {
		t.Fatal("expected opencode under auto parent to be rejected")
	}
	// list_models for claude
	mOut, err := tools.Execute(ctx, domain.ModelToolCall{Name: "list_models", Arguments: []byte(`{"agent":"claude","query":"sonnet"}`)})
	if err != nil || !strings.Contains(mOut, "claude-sonnet-4") {
		t.Fatalf("list_models(claude) = %s, err=%v", mOut, err)
	}
	// Spawn background claude child, send guidance, then complete and verify parent receives turn
	spawnOut, err := tools.Execute(ctx, domain.ModelToolCall{Name: "spawn_agent", Arguments: []byte(`{"agent":"claude","task":"check tests","title":"cl","background":true}`)})
	if err != nil {
		t.Fatalf("spawn claude: %v", err)
	}
	var spawned taskResult
	if err := json.Unmarshal([]byte(spawnOut), &spawned); err != nil {
		t.Fatal(err)
	}
	if _, err := tools.Execute(ctx, domain.ModelToolCall{Name: "send_agent", Arguments: []byte(`{"id":"` + string(spawned.SessionID) + `","message":"also check docs"}`)}); err != nil {
		t.Fatalf("send_agent external: %v", err)
	}
	ext.finish(spawned.SessionID, app.ChildOutcome{SessionID: spawned.SessionID, Agent: domain.AgentClaude, Status: "completed", Result: "all green"})

	// Wait for background delivery turn to settle on parent
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c, _ := f.Repo.LoadConversation(ctx, parentConv.ID)
		for _, m := range c.Messages {
			if strings.Contains(m.Text, "all green") {
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("parent never received background completion from external claude child")
}

type fakeTeamRepo struct {
	mu     sync.Mutex
	nextID int
	tasks  []domain.TeamTask
}

func (r *fakeTeamRepo) Board(_ context.Context, _ domain.SessionID) ([]domain.TeamTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]domain.TeamTask(nil), r.tasks...), nil
}

func (r *fakeTeamRepo) CreateTask(_ context.Context, _ domain.SessionID, build func(domain.TeamTaskID, []domain.TeamTask) (domain.TeamTask, error)) (domain.TeamTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nextID++
	t, err := build(domain.FormatTeamTaskID(r.nextID), append([]domain.TeamTask(nil), r.tasks...))
	if err != nil {
		return domain.TeamTask{}, err
	}
	r.tasks = append(r.tasks, t)
	return t, nil
}

func (r *fakeTeamRepo) UpdateTask(_ context.Context, _ domain.SessionID, id domain.TeamTaskID, rev int64, mutate func(domain.TeamTask, []domain.TeamTask) (domain.TeamTask, error)) (domain.TeamTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.tasks {
		if r.tasks[i].ID == id {
			if r.tasks[i].Revision != rev {
				return domain.TeamTask{}, nativecore.ErrTeamTaskStale
			}
			next, err := mutate(r.tasks[i], append([]domain.TeamTask(nil), r.tasks...))
			if err != nil {
				return domain.TeamTask{}, err
			}
			r.tasks[i] = next
			return next, nil
		}
	}
	return domain.TeamTask{}, nativecore.ErrTeamTaskNotFound
}

type fakeSessionLookup map[domain.SessionID]domain.SessionSnapshot

func (f fakeSessionLookup) Get(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	s, ok := f[id]
	if !ok {
		return domain.SessionSnapshot{}, app.ErrSessionNotFound
	}
	return s, nil
}

func TestTeamToolsAndProviderCoverage(t *testing.T) {
	f, _ := testFactory(t)
	boards := nativecore.NewTeamBoards(&fakeTeamRepo{}, fakeSessionLookup{
		"s-root": {ID: "s-root", Agent: domain.AgentNative, Cwd: "/w"},
	}, nil, nil)
	f.TeamBoards = boards

	binding, err := (TeamProvider{Factory: f}).Build(context.Background(), extensions.ToolBuild{
		Request: app.StartRequest{SessionID: "s-root"},
	})
	if err != nil || len(binding.Tools()) != 4 {
		t.Fatalf("TeamProvider tools = %d, err=%v", len(binding.Tools()), err)
	}
	tt := teamTools{base: noTools{}, boards: boards, session: "s-root"}
	if tt.NeedsApproval(domain.ModelToolCall{Name: "team_task_create"}) {
		t.Fatal("team tools must not require approval")
	}
	// Unknown field rejected by DisallowUnknownFields
	if _, err := tt.Execute(context.Background(), domain.ModelToolCall{
		Name:      "team_task_create",
		Arguments: []byte(`{"subject":"ok","extra":true}`),
	}); err == nil {
		t.Fatal("expected unknown field rejection")
	}
	created, err := tt.Execute(context.Background(), domain.ModelToolCall{
		Name:      "team_task_create",
		Arguments: []byte(`{"subject":"Add tests"}`),
	})
	if err != nil || !strings.Contains(created, `"task-1"`) {
		t.Fatalf("create = %s, err=%v", created, err)
	}
	listed, err := tt.Execute(context.Background(), domain.ModelToolCall{Name: "team_task_list", Arguments: []byte(`{}`)})
	if err != nil || !strings.Contains(listed, "Add tests") {
		t.Fatalf("list = %s, err=%v", listed, err)
	}
	got, err := tt.Execute(context.Background(), domain.ModelToolCall{Name: "team_task_get", Arguments: []byte(`{"id":"task-1"}`)})
	if err != nil || !strings.Contains(got, `"task-1"`) {
		t.Fatalf("get = %s, err=%v", got, err)
	}
	upd, err := tt.Execute(context.Background(), domain.ModelToolCall{
		Name:      "team_task_update",
		Arguments: []byte(`{"id":"task-1","expectedRevision":1,"action":"claim"}`),
	})
	if err != nil || !strings.Contains(upd, `"in_progress"`) {
		t.Fatalf("update = %s, err=%v", upd, err)
	}
}

func TestWorkflowAgentsExternalForegroundStopAndStandaloneList(t *testing.T) {
	f, _ := testFactory(t)
	ext := newFakeChildAgents()
	f.ChildAgents = ext
	ctx := context.Background()

	root := domain.Conversation{ID: "root-wf", Model: "codex:fresh", PermissionMode: "auto"}
	_ = f.Repo.SaveConversation(ctx, root)

	// 1. factoryWorkflowAgents Start, Wait, Interrupt
	wf := &factoryWorkflowAgents{factory: f, parent: root, session: "s-root", emit: func(domain.Event) {}}
	childID, err := wf.StartWorkflowChild(ctx, nativecore.WorkflowAgentSpec{Prompt: "run check", Title: "wf-step"})
	if err != nil {
		t.Fatalf("StartWorkflowChild: %v", err)
	}
	if err := wf.InterruptWorkflowChild(ctx, childID); err != nil {
		t.Fatalf("InterruptWorkflowChild: %v", err)
	}
	outcome, err := wf.WaitWorkflowChild(ctx, childID, time.Second)
	if err != nil || outcome.Error == "" {
		t.Fatalf("WaitWorkflowChild after interrupt = %+v, err=%v", outcome, err)
	}

	// 2. Foreground external spawn + synchronous slot release in waitExternal + stop_agent + wait_agent
	tools := &taskTools{base: noTools{}, factory: f, parent: root, session: "s-root", emit: func(domain.Event) {}}
	go func() {
		for {
			ext.mu.Lock()
			ready := ext.doneCh["ext-claude-fg"] != nil
			ext.mu.Unlock()
			if ready {
				ext.finish("ext-claude-fg", app.ChildOutcome{SessionID: "ext-claude-fg", Agent: domain.AgentClaude, Status: "completed", Result: "fg done"})
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	fgOut, err := tools.Execute(ctx, domain.ModelToolCall{Name: "spawn_agent", Arguments: []byte(`{"agent":"claude","task":"run fg","title":"fg","background":false}`)})
	if err != nil || !strings.Contains(fgOut, "fg done") {
		t.Fatalf("foreground external spawn = %s, err=%v", fgOut, err)
	}
	// Slot must already be released synchronously by waitExternal
	f.taskMu.Lock()
	if f.external["ext-claude-fg"].active {
		f.taskMu.Unlock()
		t.Fatal("expected external foreground slot to be marked inactive synchronously")
	}
	f.taskMu.Unlock()

	// DelegateNative + external stop_agent + external wait_agent
	snap, err := tools.DelegateNative(ctx, app.NativeDelegationInput{Agent: domain.AgentClaude, Task: "bg task"}, "bg")
	if err != nil || snap.Agent != domain.AgentClaude {
		t.Fatalf("DelegateNative external = %+v, err=%v", snap, err)
	}
	if _, err := tools.Execute(ctx, domain.ModelToolCall{Name: "stop_agent", Arguments: []byte(`{"id":"` + string(snap.ID) + `"}`)}); err != nil {
		t.Fatalf("stop_agent external: %v", err)
	}
	ext.finish(snap.ID, app.ChildOutcome{SessionID: snap.ID, Agent: domain.AgentClaude, Status: "interrupted", Stopped: true})
	waitOut, err := tools.Execute(ctx, domain.ModelToolCall{Name: "wait_agent", Arguments: []byte(`{"id":"` + string(snap.ID) + `"}`)})
	if err != nil || !strings.Contains(waitOut, "interrupted") {
		t.Fatalf("wait_agent external = %s, err=%v", waitOut, err)
	}

	// 3. Standalone list_agents fallback (ChildAgents == nil on a fresh factory)
	f2, _ := testFactory(t)
	root2 := domain.Conversation{ID: "root-standalone", Model: "codex:fresh"}
	_ = f2.Repo.SaveConversation(ctx, root2)
	tools2 := &taskTools{base: noTools{}, factory: f2, parent: root2, emit: func(domain.Event) {}}
	if _, err := tools2.spawn(ctx, spawnInput{Task: "sub", Title: "standalone-child", Background: true}); err != nil {
		t.Fatal(err)
	}
	listOut, err := tools2.Execute(ctx, domain.ModelToolCall{Name: "list_agents", Arguments: []byte(`{}`)})
	if err != nil || !strings.Contains(listOut, "standalone-child") {
		t.Fatalf("standalone list_agents = %s, err=%v", listOut, err)
	}

	// 4. watcherContext after Factory.Close() returns an already-cancelled context (no leak)
	_ = f.Close()
	wctx, cancel := f.watcherContext()
	defer cancel()
	if wctx.Err() == nil {
		t.Fatal("watcherContext after Factory.Close() must be cancelled immediately")
	}
}

func TestExternalChildCaseInsensitiveWordLookup(t *testing.T) {
	f, _ := testFactory(t)
	ext := newFakeChildAgents()
	ext.doneCh["amber-falcon"] = make(chan struct{})
	f.ChildAgents = ext
	ctx := context.Background()

	root := domain.Conversation{ID: "root-ext", Model: "codex:fresh", PermissionMode: "auto"}
	_ = f.Repo.SaveConversation(ctx, root)
	tools := &taskTools{base: noTools{}, factory: f, parent: root, session: "s-root", emit: func(domain.Event) {}}

	if _, err := tools.Execute(ctx, domain.ModelToolCall{
		Name:      "send_agent",
		Arguments: []byte(`{"id":"Amber-Falcon","message":"check again"}`),
	}); err != nil {
		t.Fatalf("send_agent case-folded external failed: %v", err)
	}
	ext.mu.Lock()
	got := append([]string(nil), ext.sent["amber-falcon"]...)
	ext.mu.Unlock()
	if len(got) != 1 || got[0] != "check again" {
		t.Fatalf("external sent = %v, want [check again]", got)
	}
}

func TestWaitAgentTimeout(t *testing.T) {
	f, _ := testFactory(t)
	children := newFakeChildAgents()
	f.ChildAgents = children
	child := domain.SessionID("ext-child")
	children.doneCh[child] = make(chan struct{})
	close(children.doneCh[child])
	children.outcomes[child] = app.ChildOutcome{SessionID: child, Status: "completed"}
	tasks := &taskTools{factory: f, session: "parent"}
	if _, err := tasks.executeExternal(context.Background(), "wait_agent", child, ""); err != nil {
		t.Fatal(err)
	}
	if got := children.waitLimits[0]; got != 5*time.Minute {
		t.Fatalf("wait limit = %s, want 5m", got)
	}
	if waitAgentTimeout != 5*time.Minute {
		t.Fatalf("native wait limit = %s, want 5m", waitAgentTimeout)
	}
}
