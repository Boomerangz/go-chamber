package native

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type externalChild struct {
	parentConv    string
	parentSession domain.SessionID
	rootConv      string
	agent         domain.AgentKind
	title         string
	active        bool
}

// taskTools coordinates separate journals. Children never share mutable history.
type taskTools struct {
	base    app.NativeTools
	factory *Factory
	parent  domain.Conversation
	session domain.SessionID
	emit    func(domain.Event)
}

type spawnInput struct {
	Agent          string `json:"agent,omitempty"`
	Task           string `json:"task"`
	Title          string `json:"title"`
	Background     bool   `json:"background"`
	Model          string `json:"model"`
	PermissionMode string `json:"permission_mode"`
	Worktree       bool   `json:"worktree"`
	ownerInitiated bool
}

type taskResult struct {
	ID        string           `json:"id"`
	SessionID domain.SessionID `json:"sessionId,omitempty"`
	Agent     domain.AgentKind `json:"agent,omitempty"`
	Status    string           `json:"status,omitempty"`
	Result    string           `json:"result,omitempty"`
	Error     string           `json:"error,omitempty"`
	Note      string           `json:"note,omitempty"`
	Worktree  *domain.Worktree `json:"worktree,omitempty"`
	session   domain.SessionSnapshot
}

func (t *taskTools) Definitions() []domain.ModelTool {
	tools := t.base.Definitions()
	if canSpawnAgents(t.parent) {
		tools = append(tools,
			domain.ModelTool{Name: "spawn_agent", Description: "Delegate an independent, bounded task with fresh context. By default starts a Native child sharing your folder, model and permission mode. Set agent to \"claude\", \"codex\", or \"opencode\" to delegate to an external CLI agent. Use list_models to find a model ID. The child can have narrower permissions. Set worktree=true for a separate Git branch and checkout of the current commit, without uncommitted changes. Use background=true for work you do not need to wait for; you will be notified when it finishes.", Parameters: json.RawMessage(`{"type":"object","properties":{"agent":{"type":"string","enum":["native","claude","codex","opencode"]},"task":{"type":"string"},"title":{"type":"string"},"background":{"type":"boolean"},"model":{"type":"string","description":"Exact model ID from list_models."},"permission_mode":{"type":"string","enum":["read-only","auto","safety-net","full-access"]},"worktree":{"type":"boolean"}},"required":["task"],"additionalProperties":false}`)},
			domain.ModelTool{Name: "list_models", Description: "Find models by provider, name or ID for spawn_agent. Optional agent defaults to native. Returns up to 20 matches.", Parameters: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"},"agent":{"type":"string","enum":["native","claude","codex","opencode"]}},"required":["query"],"additionalProperties":false}`)})
	}
	return append(tools,
		domain.ModelTool{Name: "list_agents", Description: "List subagents in your own subtree with their handles, session IDs, depth, agent kind, and status.", Parameters: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)},
		domain.ModelTool{Name: "wait_agent", Description: "Wait up to 30 seconds for a background child agent; completed results remain available. You are notified when a background child finishes, so do not poll with it.", Parameters: json.RawMessage(`{"type":"object","properties":{"id":{"type":"string","description":"Subagent name/ID returned by spawn_agent or list_agents."}},"required":["id"],"additionalProperties":false}`)},
		domain.ModelTool{Name: "stop_agent", Description: "Interrupt your child agent and its descendants.", Parameters: json.RawMessage(`{"type":"object","properties":{"id":{"type":"string","description":"Subagent name/ID returned by spawn_agent or list_agents."}},"required":["id"],"additionalProperties":false}`)},
		domain.ModelTool{Name: "send_agent", Description: "Send guidance to your child agent; starts a new turn if idle.", Parameters: json.RawMessage(`{"type":"object","properties":{"id":{"type":"string","description":"Subagent name/ID returned by spawn_agent or list_agents."},"message":{"type":"string"}},"required":["id","message"],"additionalProperties":false}`)})
}

func (t *taskTools) NeedsApproval(call domain.ModelToolCall) bool {
	switch call.Name {
	case "spawn_agent":
		var input spawnInput
		if json.Unmarshal(call.Arguments, &input) != nil {
			return false
		}
		if input.Worktree {
			return true
		}
		target := domain.AgentKind(strings.TrimSpace(input.Agent))
		if target == "" {
			target = domain.AgentNative
		}
		if target != domain.AgentNative {
			mapped, err := domain.DelegateChildPermissionMode(t.parent.PermissionMode, target, input.PermissionMode)
			if err == nil && domain.DelegateChildNeedsApproval(t.parent.PermissionMode, target, mapped) {
				return true
			}
		}
		return false
	case "list_models", "list_agents", "wait_agent", "stop_agent", "send_agent":
		return false
	default:
		return t.base.NeedsApproval(call)
	}
}

func (t *taskTools) Execute(ctx context.Context, call domain.ModelToolCall) (string, error) {
	switch call.Name {
	case "list_models":
		var input struct {
			Query string `json:"query"`
			Agent string `json:"agent"`
		}
		if err := json.Unmarshal(call.Arguments, &input); err != nil {
			return "", err
		}
		return t.listModels(ctx, input.Query, domain.AgentKind(strings.TrimSpace(input.Agent)))
	case "list_agents":
		return t.listAgents(ctx)
	case "spawn_agent":
		var input spawnInput
		if err := json.Unmarshal(call.Arguments, &input); err != nil {
			return "", errors.New("invalid agent arguments")
		}
		child, err := t.spawn(ctx, input)
		if err != nil {
			return "", err
		}
		if !input.Background {
			if child.Agent != "" && child.Agent != domain.AgentNative {
				return t.waitExternal(ctx, child.SessionID, 0)
			}
			return t.wait(ctx, child, 0)
		}
		raw, err := json.Marshal(child)
		return string(raw), err
	case "wait_agent", "stop_agent", "send_agent":
	default:
		return t.base.Execute(ctx, call)
	}
	var input struct {
		ID      string `json:"id"`
		Message string `json:"message"`
	}
	if json.Unmarshal(call.Arguments, &input) != nil {
		return "", errors.New("invalid agent arguments")
	}
	id := strings.TrimSpace(input.ID)
	child, err := t.factory.Repo.LoadConversation(ctx, id)
	if errors.Is(err, nativecore.ErrConversationNotFound) {
		if lower := strings.ToLower(id); lower != id && domain.IsWordSubagentName(lower) {
			if c2, err2 := t.factory.Repo.LoadConversation(ctx, lower); err2 == nil {
				child, err, id = c2, nil, lower
			}
		}
	}
	if errors.Is(err, nativecore.ErrConversationNotFound) && t.factory.ChildAgents != nil && t.session != "" {
		out, extErr := t.executeExternal(ctx, call.Name, domain.SessionID(id), input.Message)
		if errors.Is(extErr, app.ErrSessionNotFound) {
			if lower := strings.ToLower(id); lower != id && domain.IsWordSubagentName(lower) {
				return t.executeExternal(ctx, call.Name, domain.SessionID(lower), input.Message)
			}
		}
		return out, extErr
	}
	if err != nil {
		return "", err
	}
	if child.Parent != t.parent.ID {
		return "", errors.New("agent is not your child")
	}
	t.factory.mu.Lock()
	runtime := t.factory.runtimes[id]
	t.factory.mu.Unlock()
	switch call.Name {
	case "stop_agent":
		if runtime == nil {
			return "", errors.New("child is not attached")
		}
		return "Child interrupted", runtime.Interrupt(ctx)
	case "send_agent":
		if input.Message == "" || runtime == nil {
			return "", errors.New("message and attached child required")
		}
		if runtime.Running() {
			return "Guidance queued", runtime.Steer(ctx, input.Message)
		}
		turn := domain.TurnID(rand.Text())
		runtime.Emit(domain.Event{Type: domain.EventItemUpdated, Item: &domain.Item{ID: domain.ItemID(rand.Text()), SessionID: runtime.SessionID(), TurnID: turn, Kind: domain.ItemUserMessage, Status: domain.ItemCompleted, Text: input.Message}})
		return "Child started", runtime.Send(ctx, turn, input.Message)
	case "wait_agent":
		return t.wait(ctx, taskResult{ID: id, Agent: domain.AgentNative}, 30*time.Second)
	}
	return "", errors.New("unknown agent operation")
}

func (t *taskTools) executeExternal(ctx context.Context, op string, childID domain.SessionID, message string) (string, error) {
	switch op {
	case "stop_agent":
		if err := t.factory.ChildAgents.Interrupt(ctx, t.session, childID); err != nil {
			return "", err
		}
		return "Child interrupted", nil
	case "send_agent":
		return t.factory.ChildAgents.Send(ctx, t.session, childID, message)
	case "wait_agent":
		return t.waitExternal(ctx, childID, 30*time.Second)
	}
	return "", errors.New("unknown agent operation")
}

func (t *taskTools) waitExternal(ctx context.Context, childID domain.SessionID, limit time.Duration) (string, error) {
	if t.factory.ChildAgents == nil {
		return "", errors.New("external child agents are unavailable")
	}
	out, err := t.factory.ChildAgents.Wait(ctx, t.session, childID, limit)
	if err != nil {
		return "", err
	}
	if out.Status != "running" {
		t.factory.markExternalInactive(childID)
	}
	res := taskResult{
		ID:        string(out.SessionID),
		SessionID: out.SessionID,
		Agent:     out.Agent,
		Status:    out.Status,
		Result:    out.Result,
		Error:     out.Error,
	}
	raw, err := json.Marshal(res)
	return string(raw), err
}

func (t *taskTools) listAgents(ctx context.Context) (string, error) {
	if t.factory.ChildAgents != nil && t.session != "" {
		items, err := t.factory.ChildAgents.List(ctx, t.session)
		if err != nil {
			return "", err
		}
		if items == nil {
			items = []app.ChildInfo{}
		}
		raw, err := json.Marshal(map[string]any{"agents": items})
		return string(raw), err
	}
	// Standalone fallback without Manager: BFS over f.tasks.
	f := t.factory
	f.taskMu.Lock()
	byParent := map[string][]string{}
	for id, p := range f.tasks {
		byParent[p] = append(byParent[p], id)
	}
	f.taskMu.Unlock()
	type node struct {
		id     string
		parent string
		depth  int
	}
	queue := []node{}
	for _, cid := range byParent[t.parent.ID] {
		queue = append(queue, node{id: cid, parent: t.parent.ID, depth: 1})
	}
	visited := map[string]bool{t.parent.ID: true}
	items := make([]app.ChildInfo, 0)
	for len(queue) > 0 && len(items) < 100 {
		cur := queue[0]
		queue = queue[1:]
		if visited[cur.id] {
			continue
		}
		visited[cur.id] = true
		conv, err := f.Repo.LoadConversation(ctx, cur.id)
		if err != nil {
			continue
		}
		status := "idle"
		if conv.Busy || conv.PendingPrompt != "" {
			status = "running"
		}
		items = append(items, app.ChildInfo{
			Handle:     conv.ID,
			Parent:     cur.parent,
			Agent:      domain.AgentNative,
			Title:      conv.Title,
			Depth:      cur.depth,
			Status:     status,
			Background: conv.Background,
		})
		for _, next := range byParent[cur.id] {
			queue = append(queue, node{id: next, parent: cur.id, depth: cur.depth + 1})
		}
	}
	raw, err := json.Marshal(map[string]any{"agents": items})
	return string(raw), err
}

// childStartTimeout bounds how long a parent waits for the session manager to
// attach a child it has just spawned.
var childStartTimeout = 30 * time.Second

// wait blocks until the child has finished; a positive limit returns "running"
// once it passes.
func (t *taskTools) wait(ctx context.Context, result taskResult, limit time.Duration) (string, error) {
	id := result.ID
	f := t.factory
	attached := func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.runtimes[id] != nil }
	child, err := f.Repo.LoadConversation(ctx, id)
	if err != nil {
		return "", err
	}
	f.taskMu.Lock()
	_, tracked := f.tasks[id]
	f.taskMu.Unlock()
	if !attached() && !tracked && (child.Busy || child.PendingPrompt != "") {
		return `{"status":"interrupted","error":"Child runtime is not attached after restart. Open its session to resume; inspect unknown tool outcomes before retrying."}`, nil
	}
	var deadline <-chan time.Time
	if limit > 0 {
		timer := time.NewTimer(limit)
		defer timer.Stop()
		deadline = timer.C
	}
	start := time.NewTimer(childStartTimeout)
	defer start.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		if child, err = f.Repo.LoadConversation(ctx, id); err != nil {
			return "", err
		}
		if !child.Busy && child.PendingPrompt == "" {
			text := ""
			for i := len(child.Messages) - 1; i >= 0; i-- {
				if child.Messages[i].Role == "assistant" {
					text = child.Messages[i].Text
					break
				}
			}
			result.Status, result.Result, result.Error = "completed", text, child.LastError
			out, _ := json.Marshal(result)
			return string(out), nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-deadline:
			return `{"status":"running"}`, nil
		case <-start.C:
			if limit == 0 && !attached() {
				child.Busy = false
				child.PendingPrompt = ""
				child.LastError = "Child agent did not start"
				_ = f.Repo.SaveConversation(ctx, child)
				return "", errors.New("child agent did not start; do the task yourself")
			}
		case <-tick.C:
		}
	}
}

func (t *taskTools) DelegateNative(ctx context.Context, input app.NativeDelegationInput, title string) (domain.SessionSnapshot, error) {
	if t.factory.StartChild == nil && t.factory.ChildAgents == nil {
		return domain.SessionSnapshot{}, app.ErrNativeDelegationUnavailable
	}
	agent := string(input.Agent)
	if agent == "" {
		agent = string(domain.AgentNative)
	}
	child, err := t.spawn(ctx, spawnInput{
		Agent:          agent,
		Task:           input.Task,
		Title:          title,
		Background:     true,
		Model:          input.Model,
		PermissionMode: input.PermissionMode,
		Worktree:       input.Worktree,
		ownerInitiated: true,
	})
	return child.session, err
}

func (f *Factory) startChildFn() func(context.Context, domain.SessionID, app.NativeChildRequest) (domain.SessionSnapshot, error) {
	if f.ChildAgents != nil {
		return f.ChildAgents.Start
	}
	return f.StartChild
}

func (f *Factory) rootConvIDLocked(ctx context.Context, convID string) (string, error) {
	return domain.ResolveParentChainRoot(convID, func(id string) (string, bool, error) {
		if p, ok := f.tasks[id]; ok {
			return p, true, nil
		}
		if f.Repo == nil {
			return "", true, nil
		}
		c, err := f.Repo.LoadConversation(ctx, id)
		if errors.Is(err, nativecore.ErrConversationNotFound) {
			return "", true, nil
		}
		if err != nil {
			return "", false, err
		}
		return c.Parent, true, nil
	}, 16)
}

func (f *Factory) activeInTreeLocked(ctx context.Context, rootConv string) (int, error) {
	active := 0
	for id := range f.tasks {
		c, err := f.Repo.LoadConversation(ctx, id)
		if errors.Is(err, nativecore.ErrConversationNotFound) {
			delete(f.tasks, id)
			continue
		}
		if err != nil {
			return 0, err
		}
		if !c.Busy && c.PendingPrompt == "" {
			continue
		}
		r, err := f.rootConvIDLocked(ctx, id)
		if err != nil {
			continue
		}
		if r == rootConv {
			active++
		}
	}
	for _, ext := range f.external {
		if ext.active && ext.rootConv == rootConv {
			active++
		}
	}
	return active, nil
}

func (t *taskTools) spawn(ctx context.Context, input spawnInput) (taskResult, error) {
	if input.Task == "" || len(input.Task) > 128<<10 {
		return taskResult{}, errors.New("task is empty or exceeds limit")
	}
	if !canSpawnAgents(t.parent) {
		return taskResult{}, fmt.Errorf("subagent depth limit (%d) reached; complete the assigned task yourself", domain.NativeSubagentMaxDepth)
	}
	target := domain.AgentKind(strings.TrimSpace(input.Agent))
	if target == "" {
		target = domain.AgentNative
	}
	if !target.Valid() {
		return taskResult{}, fmt.Errorf("%w: unsupported agent %q", app.ErrInvalidNativeDelegation, target)
	}
	f := t.factory
	if target != domain.AgentNative {
		return t.spawnExternal(ctx, target, input)
	}
	mode, err := domain.NativeChildPermissionMode(t.parent.PermissionMode, input.PermissionMode)
	if err != nil {
		return taskResult{}, err
	}
	model, effort := t.parent.Model, t.parent.Effort
	if input.Model != "" && input.Model != model {
		if err := t.checkChildModel(ctx, input.Model); err != nil {
			return taskResult{}, err
		}
		model, effort = input.Model, ""
	}
	startChild := f.startChildFn()
	if input.Worktree && startChild == nil {
		return taskResult{}, errors.New("native worktrees are unavailable")
	}
	child := domain.Conversation{Parent: t.parent.ID, Depth: t.parent.Depth + 1, Model: model, Effort: effort, PermissionMode: mode, PendingPrompt: input.Task, Busy: true, Title: input.Title, Background: input.Background}
	child, err = f.reserveChild(ctx, child)
	if err != nil {
		return taskResult{}, err
	}
	result := taskResult{ID: child.ID, Agent: domain.AgentNative}
	if startChild != nil {
		request := app.NativeChildRequest{
			Agent: domain.AgentNative, ThreadID: child.ID, Title: child.Title, Model: model, Effort: effort, PermissionMode: mode, Worktree: input.Worktree,
		}
		if input.Worktree && !input.ownerInitiated {
			request.WorktreeApprovedInMode = cmp.Or(t.parent.PermissionMode, "auto")
		}
		session, err := startChild(ctx, t.session, request)
		if err != nil {
			f.taskMu.Lock()
			delete(f.tasks, child.ID)
			child.Busy, child.PendingPrompt, child.LastError = false, "", err.Error()
			saveErr := f.Repo.SaveConversation(context.WithoutCancel(ctx), child)
			f.taskMu.Unlock()
			return taskResult{}, errors.Join(err, saveErr)
		}
		result.SessionID, result.Worktree = session.ID, session.Worktree
		result.session = session
	} else {
		t.emit(domain.Event{Type: domain.EventSubagentSpawned, Subagent: &domain.SubagentSpawn{ThreadID: child.ID, Title: child.Title}})
	}
	if input.Background {
		result.Status = "running"
		result.Note = "You will be notified when the child finishes."
	}
	return result, nil
}

func (t *taskTools) spawnExternal(ctx context.Context, target domain.AgentKind, input spawnInput) (taskResult, error) {
	f := t.factory
	if f.ChildAgents == nil {
		return taskResult{}, app.ErrNativeDelegationUnavailable
	}
	if _, err := domain.DelegateChildPermissionMode(t.parent.PermissionMode, target, input.PermissionMode); err != nil {
		return taskResult{}, err
	}
	f.taskMu.Lock()
	rootConv, err := f.rootConvIDLocked(ctx, t.parent.ID)
	if err != nil {
		f.taskMu.Unlock()
		return taskResult{}, err
	}
	active, err := f.activeInTreeLocked(ctx, rootConv)
	if err != nil {
		f.taskMu.Unlock()
		return taskResult{}, err
	}
	if active >= domain.NativeSubagentMaxActive {
		f.taskMu.Unlock()
		return taskResult{}, fmt.Errorf("%w: %d child agents are already active in this tree; wait for one", nativecore.ErrSubagentSlotBusy, domain.NativeSubagentMaxActive)
	}
	// Reserve slot with a temporary key until session ID is known.
	tempID := domain.SessionID("pending-" + rand.Text())
	if f.external == nil {
		f.external = map[domain.SessionID]externalChild{}
	}
	f.external[tempID] = externalChild{parentConv: t.parent.ID, parentSession: t.session, rootConv: rootConv, agent: target, title: input.Title, active: true}
	f.taskMu.Unlock()

	req := app.NativeChildRequest{
		Agent:          target,
		Task:           input.Task,
		Title:          input.Title,
		Model:          input.Model,
		PermissionMode: input.PermissionMode,
		Worktree:       input.Worktree,
	}
	if input.Worktree && !input.ownerInitiated {
		req.WorktreeApprovedInMode = cmp.Or(t.parent.PermissionMode, "auto")
	}
	session, err := f.ChildAgents.Start(ctx, t.session, req)
	f.taskMu.Lock()
	delete(f.external, tempID)
	if err != nil {
		f.taskMu.Unlock()
		return taskResult{}, err
	}
	ext := externalChild{
		parentConv:    t.parent.ID,
		parentSession: t.session,
		rootConv:      rootConv,
		agent:         target,
		title:         cmp.Or(session.Title, input.Title),
		active:        true,
	}
	f.external[session.ID] = ext
	f.taskMu.Unlock()

	if input.Background {
		f.watchExternalChild(session.ID, ext)
	} else {
		// Foreground callers wait synchronously in waitExternal (which clears active
		// on terminal status); keep a safety watcher in case caller is cancelled early.
		go f.trackExternalCompletion(session.ID, ext, false, nil)
	}

	res := taskResult{
		ID:        string(session.ID),
		SessionID: session.ID,
		Agent:     target,
		Worktree:  session.Worktree,
		session:   session,
	}
	if input.Background {
		res.Status = "running"
		res.Note = "You will be notified when the child finishes."
	}
	return res, nil
}

func (f *Factory) markExternalInactive(childID domain.SessionID) {
	f.taskMu.Lock()
	if cur, ok := f.external[childID]; ok {
		cur.active = false
		f.external[childID] = cur
	}
	f.taskMu.Unlock()
}

func (f *Factory) watchExternalChild(childID domain.SessionID, ext externalChild) {
	var finish func()
	f.mu.Lock()
	if !f.closed {
		if parent := f.runtimes[ext.parentConv]; parent != nil {
			finish = parent.TrackBackgroundTask()
		}
	}
	f.mu.Unlock()
	go f.trackExternalCompletion(childID, ext, true, finish)
}

func (f *Factory) trackExternalCompletion(childID domain.SessionID, ext externalChild, notify bool, finish func()) {
	watchCtx, cancel := f.watcherContext()
	defer cancel()

	out, err := f.ChildAgents.Wait(watchCtx, ext.parentSession, childID, 0)
	f.markExternalInactive(childID)

	if !notify || err != nil {
		if finish != nil {
			finish()
		}
		return
	}
	turnRes := domain.TurnResult{
		Text:    out.Result,
		IsError: out.Status == "failed" || out.Status == "interrupted",
		Error:   out.Error,
		Stopped: out.Stopped,
	}
	childConv := domain.Conversation{
		ID:     string(childID),
		Parent: ext.parentConv,
		Title:  ext.title,
	}
	f.reportToParent(childConv, turnRes, finish)
}

func (f *Factory) watcherContext() (context.Context, context.CancelFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		return ctx, cancel
	}
	if f.closeCtx == nil {
		f.closeCtx, f.closeCancel = context.WithCancel(context.Background())
	}
	return context.WithCancel(f.closeCtx)
}

func (f *Factory) reserveChild(ctx context.Context, child domain.Conversation) (domain.Conversation, error) {
	f.taskMu.Lock()
	defer f.taskMu.Unlock()
	rootConv, err := f.rootConvIDLocked(ctx, child.Parent)
	if err != nil {
		return domain.Conversation{}, err
	}
	active, err := f.activeInTreeLocked(ctx, rootConv)
	if err != nil {
		return domain.Conversation{}, err
	}
	if active >= domain.NativeSubagentMaxActive {
		return domain.Conversation{}, fmt.Errorf("%w: four native child agents are already active; wait for one", nativecore.ErrSubagentSlotBusy)
	}
	if child.ID == "" {
		child.ID = app.NewSubagentName(func(candidate string) bool {
			if _, ok := f.tasks[candidate]; ok {
				return true
			}
			f.mu.Lock()
			attached := f.runtimes[candidate] != nil
			f.mu.Unlock()
			if attached {
				return true
			}
			if f.Repo != nil {
				if _, loadErr := f.Repo.LoadConversation(ctx, candidate); loadErr == nil {
					return true
				}
			}
			if f.SessionReader != nil {
				if _, getErr := f.SessionReader.Get(ctx, domain.SessionID(candidate)); getErr == nil {
					return true
				}
			}
			return false
		})
	}
	if err := f.Repo.SaveConversation(ctx, child); err != nil {
		return domain.Conversation{}, err
	}
	if f.tasks == nil {
		f.tasks = map[string]string{}
	}
	f.tasks[child.ID] = child.Parent
	return child, nil
}

func (t *taskTools) checkChildModel(ctx context.Context, id string) error {
	models, err := t.factory.Models(ctx, domain.AgentNative)
	if err != nil {
		return err
	}
	for _, model := range models {
		if model.ID == id {
			return nil
		}
	}
	return fmt.Errorf("%w: unknown Native model %q", domain.ErrInvalidModel, id)
}

func (t *taskTools) listModels(ctx context.Context, query string, agent domain.AgentKind) (string, error) {
	if agent == "" {
		agent = domain.AgentNative
	}
	var models []app.ModelInfo
	var err error
	if agent == domain.AgentNative {
		models, err = t.factory.Models(ctx, domain.AgentNative)
	} else if t.factory.ChildAgents != nil && t.session != "" {
		models, err = t.factory.ChildAgents.Models(ctx, t.session, agent)
	} else {
		return "", fmt.Errorf("%w: models for %s unavailable", app.ErrModelsUnsupported, agent)
	}
	if err != nil {
		return "", err
	}
	type option struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	query = strings.ToLower(strings.TrimSpace(query))
	matches := 0
	found := make([]option, 0, 20)
	for _, model := range models {
		if !strings.Contains(strings.ToLower(model.ID+" "+model.Name), query) {
			continue
		}
		matches++
		if len(found) < cap(found) {
			found = append(found, option{ID: model.ID, Name: model.Name})
		}
	}
	raw, err := json.Marshal(map[string]any{"models": found, "matches": matches})
	return string(raw), err
}

// reportToParent delivers a background child's result: into the parent's
// running turn, or as a new turn when the parent is idle.
func (f *Factory) reportToParent(child domain.Conversation, result domain.TurnResult, finish func()) {
	defer func() {
		if finish != nil {
			finish()
		}
	}()
	f.mu.Lock()
	parent := f.runtimes[child.Parent]
	f.mu.Unlock()
	if parent == nil || result.Stopped {
		return // A stopped child was cancelled by its owner; wait_agent still has the result.
	}
	name, status, body := child.Title, "completed", result.Text
	if name == "" {
		name = child.ID
	}
	if result.IsError {
		status, body = "failed", result.Error
	}
	shown := fmt.Sprintf("Background agent %q %s", name, status)
	text := fmt.Sprintf("%s. This is an automatic notification, not a message from the user.\n\n<subagent id=%q status=%q>\n%s\n</subagent>", shown, child.ID, status, body)
	ctx := context.Background()
	for range 40 {
		if parent.SteerWithNotice(ctx, text, shown) == nil {
			return
		}
		turn := domain.TurnID(rand.Text())
		err := parent.SendBackgroundResult(ctx, turn, text, finish)
		if err == nil {
			finish = nil // The parent releases the count after it publishes its turn start.
			parent.Emit(domain.Event{Type: domain.EventItemUpdated, Item: &domain.Item{ID: domain.ItemID(rand.Text()), SessionID: parent.SessionID(), TurnID: turn, Kind: domain.ItemUserMessage, Status: domain.ItemCompleted, Text: shown}})
			return
		}
		if !errors.Is(err, domain.ErrSessionBusy) {
			return
		}
		time.Sleep(50 * time.Millisecond) // The parent is between turns.
	}
}

func (f *Factory) interruptSingleNativeChild(id string) {
	f.startMu.Lock()
	f.mu.Lock()
	r := f.runtimes[id]
	f.mu.Unlock()
	if r == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		child, err := f.Repo.LoadConversation(ctx, id)
		if err == nil {
			child.Busy = false
			child.PendingPrompt = ""
			child.LastError = "Cancelled before child attachment"
			_ = f.Repo.SaveConversation(ctx, child)
		}
		cancel()
	}
	f.startMu.Unlock()
	if r != nil {
		_ = r.Interrupt(context.Background())
	} else {
		f.interruptChildren(id)
	}
}

func (f *Factory) interruptChildren(parent string) {
	// Collect the entire descendant subtree (Native + external) with cycle guard.
	f.taskMu.Lock()
	byParent := map[string][]string{}
	for id, p := range f.tasks {
		byParent[p] = append(byParent[p], id)
	}
	var nativeIDs []string
	visited := map[string]bool{parent: true}
	queue := []string{parent}
	for len(queue) > 0 && len(nativeIDs) < 256 {
		cur := queue[0]
		queue = queue[1:]
		for _, cid := range byParent[cur] {
			if visited[cid] {
				continue
			}
			visited[cid] = true
			nativeIDs = append(nativeIDs, cid)
			queue = append(queue, cid)
		}
	}
	type extTarget struct {
		parentSession domain.SessionID
		childID       domain.SessionID
	}
	var extTargets []extTarget
	for cid, ext := range f.external {
		if visited[ext.parentConv] {
			extTargets = append(extTargets, extTarget{parentSession: ext.parentSession, childID: cid})
		}
	}
	f.taskMu.Unlock()

	for _, id := range nativeIDs {
		f.startMu.Lock()
		f.mu.Lock()
		r := f.runtimes[id]
		f.mu.Unlock()
		if r == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			child, err := f.Repo.LoadConversation(ctx, id)
			if err == nil && (child.Busy || child.PendingPrompt != "") {
				child.Busy = false
				child.PendingPrompt = ""
				child.LastError = "Cancelled before child attachment"
				_ = f.Repo.SaveConversation(ctx, child)
			}
			cancel()
		}
		f.startMu.Unlock()
		if r != nil {
			_ = r.Interrupt(context.Background())
		}
	}
	if f.ChildAgents != nil {
		for _, target := range extTargets {
			_ = f.ChildAgents.Interrupt(context.Background(), target.parentSession, target.childID)
		}
	}
}

func canSpawnAgents(conversation domain.Conversation) bool {
	return domain.SubagentDepthAllows(conversation)
}
