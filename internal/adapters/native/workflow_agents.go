package native

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

// factoryWorkflowAgents adapts Native subagent spawning for declarative workflows.
type factoryWorkflowAgents struct {
	factory *Factory
	parent  domain.Conversation
	session domain.SessionID
	emit    func(domain.Event)
	mu      sync.Mutex
	convIDs map[domain.SessionID]string
}

func (w *factoryWorkflowAgents) StartWorkflowChild(ctx context.Context, spec nativecore.WorkflowAgentSpec) (domain.SessionID, error) {
	t := &taskTools{
		base:    noBaseTools{},
		factory: w.factory,
		parent:  w.parent,
		session: w.session,
		emit:    w.emit,
	}
	res, err := t.spawn(ctx, spawnInput{
		Agent:          string(domain.AgentNative),
		Task:           spec.Prompt,
		Title:          spec.Title,
		Background:     false,
		Model:          spec.Model,
		PermissionMode: spec.PermissionMode,
	})
	if err != nil {
		return "", err
	}
	sid := res.SessionID
	if sid == "" {
		sid = domain.SessionID(res.ID)
	}
	w.mu.Lock()
	if w.convIDs == nil {
		w.convIDs = map[domain.SessionID]string{}
	}
	w.convIDs[sid] = res.ID
	w.mu.Unlock()
	return sid, nil
}

func (w *factoryWorkflowAgents) WaitWorkflowChild(ctx context.Context, id domain.SessionID, limit time.Duration) (nativecore.WorkflowOutcome, error) {
	w.mu.Lock()
	convID := w.convIDs[id]
	w.mu.Unlock()
	if convID == "" {
		convID = string(id)
	}
	t := &taskTools{
		base:    noBaseTools{},
		factory: w.factory,
		parent:  w.parent,
		session: w.session,
		emit:    w.emit,
	}
	raw, err := t.wait(ctx, taskResult{ID: convID, SessionID: id}, limit)
	if err != nil {
		return nativecore.WorkflowOutcome{}, err
	}
	var parsed taskResult
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nativecore.WorkflowOutcome{SessionID: id, Status: "completed", Result: raw}, nil
	}
	status := parsed.Status
	if status == "" {
		status = "completed"
	}
	if parsed.Error != "" && status == "completed" {
		status = "failed"
	}
	return nativecore.WorkflowOutcome{
		SessionID: id,
		Status:    status,
		Result:    parsed.Result,
		Error:     parsed.Error,
	}, nil
}

func (w *factoryWorkflowAgents) InterruptWorkflowChild(_ context.Context, id domain.SessionID) error {
	w.mu.Lock()
	convID := w.convIDs[id]
	w.mu.Unlock()
	if convID == "" {
		convID = string(id)
	}
	w.factory.interruptSingleNativeChild(convID)
	return nil
}

var _ nativecore.WorkflowAgents = (*factoryWorkflowAgents)(nil)
