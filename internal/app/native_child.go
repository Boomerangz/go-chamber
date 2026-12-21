package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	ErrInvalidNativeDelegation     = errors.New("invalid Native delegation")
	ErrNativeDelegationUnavailable = errors.New("native delegation is unavailable")
)

type NativeDelegationInput struct {
	Agent          domain.AgentKind `json:"agent,omitempty"`
	Task           string           `json:"task"`
	Model          string           `json:"model"`
	PermissionMode string           `json:"permissionMode"`
	Worktree       bool             `json:"worktree"`
}

type NativeDelegationRuntime interface {
	DelegateNative(context.Context, NativeDelegationInput, string) (domain.SessionSnapshot, error)
}

type nativeDelegationRuntime = NativeDelegationRuntime

// ChildOutcome summarizes the current or completed state of a delegated child.
type ChildOutcome struct {
	SessionID domain.SessionID `json:"sessionId"`
	Agent     domain.AgentKind `json:"agent"`
	Status    string           `json:"status"` // completed | failed | running | interrupted
	Result    string           `json:"result,omitempty"`
	Error     string           `json:"error,omitempty"`
	Stopped   bool             `json:"stopped,omitempty"`
}

// ChildInfo is a compact discovery record returned by list_agents.
type ChildInfo struct {
	Handle     string           `json:"handle"`
	SessionID  domain.SessionID `json:"sessionId"`
	Parent     string           `json:"parent"`
	Agent      domain.AgentKind `json:"agent"`
	Title      string           `json:"title,omitempty"`
	Depth      int              `json:"depth"`
	Status     string           `json:"status"`
	Background bool             `json:"background,omitempty"`
}

// ChildAgents is the port Native subagent tools use to start, inspect,
// message, wait on, and cancel child sessions (including external CLI agents).
type ChildAgents interface {
	Start(ctx context.Context, parent domain.SessionID, req NativeChildRequest) (domain.SessionSnapshot, error)
	Wait(ctx context.Context, parent, child domain.SessionID, limit time.Duration) (ChildOutcome, error)
	Send(ctx context.Context, parent, child domain.SessionID, message string) (string, error)
	Interrupt(ctx context.Context, parent, child domain.SessionID) error
	Models(ctx context.Context, parent domain.SessionID, agent domain.AgentKind) ([]ModelInfo, error)
	List(ctx context.Context, parent domain.SessionID) ([]ChildInfo, error)
}

// DelegateNative starts a background child from a task entered by the user.
func (m *Manager) DelegateNative(ctx context.Context, id domain.SessionID, input NativeDelegationInput) (domain.SessionSnapshot, error) {
	parent, err := m.session(ctx, id)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	m.mu.Lock()
	snap := parent.Snapshot()
	m.mu.Unlock()
	if snap.Agent != domain.AgentNative || snap.ParentID != "" || !snap.ArchivedAt.IsZero() {
		return domain.SessionSnapshot{}, fmt.Errorf("%w: active root Native session required", ErrInvalidNativeDelegation)
	}
	agent := input.Agent
	if agent == "" {
		agent = domain.AgentNative
	}
	if !agent.Valid() {
		return domain.SessionSnapshot{}, fmt.Errorf("%w: unsupported agent %q", ErrInvalidNativeDelegation, agent)
	}
	input.Task = strings.TrimSpace(input.Task)
	if input.Task == "" || len(input.Task) > 128<<10 {
		return domain.SessionSnapshot{}, fmt.Errorf("%w: task is empty or exceeds 128 KiB", ErrInvalidNativeDelegation)
	}
	if agent == domain.AgentNative {
		if input.PermissionMode == "" && snap.PermissionMode == "" {
			input.PermissionMode = "auto"
		}
		input.PermissionMode, err = domain.NativeChildPermissionMode(snap.PermissionMode, input.PermissionMode)
		if err != nil {
			return domain.SessionSnapshot{}, err
		}
		if input.Model == "" {
			input.Model = snap.Model
		}
	} else {
		// Validate the permission ceiling upfront (the mapped mode is resolved in StartNativeChild).
		if _, err := domain.DelegateChildPermissionMode(snap.PermissionMode, agent, input.PermissionMode); err != nil {
			return domain.SessionSnapshot{}, err
		}
	}
	runtime, err := m.ensureRuntime(ctx, parent)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	delegator, ok := runtime.(nativeDelegationRuntime)
	if !ok {
		return domain.SessionSnapshot{}, ErrNativeDelegationUnavailable
	}
	// A fresh parent has no persisted journal reference until its first attach.
	if _, err = m.announce(ctx, parent); err != nil {
		return domain.SessionSnapshot{}, err
	}
	return delegator.DelegateNative(ctx, input, titleFromText(input.Task))
}

type NativeChildRequest struct {
	Agent          domain.AgentKind
	ThreadID       string
	Task           string
	Title          string
	Model          string
	Effort         string
	PermissionMode string
	Worktree       bool
	// WorktreeApprovedInMode is the permission mode used to authorize a
	// model-initiated checkout. An empty value denotes an owner's direct request.
	WorktreeApprovedInMode string
}

// StartNativeChild attaches a child before reporting success to its parent.
// A new branch belongs to the child session and uses the ordinary worktree lifecycle.
func (m *Manager) StartNativeChild(ctx context.Context, parentID domain.SessionID, req NativeChildRequest, worktrees *Worktrees) (_ domain.SessionSnapshot, err error) {
	if err := ctx.Err(); err != nil {
		return domain.SessionSnapshot{}, err
	}
	parent, err := m.session(ctx, parentID)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	agent := req.Agent
	if agent == "" {
		agent = domain.AgentNative
	}
	if !agent.Valid() {
		return domain.SessionSnapshot{}, fmt.Errorf("%w: unsupported agent %q", ErrInvalidNativeDelegation, agent)
	}
	m.mu.Lock()
	parentSnap := parent.Snapshot()
	m.mu.Unlock()
	if parentSnap.Agent != domain.AgentNative || !parentSnap.ArchivedAt.IsZero() {
		return domain.SessionSnapshot{}, errors.New("native delegation requires an active Native session")
	}
	if agent == domain.AgentNative && req.ThreadID == "" {
		return domain.SessionSnapshot{}, errors.New("native delegation requires a child thread")
	}
	if agent != domain.AgentNative {
		if strings.TrimSpace(req.Task) == "" {
			return domain.SessionSnapshot{}, fmt.Errorf("%w: task is required for external delegation", ErrInvalidNativeDelegation)
		}
		if err := m.checkCLI(agent); err != nil {
			return domain.SessionSnapshot{}, err
		}
	}

	parentMode := parentSnap.PermissionMode
	mappedMode, err := domain.DelegateChildPermissionMode(parentMode, agent, req.PermissionMode)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	cwd := parentSnap.Cwd
	if agent != domain.AgentNative && req.Model != "" {
		models, modelErr := m.ModelsInFolder(ctx, agent, cwd)
		if modelErr != nil {
			return domain.SessionSnapshot{}, modelErr
		}
		found := false
		for _, item := range models {
			if item.ID == req.Model {
				found = true
				break
			}
		}
		if !found {
			return domain.SessionSnapshot{}, fmt.Errorf("%w: unknown %s model %q", domain.ErrInvalidModel, agent, req.Model)
		}
	}

	id, releaseID := m.reserveChildSessionID(ctx, req.ThreadID)
	defer releaseID()

	var wt *domain.Worktree
	if req.Worktree {
		if parentSnap.ChatWorkspace != "" {
			return domain.SessionSnapshot{}, fmt.Errorf("%w: a chat cannot use a worktree", domain.ErrInvalidSession)
		}
		if _, err := domain.NativeChildPermissionMode(parentMode, req.WorktreeApprovedInMode); err != nil {
			return domain.SessionSnapshot{}, fmt.Errorf("parent permissions changed after worktree authorization: %w", err)
		}
		if worktrees == nil {
			return domain.SessionSnapshot{}, errors.New("native worktrees are unavailable")
		}
		branchSuffix := req.ThreadID
		if branchSuffix == "" {
			branchSuffix = string(id)
		}
		// Finish creating the checkout before checking cancellation so Git
		// cannot be interrupted between creating the branch and the worktree.
		created, createErr := worktrees.add(context.WithoutCancel(ctx), cwd, string(agent)+"-"+branchSuffix, worktrees.cfg.Git.AddWorktree)
		if createErr != nil {
			return domain.SessionSnapshot{}, fmt.Errorf("create child worktree: %w", createErr)
		}
		wt, cwd = &created, created.Path
		defer func() {
			if err != nil && wt != nil {
				err = errors.Join(err, worktrees.discard(context.WithoutCancel(ctx), *wt, true))
			}
		}()
	}
	if err := ctx.Err(); err != nil {
		return domain.SessionSnapshot{}, err
	}
	child, err := domain.NewChildSession(id, agent, cwd, parentID)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	if req.Title != "" {
		child.Rename(req.Title)
	}
	child.Touch(m.cfg.Now().UTC())
	effort := req.Effort
	preset := parentSnap.Preset
	if agent != domain.AgentNative {
		effort = ""
		preset = ""
	}
	for _, setupErr := range []error{
		child.SetModel(req.Model, effort),
		child.SetPermissionMode(mappedMode),
		child.SetPreset(preset),
		child.SetChatWorkspace(parentSnap.ChatWorkspace),
		child.SetWorktree(wt),
	} {
		if setupErr != nil {
			return domain.SessionSnapshot{}, setupErr
		}
	}
	if err := m.saveNativeChild(ctx, parent, child); err != nil {
		return domain.SessionSnapshot{}, err
	}
	if agent == domain.AgentNative {
		if m.cfg.CopyNativeOverrides != nil {
			_ = m.cfg.CopyNativeOverrides(ctx, parentID, id)
		}
		if _, err := m.ensureRuntimeFor(ctx, child, req.ThreadID, true, false, nil); err != nil {
			if cleanupErr := m.DeleteSession(context.WithoutCancel(ctx), id); cleanupErr != nil {
				wt = nil // The surviving session still owns the worktree.
				return domain.SessionSnapshot{}, errors.Join(err, cleanupErr)
			}
			return domain.SessionSnapshot{}, err
		}
		m.cfg.Bus.Publish(domain.Event{SessionID: parentID, Type: domain.EventSubagentSpawned, Subagent: &domain.SubagentSpawn{ThreadID: req.ThreadID, Title: req.Title}})
		m.settle(child)
		m.mu.Lock()
		defer m.mu.Unlock()
		return child.Snapshot(), nil
	}

	// External CLI child: normal runtime attach + send initial task.
	if _, err := m.ensureRuntimeFor(ctx, child, "", false, false, nil); err != nil {
		if cleanupErr := m.DeleteSession(context.WithoutCancel(ctx), id); cleanupErr != nil {
			wt = nil
			return domain.SessionSnapshot{}, errors.Join(err, cleanupErr)
		}
		return domain.SessionSnapshot{}, err
	}
	if err := m.sendInput(WithSender(ctx, parentID), id, req.Task, nil, inputOptions{}); err != nil {
		if cleanupErr := m.DeleteSession(context.WithoutCancel(ctx), id); cleanupErr != nil {
			wt = nil
			return domain.SessionSnapshot{}, errors.Join(err, cleanupErr)
		}
		return domain.SessionSnapshot{}, err
	}
	m.settle(child)
	m.mu.Lock()
	defer m.mu.Unlock()
	return child.Snapshot(), nil
}

func (m *Manager) saveNativeChild(ctx context.Context, parent, child *domain.Session) error {
	m.chatMu.Lock()
	defer m.chatMu.Unlock()
	m.mu.Lock()
	live := m.sessions[parent.ID()] == parent
	m.mu.Unlock()
	if !live {
		return ErrSessionNotFound
	}
	if err := m.cfg.Repo.Save(ctx, child.Snapshot()); err != nil {
		return err
	}
	m.mu.Lock()
	m.sessions[child.ID()] = child
	m.mu.Unlock()
	return nil
}

type managerChildAgents struct {
	manager   *Manager
	worktrees *Worktrees
}

// ChildAgents returns a ChildAgents port bound to Manager and worktrees.
func (m *Manager) ChildAgents(worktrees *Worktrees) ChildAgents {
	return managerChildAgents{manager: m, worktrees: worktrees}
}

func (c managerChildAgents) Start(ctx context.Context, parent domain.SessionID, req NativeChildRequest) (domain.SessionSnapshot, error) {
	return c.manager.StartNativeChild(ctx, parent, req, c.worktrees)
}

func (c managerChildAgents) verifyChild(ctx context.Context, parent, child domain.SessionID) (*domain.Session, domain.SessionSnapshot, error) {
	s, err := c.manager.session(ctx, child)
	if err != nil {
		return nil, domain.SessionSnapshot{}, err
	}
	c.manager.mu.Lock()
	snap := s.Snapshot()
	c.manager.mu.Unlock()
	if snap.ParentID != parent {
		return nil, domain.SessionSnapshot{}, errors.New("agent is not your child")
	}
	return s, snap, nil
}

func (c managerChildAgents) lastAssistantText(_ context.Context, child domain.SessionID) string {
	if c.manager.cfg.History == nil {
		return ""
	}
	events := c.manager.cfg.History.History(child, 0)
	items := map[domain.ItemID]domain.Item{}
	var order []domain.ItemID
	for _, ev := range events {
		switch ev.Type {
		case domain.EventItemUpdated:
			if ev.Item != nil {
				if _, seen := items[ev.Item.ID]; !seen {
					order = append(order, ev.Item.ID)
				}
				items[ev.Item.ID] = *ev.Item
			}
		case domain.EventTextDelta:
			if ev.Delta != nil {
				if it, ok := items[ev.Delta.ItemID]; ok {
					it.AppendText(ev.Delta.Text)
					items[ev.Delta.ItemID] = it
				}
			}
		}
	}
	for i := len(order) - 1; i >= 0; i-- {
		it := items[order[i]]
		if it.Kind == domain.ItemAssistantMessage && strings.TrimSpace(it.Text) != "" {
			return it.Text
		}
	}
	return ""
}

func (c managerChildAgents) outcomeFromResult(ctx context.Context, snap domain.SessionSnapshot, res domain.TurnResult) ChildOutcome {
	out := ChildOutcome{
		SessionID: snap.ID,
		Agent:     snap.Agent,
		Status:    "completed",
		Result:    res.Text,
		Error:     res.Error,
		Stopped:   res.Stopped,
	}
	if out.Result == "" {
		out.Result = c.lastAssistantText(ctx, snap.ID)
	}
	if res.InterruptionReason != "" {
		out.Status = "interrupted"
	} else if res.IsError {
		out.Status = "failed"
	}
	return out
}

func (c managerChildAgents) Wait(ctx context.Context, parent, child domain.SessionID, limit time.Duration) (ChildOutcome, error) {
	s, snap, err := c.verifyChild(ctx, parent, child)
	if err != nil {
		return ChildOutcome{}, err
	}
	c.manager.mu.Lock()
	live := c.manager.runtimes[child] != nil
	status := s.Status()
	lastRes, hasRes := c.manager.turnResults[child]
	if status != domain.StatusRunning {
		c.manager.mu.Unlock()
		if !live && !hasRes && status == domain.StatusInterrupted {
			return ChildOutcome{
				SessionID: snap.ID,
				Agent:     snap.Agent,
				Status:    "interrupted",
				Error:     "Child runtime is not attached after restart. Open its session to resume.",
			}, nil
		}
		if hasRes {
			return c.outcomeFromResult(ctx, snap, lastRes), nil
		}
		out := ChildOutcome{
			SessionID: snap.ID,
			Agent:     snap.Agent,
			Status:    "completed",
			Result:    c.lastAssistantText(ctx, child),
		}
		if status == domain.StatusInterrupted {
			out.Status = "interrupted"
		}
		return out, nil
	}
	if !live {
		c.manager.mu.Unlock()
		return ChildOutcome{
			SessionID: snap.ID,
			Agent:     snap.Agent,
			Status:    "interrupted",
			Error:     "Child runtime is not attached after restart. Open its session to resume.",
		}, nil
	}
	ch := make(chan domain.TurnResult, 1)
	if c.manager.turnWaiters == nil {
		c.manager.turnWaiters = map[domain.SessionID][]chan domain.TurnResult{}
	}
	c.manager.turnWaiters[child] = append(c.manager.turnWaiters[child], ch)
	c.manager.mu.Unlock()

	defer func() {
		c.manager.mu.Lock()
		list := c.manager.turnWaiters[child]
		for i, w := range list {
			if w == ch {
				c.manager.turnWaiters[child] = append(list[:i], list[i+1:]...)
				break
			}
		}
		c.manager.mu.Unlock()
	}()

	var deadline <-chan time.Time
	if limit > 0 {
		timer := time.NewTimer(limit)
		defer timer.Stop()
		deadline = timer.C
	}
	select {
	case res := <-ch:
		return c.outcomeFromResult(ctx, snap, res), nil
	case <-deadline:
		return ChildOutcome{SessionID: snap.ID, Agent: snap.Agent, Status: "running"}, nil
	case <-ctx.Done():
		return ChildOutcome{}, ctx.Err()
	}
}

func (c managerChildAgents) Send(ctx context.Context, parent, child domain.SessionID, message string) (string, error) {
	if strings.TrimSpace(message) == "" {
		return "", errors.New("message is required")
	}
	s, _, err := c.verifyChild(ctx, parent, child)
	if err != nil {
		return "", err
	}
	c.manager.mu.Lock()
	running := s.Status() == domain.StatusRunning
	c.manager.mu.Unlock()
	if running {
		if err := c.manager.Steer(WithSender(ctx, parent), child, message); err == nil {
			return "Guidance queued", nil
		}
	}
	if err := c.manager.SendMessage(WithSender(ctx, parent), child, message); err != nil {
		return "", err
	}
	return "Child started", nil
}

func (c managerChildAgents) Interrupt(ctx context.Context, parent, child domain.SessionID) error {
	if _, _, err := c.verifyChild(ctx, parent, child); err != nil {
		return err
	}
	err := c.manager.Interrupt(ctx, child)
	if errors.Is(err, ErrNoRuntime) {
		return nil
	}
	return err
}

func (c managerChildAgents) Models(ctx context.Context, parent domain.SessionID, agent domain.AgentKind) ([]ModelInfo, error) {
	if !agent.Valid() {
		return nil, fmt.Errorf("%w: unsupported agent %q", ErrInvalidNativeDelegation, agent)
	}
	p, err := c.manager.session(ctx, parent)
	if err != nil {
		return nil, err
	}
	c.manager.mu.Lock()
	cwd := p.Cwd()
	c.manager.mu.Unlock()
	return c.manager.ModelsInFolder(ctx, agent, cwd)
}

func (c managerChildAgents) List(ctx context.Context, parent domain.SessionID) ([]ChildInfo, error) {
	snaps, err := c.manager.ListSessions(ctx)
	if err != nil {
		return nil, err
	}
	byParent := make(map[domain.SessionID][]domain.SessionSnapshot)
	handleOf := make(map[domain.SessionID]string, len(snaps))
	for _, s := range snaps {
		handle := string(s.ID)
		if s.Agent == domain.AgentNative && s.NativeID != "" {
			handle = s.NativeID
		}
		handleOf[s.ID] = handle
		if s.ParentID != "" {
			byParent[s.ParentID] = append(byParent[s.ParentID], s)
		}
	}
	type node struct {
		snap  domain.SessionSnapshot
		depth int
	}
	queue := make([]node, 0, len(byParent[parent]))
	for _, ch := range byParent[parent] {
		queue = append(queue, node{snap: ch, depth: 1})
	}
	visited := map[domain.SessionID]bool{parent: true}
	out := make([]ChildInfo, 0)
	for len(queue) > 0 && len(out) < 100 {
		cur := queue[0]
		queue = queue[1:]
		if visited[cur.snap.ID] {
			continue
		}
		visited[cur.snap.ID] = true
		status := string(cur.snap.Status)
		c.manager.mu.Lock()
		attached := c.manager.runtimes[cur.snap.ID] != nil
		c.manager.mu.Unlock()
		if cur.snap.Status == domain.StatusIdle && !attached {
			status = "idle"
		}
		out = append(out, ChildInfo{
			Handle:    handleOf[cur.snap.ID],
			SessionID: cur.snap.ID,
			Parent:    handleOf[cur.snap.ParentID],
			Agent:     cur.snap.Agent,
			Title:     cur.snap.Title,
			Depth:     cur.depth,
			Status:    status,
		})
		for _, child := range byParent[cur.snap.ID] {
			queue = append(queue, node{snap: child, depth: cur.depth + 1})
		}
	}
	return out, nil
}
