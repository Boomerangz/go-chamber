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
	"github.com/igorzygin/go-chamber/internal/domain"
)

// taskTools coordinates separate journals. Children never share mutable history.
type taskTools struct {
	base    app.NativeTools
	factory *Factory
	parent  domain.Conversation
	session domain.SessionID
	emit    func(domain.Event)
}

type spawnInput struct {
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
			domain.ModelTool{Name: "spawn_agent", Description: "Delegate an independent, bounded task with fresh context. By default the child shares your folder, model and permission mode. Use list_models to find a model ID. The child can have narrower permissions. Set worktree=true for a separate Git branch and checkout of the current commit, without uncommitted changes. Use background=true for work you do not need to wait for; you will be notified when it finishes.", Parameters: json.RawMessage(`{"type":"object","properties":{"task":{"type":"string"},"title":{"type":"string"},"background":{"type":"boolean"},"model":{"type":"string","description":"Exact provider:model ID from list_models."},"permission_mode":{"type":"string","enum":["read-only","auto","full-access"]},"worktree":{"type":"boolean"}},"required":["task"],"additionalProperties":false}`)},
			domain.ModelTool{Name: "list_models", Description: "Find Native models by provider, name or ID for spawn_agent. Returns up to 20 matches.", Parameters: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}},"required":["query"],"additionalProperties":false}`)})
	}
	return append(tools,
		domain.ModelTool{Name: "wait_agent", Description: "Wait up to 30 seconds for a background child agent; completed results remain available. You are notified when a background child finishes, so do not poll with it.", Parameters: json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}},"required":["id"],"additionalProperties":false}`)},
		domain.ModelTool{Name: "stop_agent", Description: "Interrupt your child agent and its descendants.", Parameters: json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}},"required":["id"],"additionalProperties":false}`)},
		domain.ModelTool{Name: "send_agent", Description: "Send guidance to your child agent; starts a new turn if idle.", Parameters: json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"},"message":{"type":"string"}},"required":["id","message"],"additionalProperties":false}`)})
}
func (t *taskTools) NeedsApproval(call domain.ModelToolCall) bool {
	switch call.Name {
	case "spawn_agent":
		var input spawnInput
		return json.Unmarshal(call.Arguments, &input) == nil && input.Worktree
	case "list_models", "wait_agent", "stop_agent", "send_agent":
		return false
	default:
		return t.base.NeedsApproval(call)
	}
}
func (t *taskTools) Execute(ctx context.Context, call domain.ModelToolCall) (string, error) {
	switch call.Name {
	case "list_models":
		var input struct{ Query string }
		if err := json.Unmarshal(call.Arguments, &input); err != nil {
			return "", err
		}
		return t.listModels(ctx, input.Query)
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
	child, err := t.factory.Repo.LoadConversation(ctx, input.ID)
	if err != nil {
		return "", err
	}
	if child.Parent != t.parent.ID {
		return "", errors.New("agent is not your child")
	}
	t.factory.mu.Lock()
	runtime := t.factory.runtimes[input.ID]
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
		return t.wait(ctx, taskResult{ID: input.ID}, 30*time.Second)
	}
	return "", errors.New("unknown agent operation")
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
	if t.factory.StartChild == nil {
		return domain.SessionSnapshot{}, app.ErrNativeDelegationUnavailable
	}
	child, err := t.spawn(ctx, spawnInput{
		Task: input.Task, Title: title, Background: true, Model: input.Model, PermissionMode: input.PermissionMode, Worktree: input.Worktree,
		ownerInitiated: true,
	})
	return child.session, err
}

func (t *taskTools) spawn(ctx context.Context, input spawnInput) (taskResult, error) {
	if input.Task == "" || len(input.Task) > 128<<10 {
		return taskResult{}, errors.New("task is empty or exceeds limit")
	}
	if !canSpawnAgents(t.parent) {
		return taskResult{}, errors.New("only the root agent may spawn subagents; complete the assigned task yourself")
	}
	f := t.factory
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
	if input.Worktree && f.StartChild == nil {
		return taskResult{}, errors.New("native worktrees are unavailable")
	}
	child := domain.Conversation{ID: rand.Text(), Parent: t.parent.ID, Depth: t.parent.Depth + 1, Model: model, Effort: effort, PermissionMode: mode, PendingPrompt: input.Task, Busy: true, Title: input.Title, Background: input.Background}
	if err := f.reserveChild(ctx, child); err != nil {
		return taskResult{}, err
	}
	result := taskResult{ID: child.ID}
	if f.StartChild != nil {
		request := app.NativeChildRequest{
			ThreadID: child.ID, Title: child.Title, Model: model, Effort: effort, PermissionMode: mode, Worktree: input.Worktree,
		}
		if input.Worktree && !input.ownerInitiated {
			request.WorktreeApprovedInMode = cmp.Or(t.parent.PermissionMode, "auto")
		}
		session, err := f.StartChild(ctx, t.session, request)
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

func (f *Factory) reserveChild(ctx context.Context, child domain.Conversation) error {
	f.taskMu.Lock()
	defer f.taskMu.Unlock()
	active := 0
	for id := range f.tasks {
		c, err := f.Repo.LoadConversation(ctx, id)
		if errors.Is(err, app.ErrConversationNotFound) {
			delete(f.tasks, id)
			continue
		}
		if err != nil {
			return err
		}
		if c.Busy || c.PendingPrompt != "" {
			active++
		}
	}
	if active >= 4 {
		return errors.New("four native child agents are already active; wait for one")
	}
	if err := f.Repo.SaveConversation(ctx, child); err != nil {
		return err
	}
	if f.tasks == nil {
		f.tasks = map[string]string{}
	}
	f.tasks[child.ID] = child.Parent
	return nil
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

func (t *taskTools) listModels(ctx context.Context, query string) (string, error) {
	models, err := t.factory.Models(ctx, domain.AgentNative)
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
func (f *Factory) interruptChildren(parent string) {
	f.taskMu.Lock()
	var ids []string
	for id, p := range f.tasks {
		if p == parent {
			ids = append(ids, id)
		}
	}
	f.taskMu.Unlock()
	for _, id := range ids {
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
		}
	}
}

// Both markers are checked so old or partially populated journals cannot
// restore nested delegation.
func canSpawnAgents(conversation domain.Conversation) bool {
	return conversation.Parent == "" && conversation.Depth == 0
}
